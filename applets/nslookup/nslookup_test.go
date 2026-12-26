//go:build !tinygo && !js && !wasip1

package nslookup

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/dnsclient/dnstest"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

// TestMain lets the binary of the tests be the starter of the runs of the
// reference.
func TestMain(m *testing.M) {
	proc.RunStarter(os.Args)
	os.Exit(m.Run())
}

// TestCases runs the cases without a server in testdata/applets (D51).
func TestCases(t *testing.T) {
	applettest.Golden(t, Nslookup)
}

// TestGolden compares nslookup with the recorded answers of nslookup of BIND
// 9.20.32.
func TestGolden(t *testing.T) {
	dnstest.Golden(t, Nslookup)
}

// FuzzNslookup prints answers of a hostile server (D55).
func FuzzNslookup(f *testing.F) {
	dnstest.Fuzz(f, Nslookup, []string{
		"-retry=1 example.test 192.0.2.1",
		"-retry=1 -debug example.test 192.0.2.1",
		"-retry=1 -debug -type=soa example.test 192.0.2.1",
		"-retry=1 -type=any example.test 192.0.2.1",
		"-retry=1 -type=axfr example.test 192.0.2.1",
		"-retry=1 192.0.2.7 192.0.2.1",
	})
}

// FuzzCommands reads lines of the standard input. The server of the tests
// answers.
func FuzzCommands(f *testing.F) {
	for _, s := range []string{
		"example.test\nset type=mx\nexample.test\nexit\n", "set all\nserver localhost\nserver\n", "a..b\n",
		"set domain=\\\nhost\n", "set timeout=1\nset retry=0\nset ndots=3\nset port=1\n::1\n", "set class=ch\nset debug\nx 192.0.2.1\n",
	} {
		f.Add(s)
	}
	s, err := dnstest.New()
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, in string) {
		if len(in) > 1024 {
			return
		}
		sock := &dnstest.Canned{Answer: s.Answer}
		// A large number of tries is right, and so the run needs an end.
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		stdout, stderr, _ := dnstest.Run(ctx, Nslookup, sock, in, "-", "192.0.2.1")
		for _, s := range []string{stdout, stderr} {
			if i := strings.IndexFunc(s, func(r rune) bool { return r != '\n' && r != '\t' && (r < ' ' || r > '~') }); i >= 0 {
				t.Fatalf("the output holds %q: %q", s[i], s)
			}
		}
	})
}

// TestCancel ends nslookup while it waits for a server, and while it waits for
// its input.
func TestCancel(t *testing.T) {
	r, w := io.Pipe()
	defer w.Close()
	waits := &dnstest.Canned{Answer: func([]byte) [][]byte { return nil }}
	for name, c := range map[string]struct {
		stdin io.Reader
		args  []string
	}{
		"input":  {r, nil},
		"server": {strings.NewReader(""), []string{"-retry=2000000000", "a.test"}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			time.AfterFunc(50*time.Millisecond, cancel)
			host := applet.SystemHost()
			host.Sockets, host.NameServers = waits, nil
			start := time.Now()
			res := Nslookup.Run(ctx, &applet.Invocation{
				Args: append([]string{"nslookup"}, c.args...), Stdin: c.stdin, Stdout: io.Discard, Stderr: io.Discard,
				FS: vfs.NewMem(), Dir: "/", Host: host, Applet: "nslookup",
			})
			if d := time.Since(start); res.Status == 0 || d > 4*time.Second {
				t.Errorf("status %d after %s", res.Status, d)
			}
		})
	}
}

// TestLongLine refuses a line without an end.
func TestLongLine(t *testing.T) {
	_, stderr, st := dnstest.Run(t.Context(), Nslookup, &dnstest.Canned{}, strings.Repeat("a", maxLine+8192))
	if st != 1 || !strings.Contains(stderr, "too long") {
		t.Errorf("status %d, %q", st, stderr)
	}
}

// TestLastLine runs a last line without a line feed, and leaves the lines
// after "exit" alone.
func TestLastLine(t *testing.T) {
	s, err := dnstest.New()
	if err != nil {
		t.Fatal(err)
	}
	sock := &dnstest.Canned{Answer: s.Answer}
	for in, want := range map[string]string{
		"set type=a\nhost.example.test":                   "host.example.test",
		"set type=a\nhost.example.test\nexit\nbogus.test": "host.example.test",
	} {
		stdout, stderr, st := dnstest.Run(t.Context(), Nslookup, sock, in, "-", "192.0.2.1")
		if st != 0 || stderr != "" || !strings.Contains(stdout, "Name:\t"+want) || strings.Contains(stdout, "bogus") {
			t.Errorf("%q: status %d, %q, %q", in, st, stdout, stderr)
		}
	}
}

// TestHelp checks the help, the version and the names of the options in the
// help.
func TestHelp(t *testing.T) {
	sock := &dnstest.Canned{}
	stdout, stderr, st := dnstest.Run(t.Context(), Nslookup, sock, "", "--help")
	if st != 0 || stderr != "" || !strings.HasPrefix(stdout, "Usage: nslookup ") {
		t.Errorf("status %d, %q, %q", st, stdout, stderr)
	}
	for _, o := range []string{"type=", "class=", "domain=", "]search", "ndots=", "port=", "timeout=", "retry=", "]recurse", "]vc", "]debug", "]d2", "]fail", "all"} {
		if !strings.Contains(stdout, o) {
			t.Errorf("the help does not name %s", o)
		}
	}
	for _, a := range []string{"-version", "--version"} {
		if stdout, _, st := dnstest.Run(t.Context(), Nslookup, sock, "", a); st != 0 || !strings.Contains(stdout, "9.20.32") {
			t.Errorf("%s: status %d, %q", a, st, stdout)
		}
	}
}
