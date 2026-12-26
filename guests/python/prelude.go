//go:build !tinygo && !js && !wasip1

package python

// prelude is the Python code that runs before the program. CPython on
// WebAssembly has no fork, so go-python v0.4.0 has neither
// subprocess._fork_exec nor os.system. subprocess falls back to
// _fork_exec for a program without a directory in its name, for a cwd and
// for close_fds, so `subprocess.run(["ls"])` fails with a NameError.
//
// The prelude gives subprocess a _fork_exec that starts the program with
// os.posix_spawn, which go-python gives, and gives os a system that runs
// /bin/sh -c. It patches subprocess when the program imports it, because an
// import of subprocess at each start costs about 0.15 s.
//
// On Windows, go-python starts a program with the path and the directory as
// Python names them, and Windows does not know those of the shell, such as
// /c/x. So the prelude starts hail there, with the path of Windows of its
// program file, and hail changes the directory and executes the program. It
// finds the program, its extension and its interpreter as a script of the
// shell does. The program gets its arguments in the form of Windows, as from
// Git Bash. The program /bin/sh, which shell=True and os.system start, is
// hail under its own name, because it runs the applets under that name only.
// The standalone binary of python takes the hail on PATH (D95). Without one, it
// starts no program.
const prelude = `
import os, sys

def _hail_find(names, env):
    """Returns the program to start through hail on Windows, or None."""
    names = [os.fsdecode(n) for n in names]
    exts = [""] + env.get("PATHEXT", ".COM;.EXE;.BAT;.CMD").lower().split(";")
    for name in names:
        if name in ("/bin/sh", "/bin/bash", "/usr/bin/sh", "/usr/bin/bash"):
            return name
        for ext in exts:
            if os.path.isfile(name + ext):
                return name + ext
    base = os.path.basename(names[-1]) if names else ""
    if base in ("sh", "bash") or base in _hail_applets:
        return base
    return None

def _hail_spawn_windows(names, args, env, actions):
    import errno
    if not _hail_self:
        raise OSError(errno.ENOTSUP, "this python starts a program through "
                      "hail, and hail is not on PATH")
    if env is None:
        env = os.environ
    env = {os.fsdecode(k): os.fsdecode(v) for k, v in env.items()}
    prog = _hail_find(names, env)
    if prog is None:
        raise FileNotFoundError(errno.ENOENT, os.strerror(errno.ENOENT))
    args = [os.fsdecode(a) for a in args]
    # hail reads the folder of /tmp and other paths from the environment in
    # the form of Windows, so a variable that did not change gets it back.
    for name, (shell, native) in _hail_env.items():
        if env.get(name) == shell:
            env[name] = native
    old = cwd = os.getcwd()
    # A path of Windows follows the directory before it, as in /c/x/C:/y.
    i = cwd.rfind(":/")
    if i > 1 and cwd[i - 2] == "/":
        cwd = cwd[i - 1:]
    # The directory of the interpreter must be one that Windows knows by the
    # same name while the program starts. "/" is the root of the drive.
    os.chdir("/")
    try:
        return _hail_posix_spawn(
            _hail_self,
            ["hail", "-c", _hail_run, "hail", cwd, args[0] if args else prog, prog] + args[1:],
            env, file_actions=actions)
    finally:
        os.chdir(old)

if _hail_windows:
    # subprocess and scripts call os.posix_spawn with the path of a program.
    _hail_posix_spawn = os.posix_spawn

    def _hail_spawn_path(path, argv, env, *, file_actions=(), **kwargs):
        import errno
        # A child on Windows starts with the default of each signal.
        kwargs.pop("setsigdef", None)
        if any(kwargs.values()):
            raise OSError(errno.ENOTSUP, "this python cannot give a child "
                          "a session, a process group or signals")
        try:
            return _hail_spawn_windows([path], list(argv), env, list(file_actions or ()))
        except FileNotFoundError as e:
            raise FileNotFoundError(e.errno, e.strerror, path) from None

    os.posix_spawn = _hail_spawn_path

def _hail_fork_exec(args, executable_list, close_fds, fds_to_keep, cwd,
                    env_list, p2cread, p2cwrite, c2pread, c2pwrite, errread,
                    errwrite, errpipe_read, errpipe_write, restore_signals,
                    start_new_session, process_group, gid, gids, uid, umask,
                    preexec_fn, *rest):
    import errno
    if (preexec_fn is not None or start_new_session
            or process_group not in (None, -1) or gid is not None
            or gids is not None or uid is not None or umask >= 0):
        raise OSError(errno.ENOTSUP, "this python cannot give a child "
                      "preexec_fn, a session, a process group, a user, "
                      "groups or a umask")
    actions = []
    for fd in (p2cwrite, c2pread, errread):
        if fd != -1:
            actions.append((os.POSIX_SPAWN_CLOSE, fd))
    for fd, fd2 in ((p2cread, 0), (c2pwrite, 1), (errwrite, 2)):
        if fd != -1:
            actions.append((os.POSIX_SPAWN_DUP2, fd, fd2))
    if close_fds:
        actions.append((os.POSIX_SPAWN_CLOSEFROM, 3))
    if env_list is None:
        env = os.environ
    else:
        env = dict(kv.split(b"=", 1) for kv in env_list)
    old = None
    if cwd is not None:
        old = os.getcwd()
        os.chdir(cwd)
    try:
        failure = None
        if _hail_windows:
            try:
                return _hail_spawn_windows(executable_list, args, env, actions)
            except FileNotFoundError as e:
                executable_list, failure = [], e
        for exe in executable_list:
            try:
                return os.posix_spawn(exe, args, env, file_actions=actions)
            except (FileNotFoundError, NotADirectoryError, PermissionError) as e:
                if failure is None or not isinstance(e, FileNotFoundError):
                    failure = e
        name = args[0] if args else executable_list[0]
        if isinstance(name, bytes):
            name = os.fsdecode(name)
        if failure is None:
            failure = FileNotFoundError(errno.ENOENT, os.strerror(errno.ENOENT))
        raise type(failure)(failure.errno, os.strerror(failure.errno), name)
    finally:
        if old is not None:
            os.chdir(old)

def _hail_system(command):
    import subprocess
    rc = subprocess.call(["/bin/sh", "-c", command])
    return rc << 8 if rc >= 0 else -rc

if not hasattr(os, "system"):
    os.system = _hail_system

def _hail_subprocess(module):
    if not hasattr(module, "_fork_exec"):
        module._fork_exec = _hail_fork_exec

def _hail_zone_of_datetime(module):
    exec(compile(_hail_datetime_code, "<hail>", "exec"), globals())
    _hail_datetime(module)

_hail_patches = {"subprocess": _hail_subprocess, "_datetime": _hail_zone_of_datetime}

class _HailLoader:
    """Loads a module with its own loader, and then patches it."""
    def __init__(self, spec):
        self._spec, self._loader = spec, spec.loader

    def __getattr__(self, name):
        return getattr(self._loader, name)

    def create_module(self, spec):
        return self._loader.create_module(spec)

    def exec_module(self, module):
        self._spec.loader = module.__loader__ = self._loader
        self._loader.exec_module(module)
        _hail_patches[self._spec.name](module)

class _HailFinder:
    @classmethod
    def find_spec(cls, name, path=None, target=None):
        if name not in _hail_patches:
            return None
        for finder in sys.meta_path:
            if finder is cls or not hasattr(finder, "find_spec"):
                continue
            spec = finder.find_spec(name, path, target)
            if spec is not None:
                if spec.loader is not None:
                    spec.loader = _HailLoader(spec)
                return spec
        return None

sys.meta_path.insert(0, _HailFinder)
`
