package utmp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/xo/hail/vfs"
)

// sample is a file of testdata: what a system wrote while one user was
// logged in through SSH, or at the desktop of macOS. The names and the
// addresses are not the real ones.
type sample struct {
	goos, file, path string
	// want holds the records that Read gives.
	want []string
}

var samples = []sample{
	{"freebsd", "freebsd-utx.active", UtxActivePath, []string{
		"type 2 reboot ~ pid 0",
		"type 7 ann pts/0 pid 1297 from 192.0.2.7 192.0.2.7",
	}},
	{"netbsd", "netbsd-utmpx", UtmpxPath, []string{
		"type 2 reboot ~ pid 0",
		// The run level is m, and was t.
		"type 1  run-level m pid 29805",
		"type 6 /usr/libexec/getty constty pid 2470",
		"type 6 /usr/libexec/getty tty00 pid 2493",
		"type 7 ann pts/0 pid 1604 from 192.0.2.7 192.0.2.7",
	}},
	{"openbsd", "openbsd-utmp", Path, []string{
		"type 7 ann ttyp0 no pid from 192.0.2.7 192.0.2.7",
	}},
	{"darwin", "macos-utmpx", UtmpxPath, []string{
		"type 2 reboot ~ pid 1",
		"type 7 ann console pid 168",
		"type 7 ann ttys000 pid 559",
		"type 8 ann ttys001 pid 86160",
	}},
}

// data returns the bytes of the sample.
func (s *sample) data(tb testing.TB) []byte {
	tb.Helper()
	b, err := os.ReadFile("testdata/" + s.file)
	if err != nil {
		tb.Fatal(err)
	}
	return b
}

// lines returns a line for each record.
func lines(recs []Record) []string {
	var out []string
	for _, r := range recs {
		s := fmt.Sprintf("type %d %s %s pid %d", r.Type, r.User, r.Line, r.PID)
		if r.NoPID {
			s = fmt.Sprintf("type %d %s %s no pid", r.Type, r.User, r.Line)
		}
		if r.Host != "" {
			s += fmt.Sprintf(" from %s %d.%d.%d.%d", r.Host, r.Addr[0], r.Addr[1], r.Addr[2], r.Addr[3])
		}
		out = append(out, s)
	}
	return out
}

// TestSamples reads the files of the real systems, as the files of the system
// and as files that a caller names on another system.
func TestSamples(t *testing.T) {
	ctx := context.Background()
	for _, s := range samples {
		mem := vfs.NewMem()
		write(t, mem, s.path[1:], string(s.data(t)))
		recs, err := readSystem(ctx, inv(mem), s.goos, 0)
		if got := lines(recs); err != nil || !slices.Equal(got, s.want) {
			t.Errorf("%s: %v\n%q\nwant\n%q", s.goos, err, got, s.want)
		}
		for _, r := range recs {
			// The files are of December 2026.
			if r.Time().Year() != 2026 {
				t.Errorf("%s: the time of %+v", s.goos, r)
			}
		}
		for _, goos := range []string{"freebsd", "netbsd", "openbsd", "darwin", "windows"} {
			recs, err := readFile(ctx, inv(mem), goos, s.path, 0)
			if got := lines(recs); err != nil || !slices.Equal(got, s.want) {
				t.Errorf("%s on %s: %v\n%q\nwant\n%q", s.file, goos, err, got, s.want)
			}
		}
		// A system reads only its own file.
		if recs, _ := readSystem(ctx, inv(mem), "windows", 0); recs != nil {
			t.Errorf("Windows has %q", lines(recs))
		}
	}
}

// TestNetBSDOld checks the older file of NetBSD. It adds only the users on
// terminals that utmpx does not have.
func TestNetBSDOld(t *testing.T) {
	ctx := context.Background()
	old, err := os.ReadFile("testdata/netbsd-utmp")
	if err != nil {
		t.Fatal(err)
	}
	mem := vfs.NewMem()
	write(t, mem, "var/run/utmp", string(old))
	recs, _ := readSystem(ctx, inv(mem), "netbsd", 0)
	want := []string{"type 7 ann pts/0 no pid from 192.0.2.7 192.0.2.7"}
	if got := lines(recs); !slices.Equal(got, want) {
		t.Errorf("utmp alone: %q, want %q", got, want)
	}
	recs, _ = readFile(ctx, inv(mem), "netbsd", Path, 0)
	if got := lines(recs); !slices.Equal(got, want) {
		t.Errorf("the named file: %q, want %q", got, want)
	}
	write(t, mem, "var/run/utmpx", string(samples[1].data(t)))
	// The names of the older file end after 8 bytes.
	entry := make([]byte, 40)
	copy(entry, "ttyp7")
	copy(entry[8:], "bob")
	entry[32] = 1
	write(t, mem, "var/run/utmp", string(append(old, entry...)))
	recs, _ = readSystem(ctx, inv(mem), "netbsd", UserOnly)
	want = []string{"type 7 ann pts/0 pid 1604 from 192.0.2.7 192.0.2.7", "type 7 bob ttyp7 no pid"}
	if got := lines(recs); !slices.Equal(got, want) {
		t.Errorf("both files: %q, want %q", got, want)
	}
	// A user of utmpx whose process is gone does not come back from utmp.
	x := samples[1].data(t)
	x[len(x)-520+328], x[len(x)-520+329] = 7, 0
	write(t, mem, "var/run/utmpx", string(x))
	recs, _ = readSystem(ctx, inv(mem), "netbsd", UserOnly|CheckPIDs)
	if got := lines(recs); !slices.Equal(got, want[1:]) {
		t.Errorf("a dead process: %q, want %q", got, want[1:])
	}
}

// TestOpenBSDBoot checks the record of the boot, which the utmp file of
// OpenBSD does not have.
func TestOpenBSDBoot(t *testing.T) {
	mem := vfs.NewMem()
	write(t, mem, "var/db/host.random", "")
	if err := mem.Chtimes("var/db/host.random", time.Time{}, time.Unix(1797500000, 0), true); err != nil {
		t.Fatal(err)
	}
	recs, _ := readSystem(context.Background(), inv(mem), "openbsd", 0)
	if len(recs) != 1 || recs[0].Type != BootTime || recs[0].Sec != 1797500000 {
		t.Errorf("got %+v", recs)
	}
}

// TestDamaged cuts each sample at each byte and fills parts of it with
// other bytes. The whole records before the damage stay.
func TestDamaged(t *testing.T) {
	ctx := context.Background()
	for _, s := range samples {
		data, size := s.data(t), Files(s.goos)[0].Form.size
		all, _ := readSystem(ctx, inv(fileAt(t, s.path, data)), s.goos, 0)
		for n := 0; n < len(data); n += 1 + n%7 {
			recs, err := readSystem(ctx, inv(fileAt(t, s.path, data[:n])), s.goos, 0)
			if err != nil || len(recs) > n/size || !slices.Equal(recs, all[:len(recs)]) {
				t.Fatalf("%s, %d bytes: %v %q", s.goos, n, err, lines(recs))
			}
		}
		if len(data) < 2*size {
			t.Fatalf("%s has one record", s.file)
		}
		for _, fill := range []byte{0xff, 0x80, 'x', 7} {
			bad := slices.Clone(data)
			copy(bad[len(bad)-size:], bytes.Repeat([]byte{fill}, size))
			recs, err := readSystem(ctx, inv(fileAt(t, s.path, bad)), s.goos, 0)
			if n := len(all) - 1; err != nil || len(recs) < n || !slices.Equal(recs[:n], all[:n]) {
				t.Errorf("%s with %#x: %v %q", s.goos, fill, err, lines(recs))
			}
		}
	}
	// A directory in the place of the file gives no records.
	mem := vfs.NewMem()
	write(t, mem, "var/run/utmpx/x", "")
	if recs, err := readSystem(ctx, inv(mem), "darwin", 0); err != nil || recs != nil {
		t.Errorf("a directory: %v %q", err, lines(recs))
	}
	// A context that ended ends the read.
	ended, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := readSystem(ended, inv(fileAt(t, samples[0].path, samples[0].data(t))), "freebsd", 0); !errors.Is(err, context.Canceled) {
		t.Errorf("after the end of the context: %v", err)
	}
}

// fileAt returns a file system that holds data at the path name.
func fileAt(tb testing.TB, name string, data []byte) *vfs.Mem {
	tb.Helper()
	mem := vfs.NewMem()
	write(tb, mem, name[1:], string(data))
	return mem
}

// FuzzRead reads random bytes as the utmp file of each system, and as a file
// that the caller names there.
func FuzzRead(f *testing.F) {
	systems := []string{"linux", "freebsd", "netbsd", "openbsd", "darwin", "windows"}
	for i, s := range samples {
		f.Add(s.data(f), uint8(i+1))
	}
	f.Add([]byte{1, 0}, uint8(0))
	f.Fuzz(func(t *testing.T, data []byte, system uint8) {
		goos := systems[int(system)%len(systems)]
		mem := vfs.NewMem()
		write(t, mem, "f", string(data))
		for _, file := range Files(goos) {
			write(t, mem, file.Path[1:], string(data))
		}
		ctx := context.Background()
		recs, err := readSystem(ctx, inv(mem), goos, 0)
		named, err2 := readFile(ctx, inv(mem), goos, "/f", 0)
		if err != nil || err2 != nil {
			t.Fatal(err, err2)
		}
		// The shortest record has 40 bytes, or 2 in a log of FreeBSD. One
		// record of the boot can come after those of the file.
		if len(recs) > 2*len(data)/40+1 || len(named) > len(data)/2+1 {
			t.Errorf("%d and %d records from %d bytes", len(recs), len(named), len(data))
		}
	})
}
