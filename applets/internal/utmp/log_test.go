package utmp_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/utmp"
	"github.com/xo/hail/applets/internal/utmp/utmptest"
	"github.com/xo/hail/vfs"
)

// allForms holds each form of a log.
var allForms = []*utmp.Form{utmp.Linux384, utmp.Linux400, utmp.FreeBSD, utmp.FreeBSD197, utmp.NetBSD520, utmp.NetBSD516, utmp.NetBSD40, utmp.MacOS, utmp.OpenBSD}

// open opens a log with the bytes data.
func open(t *testing.T, data []byte, native *utmp.Form) *utmp.Log {
	t.Helper()
	mem := vfs.NewMem()
	f, err := vfs.OpenFile(mem, "log", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	l, err := utmp.OpenLog(&applet.Invocation{FS: mem, Dir: "/"}, "log", native)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

// all returns the records of l, the newest first.
func all(t *testing.T, l *utmp.Log) []utmp.Record {
	t.Helper()
	var recs []utmp.Record
	for len(recs) < 1e6 {
		r, ok, err := l.Prev()
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		recs = append(recs, r)
	}
	return recs
}

// base is the time of the first record of the logs of the tests.
const base = 1797000000

// story is a log that holds each kind of record.
var story = []utmp.Record{
	{Type: utmp.BootTime, User: "reboot", Line: "~", Sec: base},
	{Type: utmp.UserProcess, User: "ann", Line: "tty1", ID: "1", PID: 100, Sec: base + 60, Usec: 5},
	{Type: utmp.UserProcess, User: "bob", Line: "pts/0", ID: "ts/0", PID: 200, Host: "192.0.2.7", Addr: [16]byte{192, 0, 2, 7}, Sec: base + 120},
	{Type: utmp.OldTime, User: "date", Line: "|", Sec: base + 180},
	{Type: utmp.NewTime, User: "date", Line: "{", Sec: base + 200},
	{Type: utmp.DeadProcess, Line: "pts/0", ID: "ts/0", PID: 200, Sec: base + 240},
	{Type: utmp.RunLevel, User: "shutdown", Line: "~", Sec: base + 300},
}

// TestForms reads the same story in each form, on a system of each form.
func TestForms(t *testing.T) {
	for _, form := range allForms {
		data := utmptest.Log(form, story...)
		for _, native := range allForms {
			t.Run(fmt.Sprintf("%v on %v", form, native), func(t *testing.T) {
				l := open(t, data, native)
				got := all(t, l)
				if form == utmp.MacOS {
					// The record at the start of the file is empty.
					if n := len(got); n == 0 || got[n-1] != (utmp.Record{}) {
						t.Fatalf("the first record: %+v", got)
					}
					got = got[:len(got)-1]
				}
				if len(got) != len(story) {
					t.Fatalf("%d records, want %d: %+v", len(got), len(story), got)
				}
				for i, want := range story {
					r := got[len(got)-1-i]
					if r.Type != want.Type || r.User != want.User || r.Sec != want.Sec || r.Addr != want.Addr || r.Host != want.Host {
						t.Errorf("record %d = %+v, want %+v", i, r, want)
					}
					if form != utmp.FreeBSD && form != utmp.FreeBSD197 && r.Line != want.Line {
						t.Errorf("record %d has the line %q, want %q", i, r.Line, want.Line)
					}
				}
				if form == utmp.FreeBSD && (got[1].Key == "" || got[1].Key != got[4].Key || got[1].Key == got[5].Key) {
					t.Errorf("a login and its logout have the keys %q and %q", got[4].Key, got[1].Key)
				}
				if !l.First().Equal(time.Unix(base, 0)) {
					t.Errorf("the log begins at %v", l.First())
				}
			})
		}
	}
}

// TestLong reads logs of many blocks, with a part of a record at the end.
func TestLong(t *testing.T) {
	const n = 3000
	for _, form := range allForms {
		var recs []utmp.Record
		for i := range n {
			recs = append(recs, utmp.Record{Type: utmp.UserProcess, User: "u", Line: fmt.Sprint(i), Sec: base + int64(i)})
		}
		data := utmptest.Log(form, recs...)
		data = append(data, utmptest.Record(form, recs[0])[:20]...)
		got := all(t, open(t, data, form))
		if form == utmp.MacOS {
			got = got[:len(got)-1]
		}
		if len(got) != n {
			t.Errorf("%v: %d records, want %d", form, len(got), n)
			continue
		}
		for i, r := range got {
			if want := n - 1 - i; r.Line != fmt.Sprint(want) || r.Sec != base+int64(want) {
				t.Errorf("%v: record %d is %+v", form, i, r)
				break
			}
		}
	}
}

// TestLate checks times after 2038, which struct utmp of 32 bits holds as a
// number without a sign.
func TestLate(t *testing.T) {
	const late = 1<<31 + 1000
	for _, form := range allForms {
		got := all(t, open(t, utmptest.Log(form, utmp.Record{Type: utmp.UserProcess, User: "u", Line: "l", Sec: late}), form))
		if len(got) == 0 || got[0].Sec != late {
			t.Errorf("%v: %+v", form, got)
		}
	}
}

// TestLogErrors checks files that are not logs.
func TestLogErrors(t *testing.T) {
	mem := vfs.NewMem()
	inv := &applet.Invocation{FS: mem, Dir: "/"}
	if _, err := utmp.OpenLog(inv, "no", utmp.Linux384); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing file: %v", err)
	}
	if err := mem.Mkdir("d", 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := utmp.OpenLog(inv, "d", utmp.Linux384); err == nil || runtime.GOOS != "windows" && !errors.Is(err, syscall.EISDIR) {
		t.Errorf("a directory: %v", err)
	}
	for _, data := range []string{"", "x", "\x00", "\xff\xff", string(bytes.Repeat([]byte{0}, 100))} {
		for _, form := range allForms {
			l := open(t, []byte(data), form)
			if got := all(t, l); len(got) > 100 {
				t.Errorf("%q as %v: %d records", data, form, len(got))
			}
			if len(data) < 2 && time.Since(l.First()).Abs() > time.Hour {
				t.Errorf("%q as %v begins %v, want the time of the file", data, form, l.First())
			}
		}
	}
}

// TestReadLinux400 reads a utmp file of ARM of 64 bits, as who does.
func TestReadLinux400(t *testing.T) {
	for _, form := range []*utmp.Form{utmp.Linux384, utmp.Linux400} {
		mem := vfs.NewMem()
		f, err := vfs.OpenFile(mem, "utmp", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(utmptest.Log(form, story[:3]...)); err != nil {
			t.Fatal(err)
		}
		f.Close()
		recs, err := utmp.Read(context.Background(), &applet.Invocation{FS: mem, Dir: "/"}, "/utmp", utmp.UserOnly)
		if err != nil || len(recs) != 2 || recs[1].User != "bob" || recs[1].Sec != base+120 || recs[1].Addr != story[2].Addr {
			t.Errorf("%v: %+v, %v", form, recs, err)
		}
	}
}

// FuzzLog reads random bytes as a log of each system.
func FuzzLog(f *testing.F) {
	for i, form := range allForms {
		f.Add(utmptest.Log(form, story...), uint8(i))
	}
	f.Fuzz(func(t *testing.T, data []byte, native uint8) {
		all(t, open(t, data, allForms[int(native)%len(allForms)]))
	})
}
