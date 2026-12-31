package sshrun

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

func TestGetopt(t *testing.T) {
	for _, tt := range []struct{ args, flags, rest, err string }{
		{"-a -b x y -a", "a= b=x", "y -a", ""},
		{"-abx -- -a", "a= b=x", "-a", ""},
		{"-ab", "a=", "", "option requires an argument -- b"},
		{"-az y", "a=", "", "unknown option -- z"},
		{"-:", "", "", "unknown option -- :"},
		{"- -a", "", "- -a", ""},
		{"-b --", "b=--", "", ""},
	} {
		var flags []string
		rest, err := Getopt(strings.Fields(tt.args), "ab:", func(c byte, v string) bool {
			flags = append(flags, string(rune(c))+"="+v)
			return true
		})
		text := ""
		if err != nil {
			text = err.Error()
		}
		if got := strings.Join(flags, " "); got != tt.flags || strings.Join(rest, " ") != tt.rest || text != tt.err {
			t.Errorf("%q: flags %q, rest %q, error %q", tt.args, got, rest, text)
		}
	}
}

func TestParseHostPath(t *testing.T) {
	for in, want := range map[string]Target{
		"h:p":           {Host: "h", Path: "p"},
		"h:":            {Host: "h", Path: "."},
		"u@h:p:q":       {User: "u", HasUser: true, Host: "h", Path: "p:q"},
		"a@b@h:p":       {User: "a@b", HasUser: true, Host: "h", Path: "p"},
		"[::1]:p":       {Host: "::1", Path: "p"},
		"u@[fe80::1]:p": {User: "u", HasUser: true, Host: "fe80::1", Path: "p"},
	} {
		want.Port, want.HasPath = -1, true
		if got, ok := ParseHostPath(in); !ok || got != want {
			t.Errorf("%q: %+v, %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "p", "./a:b", "a/b:c", ":x", "[::1]", "[::1"} {
		if got, ok := ParseHostPath(in); ok {
			t.Errorf("%q: %+v", in, got)
		}
	}
}

func TestParseURI(t *testing.T) {
	inv := &applet.Invocation{FS: vfs.NewMem(), Dir: "/"}
	for in, want := range map[string]Target{
		"scp://h":              {Host: "h", Port: -1},
		"scp://h/":             {Host: "h", Port: -1},
		"scp://h/a/b":          {Host: "h", Port: -1, Path: "a/b", HasPath: true},
		"scp://h//a":           {Host: "h", Port: -1, Path: "/a", HasPath: true},
		"scp://u;x=y@h:22/%41": {User: "u", HasUser: true, Host: "h", Port: 22, Path: "A", HasPath: true},
	} {
		if got, ok, err := ParseURI(inv, "scp", in); !ok || err != nil || got != want {
			t.Errorf("%q: %+v, %v, %v", in, got, ok, err)
		}
	}
	for _, in := range []string{"scp://", "scp:///x", "scp://@h", "scp://h:0/x", "scp://h:99999/x", "scp://h:x/", "scp://-h/x", "scp://h h/x", "scp://h..a/x", "scp://h/%00", "scp://h/%4", "scp://[::1/x"} {
		if got, ok, err := ParseURI(inv, "scp", in); ok || err == nil {
			t.Errorf("%q: %+v", in, got)
		}
	}
	if _, ok, err := ParseURI(inv, "scp", "sftp://h"); ok || err != nil {
		t.Errorf("another scheme: %v, %v", ok, err)
	}
}

func TestNumbers(t *testing.T) {
	for in, want := range map[string]int64{"12": 12, "1k": 1024, "1.5K": 1536, "2M": 2 << 20, "1b": 1, "": 0, "7E": 7 << 60} {
		if n, err := scanScaled(in); err != nil || n != want {
			t.Errorf("scanScaled(%q) = %d, %v", in, n, err)
		}
	}
	for _, in := range []string{"1x", "1kk", "9E", "1..2", "99999999999999999999"} {
		if n, err := scanScaled(in); err == nil {
			t.Errorf("scanScaled(%q) = %d", in, n)
		}
	}
	for in, want := range map[string]string{"5": "", "0": "too small", "11": "too large", "99999999999999999999": "too large", "x": "invalid", "5x": "invalid"} {
		_, err := Strtonum(in, 1, 10)
		if text := errorText(err); text != want {
			t.Errorf("Strtonum(%q): %q", in, text)
		}
	}
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestSplit(t *testing.T) {
	for in, want := range map[string][]string{
		"a b\t c": {"a", "b", "c"}, `'a b'c "d'e"`: {"a bc", "d'e"}, `a\ b \"`: {"a b", `"`}, "a #b": {"a"}, "a#b": {"a#b"}, "''": {""}, "": nil,
	} {
		if got, err := Split(in); err != nil || !slices.Equal(got, want) {
			t.Errorf("Split(%q) = %q, %v", in, got, err)
		}
	}
	if got, err := Split("'a"); err == nil {
		t.Errorf("an open quote gives %q", got)
	}
}

// runner is a program of a test.
type runner func(ctx context.Context, inv *applet.Invocation) (applet.Result, error)

func (r runner) Run(ctx context.Context, inv *applet.Invocation, _ []string) (applet.Result, error) {
	return r(ctx, inv)
}

func TestProc(t *testing.T) {
	start := func(r applet.Runner) (*Proc, *error) {
		ended := new(error)
		p := Start(context.Background(), &applet.Invocation{Runner: r}, []string{"x"}, func(err error) { *ended = err })
		return p, ended
	}
	p, _ := start(runner(func(_ context.Context, inv *applet.Invocation) (applet.Result, error) {
		_, err := io.Copy(inv.Stdout, inv.Stdin)
		return applet.Exit(0), err
	}))
	_ = applet.Go(func() { _, _ = io.WriteString(p.W, "ping") })
	b := make([]byte, 4)
	if _, err := io.ReadFull(p.R, b); err != nil || string(b) != "ping" {
		t.Errorf("read %q, %v", b, err)
	}
	if !p.Wait() {
		t.Error("the program failed")
	}
	p, ended := start(runner(func(context.Context, *applet.Invocation) (applet.Result, error) {
		return applet.Result{}, fs.ErrNotExist
	}))
	if _, err := p.R.Read(b); !errors.Is(err, io.EOF) || !errors.Is(*ended, fs.ErrNotExist) {
		t.Errorf("read error %v, end %v", err, *ended)
	}
	if p.Wait() {
		t.Error("a program that did not start is well")
	}
	// Kill ends a program that writes without an end and reads nothing.
	p, _ = start(runner(func(ctx context.Context, inv *applet.Invocation) (applet.Result, error) {
		for ctx.Err() == nil {
			_, _ = inv.Stdout.Write([]byte("y"))
		}
		return applet.Canceled(ctx), nil
	}))
	p.Kill()
	if p.Wait() {
		t.Error("a killed program is well")
	}
}

// TestProcOutputEnd makes sure that the reader of a program without the
// function ended sees the end of the output while the program still runs, and
// that Close lets the program end with its own status.
func TestProcOutputEnd(t *testing.T) {
	p := Start(context.Background(), &applet.Invocation{Runner: runner(func(ctx context.Context, inv *applet.Invocation) (applet.Result, error) {
		inv.Stdout.(applet.OutputEnder).OutputEnd()
		_, err := io.Copy(io.Discard, inv.Stdin)
		if ctx.Err() != nil {
			return applet.Canceled(ctx), nil
		}
		return applet.Exit(7), err
	})}, []string{"x"}, nil)
	if _, err := p.R.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Errorf("read error %v", err)
	}
	p.Close()
	if p.Wait() || p.Status() != 7 || p.Signaled() {
		t.Errorf("the status is %d", p.Status())
	}
}

// TestCloseInput makes sure that the output of a program goes on after the end
// of its input.
func TestCloseInput(t *testing.T) {
	p := Start(context.Background(), &applet.Invocation{Runner: runner(func(_ context.Context, inv *applet.Invocation) (applet.Result, error) {
		if _, err := io.Copy(io.Discard, inv.Stdin); err != nil {
			return applet.Exit(1), err
		}
		_, err := io.WriteString(inv.Stdout, "after")
		return applet.Exit(0), err
	})}, []string{"x"}, nil)
	p.CloseInput()
	if b, err := io.ReadAll(p.R); err != nil || string(b) != "after" {
		t.Errorf("read %q, %v", b, err)
	}
	if !p.Wait() {
		t.Error("the program failed")
	}
}
