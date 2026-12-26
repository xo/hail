//go:build unix && (!tinygo || linux)

package app

import (
	"os"
	"testing"
	"time"
)

// TestTrapOrder checks when the traps of signals and the trap ERR run after a
// command that fails. bash runs the trap of a signal that came during the
// command before the trap ERR, set -e and ||. It runs the trap ERR of a simple
// command and of a subshell after their redirections and assignments are gone.
// The test also runs bash when bash 5.3 is on the path.
func TestTrapOrder(t *testing.T) {
	const (
		traps = "trap 'echo sig $?' USR1; trap 'echo err $?$X' ERR; "
		// kill sends the shell a signal and fails.
		kill = `sh -c "kill -USR1 $$; exit 3"`
	)
	bash := findBash53(t)
	for _, tt := range []struct{ script, want string }{
		{traps + kill + "; echo end $?", "sig 3\nerr 3\nend 3\n"},
		{traps + kill + " || echo or $?", "sig 3\nor 3\n"},
		{traps + kill + " || " + kill + " || echo or $?", "sig 3\nsig 3\nor 3\n"},
		{traps + "! " + kill + " && echo and $?", "sig 0\nand 0\n"},
		{traps + "! : | " + kill + "; echo end $?", "sig 3\nend 0\n"},
		{traps + "(" + kill + "); echo end $?", "sig 3\nerr 3\nend 3\n"},
		{traps + "x=$(" + kill + "); echo end $?", "sig 3\nerr 3\nend 3\n"},
		{traps + `[ -n "$(` + kill + `)" ]; echo end $?`, "sig 1\nerr 1\nend 1\n"},
		{traps + "set -o pipefail; " + kill + " | cat; echo end $?", "sig 3\nerr 3\nend 3\n"},
		{traps + "set -e; " + kill + "; echo no", "sig 3\nerr 3\n"},
		{traps + "for i in 1 2; do " + kill + " || break; done; echo end $?", "sig 3\nend 0\n"},
		{"trap 'echo sig; exit 7' USR1; trap 'echo err' ERR; trap 'echo bye $?' EXIT; " + kill, "sig\nbye 7\n"},
		{"trap 'return 5' USR1; f() { " + kill + " || echo or; echo in; }; f; echo end $?", "end 5\n"},
		// The trap ERR does not run for a command of the trap of a signal
		// that runs at its start.
		{"trap 'false; echo sig' USR1; trap 'echo err $?' ERR; " + kill + "; echo end", "sig\nerr 3\nend\n"},
		{"trap 'false; echo sig' USR1; trap 'echo err $?' ERR; " + kill + " || echo or", "err 1\nsig\nor\n"},
		// The redirections and the assignments of the command.
		{traps + "false >/dev/null; echo end $?", "err 1\nend 1\n"},
		{traps + "sh -c 'exit 3' >/dev/null; echo end $?", "err 3\nend 3\n"},
		{traps + "(exit 3) >/dev/null; echo end $?", "err 3\nend 3\n"},
		{traps + "f() { return 3; }; X=1 f >/dev/null; echo end $?", "err 3\nend 3\n"},
		{traps + "x=$(exit 3) >/dev/null; echo end $?", "err 3\nend 3\n"},
		{traps + "X=1 false; echo end $?", "err 1\nend 1\n"},
		{traps + kill + " >/dev/null; echo end $?", "sig 3\nerr 3\nend 3\n"},
		{traps + "((0)) >/dev/null; echo end $?", "end 1\n"},
		{traps + "[[ a = b ]] >/dev/null; echo end $?", "end 1\n"},
		{traps + "{ false; } >/dev/null; echo end $?", "end 1\n"},
	} {
		if bash != "" {
			if out, _, _ := runProgram(t, 30*time.Second, bash, os.Environ(), "bash", "-c", tt.script); out != tt.want {
				t.Errorf("bash runs %s\nand prints %q, want %q", tt.script, out, tt.want)
			}
		}
		if out, stderr, _ := runHail(t, 30*time.Second, "-c", tt.script); out != tt.want {
			t.Errorf("hail runs %s\nand prints %q, %q, want %q", tt.script, out, stderr, tt.want)
		}
	}
}
