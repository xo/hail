package infocmp

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/tinfo/tinfotest"
	"github.com/xo/hail/internal/terminals"
	"github.com/xo/hail/vfs"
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
	flags := []string{"-x", "-1fx", "-W -w 20 -x", "-0Lx", "-i", "-Ex", "-ex", "-dx dumb", "-ux dumb", "-RHP", "-RAIX", "-Gq",
		"-C", "-CrTx", "-K -rx", "-CWx -w 30", "-Q3", "-Q3x", "-Cdx dumb", "-RBSD -sc"}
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

// FuzzFiles compares a broken file of the source form with a good one. It must
// end, write a bounded output, and write no control character but tabs and ends
// of lines.
func FuzzFiles(f *testing.F) {
	for i, text := range []string{oldSource, newSource, "a|b:am:co#80:cm=\\E[%i%d;%dH:tc=c:\nc|d:bs:\n"} {
		f.Add([]byte(text), uint8(i))
	}
	flags := []string{"-Fx", "-F -c", "-FTx", "-FTx -n"}
	f.Fuzz(func(t *testing.T, text []byte, mode uint8) {
		if len(text) > 1<<14 {
			return
		}
		mem := vfs.NewMem()
		for name, b := range map[string][]byte{"a": text, "b": []byte(oldSource)} {
			w, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write(b); err != nil {
				t.Fatal(err)
			}
			w.Close()
		}
		var out strings.Builder
		inv := &applet.Invocation{
			Args:  append(append([]string{"infocmp"}, strings.Fields(flags[int(mode)%len(flags)])...), "/a", "/b"),
			Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out, FS: mem, Dir: "/", Env: applet.Environ{"TERM=dumb"},
		}
		Infocmp.Run(t.Context(), inv)
		// Each entry lists at most the names of all capabilities.
		if n := strings.Count(oldSource, "\n") + strings.Count(string(text), "\n") + 1; out.Len() > maxGrowth*len(text)+n*maxNames {
			t.Errorf("%d bytes give %d bytes", len(text), out.Len())
		}
		for _, c := range []byte(out.String()) {
			if c < ' ' && c != '\n' && c != '\t' || c == 0x7f {
				t.Fatalf("the output has the control character %#x", c)
			}
		}
	})
}
