package sysstat_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/iostat"
	"github.com/xo/hail/applets/mpstat"
	"github.com/xo/hail/vfs"
)

// samples is the number of the samples of a tree.
const samples = 4

// cannedSystem is a system in memory that goes from one sample to the next at
// each sleep. After the last sample, it sends SIGINT, as canned.c does.
type cannedSystem struct {
	*vfs.Mem
	mems  [samples]*vfs.Mem
	n     int
	now   time.Time
	catch chan os.Signal
}

func (s *cannedSystem) Now() time.Time { return s.now }

func (s *cannedSystem) Sleep(ctx context.Context, d time.Duration) error {
	if s.n++; s.n == samples {
		s.catch <- os.Interrupt
		<-ctx.Done()
		return ctx.Err()
	}
	s.now = s.now.Add(d)
	s.Mem = s.mems[s.n]
	return nil
}

// Catch gives the applet the signals of s.
func (s *cannedSystem) Catch(...syscall.Signal) (<-chan os.Signal, func()) {
	return s.catch, func() {}
}

// makeFolders makes the folders of the file name.
func makeFolders(t *testing.T, mem *vfs.Mem, name string) {
	t.Helper()
	for i, c := range name {
		if c != '/' {
			continue
		}
		if err := mem.Mkdir(name[:i], 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			t.Fatal(err)
		}
	}
}

// newSystem reads the tree in the file name. testdata/unpack.awk describes
// the form.
func newSystem(t *testing.T, name string) *cannedSystem {
	t.Helper()
	s := &cannedSystem{now: time.Date(2026, 12, 26, 13, 0, 0, 0, time.UTC), catch: make(chan os.Signal, 1)}
	for i := range s.mems {
		s.mems[i] = vfs.NewMem()
	}
	s.Mem = s.mems[0]
	buf, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	// each calls f with the file systems of a path, and the path in them.
	each := func(p string, f func(mem *vfs.Mem, name string)) {
		sample, rest, _ := strings.Cut(p, "/")
		for i, mem := range s.mems {
			if sample == "all" || sample == string(rune('0'+i)) {
				makeFolders(t, mem, rest)
				f(mem, rest)
			}
		}
	}
	write := func(p, text string) {
		each(p, func(mem *vfs.Mem, name string) {
			f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o644)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.Write([]byte(text)); err != nil {
				t.Fatal(err)
			}
			f.Close()
		})
	}
	file, text := "", ""
	for line := range strings.Lines(strings.ReplaceAll(string(buf), "\r\n", "\n")) {
		p, target, isLink := strings.Cut(strings.TrimSuffix(line, "\n"), " -> ")
		switch {
		case strings.HasPrefix(line, "-- "):
			if file != "" {
				write(file, text)
			}
			file, text = strings.Fields(line)[1], ""
		case file != "":
			text += line
		case strings.HasPrefix(line, "#"):
		case isLink:
			each(p, func(mem *vfs.Mem, name string) {
				if err := mem.Symlink(target, name); err != nil {
					t.Fatal(err)
				}
			})
		default:
			p, data, _ := strings.Cut(line, ": ")
			write(p, data)
		}
	}
	write(file, text)
	return s
}

// linuxSystem is the part System of a test.
type linuxSystem struct{}

func (linuxSystem) Uname() (applet.Uname, error) {
	return applet.Uname{Sysname: "Linux", Nodename: "canned", Release: "7.0.0", Machine: "x86_64"}, nil
}
func (linuxSystem) NumCPU() (int, int, error) { return 1, 1, nil }
func (linuxSystem) HostID() (uint32, error)   { return 0, nil }

// linuxDisks is the part DiskIO of Linux.
type linuxDisks struct{}

func (linuxDisks) DiskCounters() ([]applet.DiskCounter, error) { return nil, applet.ErrDiskFiles }

// runCase runs the line of variables, a program and its flags.
func runCase(t *testing.T, tree, line string) (stdout, stderr string, status int) {
	t.Helper()
	s := newSystem(t, tree)
	env := applet.Environ{"LC_ALL=C", "TZ=UTC"}
	args := strings.Fields(line)
	for strings.Contains(args[0], "=") {
		env, args = append(env, args[0]), args[1:]
	}
	var out, errs bytes.Buffer
	inv := &applet.Invocation{
		Args: args, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errs,
		FS: s, Dir: "/", Env: env, Catcher: s,
		Host: applet.Host{Procs: &applet.FileProcs{FS: s}, System: linuxSystem{}, DiskIO: linuxDisks{}, Clock: s},
	}
	cmd := iostat.Iostat
	if args[0] == "mpstat" {
		cmd = mpstat.Mpstat
	}
	status = cmd.Run(context.Background(), inv).Status
	return out.String(), errs.String(), status
}

// difference returns the first lines of got and want that differ.
func difference(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	i := 0
	for i < len(g)-1 && i < len(w)-1 && g[i] == w[i] {
		i++
	}
	return fmt.Sprintf("line %d: got\n%q\nwant\n%q", i+1, g[i], w[i])
}

// TestGolden compares the answers for the system of testdata/samples.tree
// with those of sysstat 12.8.0, which testdata/record.sh writes to
// testdata/golden.txt.
func TestGolden(t *testing.T) {
	tree, golden := filepath.Join("testdata", "samples.tree"), filepath.Join("testdata", "golden.txt")
	buf, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	cases := strings.Split("\n"+strings.ReplaceAll(string(buf), "\r\n", "\n"), "\n$ ")[1:]
	if len(cases) < 50 {
		t.Fatalf("got %d cases, want 50 or more", len(cases))
	}
	for i, c := range cases {
		line, want, _ := strings.Cut(c, "\n")
		if i < len(cases)-1 {
			want += "\n"
		}
		stdout, stderr, st := runCase(t, tree, line)
		if want == "a usage error\nstatus 1\n" {
			// hail points to --help, where the reference prints its help.
			if st != 1 || stdout != "" || !strings.Contains(stderr, "--help") {
				t.Errorf("%s: got status %d, %q, %q, want a usage error", line, st, stdout, stderr)
			}
			continue
		}
		if stdout != want || stderr != "" || st != 0 {
			t.Errorf("%s: got status %d, %q\n%s", line, st, stderr, difference(stdout, want))
		}
	}
}
