package utmpdump

import (
	"bytes"
	"context"
	"io/fs"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/utmp"
	"github.com/xo/hail/applets/internal/utmp/utmptest"
	"github.com/xo/hail/vfs"
)

// linux is utmpdump on Linux with processors of 64 bits, where the answers of
// the reference come from.
var linux = &applet.Command{Name: "utmpdump", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return run(ctx, inv, "linux", "amd64")
}}

// TestGolden runs the cases of utmpdump and compares the answers with
// util-linux.
func TestGolden(t *testing.T) { applettest.Golden(t, linux) }

// invocation returns a run with the arguments args on the files of mem, and
// its output and its errors.
func invocation(mem *vfs.Mem, stdin string, args ...string) (inv *applet.Invocation, out, errs *bytes.Buffer) {
	out, errs = new(bytes.Buffer), new(bytes.Buffer)
	return &applet.Invocation{
		Args: append([]string{"utmpdump"}, args...), Stdin: strings.NewReader(stdin), Stdout: out, Stderr: errs,
		FS: mem, Dir: "/", Env: applet.Environ{"LC_ALL=C"},
	}, out, errs
}

// login is a record that every form holds.
var login = utmp.Record{
	Type: utmp.UserProcess, PID: 1234, Line: "pts/0", ID: "ts/0", User: "user", Host: "10.0.1.2",
	Sec: 1798624800, Usec: 123456, Addr: utmp.AddrOf("10.0.1.2"),
}

// TestForms dumps a log of each system on each system.
func TestForms(t *testing.T) {
	const want = "[7] [01234] [ts/0] [user    ] [pts/0       ] [10.0.1.2            ] [10.0.1.2       ] [2026-12-30T10:00:00,123456+00:00]\n"
	const old = "[7] [00000] [    ] [user    ] [pts/0       ] [10.0.1.2            ] [10.0.1.2       ] [2026-12-30T10:00:00,000000+00:00]\n"
	for _, f := range []*utmp.Form{
		utmp.Linux384, utmp.Linux400, utmp.FreeBSD, utmp.FreeBSD197, utmp.NetBSD520, utmp.NetBSD516, utmp.NetBSD40, utmp.OpenBSD, utmp.MacOS,
	} {
		data := utmptest.Log(f, login, login)
		for _, goos := range []string{"linux", "darwin", "freebsd", "netbsd", "openbsd", "windows"} {
			inv, out, errs := invocation(vfs.NewMem(), string(data))
			res := run(t.Context(), inv, goos, "amd64")
			w := want
			if f == utmp.NetBSD40 || f == utmp.OpenBSD {
				w = old
			}
			got := out.String()
			if f == utmp.MacOS {
				// The record that names the version of the file.
				_, got, _ = strings.Cut(got, "\n")
			}
			if got != w+w || res.Status != 0 || errs.String() != "Utmp dump of /dev/stdin\n" {
				t.Errorf("%s on %s: got %q, %q, %d", f, goos, got, errs, res.Status)
			}
		}
	}
}

// TestReverse makes the records of Linux, and says on the other systems that
// it does not.
func TestReverse(t *testing.T) {
	text := line(&login)
	for _, tt := range []struct {
		goos, goarch string
		want         []byte
	}{
		{"linux", "amd64", login.Bytes()}, {"linux", "386", login.Bytes()}, {"linux", "riscv64", login.Bytes()},
		{"linux", "arm64", login.Bytes400()}, {"linux", "loong64", login.Bytes400()},
		{"darwin", "arm64", nil}, {"freebsd", "amd64", nil}, {"netbsd", "amd64", nil}, {"openbsd", "amd64", nil}, {"windows", "amd64", nil},
	} {
		inv, out, errs := invocation(vfs.NewMem(), text, "-r")
		res := run(t.Context(), inv, tt.goos, tt.goarch)
		if !bytes.Equal(out.Bytes(), tt.want) || (res.Status == 0) != (tt.want != nil) {
			t.Errorf("%s/%s: got %q, %q, %d", tt.goos, tt.goarch, out, errs, res.Status)
		}
		if tt.want == nil && errs.String() != "utmpdump: --reverse makes the records of Linux, and "+tt.goos+" has other ones\n" {
			t.Errorf("%s: got %q", tt.goos, errs)
		}
	}
}

// TestDiffers checks what hail does in another way than the reference.
// docs/APPLETS.md lists each difference.
func TestDiffers(t *testing.T) {
	const head, tail = "[7] [01234] [ts/0] ", " [host] [10.0.1.2] [2026-12-30T10:00:00,123456+00:00]\n"
	good := head + "[user] [pts/0]" + tail
	for _, tt := range []struct {
		name, text string
		want       utmp.Record
	}{
		{"a name with a blank", head + "[a b     ] [ pts/0 ]" + tail, utmp.Record{Type: 7, PID: 1234, ID: "ts/0", User: "a b", Line: " pts/0", Host: "host"}},
		{"a short number of a process", strings.Replace(good, "01234", "5", 1), utmp.Record{Type: 7, PID: 5, ID: "ts/0", User: "user", Line: "pts/0", Host: "host"}},
		{"a negative number of a process", strings.Replace(good, "01234", "-0005", 1), utmp.Record{Type: 7, PID: -5, ID: "ts/0", User: "user", Line: "pts/0", Host: "host"}},
		{"a short ID", strings.Replace(good, "ts/0", "1   ", 1), utmp.Record{Type: 7, PID: 1234, ID: "1", User: "user", Line: "pts/0", Host: "host"}},
		{"a date with a blank", strings.Replace(good, "30T10", "30 10", 1), utmp.Record{Type: 7, PID: 1234, ID: "ts/0", User: "user", Line: "pts/0", Host: "host"}},
	} {
		tt.want.Sec, tt.want.Usec, tt.want.Addr = login.Sec, login.Usec, login.Addr
		inv, out, errs := invocation(vfs.NewMem(), tt.text, "-r")
		if res := run(t.Context(), inv, "linux", "amd64"); !bytes.Equal(out.Bytes(), tt.want.Bytes()) || res.Status != 0 {
			t.Errorf("%s: got %q, %q", tt.name, out, errs)
		}
	}
	for _, bad := range []string{
		strings.Replace(good, "2026-12-30", "2026-13-30", 1), strings.Replace(good, "2026-12-30", "1969-12-30", 1),
		strings.Replace(good, "2026-12-30", "2107-12-30", 1), strings.Replace(good, "[7]", "[99999]", 1),
		strings.Replace(good, "01234", "2147483648", 1), "\x1b[1m\n",
	} {
		inv, out, errs := invocation(vfs.NewMem(), bad, "-r")
		res := run(t.Context(), inv, "linux", "amd64")
		if out.Len() != 0 || res.Status != 0 || !strings.Contains(errs.String(), "utmpdump: parse error: ") || strings.Contains(errs.String(), "\x1b") {
			t.Errorf("%q: got %q, %q, %d", bad, out, errs, res.Status)
		}
	}
	// The reference says the same for some of these lines, and crashes on the
	// others.
	for _, bad := range []string{good[:50] + "\n", good[:20], strings.TrimSuffix(good, "]\n")} {
		inv, out, errs := invocation(vfs.NewMem(), good+bad, "-r")
		res := run(t.Context(), inv, "linux", "amd64")
		if out.Len() != utmp.Size || res.Status != 1 || !strings.HasSuffix(errs.String(), "\nutmpdump: Extraneous newline in file. Exiting.\n") {
			t.Errorf("%q: got %q, %q, %d", bad, out, errs, res.Status)
		}
	}
	mem := vfs.NewMem()
	if err := mem.Mkdir("dir", 0o755); err != nil {
		t.Fatal(err)
	}
	inv, out, errs := invocation(mem, "", "dir")
	if res := run(t.Context(), inv, "linux", "amd64"); out.Len() != 0 || res.Status != 1 || !strings.HasSuffix(errs.String(), "utmpdump: cannot read dir: Is a directory\n") {
		t.Errorf("a folder: got %q, %q, %d", out, errs, res.Status)
	}
	inv, out, errs = invocation(mem, "", "a\x1b[1m")
	if res := run(t.Context(), inv, "linux", "amd64"); out.Len() != 0 || res.Status != 1 || strings.Contains(errs.String(), "\x1b") {
		t.Errorf("a name with a control character: got %q, %q, %d", out, errs, res.Status)
	}
}

// TestLongLine checks that a line without an end takes a bounded memory.
func TestLongLine(t *testing.T) {
	inv, out, errs := invocation(vfs.NewMem(), strings.Repeat("y", 2*maxLine), "-r")
	res := run(t.Context(), inv, "linux", "amd64")
	if out.Len() != 0 || res.Status != 1 || errs.Len() > 200 || !strings.Contains(errs.String(), "too long") {
		t.Errorf("got %d bytes, %.200q, %d", out.Len(), errs, res.Status)
	}
}

// stepClock is a clock whose Sleep does the next step in place of a wait, and
// ends the run after the last one.
type stepClock struct {
	applet.Clock
	steps []func()
	stop  context.CancelFunc
}

func (c *stepClock) Sleep(ctx context.Context, _ time.Duration) error {
	if len(c.steps) == 0 {
		c.stop()
		return ctx.Err()
	}
	step := c.steps[0]
	c.steps = c.steps[1:]
	step()
	return nil
}

// TestFollow adds records to a file that utmpdump follows.
func TestFollow(t *testing.T) {
	at := func(n int) utmp.Record {
		return utmp.Record{Type: 7, PID: n, User: "user", Line: "pts/0", Sec: int64(n)}
	}
	mem := vfs.NewMem()
	write := func(flag int, data []byte) {
		f, err := vfs.OpenFile(mem, "wtmp", vfs.O_WRONLY|vfs.O_CREATE|flag, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	for _, form := range []*utmp.Form{utmp.Linux384, utmp.FreeBSD} {
		var first []utmp.Record
		for i := range 25 {
			first = append(first, at(i+1))
		}
		write(vfs.O_TRUNC, utmptest.Log(form, first...))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		half := utmptest.Record(form, at(103))
		clock := &stepClock{stop: cancel, steps: []func(){
			func() { write(vfs.O_APPEND, utmptest.Log(form, at(101), at(102))) },
			func() { write(vfs.O_APPEND, half[:20]) },
			func() { write(vfs.O_APPEND, half[20:]) },
			func() {},
			func() { write(vfs.O_TRUNC, utmptest.Log(form, at(201))) },
			func() { write(vfs.O_APPEND, utmptest.Log(form, at(202))) },
		}}
		inv, out, errs := invocation(mem, "", "-f", "wtmp")
		inv.Host.Clock = clock
		res := run(ctx, inv, "linux", "amd64")
		var got []string
		for l := range strings.Lines(out.String()) {
			got = append(got, l[5:10])
		}
		const want = "00016 00017 00018 00019 00020 00021 00022 00023 00024 00025 00101 00102 00103 00201 00202"
		if s := strings.Join(got, " "); s != want || errs.String() != "Utmp dump of wtmp\n" || res.Status == 0 {
			t.Errorf("%s: got %s, %q, %d", form, s, errs, res.Status)
		}
	}
}

// TestSystemLog dumps the log of the system itself, and every line must have
// its eight fields.
func TestSystemLog(t *testing.T) {
	name := utmp.WtmpPath
	switch runtime.GOOS {
	case "freebsd":
		name = utmp.UtxPath
	case "netbsd":
		name = utmp.WtmpxPath
	case "darwin":
		name = utmp.UtmpxPath
	}
	out, errs := new(bytes.Buffer), new(bytes.Buffer)
	inv := &applet.Invocation{Args: []string{"utmpdump", name}, Stdin: strings.NewReader(""), Stdout: out, Stderr: errs, FS: vfs.OS(), Dir: "/"}
	if fi, err := inv.Stat(name); err != nil || fi.Size() == 0 {
		t.Skipf("no log at %s", name)
	}
	if res := Utmpdump.Run(t.Context(), inv); res.Status != 0 {
		if strings.Contains(errs.String(), applet.ErrorText(fs.ErrPermission)) {
			t.Skip(errs)
		}
		t.Fatalf("got %d, %s", res.Status, errs)
	}
	n, times := 0, 0
	for l := range strings.Lines(out.String()) {
		if strings.Count(l, "[") != 8 || strings.Count(l, "]") != 8 {
			t.Errorf("got the line %q", l)
		}
		n++
		if !strings.Contains(l, "[1970-") {
			times++
		}
	}
	t.Logf("%d records, %d with a time", n, times)
	if n == 0 || times == 0 {
		t.Errorf("got %d records, and %d with a time", n, times)
	}
}

// FuzzUtmpdump reads any bytes both as records and as text. A dump makes the
// same text again after a turn through the records.
func FuzzUtmpdump(f *testing.F) {
	f.Add(login.Bytes())
	f.Add(utmptest.Log(utmp.FreeBSD, login, login))
	f.Add([]byte(line(&login)))
	f.Add([]byte("[7] [5] [[ ] ]\n"))
	call := func(t *testing.T, in string, args ...string) string {
		inv, out, errs := invocation(vfs.NewMem(), in, args...)
		run(t.Context(), inv, "linux", "amd64")
		if strings.ContainsFunc(errs.String(), func(r rune) bool { return r < ' ' && r != '\n' || r == 0x7f }) {
			t.Fatalf("a control character reached the errors: %q", errs)
		}
		return out.String()
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		call(t, string(data), "-r")
		text := call(t, string(data))
		if strings.ContainsFunc(text, func(r rune) bool { return r != '\n' && (r < ' ' || r > '~') }) {
			t.Fatalf("a byte that does not print reached the output: %q", text)
		}
		again := call(t, call(t, text, "-r"))
		// A record of another form can hold a time that one of Linux cannot,
		// and its line gives no record.
		if strings.Count(again, "\n") == strings.Count(text, "\n") && again != text {
			t.Fatalf("got %q, want %q", again, text)
		}
	})
}
