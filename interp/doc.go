// Package interp is the interpreter of hail: the state of a shell, and the
// code that runs the tree of package syntax.
//
// The package ports the interpreter of brush-core, as docs/PORT.md maps it.
// Each file names the file of brush that it follows. hail runs on goroutines
// and not on the async tasks of brush, so the port takes the behavior and
// the messages of brush, and not its structure. Where brush and bash differ,
// the package follows bash 5.3, whose answers are the golden files of the
// YAML cases.
//
// # The state of a shell
//
// A [Shell] holds the variables, the functions, the options, the positional
// parameters, $?, the working directory, the umask, the table of file
// descriptors and the [vfs.Namespace] of its files. The directory and the
// umask are fields. The shell never calls os.Chdir, os.Setenv or
// syscall.Umask, and never calls dup2 on the descriptors of hail (D7).
//
// # Reading a program
//
// [Shell.Run] reads one complete command, runs it, and then reads the next
// one, as bash does, through syntax.Reader (W28). It reads its input one
// byte at a time, so a child that reads the same input finds the rest of
// the script. . and eval, the action of a trap and the REPL read the same
// way. Each command takes the options of the shell at the time that it is
// read. With shopt expand_aliases on, they include the aliases, which the
// reader expands while it reads (W24). So a definition takes effect from
// the next command that the shell reads. brush expands an alias when a
// simple command runs, and hail does not.
//
// # Descriptors
//
// The table of descriptors maps a number to an open file. A redirection
// changes the table and nothing else. Two descriptors that a duplication
// made share one open file, which closes when the last descriptor that
// refers to it goes away. Only a child gets real descriptors: the table
// gives each one as an *os.File in proc.Attr.Files. An open file that is
// not an *os.File, such as the body of a here-document, goes to the child
// through a pipe and a goroutine that copies the data.
//
// # Subshells
//
// A subshell runs on a copy of the state (D6): the variables, the
// functions, the options and the parameters are copied, and the copy of the
// table shares the open files of its parent. Each stage of a pipeline of
// more than one command runs in a subshell on a goroutine of its own, joined
// to the next stage by a pipe of the system, so that a child gets a real
// descriptor. WebAssembly has no such pipe, and uses one in memory. A
// subshell in parentheses runs on the goroutine of its caller, which waits
// for it anyway. Every child starts through package proc.
//
// A command substitution runs in a subshell on the goroutine of its caller
// too, and a goroutine reads its output from a pipe (subst.go). A list that
// ends with &, a process substitution and a coprocess each run as a job: a
// subshell on a goroutine of its own, with a made-up process ID as its $!
// (job.go, procsubst.go). A made-up process ID is above every process ID
// that a system gives, so kill never reaches a real process with one. A
// signal that kill sends to a job ends the job, or goes to the program of
// a job of one simple command. wait waits for the jobs of the shell.
//
// bash starts a process for each subshell, so a script that starts
// subshells without end stops when the system refuses a process. hail
// counts its subshells instead. It refuses a subshell past a depth of 256,
// or past 4096 subshells on goroutines at once, with the error of bash for
// a process that the system refused.
//
// A child whose umask or limits differ from those of hail starts through a
// copy of hail, which sets them and then runs the child in its own process
// (D6, proc.RunStarter). Config.Self names that copy.
//
// # Exit, return, break and continue
//
// A function of the executor returns an error value to change the flow of
// a script. exit returns an *exitError, return a *returnError, and break
// and continue a *loopError. Each one rises through its callers to the
// construct that it ends: a loop, a function or a sourced file, or a
// subshell or the shell. A subshell turns each one into its status, so exit
// in a subshell ends only the subshell. A *discardError abandons the
// complete command that runs, as bash does after an assignment to a
// readonly variable. In an interactive shell, outside a subshell, it
// abandons only the complete command of the text of ., eval, fc or bind -x
// that runs, and that text goes on, as parse_and_execute of bash does. No
// panic is used, and none crosses a goroutine.
//
// # Variables and arrays
//
// A variable is a scalar, an indexed array or an associative array, with
// the attributes of declare. An indexed array keeps its indices sorted, so
// it can be sparse. An associative array keeps its keys in the buckets of
// a hash table as bash does, so that ${!a[@]} lists them in the order of
// bash. Each assignment applies the attributes of its variable: declare -i
// evaluates the value as arithmetic, and -l, -u and -c change its case. The
// shell keeps FUNCNAME, BASH_SOURCE, BASH_LINENO and PIPESTATUS up to date
// as arrays, from its call stack and its pipelines.
//
// The declaration builtins declare, typeset, local, export and readonly
// get the assignments of arrays in their arguments as they were written,
// and expand them once they know the kind of each variable. So the keys of
// declare -A a=([k]=v) are text, and not arithmetic.
//
// # Builtins
//
// The builtins live in this package, one file for each builtin or small
// family, named builtin_*.go after it, with the file of brush-builtins that
// it follows in its header. A builtin reads and changes the variables, the
// options, the functions, the descriptors and the call stack of the shell,
// which are unexported. A package of their own needs all of that
// exported, so they stay beside the state that they change, and the API
// of the package stays small. builtins.go holds the table of builtins.
//
// In POSIX mode, a special builtin comes before a function, the
// assignments before it stay, and its usage and assignment errors end a
// shell that is not interactive, as in bash.
//
// # Traps
//
// trap.go runs the traps EXIT, ERR, DEBUG and RETURN at the points that
// bash runs them. Each process of the shell has a queue of signals
// (signals.go): the shell at the top, and each subshell, which runs in a
// goroutine with a process ID of its own. kill puts a signal in the queue
// of its process, and Shell.HandleSignals puts each signal that another
// process sends to hail in the queue of the shell at the top. A shell takes
// its signals between two commands and while it waits, and runs the trap,
// ignores the signal or ends, as bash does. While the line editor of an
// interactive shell waits for a key, Shell.AtPrompt acts on the signals
// that bash acts on while readline waits, and prints the notices of set -b
// (atprompt.go).
//
// # Jobs
//
// job.go, jobctl.go and builtin_jobs.go hold the jobs and job control. A
// job of & runs in a subshell on a goroutine. When the shell is hail
// itself, the job also gets a keeper, a copy of hail whose process ID is
// the $! of the job, so that another program sees the job and signals it
// (proc.Keeper). The keeper stops and goes on with a job of one command, or
// with the subshell of the job, so that SIGCONT from another program makes
// the job go on (job.goOn). With set -m, a program of the foreground leads a process
// group of its own and gets the terminal, a job of & runs in the process
// group of its keeper, and a pipeline or a subshell of the foreground gets
// a keeper too, which leads its group. Shell.SetTerminal takes the
// terminal for an interactive shell.
//
// # Windows
//
// windows.go holds the rules that the shell follows on Windows (W12). The
// shell names a path as Git Bash does, as in /c/x, and msys.go converts
// the arguments and the environment of a program of Windows as Git Bash
// does (D36). PATH and CDPATH are lists split by ":", and Path in the
// environment becomes PATH. A command is found with the extensions of PATHEXT. A file can run
// when its extension is in PATHEXT, or when it starts with "#!" or "MZ", as
// Cygwin decides, so test -x decides the same way. A script with a #! line
// runs through the program that the line names, found in PATH by its last
// name. The shell drops the CR of each CRLF of the text that it reads, and
// a command substitution drops the CRs at its end, as Git for Windows does.
// A process substitution that is a word gives a temporary file (D12), and
// /dev/null is the device NUL. Ctrl-C reaches the shell through os/signal,
// kill reaches a program through proc.Kill, and the shell has no job
// control: no keeper, no process group and no stop.
//
// # What is left out
//
// An expansion that package expand does not give yet ends the shell with
// a message. A program cannot see or signal the process ID of a subshell,
// a pipeline stage or a process substitution, which hail makes up. Windows
// has no job control: fg, bg, Ctrl-Z and the stop of a job need a stop,
// which Windows does not have.
//
// # Key bindings
//
// bind works on a model of the keymaps of readline, which is what it
// prints, with or without a terminal (bind.go). An interactive shell on a
// terminal gets a KeyBinder from package repl, and each change to the model
// goes to it too, so that the keys that the editor runs stay in step with
// what bind shows (keybinder.go). set -o vi and set -o emacs set the
// editing mode of the model, and a key that switches the mode in the editor
// sets the options, as in bash. RunKeyCommand runs a shell command of bind
// -x on the line, the cursor, the mark and the numeric argument of the
// editor, and CompleteAs completes a word as a file, a command, a
// variable, a user, a host or a pattern, for the keys of bash that do so
// whatever the word is.
package interp
