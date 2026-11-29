package interp

import "testing"

// TestBind changes and shows key bindings with bind, from the bindings
// that bash starts with and no inputrc file.
func TestBind(t *testing.T) {
	const warn = "bash: line 1: bind: warning: line editing not enabled\n"
	check(t, []scriptTest{
		{name: "query", script: `INPUTRC=/dev/null; bind -q abort 2>/dev/null`,
			stdout: "abort can be invoked via \"\\C-g\", \"\\C-x\\C-g\", \"\\e\\C-g\".\n"},
		{name: "many keys", script: `INPUTRC=/dev/null; bind -q self-insert 2>/dev/null`,
			stdout: "self-insert can be invoked via \" \", \"!\", \"\\\"\", \"#\", \"$\", ...\n"},
		{name: "bind and unbind", script: `INPUTRC=/dev/null; bind -u clear-screen 2>/dev/null; bind -q clear-screen 2>/dev/null; bind '"\C-t": clear-screen' 2>/dev/null; bind -q clear-screen 2>/dev/null; bind -r '\C-t' 2>/dev/null; bind -P 2>/dev/null | grep clear-screen`,
			stdout: "clear-screen is not bound to any keys.\nclear-screen can be invoked via \"\\C-t\".\nclear-screen is not bound to any keys\n"},
		{name: "macro", script: `INPUTRC=/dev/null; bind '"\ec": " \C-b\"\\x"' 2>/dev/null; bind -s 2>/dev/null; bind -S 2>/dev/null`,
			stdout: "\"\\ec\": \" \\C-b\\\"\\\\x\"\n\\ec outputs  \\C-b\\\"\\\\x\n"},
		{name: "shell command", script: `INPUTRC=/dev/null; bind -x '"\C-t": "echo hi"' 2>/dev/null; bind -X 2>/dev/null; bind '"\C-t": abort' 2>/dev/null; bind -X 2>/dev/null; echo end`,
			stdout: "\"\\C-t\" \"echo hi\"\nend\n"},
		{name: "variables", script: `INPUTRC=/dev/null; bind 'set bell-style none' 'set completion-query-items 5' 2>/dev/null; bind -V 2>/dev/null | grep -e bell-style -e query-items`,
			stdout: "bell-style is set to `none'\ncompletion-query-items is set to `5'\n"},
		{name: "keymap", script: `INPUTRC=/dev/null; bind -m vi -q vi-append-eol 2>/dev/null; bind -m bogus -p 2>/dev/null; echo $?`,
			stdout: "vi-append-eol can be invoked via \"A\".\n1\n"},
		{name: "inputrc", script: `printf '"\\C-o": "macro"\nset mark-directories off\n' > rc; INPUTRC=rc; bind -s 2>/dev/null; bind -v 2>/dev/null | grep mark-directories`,
			stdout: "\"\\C-o\": \"macro\"\nset mark-directories off\n"},
		{name: "errors", script: `INPUTRC=/dev/null; bind -q nofn; echo $?`,
			stdout: "1\n", stderr: warn + "bash: line 1: bind: `nofn': unknown function name\n"},
		{name: "bytes", script: `INPUTRC=/dev/null; bind '"\377": abort' '"\C-\\": abort' 2>/dev/null; bind -q abort 2>/dev/null; bind -r '\xff' 2>/dev/null; bind -q abort 2>/dev/null`,
			stdout: "abort can be invoked via \"\\C-g\", \"\\C-x\\C-g\", \"\\e\\C-g\", \"\\C-\\\\\", \"\\377\".\nabort can be invoked via \"\\C-g\", \"\\C-x\\C-g\", \"\\e\\C-g\", \"\\C-\\\\\".\n"},
		{name: "macro bytes", script: `INPUTRC=/dev/null; bind '"\ec": "a\341b"' '"\C-o": "é"' 2>/dev/null; bind -s 2>/dev/null; bind -x '"\C-t": echo é' 2>/dev/null; bind -X 2>/dev/null`,
			stdout: "\"\\C-o\": \"\\M-C\\M-)\"\n\"\\ec\": \"a\\M-ab\"\n\"\\C-t\" \"echo \\M-C\\M-)\"\n"},
		{name: "subshell", script: `INPUTRC=/dev/null; (bind '"\C-t": abort') 2>/dev/null; bind -q abort 2>/dev/null`,
			stdout: "abort can be invoked via \"\\C-g\", \"\\C-x\\C-g\", \"\\e\\C-g\".\n"},
	})
}
