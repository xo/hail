package infocmp

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/xo/hail/applets/internal/tinfo/tinfotest"
	"github.com/xo/hail/internal/terminals"
)

// maxGrowth bounds the output of infocmp for each byte of the entry. The names
// of all capabilities add to it.
const (
	maxGrowth = 64
	maxNames  = 1 << 17
)

// FuzzEntry gives infocmp a broken compiled entry. It must end, write a bounded
// output, and write no control character but tabs and ends of lines (D82).
func FuzzEntry(f *testing.F) {
	flags := []string{"-x", "-1fx", "-W -w 20 -x", "-0Lx", "-i", "-Ex", "-ex", "-dx dumb", "-ux dumb", "-RHP", "-RAIX", "-Gq"}
	for i, name := range []string{"vt100", "xterm-256color", "linux", "tmux-direct"} {
		f.Add(terminals.Read(name), uint8(i))
	}
	f.Fuzz(func(t *testing.T, entry []byte, mode uint8) {
		if len(entry) < 13 || len(entry) > 1<<15 {
			return
		}
		name, _, _ := strings.Cut(string(entry[12:]), "\x00")
		name, _, _ = strings.Cut(name, "|")
		if name == "" || strings.Contains(name, "\n") {
			return
		}
		env := []string{"TERM=dumb", "TERMINFO=b64:" + base64.RawURLEncoding.EncodeToString(entry)}
		args := strings.Fields(flags[int(mode)%len(flags)])
		got := tinfotest.RunBare(Infocmp, env, "", append(args, "--", name)...)
		if len(got.Stdout) > maxGrowth*len(entry)+maxNames {
			t.Errorf("%d bytes give %d bytes", len(entry), len(got.Stdout))
		}
		for _, c := range []byte(got.Stdout + got.Stderr) {
			if c < ' ' && c != '\n' && c != '\t' || c == 0x7f {
				t.Fatalf("the output has the control character %#x: %s", c, got)
			}
		}
	})
}
