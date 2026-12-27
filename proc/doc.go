// Package proc starts a child process for hail. It is the only package of
// hail that starts a child (AGENTS.md, rule 14).
//
// # Two paths
//
// A build by Go starts a child through os/exec. A build by TinyGo cannot do
// that, because os.StartProcess of TinyGo refuses a directory, a SysProcAttr
// and any file. So a build by TinyGo on Linux starts a child with a spawner
// of its own, on raw system calls (D24). A build by TinyGo for another
// platform, and every WebAssembly build, cannot start a child. There, [Start]
// returns [ErrNotSupported], and [CanStart] is false. TinyGo 0.44.0 for Windows cannot call a
// function of a DLL, which golang.org/x/sys/windows and CreateProcess need,
// so no spawner is written for it.
//
// A build by Go uses the spawner for one kind of child, which enters the
// namespaces of another process (D127, [Enter]). os/exec cannot do that.
//
// Only the files that start a child carry a build constraint on tinygo. The
// API is the same for both compilers, and so is the behavior that the tests
// of this package check.
//
// # The promise of Start
//
// [Start] returns after the child called execve, or with the error of the
// step that failed, such as the error of execve. When Start fails, no child
// is left behind: the child either never started, or Start waited for it.
// When Start returns with no error, the process group and the terminal of
// [Attr] are already set.
//
// [Start] does not search $PATH. The shell finds the file and gives its path.
// [Start] changes no state of the whole process of hail, such as its
// directory, its environment or its descriptors (D7). The child gets each of
// them from [Attr].
//
// # The starter
//
// A child gets its umask and its limits of resources from the process that
// starts it, and hail does not change its own (D7). syscall.SysProcAttr has
// no field for either. So a child with a umask or limits of its own in
// [Attr] starts through a starter: a copy of hail, at the path
// [Attr.Starter], that sets them and then runs the child in its own process
// with execve (D6). The main function of hail calls [RunStarter] first, and
// a test binary that is a starter does the same in its TestMain.
//
// On FreeBSD and DragonFly, the package syscall gives a child its path as
// argv[0] when argv[0] is longer than the path. A child with such an
// argv[0], as from exec -a, starts through the starter too, when
// [Attr.Starter] is set.
//
// hail starts the starter with the arguments "hail --hail-starter" and
// nothing more, through /proc/self/exe on Linux. The starter first checks
// that its parent is the same binary with the same user and group IDs
// (D48). It reads its request from a pipe on descriptor 3, and gets the
// files of the child two places above their own, which it moves down at
// its start-up. A user who gives a copy of hail any argument, as through
// sudo, cannot make it a starter that does what the user asks (D56).
//
// The starter also gets the end of a pipe on descriptor 4, which closes when
// execve succeeds. When a step fails, the starter writes the step and the
// errno on it. So [Start] keeps its promise through a starter too, and the
// error of execve, such as ENOEXEC, reaches the shell as it does without a
// starter. Windows has no umask and no such limits, and leaves them out.
//
// # Windows
//
// A program on Windows gets its arguments as one command line, and splits
// it itself. [Start] joins the arguments by the rules of the C runtime of
// Microsoft, which CommandLineToArgvW follows, and runs a batch file,
// .bat or .cmd, through cmd.exe with a command line quoted by the rules of
// cmd.exe, as the standard library of Rust does since the fault known as
// BatBadBut (cmdline.go). The child gets only descriptors 0, 1 and 2.
//
// Windows has no signals between processes, no process groups as Unix has
// them, and no stops. Each child starts suspended, joins a job object, and
// then runs, so that every process that it starts joins the job too. A
// child that ignores SIGINT, as a program of a job of & does, or that
// asks for a process group, leads a console process group of its own, which
// Ctrl-C at the console does not reach. [Kill] sends Ctrl-Break for SIGINT
// to such a child, ends the whole job object for most other signals, and
// fails for the signals that stop a process. A child that Ctrl-C ended,
// and a program of Cygwin that a signal ended, report the signal in
// [Status]. A build by TinyGo for Windows cannot start a child (D24).
//
// The starter also sets the action of a signal in the child. os/exec cannot
// make a child ignore a signal that hail does not ignore, as a shell starts
// the programs of a list that ends with & with SIGINT and SIGQUIT ignored
// ([Attr.Ignore]), nor give the default action to a signal that hail
// ignores ([Attr.Default]). Under Go, such a child starts through the
// starter. The spawner of TinyGo sets the actions itself.
//
// # Job control
//
// [Process.WaitChange] reports a child that stops or goes on, as a shell
// with job control waits for its jobs, and [Process.PollChange] reports a
// change without a wait. hail waits for each child with wait4 itself, and
// never with Wait of exec.Cmd, which does not report a stop. [Attr.Setpgid] and [Attr.Foreground] give a child a process group
// and the terminal as it starts, and [SetForeground] gives the terminal
// back to hail. [Attr.Setsid] starts a child in a session of its own, as a
// test starts hail on a pseudo-terminal.
//
// A keeper ([StartKeeper]) is a copy of hail that stands for a job of the
// shell, which runs on goroutines (D6). Its process ID is the process ID of
// the job, and with job control its process group is the group of the job.
// It sends hail each signal that it gets, and hail sees it stop.
package proc
