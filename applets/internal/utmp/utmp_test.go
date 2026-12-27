package utmp

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"path"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// write makes the file name of mem with data, and its folders.
func write(t testing.TB, mem *vfs.Mem, name, data string) {
	t.Helper()
	p := ""
	for _, part := range strings.Split(path.Dir(name), "/") {
		p = path.Join(p, part)
		if err := mem.Mkdir(p, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			t.Fatal(err)
		}
	}
	f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte(data))
	f.Close()
}

// signals says that the process 7 does not exist.
type signals struct{}

func (signals) Kill(pid int, _ syscall.Signal) error {
	if pid == 7 {
		return syscall.ESRCH
	}
	return syscall.EPERM
}

// inv returns an invocation on mem.
func inv(mem *vfs.Mem) *applet.Invocation {
	return &applet.Invocation{FS: mem, Dir: "/", Host: applet.Host{Signals: signals{}}}
}

// TestRecord checks that a record keeps its fields through Bytes and
// Parse, and the offsets of the fields of glibc.
func TestRecord(t *testing.T) {
	r := Record{Type: UserProcess, PID: 1234, Line: "pts/1", ID: "ts/1", User: "ann", Host: "h:0",
		Termination: 2, Exit: 3, Session: 5, Sec: 1797000000, Usec: 999999, Addr: [16]byte{10, 0, 0, 1}}
	b := r.Bytes()
	if len(b) != Size || b[0] != UserProcess || string(b[8:13]) != "pts/1" || string(b[44:47]) != "ann" || string(b[76:79]) != "h:0" || b[348] != 10 {
		t.Fatalf("bad layout: % x", b[:64])
	}
	if got := Parse(b); got != r {
		t.Errorf("got %+v, want %+v", got, r)
	}
	if got := r.Time(); !got.Equal(time.Unix(1797000000, 999999000)) {
		t.Errorf("Time = %v", got)
	}
	long := Record{User: strings.Repeat("u", 40), Line: strings.Repeat("l", 40)}
	if got := Parse(long.Bytes()); got.User != strings.Repeat("u", NameSize) || got.Line != strings.Repeat("l", LineSize) {
		t.Errorf("long strings: %q %q", got.User, got.Line)
	}
}

// TestRead checks the options of Read, a part of a record at the end, and
// a file that does not exist.
func TestRead(t *testing.T) {
	mem := vfs.NewMem()
	var b bytes.Buffer
	for _, r := range []Record{
		{Type: BootTime, User: "reboot", Line: "~", Sec: 30},
		{Type: RunLevel, User: "runlevel", Line: "~", Sec: 1797000000},
		{Type: UserProcess, PID: 7, User: "gone", Line: "pts/1"},
		{Type: UserProcess, PID: 8, User: "here", Line: "pts/2"},
		{Type: UserProcess, PID: 9, Line: "pts/3"},
		{Type: DeadProcess, PID: 10, Line: "pts/4"},
	} {
		b.Write(r.Bytes())
	}
	b.WriteString("part")
	write(t, mem, "f", b.String())
	if runtime.GOOS == "linux" {
		write(t, mem, "var/run/utmp", b.String())
	}
	ctx := context.Background()
	users := func(recs []Record) string {
		var s []string
		for _, r := range recs {
			s = append(s, r.User)
		}
		return strings.Join(s, ",")
	}
	for _, test := range []struct {
		name string
		opts int
		want string
	}{
		{"/f", 0, "reboot,runlevel,gone,here,,"},
		{"/f", UserOnly, "gone,here"},
		{"/f", CheckPIDs, "reboot,runlevel,here,,"},
		{"/f", UserOnly | CheckPIDs, "here"},
		{"/missing", 0, ""},
		{"/", 0, ""},
	} {
		recs, err := Read(ctx, inv(mem), test.name, test.opts)
		if err != nil || users(recs) != test.want {
			t.Errorf("%s %d: got %q, %v; want %q", test.name, test.opts, users(recs), err, test.want)
		}
	}
	// In the file of the system, a boot before the clock was set takes the
	// time of the runlevel.
	for _, name := range []string{Path, "ReadSystem"} {
		recs, err := Read(ctx, inv(mem), name, 0)
		if name != Path {
			recs, err = ReadSystem(ctx, inv(mem), 0)
		}
		if runtime.GOOS != "linux" || err == nil && recs[0].Sec == 1797000000 {
			continue
		}
		t.Errorf("boot at %d, want the time of the runlevel", recs[0].Sec)
	}
}

// TestBootFile checks the record of the boot that Read adds for the file
// of the system when it has none.
func TestBootFile(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the boot files are those of Linux")
	}
	mem := vfs.NewMem()
	u := Record{Type: UserProcess, PID: 8, User: "here", Line: "pts/2"}
	write(t, mem, "var/run/utmp", string(u.Bytes()))
	write(t, mem, "var/lib/random-seed", "")
	if err := mem.Chtimes("var/lib/random-seed", time.Time{}, time.Unix(1797500000, 0), true); err != nil {
		t.Fatal(err)
	}
	recs, _ := Read(context.Background(), inv(mem), Path, 0)
	if len(recs) != 2 || recs[1].Type != BootTime || recs[1].Sec != 1797500000 {
		t.Errorf("got %+v", recs)
	}
	recs, _ = Read(context.Background(), inv(mem), Path, UserOnly)
	if len(recs) != 1 {
		t.Errorf("UserOnly: got %+v", recs)
	}
}

// TestSessions checks the names of the sessions, their variables and the
// count of users.
func TestSessions(t *testing.T) {
	mem := vfs.NewMem()
	if got := SessionIDs(inv(mem)); got != nil {
		t.Errorf("no folder: got %q", got)
	}
	write(t, mem, "run/systemd/sessions/1", "CLASS=user\nUSER=ann\nREMOTE_HOST=\"a \\\"b\\\"\"\n# CLASS=x\n")
	write(t, mem, "run/systemd/sessions/2", "CLASS=greeter\nUSER=\n")
	write(t, mem, "run/systemd/sessions/.3", "CLASS=user\n")
	write(t, mem, "run/systemd/sessions/4.rpmsave", "CLASS=user\n")
	if err := mem.Mkdir("run/systemd/sessions/5", 0o755); err != nil {
		t.Fatal(err)
	}
	ids := SessionIDs(inv(mem))
	if strings.Join(ids, ",") != "1,2" && strings.Join(ids, ",") != "2,1" {
		t.Errorf("got %q", ids)
	}
	s, err := ReadSession(inv(mem), "1")
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := s.Get("REMOTE_HOST"); v != `a "b"` {
		t.Errorf("REMOTE_HOST = %q", v)
	}
	if v, _ := s.Get("CLASS"); v != "user" {
		t.Errorf("CLASS = %q", v)
	}
	s, _ = ReadSession(inv(mem), "2")
	if _, ok := s.Get("USER"); ok {
		t.Error("an empty USER is missing")
	}
	if _, err := ReadSession(inv(mem), "9"); !errors.Is(err, syscall.ENXIO) {
		t.Errorf("a missing session: %v", err)
	}
	if _, err := ReadSession(inv(mem), "../x"); !errors.Is(err, syscall.ENXIO) {
		t.Errorf("a bad name: %v", err)
	}
	if n := CountUsers(context.Background(), inv(mem)); n != 1 {
		t.Errorf("CountUsers = %d, want 1", n)
	}
}
