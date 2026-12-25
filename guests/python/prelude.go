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
const prelude = `
import os, sys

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

class _HailSubprocessFinder:
    @classmethod
    def find_spec(cls, name, path=None, target=None):
        if name != "subprocess":
            return None
        for finder in sys.meta_path:
            if finder is cls or not hasattr(finder, "find_spec"):
                continue
            spec = finder.find_spec(name, path, target)
            if spec is not None:
                break
        else:
            return None
        run = spec.loader.exec_module
        def exec_module(module):
            run(module)
            if not hasattr(module, "_fork_exec"):
                module._fork_exec = _hail_fork_exec
        spec.loader.exec_module = exec_module
        return spec

sys.meta_path.insert(0, _HailSubprocessFinder)
`
