//go:build unix && (!tinygo || linux)

package app

import (
	"os"
	"testing"
	"time"
)

// TestStopsAgain runs fg, and kill -s CONT, for a job that stops again at once,
// many times. The shell must see each stop (W249). A shell that misses one waits
// without end. In the last script, the program stops its whole group, and so the
// keeper of the job too. The shell can then see the two stops one after the
// other, and the count can differ. The test also runs bash when bash 5.3 is on
// the path.
func TestStopsAgain(t *testing.T) {
	const (
		job   = `set -m; sh -c 'i=0; while [ $i -lt 1000 ]; do i=$((i + 1)); kill -STOP $$; done' & wait %1; n=1; `
		group = `set -m; sh -c 'i=0; while [ $i -lt 1000 ]; do i=$((i + 1)); kill -STOP 0; done' & wait %1; `
		again = `st=$?; [ $st -gt 128 ]; do `
	)
	bash := findBash53(t)
	for _, tt := range []struct{ name, script, want string }{
		{"fg", job + `while fg >/dev/null; ` + again + `n=$((n + 1)); done; echo "$n $st"`, "1000 0\n"},
		{"kill", job + `while kill -s CONT %1; wait %1; ` + again + `n=$((n + 1)); done; echo "$n $st"`, "1000 0\n"},
		{"group", group + `while fg >/dev/null; ` + again + `:; done; echo $st`, "0\n"},
	} {
		if bash != "" {
			if out, _, _ := runProgram(t, 60*time.Second, bash, os.Environ(), "bash", "-c", tt.script); out != tt.want {
				t.Errorf("%s: bash prints %q, want %q", tt.name, out, tt.want)
			}
		}
		if out, stderr, _ := runHail(t, 60*time.Second, "-c", tt.script); out != tt.want {
			t.Errorf("%s: hail prints %q, %q, want %q", tt.name, out, stderr, tt.want)
		}
	}
}
