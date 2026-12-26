//go:build linux

package app

// The tests of the interactive shell on a pseudo-terminal (W10). Each
// session runs the test binary as hail on a pseudo-terminal, sends keys,
// and compares the screen after each step with a golden transcript in
// testdata/pty. Run the tests with -update to write the transcripts again,
// and read the diff before you keep it: a transcript holds what hail does,
// and a wrong answer that is written down passes from then on.
//
// Each session runs in a new home directory, with INPUTRC and
// XDG_CONFIG_HOME in it, so that no file of the person who runs the test
// reaches hail. Run the tests through contrib/contain.sh, as every run of
// hail.

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// update writes the golden transcripts again.
var update = flag.Bool("update", false, "write the golden transcripts of the pseudo-terminal tests")

// jobGone is a file of the home directory that defines the function gone, which
// ends the last job, writes "one", and returns when the job surely ended. The
// system has the process of the job until the shell knows that it ended.
const jobGone = `gone() {
	kill $!
	for ((n = 0; n < 1000; n++)); do kill -0 $! 2>/dev/null || break; sleep 0.01; done
	echo one
}
`

// sessions are the recorded sessions.
func sessions() []session {
	return []session{
		{
			name:  "basic",
			about: "a command runs, a failed command and a syntax error leave the shell at its prompt, COLUMNS and LINES give the size of the terminal, and Ctrl-D ends the shell with the last status",
			steps: []step{
				{send: "echo hi" + keyEnter, expect: "test$ "},
				{send: "echo $COLUMNS $LINES $-" + keyEnter, expect: "test$ "},
				{send: "nosuchcommand" + keyEnter, expect: "test$ "},
				{send: "echo )" + keyEnter, expect: "test$ "},
				{send: "false" + keyEnter, expect: "test$ "},
				{send: keyCtrlD, expect: ended},
			},
		},
		{
			name:  "exit-status",
			about: "exit ends the shell with its status and writes exit",
			steps: []step{
				{send: "exit 3" + keyEnter, expect: ended},
			},
		},
		{
			name:  "continuation",
			about: "a command that is not complete shows PS2 on its next line, and runs once it is complete. A backslash at the end of the line joins the next line, and a backslash that another backslash quotes ends the line, as in bash",
			env:   []string{"PS2=more> "},
			steps: []step{
				{send: "if true" + keyEnter, expect: "more> "},
				{send: "then echo yes" + keyEnter, expect: "more> "},
				{send: "fi" + keyEnter, expect: "test$ "},
				{send: "echo 'a" + keyEnter, expect: "more> "},
				{send: "b'" + keyEnter, expect: "test$ "},
				{send: `echo c\` + keyEnter, expect: "more> "},
				{send: "d" + keyEnter, expect: "cd"},
				{send: `x=e\\` + keyEnter, expect: "test$ "},
				{send: `echo "[$x]"` + keyEnter, expect: `[e\]`},
			},
		},
		{
			name:  "prompt-escapes",
			about: "PS1 expands the escapes of bash and the variables, and the bytes between \\[ and \\] take no width",
			env:   []string{`PS1=\[\e[1m\][\#:\!] \W \$\[\e[0m\] `, "X=1"},
			steps: []step{
				{send: "cd /usr" + keyEnter, expect: "usr $ "},
				{send: `PS1='$X\n> '` + keyEnter, expect: "> "},
				{send: "X=2" + keyEnter, expect: "> "},
			},
		},
		{
			name:  "prompt-command",
			about: "PROMPT_COMMAND runs before each prompt and PS0 after each command is read, and $? stays",
			env:   []string{"PROMPT_COMMAND=echo before", `PS0=after\n`},
			ready: "test$ ",
			steps: []step{
				{send: "false" + keyEnter, expect: "test$ "},
				{send: "echo $?" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "history",
			about: "Up brings back the last command, history lists the commands, and the shell writes HISTFILE when it ends",
			env:   []string{"HISTCONTROL=ignorespace"},
			steps: []step{
				{send: "echo one" + keyEnter, expect: "test$ "},
				{send: " echo secret" + keyEnter, expect: "test$ "},
				{send: "echo two" + keyEnter, expect: "test$ "},
				{send: keyUp, expect: "echo two"},
				{send: keyEnter, expect: "test$ "},
				{send: "history" + keyEnter, expect: "test$ "},
				{send: "exit" + keyEnter, expect: ended},
			},
			check: func(home string) error {
				return wantFile(filepath.Join(home, ".local/state/hail/history"), "echo one\necho two\necho two\nhistory\nexit\n")
			},
		},
		{
			name:  "history-duplicates",
			about: "Up walks each copy of a line that the history holds more than once, as bash does with HISTCONTROL unset",
			steps: []step{
				{send: "echo one" + keyEnter, expect: "test$ "},
				{send: "echo two" + keyEnter, expect: "test$ "},
				{send: "echo one" + keyEnter, expect: "test$ "},
				{send: keyUp, expect: "one"},
				{send: keyUp, expect: "two"},
				{send: keyUp, expect: "one"},
				{send: keyEnter, expect: "test$ "},
				{send: "history" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "history-file",
			about: "the shell reads HISTFILE when it starts, and Up walks it",
			files: map[string]string{".local/state/hail/history": "echo from-file\n", ".bash_history": "echo from-bash\n"},
			steps: []step{
				{send: keyUp, expect: "from-file"},
				{send: keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "history-expansion",
			about: "!! runs the last command again, and the shell writes the line that it runs",
			steps: []step{
				{send: "echo one" + keyEnter, expect: "test$ "},
				{send: "!!" + keyEnter, expect: "test$ "},
				{send: "!nosuch" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "complete-command",
			about: "Tab completes the name of a command, a builtin among them",
			steps: []step{
				{send: "ech" + keyTab, expect: "echo "},
				{send: "done" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "complete-file",
			about: "Tab completes a file name after a command, with a / after a directory, and a list of matches",
			files: map[string]string{"file-one.txt": "1\n", "dir/inner.txt": "2\n", "other.txt": ""},
			steps: []step{
				{send: "cat fi" + keyTab, expect: "file-one.txt "},
				{send: keyEnter, expect: "test$ "},
				{send: "ls di" + keyTab, expect: "dir/"},
				{send: keyTab, expect: "inner.txt"},
				{send: keyEnter, expect: "test$ "},
				{send: "cat " + keyTab + keyTab, expect: "other.txt"},
				{send: "o" + keyTab, expect: "other.txt "},
				{send: keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "complete-variable",
			about: "Tab completes the name of a variable after $",
			env:   []string{"HAIL_TEST_VALUE=xyz"},
			steps: []step{
				{send: "echo $HAIL_TEST_V" + keyTab, expect: "VALUE"},
				{send: keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "complete-programmable",
			about: "a specification of complete completes the arguments of its command",
			steps: []step{
				{send: `complete -W "alpha beta" zz; zz() { echo "zz $*"; }` + keyEnter, expect: "test$ "},
				{send: "zz a" + keyTab, expect: "alpha "},
				{send: keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "interrupt-line",
			about: "Ctrl-C gives up the line that the user types, and the shell shows a new prompt",
			steps: []step{
				{send: "echo never", expect: "never"},
				{send: keyCtrlC, expect: "test$ "},
				{send: "echo after" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "line-editing",
			about: "Ctrl-A goes to the start of the line, and Backspace deletes",
			steps: []step{
				{send: "cho hi!", expect: "hi!"},
				{send: keyBackspace + keyCtrlA + "e", expect: "echo"},
				{send: keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "read-edit",
			about: "read -e reads a line with the line editor, which ends at Enter even when the line is not complete shell text",
			steps: []step{
				{send: `read -e -p "name? " x; echo "[$x]"` + keyEnter, expect: "name? "},
				{send: "it's", expect: "it's"},
				{send: keyCtrlA + "> ", expect: "> it's"},
				{send: keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "read-edit-initial",
			about: "read -e -i starts the line with its text, and an undo takes the text back out, as in bash 5.3",
			steps: []step{
				{send: `read -e -i abc -p "name? " x; echo "[$x]"` + keyEnter, expect: "\nname? "},
				{send: "d", expect: "d"},
				{send: keyEnter, expect: "test$ "},
				{send: `read -e -i xyz y; echo "[$y]"` + keyEnter, expect: "xyz"},
				{send: keyCtrlUndo, expect: ""},
				{send: "q" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "read-edit-history",
			about: "Up in read -e brings back the command that runs, which bash adds to the history before it runs it",
			steps: []step{
				{send: "echo one" + keyEnter, expect: "test$ "},
				{send: `read -e x; echo "[$x]"` + keyEnter, expect: ""},
				{send: keyUp, expect: "read -e x"},
				{send: keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "read-edit-eof",
			about: "Ctrl-D on an empty line of read -e ends the input, and read fails. With bracketed paste on, readline moves below the line first, so the next output starts on a new row, as in bash 5.3",
			steps: []step{
				{send: `read -e x; echo "status $?"` + keyEnter, expect: ""},
				{send: keyCtrlD, expect: "test$ "},
				{send: keyCtrlD, expect: ended},
			},
		},
		{
			name:  "ignoreeof-paste",
			about: "with ignoreeof and bracketed paste on, Ctrl-D moves below the prompt, and bash writes its message on the next row",
			steps: []step{
				{send: "set -o ignoreeof" + keyEnter, expect: "test$ "},
				{send: keyCtrlD, expect: "test$ "},
				{send: "exit" + keyEnter, expect: ended},
			},
		},
		{
			name:  "ignoreeof",
			about: "with ignoreeof, Ctrl-D does not end the shell, and says how to leave. set -o ignoreeof sets IGNOREEOF to 10 over the value of the environment, and a value of IGNOREEOF counts again. With bracketed paste off, bash writes the message and exit after the prompt, on its line",
			env:   []string{"IGNOREEOF=1"},
			files: map[string]string{".inputrc": "set enable-bracketed-paste off\n"},
			steps: []step{
				{send: "set -o ignoreeof" + keyEnter, expect: "test$ "},
				{send: keyCtrlD, expect: "test$ "},
				{send: keyCtrlD, expect: "test$ "},
				{send: "echo $IGNOREEOF" + keyEnter, expect: "test$ "},
				{send: "IGNOREEOF=1" + keyEnter, expect: "test$ "},
				{send: keyCtrlD, expect: "test$ "},
				{send: keyCtrlD, expect: ended},
			},
		},
		{
			name:  "config-bindings",
			about: "the key bindings of config.yaml go over those of the inputrc file, which still hold for the other keys, and bind shows both",
			files: map[string]string{
				".inputrc":                 "\"\\C-o\": \"echo from-inputrc\"\n\"\\C-t\": \"echo also-inputrc\"\n",
				".config/hail/config.yaml": "editor:\n  bindings:\n    - '\"\\C-o\": \"echo from-config\"'\n",
			},
			steps: []step{
				{send: keyCtrlO, expect: "from-config"},
				{send: keyEnter, expect: "test$ "},
				{send: keyCtrlT, expect: "also-inputrc"},
				{send: keyEnter, expect: "test$ "},
				{send: "bind -s" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "config-vi",
			about: "editor.vi of config.yaml starts the editor in vi mode, and the key bindings of config.yaml go to the keymap of vi insert mode",
			files: map[string]string{
				".config/hail/config.yaml": "editor:\n  vi: true\n  bindings:\n    - '\"\\C-o\": \"echo vi-config\"'\n",
				// After Esc, rline waits keyseq-timeout for the rest of a
				// key sequence, as readline does. The test waits less
				// than the 500 ms of the default.
				".inputrc": "set keyseq-timeout 50\n",
			},
			steps: []step{
				{send: keyCtrlO, expect: "vi-config"},
				{send: keyEnter, expect: "test$ "},
				{send: "echo abcd", expect: "abcd"},
				{send: keyEsc, expect: ""},
				{send: "x", expect: ""},
				{send: keyEnter, expect: "test$ "},
				{send: "echo $SHELLOPTS" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "bind-prompt",
			about: "bind at the prompt changes the next key, and bind -r takes the binding away",
			steps: []step{
				{send: `bind '"\C-o": "echo bound"'` + keyEnter, expect: "test$ "},
				{send: keyCtrlO, expect: "bound"},
				{send: keyEnter, expect: "test$ "},
				{send: `bind -r '\C-o'` + keyEnter, expect: "test$ "},
				{send: "echo x" + keyCtrlO, expect: "x"},
				{send: keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "bind-x",
			about: "a shell command of bind -x changes the line and the cursor through READLINE_LINE and READLINE_POINT",
			steps: []step{
				{send: `up() { READLINE_LINE=${READLINE_LINE^^}; READLINE_POINT=0; }` + keyEnter, expect: "test$ "},
				{send: `bind -x '"\C-o": up'` + keyEnter, expect: "test$ "},
				{send: "echo hi", expect: "hi"},
				{send: keyCtrlO, expect: "HI"},
				{send: "echo ", expect: "echo ECHO"},
				{send: keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "set-vi",
			about: "set -o vi at the prompt puts the next line in vi mode, where Esc and x delete a character, and set -o emacs puts it back",
			// The wait after Esc, as in config-vi.
			files: map[string]string{".inputrc": "set keyseq-timeout 50\n"},
			steps: []step{
				{send: "set -o vi" + keyEnter, expect: "test$ "},
				{send: "echo abcd", expect: "abcd"},
				{send: keyEsc, expect: ""},
				{send: "x", expect: ""},
				{send: keyEnter, expect: "test$ "},
				{send: "set -o | grep -e ^vi -e ^emacs" + keyEnter, expect: "test$ "},
				{send: "set -o emacs" + keyEnter, expect: "test$ "},
				{send: "cho emacs" + keyCtrlA + "e", expect: "echo"},
				{send: keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "edit-and-execute-vi",
			about: "v in vi command mode edits the line in $EDITOR and runs what the editor leaves, as in bash 5.3",
			env:   []string{"EDITOR=sed -i s/one/two/"},
			steps: []step{
				{send: "set -o vi" + keyEnter, expect: "test$ "},
				{send: "echo one", expect: "one"},
				{send: keyEsc + "v", expect: "test$ "},
				{send: "echo three" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "edit-and-execute",
			about: "Ctrl-X Ctrl-E edits the line in $EDITOR and runs what the editor leaves, and the history holds both",
			env:   []string{"EDITOR=sed -i s/one/two/"},
			steps: []step{
				{send: "echo one", expect: "one"},
				{send: keyCtrlX + keyCtrlE, expect: "test$ "},
				{send: "history" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "complete-filename",
			about: "Esc / completes a file name, even where a command name goes",
			files: map[string]string{"file-one.txt": "1\n"},
			steps: []step{
				{send: "fil" + keyEsc + "/", expect: "file-one.txt"},
				{send: keyCtrlA + "cat ", expect: "cat"},
				{send: keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "complete-filename-list",
			about: "Esc / completes a file name as far as the matches agree, the next Esc / changes nothing, the one after it lists the matches, and Ctrl-X / lists them, as in bash 5.3",
			files: map[string]string{"file-one.txt": "1\n", "file-two.txt": "2\n"},
			steps: []step{
				{send: "cat fil" + keyEsc + "/", expect: ""},
				{send: keyEsc + "/", expect: ""},
				{send: keyEsc + "/", expect: "file-two.txt"},
				{send: keyCtrlX + "/", expect: "file-two.txt"},
				{send: "o", expect: "o"},
				{send: keyEsc + "/", expect: ""},
				{send: keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "complete-variable-list",
			about: "Esc $ completes the name of a variable, with or without the $, a press that completes nothing lists the matches on the next press, Ctrl-X $ lists them, and Tab lists them with the $ in the same way, as in bash 5.3",
			env:   []string{"ZZ_A=1", "ZZ_B=2"},
			steps: []step{
				{send: "echo $ZZ" + keyEsc + "$", expect: ""},
				{send: keyEsc + "$", expect: ""},
				{send: keyEsc + "$", expect: "ZZ_B"},
				{send: keyCtrlX + "$", expect: "ZZ_B"},
				{send: keyCtrlU + "echo ZZ_" + keyEsc + "$", expect: ""},
				{send: keyEsc + "$", expect: "ZZ_B"},
				{send: keyCtrlU + "echo $ZZ" + keyTab, expect: ""},
				{send: keyTab, expect: ""},
				{send: keyTab, expect: "ZZ_B"},
				{send: keyCtrlU, expect: ""},
			},
		},
		{
			name:  "complete-keys",
			about: "Esc ~, Esc @ and Esc ! complete a user, a host of HOSTFILE and a command, Ctrl-X @ lists the hosts, Ctrl-X g lists what a pattern matches, Ctrl-X * puts it in, Esc g completes a pattern, and Esc Tab completes a word of the history, as in bash 5.3",
			env:   []string{"HOSTFILE=hosts"},
			files: map[string]string{"a1.txt": "", "a2.txt": "", "hosts": "127.0.0.1 alpha beta\n"},
			steps: []step{
				{send: "echo ~roo", expect: "roo"},
				{send: keyEsc + "~", expect: ""},
				{send: keyCtrlU + "ssh al", expect: "al"},
				{send: keyEsc + "@", expect: ""},
				{send: keyCtrlU + "ssh @b", expect: "b"},
				{send: keyEsc + "@", expect: ""},
				{send: keyCtrlU + "x @", expect: "@"},
				{send: keyCtrlX + "@", expect: "beta"},
				{send: keyCtrlU + "ech", expect: "ech"},
				{send: keyEsc + "!", expect: ""},
				{send: keyCtrlU + "ls a*", expect: "*"},
				{send: keyCtrlX + "g", expect: "a2.txt"},
				{send: keyCtrlX + "*", expect: ""},
				{send: keyCtrlU + "ls a?", expect: "?"},
				{send: keyEsc + "g", expect: ""},
				{send: keyCtrlU + "echo uniqueword" + keyEnter, expect: "test$ "},
				{send: "echo uni", expect: "uni"},
				{send: keyEsc + keyTab, expect: ""},
				{send: keyCtrlU, expect: ""},
			},
		},
		{
			name:  "complete-command-list",
			about: "Esc ! on a name that the matches cannot complete further lists them on the second press, as in bash 5.3",
			steps: []step{
				{send: "zzfun_alpha() { :; }; zzfun_beta() { :; }" + keyEnter, expect: "test$ "},
				{send: "zzfun_" + keyEsc + "!", expect: ""},
				{send: keyEsc + "!", expect: "zzfun_beta"},
				{send: keyCtrlU, expect: ""},
			},
		},
		{
			name:  "dabbrev-expand",
			about: "dabbrev-expand puts in the newest word of the history that starts with the word at the cursor, with no space after it, and the next press puts in the next word, as in bash 5.3",
			steps: []step{
				{send: `bind '"\C-o": dabbrev-expand'` + keyEnter, expect: "test$ "},
				{send: "echo alpha1 beta" + keyEnter, expect: "test$ "},
				{send: "echo alpha2" + keyEnter, expect: "test$ "},
				{send: "echo al" + keyCtrlO, expect: "alpha2"},
				{send: keyCtrlO, expect: ""},
				{send: keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "display-shell-version",
			about: "Ctrl-X Ctrl-V writes the version of bash below the line, and the line comes back below it, as in bash 5.3. hail gives the release that it follows",
			steps: []step{
				{send: "echo abc", expect: "abc"},
				{send: keyCtrlX + keyCtrlV, expect: "GNU bash"},
				{send: keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "line-wrap",
			about: "a line wider than the terminal goes on in the next row, with no mark, and each line of a command after the first starts with PS2 at the left edge, as in bash 5.3. bash fills each row to the edge, and starts a row that only wraps at the left edge. rline ends the row two columns early, and draws PS2 in front of such a row",
			env:   []string{"PS2=> "},
			steps: []step{
				{send: "echo " + strings.Repeat("a", 90), expect: "aaaa"},
				{send: keyEnter, expect: "test$ "},
				{send: "for i in 1; do" + keyEnter, expect: "> "},
				{send: "echo " + strings.Repeat("b", 90) + keyEnter, expect: "> "},
				{send: "done" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "bind-x-output",
			about: "the output of a shell command of bind -x goes where the line was, and the prompt and the line come back below it, as in bash 5.3",
			steps: []step{
				{send: `bind -x '"\C-o": echo "output of bind -x"'` + keyEnter, expect: "test$ "},
				{send: "echo abc", expect: "abc"},
				{send: keyCtrlO, expect: "output of bind -x"},
				{send: keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "bind-x-read",
			about: "a shell command of bind -x can read the terminal, which echoes what the user types. bash 5.3 leaves the terminal as readline sets it, with no echo, and Enter sends a carriage return that read does not end at",
			steps: []step{
				{send: `bind -x '"\C-t": read -r -p "name? " n; READLINE_LINE+=" $n"'` + keyEnter, expect: "test$ "},
				{send: "echo abc", expect: "abc"},
				{send: keyCtrlT, expect: "name? "},
				{send: "zed" + keyEnter, expect: "abc zed"},
				{send: keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "bind-x-mark",
			about: "a shell command of bind -x sees the mark in READLINE_MARK and a numeric argument in READLINE_ARGUMENT, only when one was typed, and moves the mark, as in bash 5.3",
			steps: []step{
				{send: `m() { echo "mark=$READLINE_MARK point=$READLINE_POINT"; }` + keyEnter, expect: "test$ "},
				{send: `mk() { m; echo "arg=${READLINE_ARGUMENT-none}"; READLINE_MARK=2; }` + keyEnter, expect: "test$ "},
				{send: `bind -x '"\C-o": mk'` + keyEnter, expect: "test$ "},
				{send: ": abcdef", expect: "abcdef"},
				{send: keyCtrlA + keyCtrlF + keyCtrlF + keyCtrlF + keyCtrlF + keyCtrlF + keyCtrlAt + keyCtrlE, expect: ""},
				{send: keyCtrlO, expect: "arg=none"},
				{send: keyEsc + "3" + keyCtrlO, expect: "arg=3"},
				{send: keyCtrlX + keyCtrlX + "X", expect: "Xabcdef"},
				{send: keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "shell-kill-word",
			about: "Esc Ctrl-F and Esc Ctrl-B move over shell words, where a quoted string is one word, Esc Ctrl-D and shell-backward-kill-word kill one, and Ctrl-Y yanks it back, as in bash 5.3",
			steps: []step{
				{send: `bind '"\C-o": shell-backward-kill-word'` + keyEnter, expect: "test$ "},
				{send: `echo "one two" three`, expect: "three"},
				{send: keyCtrlA + keyEsc + keyCtrlF + keyEsc + keyCtrlF + "!", expect: `two"!`},
				{send: keyBackspace + keyEsc + keyCtrlB + keyEsc + keyCtrlD, expect: ""},
				{send: keyCtrlE + " " + keyCtrlY, expect: `"one two"`},
				{send: keyCtrlO, expect: ""},
				{send: keyCtrlY + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "config-yaml",
			about: "an interactive hail reads config.yaml: the prompt, a variable, an alias, an option and a script with a function",
			files: map[string]string{
				".config/hail/config.yaml":  "prompt: 'conf \\$ '\nenv:\n  FROM_CONFIG: yes\naliases:\n  greet: echo hello\nset: [noclobber]\nsource:\n  - functions.sh\n",
				".config/hail/functions.sh": "fn() { echo \"fn from a script, $FROM_CONFIG\"; }\n",
				".bashrc":                   "echo bashrc ran\n",
			},
			steps: []step{
				{send: "greet; fn; echo $SHELLOPTS" + keyEnter, expect: "conf $ "},
			},
		},
		{
			name:  "config-yaml-norc",
			about: "--norc keeps an interactive hail from reading config.yaml",
			args:  []string{"--norc"},
			files: map[string]string{".config/hail/config.yaml": "prompt: 'conf \\$ '\n"},
			steps: []step{
				{send: "echo ${FROM_CONFIG-none}" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "config-yaml-z",
			about: "z: true in config.yaml turns on z: hail records each directory before the prompt, and z goes back to one, as z.sh does in bash",
			files: map[string]string{".config/hail/config.yaml": "z: true\n"},
			steps: []step{
				{send: "mkdir -p proj/foo proj/bar; cd proj/foo" + keyEnter, expect: "test$ "},
				{send: "cd ../bar" + keyEnter, expect: "test$ "},
				{send: "cd; sleep 0.5" + keyEnter, expect: "test$ "},
				{send: "z foo; echo ${PWD#$HOME}" + keyEnter, expect: "test$ "},
				{send: "z -e bar | wc -l; z nothing; echo $?" + keyEnter, expect: "test$ "},
				{send: "type z; complete -p z" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "bash-name",
			about: "under the name bash, hail reads ~/.bashrc and not config.yaml",
			argv0: "bash",
			files: map[string]string{
				".config/hail/config.yaml": "prompt: 'conf \\$ '\n",
				".bashrc":                  "echo bashrc ran\nPS1='rc \\$ '\n",
			},
			steps: []step{
				{send: "echo $0" + keyEnter, expect: "rc $ "},
			},
		},
		{
			name:  "bash-login",
			about: "a login shell under the name bash reads the profile of the system, then ~/.bash_profile, and not ~/.bashrc",
			argv0: "-bash",
			files: map[string]string{
				"etc-profile":   "echo system profile ran\n",
				".bash_profile": "echo profile ran\n",
				".bashrc":       "echo bashrc ran\n",
			},
			steps: []step{
				{send: "shopt login_shell" + keyEnter, expect: "test$ "},
				{send: "logout" + keyEnter, expect: ended},
			},
		},
		{
			name:     "job-stop",
			about:    "Ctrl-Z stops the program in the foreground, which becomes a job, jobs lists it, bg makes it go on, fg brings it back, and Ctrl-C ends it, as in bash",
			argv0:    "bash",
			args:     []string{"--norc"},
			hideKeys: true,
			steps: []step{
				{send: "sleep 30; echo after" + keyEnter, expect: ""},
				{send: keyCtrlZ, expect: "test$ "},
				{send: "jobs" + keyEnter, expect: "test$ "},
				{send: "bg" + keyEnter, expect: "test$ "},
				{send: "jobs" + keyEnter, expect: "test$ "},
				{send: "fg" + keyEnter, expect: "sleep 30"},
				{send: keyCtrlC, expect: "test$ "},
				{send: "echo $?; jobs" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:     "job-stop-loop",
			about:    "Ctrl-Z in a loop stops its program and ends the loop, and kill ends the job, which the shell reports at the next prompt",
			argv0:    "bash",
			args:     []string{"--norc"},
			hideKeys: true,
			steps: []step{
				{send: "for i in 1 2; do sleep 30; echo i=$i; done" + keyEnter, expect: ""},
				{send: keyCtrlZ, expect: "test$ "},
				// The job ends before or after the next prompt, in bash too, so
				// the line waits for it.
				{send: "kill %1; sleep 0.5" + keyEnter, expect: "test$ "},
				{send: "echo next" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:     "job-stop-pipeline",
			about:    "Ctrl-Z stops a pipeline, and fg and Ctrl-C end it",
			argv0:    "bash",
			args:     []string{"--norc"},
			hideKeys: true,
			steps: []step{
				{send: "sleep 30 | cat" + keyEnter, expect: ""},
				{send: keyCtrlZ, expect: "test$ "},
				{send: "jobs" + keyEnter, expect: "test$ "},
				{send: "fg %1" + keyEnter, expect: "cat"},
				{send: keyCtrlC, expect: "test$ "},
			},
		},
		{
			name:  "job-done",
			about: "the shell reports a job that ended before the next prompt",
			argv0: "bash",
			args:  []string{"--norc"},
			steps: []step{
				{send: "{ sleep 0.2 & } 2>/dev/null" + keyEnter, expect: "test$ "},
				{send: "sleep 0.5" + keyEnter, expect: "Done"},
				{send: "jobs" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "job-notify",
			about: "with set -b, the shell reports a job that ended at once",
			argv0: "bash",
			args:  []string{"--norc"},
			steps: []step{
				{send: "set -b; { sleep 0.2 & } 2>/dev/null" + keyEnter, expect: "Done"},
			},
		},
		{
			name:  "job-notify-fg",
			about: "with set -b, the shell does not report the end of a job that fg waits for, as bash does not",
			argv0: "bash",
			args:  []string{"--norc"},
			steps: []step{
				{send: "set -b; { sh -c 'kill -STOP $$' & } 2>/dev/null; for ((n = 0; n < 1000; n++)); do [[ $(jobs -s) ]] && break; sleep 0.01; done" + keyEnter, expect: "test$ "},
				{send: "fg; echo a" + keyEnter, expect: "test$ "},
				{send: "echo next" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "job-prompt-command",
			about: "a job that ends while PROMPT_COMMAND runs is reported after the last command of PROMPT_COMMAND and before the prompt, and so with set -b, as in bash 5.3",
			argv0: "bash",
			args:  []string{"--norc"},
			files: map[string]string{"gone": jobGone},
			steps: []step{
				{send: `. ./gone; PROMPT_COMMAND='$c; c='` + keyEnter, expect: "test$ "},
				{send: "{ sleep 30 & } 2>/dev/null; c=gone" + keyEnter, expect: "test$ "},
				{send: `PROMPT_COMMAND=('$c' '${c:+echo} two; c=')` + keyEnter, expect: "test$ "},
				{send: "{ sleep 30 & } 2>/dev/null; c=gone" + keyEnter, expect: "test$ "},
				{send: "set -b; { sleep 30 & } 2>/dev/null; c=gone" + keyEnter, expect: "test$ "},
				{send: "echo next" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "job-prompt-expand",
			about: "a job that ends while the commands of PS0 and PS1 run is reported before the next command of the line and before the prompt, as in bash 5.3",
			argv0: "bash",
			args:  []string{"--norc"},
			files: map[string]string{"gone": jobGone},
			steps: []step{
				// The keys hold no text of the prompt, which the test waits
				// for.
				{send: `. ./gone; p=$PS1; PS1='$($c)$p'; { sleep 30 & } 2>/dev/null; c=gone` + keyEnter, expect: "test$ "},
				{send: "c=" + keyEnter, expect: "test$ "},
				{send: `PS1=$p; PS0='$($c)'; { sleep 30 & } 2>/dev/null; c=gone` + keyEnter, expect: "test$ "},
				{send: "c=; echo a; echo b" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "job-list",
			about: "a job that ends in a list is reported before the next command after a ; or a new line, in a function and in eval too, but not after &&, nor in a trap, in a file of . and in POSIX mode, as in bash 5.3",
			argv0: "bash",
			args:  []string{"--norc"},
			files: map[string]string{"gone": jobGone, "file": "gone; echo a; echo b\n"},
			steps: []step{
				{send: `. ./gone; f() { { sleep 30 & } 2>/dev/null; gone; echo a; }` + keyEnter, expect: "test$ "},
				{send: "f; echo b" + keyEnter, expect: "test$ "},
				{send: "eval 'f; echo b'" + keyEnter, expect: "test$ "},
				{send: "{ sleep 30 & } 2>/dev/null; gone && echo a && echo b" + keyEnter, expect: "test$ "},
				{send: "{ sleep 30 & } 2>/dev/null; . ./file && echo c; echo d" + keyEnter, expect: "test$ "},
				{send: "trap '. ./file; echo c' USR1; { sleep 30 & } 2>/dev/null; kill -USR1 $$; echo d" + keyEnter, expect: "test$ "},
				{send: "set -o posix; { sleep 30 & } 2>/dev/null; gone; echo a" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "job-stop-background",
			about: "the shell writes an empty line before the notice of a job that stopped in the background, as bash does",
			argv0: "bash",
			args:  []string{"--norc"},
			steps: []step{
				// The line ends only after the job stopped.
				{send: "{ sh -c 'kill -STOP $$' & } 2>/dev/null; for ((n = 0; n < 1000; n++)); do [[ $(jobs -s) ]] && break; sleep 0.01; done" + keyEnter, expect: "test$ "},
				{send: "echo next" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "job-disown",
			about: "disown takes a job out of the table of jobs",
			argv0: "bash",
			args:  []string{"--norc"},
			steps: []step{
				{send: "{ sleep 30 & } 2>/dev/null; disown; jobs" + keyEnter, expect: "test$ "},
				{send: "kill %1; echo $?" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:     "read-interrupt",
			about:    "Ctrl-C ends a read from the terminal, and the shell shows its prompt with status 130",
			argv0:    "bash",
			args:     []string{"--norc"},
			hideKeys: true,
			steps: []step{
				{send: "read x; echo unreached" + keyEnter, expect: ""},
				{send: keyCtrlC, expect: "test$ "},
				{send: "echo $?" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "line-interrupt",
			about: "Ctrl-C gives up the line at the prompt and at PS2, and $? is then 130, as in bash",
			argv0: "bash",
			args:  []string{"--norc"},
			steps: []step{
				{send: "abc", expect: "abc"},
				{send: keyCtrlC, expect: "test$ "},
				{send: "echo $?" + keyEnter, expect: "test$ "},
				{send: "if true" + keyEnter, expect: "> "},
				{send: keyCtrlC, expect: "test$ "},
				{send: "echo $?" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "plain-noediting",
			about: "with --noediting, the terminal shows each line as the user types it, and the shell writes it no second time. Ctrl-C gives up the line at the prompt and at PS2. A line that Ctrl-D ends with no new line runs at the next Ctrl-D, and Ctrl-D on an empty line ends the shell, as in bash",
			argv0: "bash",
			args:  []string{"--norc", "--noediting"},
			env:   []string{"PS2=> "},
			steps: []step{
				{send: "echo hi" + keyEnter, expect: "test$ "},
				{send: "if true" + keyEnter, expect: "> "},
				{send: "then echo yes" + keyEnter, expect: "> "},
				{send: "fi" + keyEnter, expect: "test$ "},
				{send: "abc" + keyCtrlC, expect: "test$ "},
				{send: "echo $?" + keyEnter, expect: "test$ "},
				{send: `echo "a` + keyEnter, expect: "> "},
				{send: keyCtrlC, expect: "test$ "},
				{send: "echo zz" + keyCtrlD, expect: "zz"},
				{send: keyCtrlD, expect: "test$ "},
				{send: keyCtrlD, expect: ended},
			},
		},
		{
			name:  "plain-noediting-trap",
			about: "with --noediting, the trap of Ctrl-C runs at the prompt and the shell reads on, an ignored Ctrl-C does nothing, the trap of SIGUSR1 runs at once, and exit in a trap ends the shell and writes nothing, as in bash",
			argv0: "bash",
			args:  []string{"--norc", "--noediting"},
			steps: []step{
				{send: "trap 'echo got INT' INT" + keyEnter, expect: "test$ "},
				{send: "abc" + keyCtrlC, expect: "got INT"},
				{send: "echo $?" + keyEnter, expect: "test$ "},
				{send: "trap '' INT" + keyEnter, expect: "test$ "},
				{send: "abc" + keyCtrlC, expect: ""},
				{send: "echo $?" + keyEnter, expect: "test$ "},
				{send: "trap 'echo got USR1' USR1" + keyEnter, expect: "test$ "},
				{send: "", signal: unix.SIGUSR1, expect: "got USR1"},
				{send: "trap 'exit 7' USR2" + keyEnter, expect: "test$ "},
				{send: "", signal: unix.SIGUSR2, expect: ended},
			},
		},
		{
			name:  "plain-set-editing",
			about: "set +o emacs turns the line editor off, so that the shell reads plain lines, and set -o emacs turns it on again, as in bash",
			argv0: "bash",
			args:  []string{"--norc"},
			steps: []step{
				{send: "set +o emacs" + keyEnter, expect: "test$ "},
				{send: "echo hi" + keyEnter, expect: "test$ "},
				{send: "set -o emacs" + keyEnter, expect: "test$ "},
				{send: "echo yo" + keyUp, expect: "set -o emacs"},
				{send: keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "plain-noediting-vi",
			about: "with --noediting, set -o vi starts the line editor in vi mode, and set +o vi turns it off again, as in bash",
			argv0: "bash",
			args:  []string{"--norc", "--noediting"},
			steps: []step{
				{send: "echo hi" + keyEnter, expect: "test$ "},
				{send: "set -o vi" + keyEnter, expect: "test$ "},
				{send: "echo yo" + keyEsc + "0", expect: ""},
				{send: "iX" + keyEnter, expect: "test$ "},
				{send: "set +o vi" + keyEnter, expect: "test$ "},
				{send: "echo zz" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "plain-dumb",
			about: "with TERM=dumb, the terminal shows each line as the user types it, and the shell writes it no second time",
			argv0: "bash",
			args:  []string{"--norc"},
			env:   []string{"TERM=dumb", "PS2=> "},
			steps: []step{
				{send: "echo hi" + keyEnter, expect: "test$ "},
				{send: "if true" + keyEnter, expect: "> "},
				{send: "then echo yes; fi" + keyEnter, expect: "test$ "},
				{send: `echo c\` + keyEnter, expect: "> "},
				{send: "d" + keyEnter, expect: "cd"},
				{send: `x=e\\` + keyEnter, expect: "test$ "},
				{send: "abc" + keyCtrlC, expect: "test$ "},
				{send: "echo $?" + keyEnter, expect: "test$ "},
				{send: keyCtrlD, expect: ended},
			},
		},
		{
			name:  "trap-interrupt-line",
			about: "Ctrl-C gives up the line in the line editor and runs the trap of SIGINT with $? 130. exit in the trap ends the shell and writes nothing, as in bash. The output of the trap goes over the start of the line, as in bash",
			argv0: "bash",
			args:  []string{"--norc"},
			steps: []step{
				{send: "trap 'echo got INT $?' INT" + keyEnter, expect: "test$ "},
				{send: "abc", expect: "abc"},
				{send: keyCtrlC, expect: "got INT 130"},
				{send: "echo $?" + keyEnter, expect: "130"},
				{send: "trap 'exit 7' INT" + keyEnter, expect: "test$ "},
				{send: keyCtrlC, expect: ended},
			},
		},
		{
			name:  "trap-signal",
			about: "the traps of SIGUSR1 and SIGWINCH run for a signal that another process sends, and SIGTERM and SIGQUIT do not end the shell",
			argv0: "bash",
			args:  []string{"--norc"},
			steps: []step{
				{send: "trap 'echo got USR1' USR1; trap 'echo got WINCH' WINCH" + keyEnter, expect: "test$ "},
				{send: "sh -c 'kill -USR1 $PPID; kill -WINCH $PPID'" + keyEnter, expect: "test$ "},
				{send: "sh -c 'kill -TERM $PPID; kill -QUIT $PPID'; echo alive" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "trap-int-kill",
			about: "the trap of SIGINT runs for a SIGINT that another process sends, and the command goes on, as in bash 5.3. SIGINT that only a program of the foreground gets ends the line, and the trap does not run",
			argv0: "bash",
			args:  []string{"--norc"},
			steps: []step{
				{send: "trap 'echo got INT' INT" + keyEnter, expect: "test$ "},
				{send: "sh -c 'kill -INT $PPID'; echo same line" + keyEnter, expect: "test$ "},
				{send: "sh -c 'kill -INT $$'; echo status $?" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "trap-prompt",
			about: "while the shell waits for a key, the trap of SIGUSR1 from another process runs only after Enter, before the command, and the trap of SIGWINCH runs at once, as in bash 5.3. bash writes the output of the trap after the line, and hail draws the prompt and the line again below it",
			argv0: "bash",
			args:  []string{"--norc"},
			steps: []step{
				{send: "trap 'echo got USR1' USR1" + keyEnter, expect: "test$ "},
				{send: "echo abc", expect: "abc"},
				{send: "", signal: unix.SIGUSR1, expect: ""},
				{send: "d" + keyEnter, expect: "test$ "},
				{send: "trap 'echo got WINCH' WINCH" + keyEnter, expect: "test$ "},
				{send: "echo abc", expect: "abc"},
				{send: "", signal: unix.SIGWINCH, expect: ""},
				{send: "d" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "trap-prompt-chld",
			about: "the trap of SIGCHLD for a job that ends while the shell waits for a key runs only after Enter, before the command, as in bash 5.3",
			argv0: "bash",
			args:  []string{"--norc"},
			steps: []step{
				{send: "trap 'echo got CHLD' CHLD; { sleep 0.3 & } 2>/dev/null" + keyEnter, expect: "test$ "},
				{send: "echo abc", expect: ""},
				{send: "", expect: ""},
				{send: "d" + keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "job-notify-prompt",
			about: "with set -b, the shell reports at once a job that ends while it waits for a key, as in bash 5.3. bash writes the report after the line, and hail draws the prompt and the line again below it",
			argv0: "bash",
			args:  []string{"--norc"},
			steps: []step{
				{send: "set -b; { sleep 0.3 & } 2>/dev/null" + keyEnter, expect: "test$ "},
				{send: "echo abc", expect: "Done"},
				{send: keyEnter, expect: "test$ "},
			},
		},
		{
			name:  "sh-name",
			about: "under the name sh, hail is in POSIX mode and reads the file that ENV names",
			argv0: "sh",
			env:   []string{"ENV=$HOME/env.sh"},
			files: map[string]string{"env.sh": "echo env ran\n", ".bashrc": "echo bashrc ran\n"},
			steps: []step{
				{send: "shopt -o posix" + keyEnter, expect: "test$ "},
			},
		},
	}
}

// wantFile checks that the file at path holds want.
func wantFile(path, want string) error {
	got, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if string(got) != want {
		return fmt.Errorf("%s holds %q, want %q", path, got, want)
	}
	return nil
}

// TestInteractive records each session and compares it with its golden
// transcript.
func TestInteractive(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	// The transcripts were recorded on x86_64. On another machine, the
	// type of the machine in the version of bash is that of the machine,
	// and the test reads it back as the type of the transcripts.
	mach, _, _ := runHail(t, 10*time.Second, "-c", `printf %s "$MACHTYPE"`)
	for _, s := range sessions() {
		t.Run(s.name, func(t *testing.T) {
			rec, err := record(self, t.TempDir(), s)
			if err != nil {
				t.Fatalf("recording: %v\nraw output: %q", err, rawOf(rec))
			}
			got := rec.encode(s)
			if mach != "" {
				got = strings.ReplaceAll(got, "("+mach+")", "(x86_64-pc-linux-gnu)")
			}
			if os.Getenv("HAIL_PTY_RAW") != "" {
				t.Logf("raw output: %q", rec.raw)
			}
			golden := filepath.Join("testdata", "pty", s.name+".txt")
			if *update {
				if err := os.MkdirAll(filepath.Dir(golden), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("reading the transcript: %v. Run the test with -update to write it", err)
			}
			if got != string(want) {
				t.Errorf("the session differs from %s:\n%s", golden, diffLines(string(want), got))
			}
		})
	}
}

// TestInteractiveColors checks that the line editor colors a keyword and
// a string as the user types them, and that NO_COLOR turns the colors off.
func TestInteractiveColors(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	line := `if true; then echo "s"; fi`
	steps := []step{{send: line, expect: "fi"}, {send: keyEnter, expect: "test$ "}}
	for _, noColor := range []bool{false, true} {
		s := session{name: "colors", steps: steps}
		if noColor {
			s.env = []string{"NO_COLOR=1"}
		}
		rec, err := record(self, t.TempDir(), s)
		if err != nil {
			t.Fatalf("recording: %v", err)
		}
		// The keyword if and the string, each in a color of its own.
		keyword := colored.Match(rec.raw)
		str := coloredString.Match(rec.raw)
		switch {
		case noColor && (keyword || str):
			t.Errorf("NO_COLOR: the line has colors: %q", rec.raw)
		case !noColor && (!keyword || !str):
			t.Errorf("the line lacks the colors of a keyword and a string: %q", rec.raw)
		}
	}
}

// TestInteractiveStyle checks the colors of the keyword "if" on the line:
// onedark by default, in the colors of the terminal, the style that
// config.yaml names, an override of config.yaml, and onedark after a
// warning when config.yaml names a style that does not exist.
func TestInteractiveStyle(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	dir := t.TempDir()
	mine := filepath.Join(dir, "mine.json")
	if err := os.WriteFile(mine, []byte(`{"name": "mine", "default": "", "captures": {"keyword": "#123456"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		env    []string
		config string
		// keyword is the escape before "if", and warning a text that the
		// output must hold.
		keyword, warning string
	}{
		{name: "onedark-256", keyword: "\x1b[38;5;176m"},
		{name: "onedark-truecolor", env: []string{"COLORTERM=truecolor"}, keyword: "\x1b[38;2;198;120;221m"},
		{name: "onedark-16", env: []string{"TERM=xterm"}, keyword: "\x1b[95m"},
		{name: "dracula", env: []string{"COLORTERM=truecolor"}, config: "editor:\n  style: dracula\n", keyword: "\x1b[38;2;255;121;198m"},
		{name: "file", env: []string{"COLORTERM=truecolor"}, config: "editor:\n  style: " + mine + "\n", keyword: "\x1b[38;2;18;52;86m"},
		{
			name: "override", env: []string{"COLORTERM=truecolor"},
			config:  "editor:\n  style: dracula\n  styles:\n    keyword: '#ff0000'\n",
			keyword: "\x1b[38;2;255;0;0m",
		},
		{
			name: "no-such-style", env: []string{"COLORTERM=truecolor"},
			config:  "editor:\n  style: nope\n",
			keyword: "\x1b[38;2;198;120;221m",
			warning: `editor.style: "nope": no style has this name (hail --list-styles lists them). hail uses onedark`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			s := session{
				name:  "style",
				env:   test.env,
				steps: []step{{send: "if true; then :; fi", expect: "fi"}, {send: keyEnter, expect: "test$ "}},
			}
			if test.config != "" {
				s.files = map[string]string{".config/hail/config.yaml": test.config}
			}
			rec, err := record(self, t.TempDir(), s)
			if err != nil {
				t.Fatalf("recording: %v", err)
			}
			if !strings.Contains(string(rec.raw), test.keyword+"if") {
				t.Errorf("the keyword if does not follow %q: %q", test.keyword, rec.raw)
			}
			if test.warning != "" && !strings.Contains(string(rec.raw), test.warning) {
				t.Errorf("the output lacks the warning %q: %q", test.warning, rec.raw)
			}
		})
	}
}

// TestInteractiveTypeAhead checks that a key typed with no pause reaches
// the editor. Ctrl-D comes at once after the prompt that follows the
// output of a command, or in the same write as the Enter of the command,
// before the command runs. Each time the shell must end, with status 0.
//
// A Ctrl-D that comes while a command runs, after the editor gave the
// terminal back, is lost in bash and in hail: the terminal is then in
// canonical mode, and Linux keeps an end of file there as a zero byte,
// which the editor reads as Ctrl-@ once it takes the terminal again.
func TestInteractiveTypeAhead(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	// The echo writes "typed", and its line holds "ty''ped", so that the
	// wait sees the output and not the line that the editor draws.
	tests := []struct {
		name  string
		steps []step
	}{
		{"after-prompt", []step{
			{send: "echo ty''ped" + keyEnter, expect: "typed\r\ntest$ ", now: true},
			{send: keyCtrlD, expect: ended},
		}},
		{"with-enter", []step{
			{send: "echo ty''ped" + keyEnter + keyCtrlD, expect: ended},
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// The race is short, so each session runs a few times.
			for range 5 {
				rec, err := record(self, t.TempDir(), session{name: "type-ahead", steps: test.steps})
				if err != nil {
					t.Fatalf("recording: %v\nraw output: %q", err, rawOf(rec))
				}
				if rec.status.Code != 0 || rec.status.Signal != nil {
					t.Fatalf("hail ended with %v, want status 0\nraw output: %q", rec.status, rec.raw)
				}
			}
		})
	}
}

// TestInteractiveJobCR checks the bytes of the lines of jobs, which the
// screen of a transcript does not show. With set -b, an interactive bash
// writes a carriage return before the new line of each line of a job, and
// the terminal adds another, as bash 5.3 writes "sleep 9 &\r\r\n". A
// command substitution and a shell without set -b write none.
func TestInteractiveJobCR(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	s := session{
		name:  "job-cr",
		argv0: "bash",
		args:  []string{"--norc", "--noediting"},
		steps: []step{
			{send: "set -b; sleep 9 &" + keyEnter, expect: "test$ "},
			{send: `jobs; case "$(jobs)" in *$'\r'*) echo has-cr;; *) echo no-cr;; esac` + keyEnter, expect: "test$ "},
			{send: "sleep 8" + keyEnter, expect: ""},
			{send: keyCtrlZ, expect: "test$ "},
			{send: "set +b; jobs %1" + keyEnter, expect: "test$ "},
			{send: "kill %1 %2" + keyEnter, expect: "test$ "},
		},
	}
	rec, err := record(self, t.TempDir(), s)
	if err != nil {
		t.Fatalf("recording: %v\nraw output: %q", err, rawOf(rec))
	}
	raw := string(rec.raw)
	for _, want := range []string{
		"[1]+  Running                    sleep 9 &\r\r\n",
		"\r\nno-cr\r\n",
		"[2]+  Stopped                    sleep 8\r\r\n",
		"[1]-  Running                    sleep 9 &\r\ntest$ ",
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("the output lacks %q:\n%q", want, raw)
		}
	}
}

// colored and coloredString find the keyword "if" and the string "s",
// each after a color.
var (
	colored       = regexp.MustCompile(`\x1b\[[0-9;]*[0-9]m(\x1b\[[0-9;]*m)*if\x1b`)
	coloredString = regexp.MustCompile(`\x1b\[[0-9;]*[0-9]m(\x1b\[[0-9;]*m)*"s"\x1b`)
)

// rawOf returns the bytes of a recording, or nothing.
func rawOf(rec *recording) []byte {
	if rec == nil {
		return nil
	}
	return rec.raw
}

// diffLines shows the lines that differ between want and got.
func diffLines(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	var b strings.Builder
	for i := 0; i < max(len(w), len(g)); i++ {
		var wl, gl string
		if i < len(w) {
			wl = w[i]
		}
		if i < len(g) {
			gl = g[i]
		}
		if wl != gl {
			fmt.Fprintf(&b, "line %d:\n  want %q\n  got  %q\n", i+1, wl, gl)
		}
	}
	return b.String()
}

// TestInteractiveBash records the sessions of job control and of traps
// under bash, when HAIL_PTY_BASH_DIR names a folder, and writes each
// transcript there, so that a person compares them with the transcripts of
// hail. HAIL_PTY_BASH_RUN, a regular expression, picks the sessions by
// name in their place. The sessions run bash with the same keys, home
// directory and environment.
func TestInteractiveBash(t *testing.T) {
	dir := os.Getenv("HAIL_PTY_BASH_DIR")
	if dir == "" {
		t.Skip("HAIL_PTY_BASH_DIR is not set")
	}
	bash := findBash53(t)
	if bash == "" {
		t.Skip("no bash 5.3 on the path")
	}
	var run *regexp.Regexp
	if pat := os.Getenv("HAIL_PTY_BASH_RUN"); pat != "" {
		run = regexp.MustCompile(pat)
	}
	for _, s := range sessions() {
		keep := strings.HasPrefix(s.name, "job-") || strings.HasPrefix(s.name, "trap-") || s.name == "read-interrupt"
		if run != nil {
			keep = run.MatchString(s.name)
		}
		if !keep {
			continue
		}
		t.Run(s.name, func(t *testing.T) {
			rec, err := record(bash, t.TempDir(), s)
			if err != nil {
				t.Fatalf("recording: %v", err)
			}
			if err := os.WriteFile(filepath.Join(dir, s.name+".txt"), []byte(rec.encode(s)), 0o644); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestGroupSignalReachesStage checks that a program's signal to the process
// group of a pipeline in the foreground ends a stage that runs a function,
// as it ends the subshell of that stage in bash. The keeper of the job gets
// the signal and gives it to the stage, and the stage waits for it after
// the program ends. bash 5.3 prints status=143 143. The function waits until
// the other stage runs, because a stage that starts after the signal ends with
// status 0.
func TestGroupSignalReachesStage(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	s := session{
		name:  "group-signal",
		argv0: "bash",
		args:  []string{"--norc"},
		steps: []step{
			{send: "f() { for ((i = 0; i < 200; i++)); do [ -e up ] && break; sleep 0.05; done; sh -c 'kill 0'; echo not-reached; }" + keyEnter, expect: "test$ "},
			{send: "f | sh -c ': > up; exec cat'; echo \"status=${PIPESTATUS[*]}\"" + keyEnter, expect: "test$ "},
		},
	}
	rec, err := record(self, t.TempDir(), s)
	if err != nil {
		t.Fatalf("recording: %v\nraw output: %q", err, rawOf(rec))
	}
	out := plainText(rec.raw)
	if !strings.Contains(out, "status=143 143") || strings.Contains(out, "not-reached\r\n") {
		t.Errorf("the stage did not end by the signal:\n%s", out)
	}
}
