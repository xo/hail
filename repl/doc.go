// Package repl is the interactive shell of hail: the loop that shows a
// prompt, reads a command, runs it and shows the next prompt.
//
// The package ports what brush-interactive does around its line editors.
// rline replaces those editors, and transit, with its bash grammar, colors
// the line and finds what the cursor completes (D5). The shell itself, in
// package interp, expands the prompts, keeps the history, runs the
// commands and gives the completions. This package joins the two.
//
// # Two readers
//
// When standard input and standard error are both terminals, rline reads
// each command, with editing, the history, completion and colors. Enter
// ends the command only when the parser says that it is complete, after it
// expands the aliases, so a
// command of several lines comes back at once, and rline draws PS2 at the
// start of each line after the first.
//
// Otherwise, such as when a pipe feeds hail -i, the shell reads one byte at
// a time from its descriptor 0, so that a command that reads standard input
// finds the rest of it, as in bash. The prompts and an echo of each line go
// to standard error, as readline writes them when it cannot edit.
//
// # Key bindings
//
// rline reads the defaults of readline and the inputrc file of the user.
// The terminal reader is also the interp.KeyBinder of the shell, so that
// bind, set -o vi and the key bindings of config.yaml change the keys of
// rline, through its methods Bind, Unbind, AddCommand and SetVariable
// (rline's D76). It adds, as commands of rline, the functions of bash that
// readline does not have and that hail can run (keys.go): the five that
// complete a file, a command, a variable, a user or a host, and the five
// that list them, through a completer of their own (rline's D80), the
// three of patterns, dynamic-complete-history, dabbrev-expand, the five of
// shell words, which kill onto the kill ring (rline's D83, words.go),
// display-shell-version, which writes below the line (rline's D85), and
// edit-and-execute-command and vi-edit-and-execute-command, which run the
// editor and the command after rline accepts the line and leaves raw mode
// (rline's D85). A key that completes lists the matches on the next press
// after a press that completed nothing, as in bash (rline's D84). A shell
// command of bind -x has the terminal while it runs (rline's D81), and
// sees the mark and the numeric argument (rline's D82).
//
// # Signals
//
// The shell receives its signals itself, through interp.Shell.HandleSignals,
// which main calls: an interactive shell ignores SIGTERM and SIGQUIT, and
// Ctrl-C abandons the command list that runs. With job control, which
// interp.Shell.SetTerminal turns on, Ctrl-Z stops the job in the
// foreground. Before each prompt, interp.Shell.BeforePrompt prints the jobs
// that ended or stopped, and interp.Shell.NotifyJobs those that did so while
// PROMPT_COMMAND and the commands of PS1 ran.
//
// While rline waits for a key, the shell runs what bash runs while readline
// waits: the trap of a signal that readline catches, such as SIGWINCH, and
// with set -b the notice of a job that ended. The shell asks for it through
// interp.Shell.SetPromptWaker, and rline runs interp.Shell.AtPrompt on the
// goroutine of ReadLine and draws the line again below (rline's D87). A trap
// of any other signal, such as SIGUSR1, runs before the next command.
package repl
