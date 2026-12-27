# D48. hail runs an applet in its own process when the file that the search finds is hail

Status: Decided. Amended by D76 for the name hail, by D79 for making the links, and by D118 for the option hailapplets.

The maintainer proposed on 2026-12-06 that each applet is also a link on the
disk, such as `/usr/bin/cp` to `hail`. Another program that runs the link
starts hail, which runs the applet by the name of the binary. When hail
itself runs a command and the file that it finds is hail, it runs the applet
in its own process. When the file is another program, hail runs that
program. This decision holds that rule with the details that the code and
two models added. The maintainer accepted it on 2026-12-27.

## The rules

- The search keeps the order of bash: a function, a builtin, then a file.
  An applet is not a builtin. `type`, `command -v`, `hash` and `$_` show
  the path of the file, as for any program.
- hail compares the file that the search finds, or the path that a command
  names, with its own binary by device and inode, as `os.SameFile` does. A
  chain of symbolic links and a hard link both match. The text of a link
  does not decide. hail records its own identity at start-up.
- The file must be hail, and the last element of its name must be an
  applet of this build. The kernel must also run the file with no change of
  rights or rules: it is executable for the effective IDs, its file system
  is not mounted `noexec`, it has no set-ID bit and no file capabilities,
  and no security module confines hail (D56). Then the applet runs in the
  process of the shell. Otherwise the file runs as a program.
- hail holds its own binary open from start-up. On Linux without `/proc`,
  every file runs as a program.
- Any other file starts as a program: a real GNU `cp` that replaced the
  link, and a link to another copy of hail.
- A hashed path gets one `stat` before each run, so that a replaced link
  runs the new program.
- A name with no file on `PATH` is not found. The shell prints its usual
  message, such as `hail: cp: command not found`, with status 127. The
  maintainer decided on 2026-12-06 that the shell option
  `applet_fallback` of `shopt` changes this. It is off by default. When it
  is on, an applet of this build runs when no file has its name. A build
  that cannot start a process, such as a WebAssembly build, starts with
  the option on.
- When the shell option `applet_process` of `shopt` is on, each applet
  runs as a copy of hail with the name of the applet, and never in the
  process of the shell. The maintainer decided on 2026-12-06 that it is on
  by default in an interactive shell, and off in a script. A shell whose
  effective user ID is 0, and a shell that a security module such as
  SELinux or AppArmor confines, run every applet as a copy of hail,
  whatever the option says. A build that cannot start a process, such as a
  WebAssembly build, has the option off.
- These two options exist only in a build that holds an applet, so that
  `shopt` in any other build lists what bash lists. `config.yaml` can set
  them for an interactive shell, as it sets any option of `shopt`.
- `exec` replaces the shell with a copy of hail named for the applet. With
  `applet_fallback` on, `exec` of a name that no file has does the same.
  `type` and `command -v` still find no file for that name.
- A wrapper, such as `env`, `timeout`, `xargs` or `find -exec`, finds its
  program as a file on `PATH`, as GNU does, and never as a function, an
  alias or a builtin of the shell (D56). If that file is hail, the rules
  above run the applet. A wrapper that sets an attribute of a process,
  such as `nice`, `nohup`, `chroot` or `setsid`, starts its program as a
  real process. Until W83, `timeout` also starts its program as a process,
  because an applet in the shell cannot yet end in the middle of a read.
- `hail`, `sh`, `bash` and `rbash` are never names of applets.
- Started under the name of an applet, hail runs the applet as a whole
  process, before the start-up of the shell. An applet that a signal ended
  ends hail with the same signal.
- The main function checks the name first. A binary that runs under the
  name of a known applet never reads `--hail-starter`, `--applet` or any
  other option of hail. It gives every argument to the applet, as the GNU
  program does. hail starts its own starter and keeper with `argv[0]` set
  to `hail`, whatever the name of the file is.
- On Linux, a starter or a keeper also checks that its parent process is
  the same binary as itself, by device and inode of `/proc/<ppid>/exe`, and
  runs with the same user and group IDs as that parent. Otherwise it fails
  with status 127. A user can type any argument after `sudo`, but cannot
  make `sudo` the copy of hail that started the process. A starter in a new
  user namespace cannot read `/proc/<ppid>/exe`, and checks only the IDs.
  It holds no right that the process that made the namespace lacks.
- hail, its links and its standalone binaries (D54) are never installed
  setuid or setgid. `sudo`, `doas`, `su` and other programs that change the
  user stay out (D47).
- `hail --applet=cp a b` runs the applet `cp` with the operands `a b`,
  with no link. The maintainer accepted this form on 2026-12-06. bash has
  no option of that name.
- The build knows the names of every applet of the project. A known name
  that this build lacks fails with status 127, so that a link to the wrong
  build never starts a shell that reads the operands as a script.

## Why

The rule keeps `PATH` in charge. An administrator who installs GNU `cp`
gets GNU `cp`, and `type` tells the truth. GPT-6 Astra and Gemini 3.1 Pro
both preferred the identity of the file to the text of the link, and
rejected a rule that lets an applet win over any program of its name.
Gemini proposed a shell option that puts applets before `PATH`, as BusyBox
does. The maintainer chose an option that runs an applet only when `PATH`
holds no file of its name, and left it off by default.

Today `RunStarter` in `proc/starter.go` runs when the second argument is
`--hail-starter`, whatever the name of the binary is. With links, `sudo ls
--hail-starter -- /bin/sh` then runs a shell as root, under a sudoers rule
such as `user ALL=(root) /usr/bin/ls *`, which is safe with GNU `ls`. The
check of the name and the check of the parent close that hole.

A link that another program runs starts a copy of hail. On 2026-12-06 a
copy of hail took 1.9 ms to start, and a C program 0.3 ms. The start of an
applet without the start-up of the shell is W82, and W88 measures it.
