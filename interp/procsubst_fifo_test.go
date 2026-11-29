//go:build unix && (!tinygo || linux)

package interp

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// TestProcSubstFifo runs process substitutions through named pipes, as hail
// does where /dev/fd names only the standard descriptors, such as on
// FreeBSD without fdescfs. The shell makes each pipe in TMPDIR, and removes
// it after the command.
func TestProcSubstFifo(t *testing.T) {
	tests := []scriptTest{
		{name: "read two", script: `cat <(echo a) <(echo b)`, stdout: "a\nb\n"},
		{name: "the name", script: `echo <(:)`, stdout: "TMP/sh-np.\n"},
		{name: "write", script: "tee >(cat >out) <<<hi >/dev/null; wait; cat out", stdout: "hi\n"},
		{name: "a builtin reads it", script: `while read -r l; do echo "[$l]"; done < <(echo x); source <(echo 'echo src')`, stdout: "[x]\nsrc\n"},
		{name: "never opened to read", script: `: <(echo x); wait; echo $?`, stdout: "0\n"},
		{name: "never opened to write", script: `: >(cat); wait; echo $?`, stdout: "0\n"},
		{name: "a large output that the command does not read", script: `head -c 1 <(yes); echo; wait`, stdout: "y\n"},
		{name: "the pipes are gone", script: "cat <(echo a) >/dev/null; : >(cat); wait; ls \"$TMPDIR\"", stdout: ""},
		{name: "$!", script: `cat <(echo a) >/dev/null; [ "$!" -gt 0 ] && echo set`, stdout: "set\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, tmp := t.TempDir(), t.TempDir()
			var stdout, stderr bytes.Buffer
			sh := New(Config{
				Name:   "bash",
				Env:    []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "TMPDIR=" + tmp},
				Dir:    dir,
				Stdin:  strings.NewReader(""),
				Stdout: &stdout,
				Stderr: &stderr,
				Umask:  0o022,
				Path:   "/bin/hail",
				Self:   self,
			})
			sh.fam.fifo = true
			status := sh.RunString(tt.script)
			got := stdout.String()
			if tt.name == "the name" {
				// The name ends with digits that differ in each run.
				got = strings.TrimRight(strings.ReplaceAll(got, tmp, "TMP"), "0123456789\n") + "\n"
			}
			if got != tt.stdout || stderr.Len() != 0 || status != tt.status {
				t.Errorf("got %q, %q, %d, want %q, \"\", %d", got, stderr.String(), status, tt.stdout, tt.status)
			}
		})
	}
}
