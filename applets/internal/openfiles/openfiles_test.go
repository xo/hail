package openfiles

import (
	"errors"
	"io/fs"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// fakeProcs is a part Procs whose files a test gives. dirs is nil on a system
// that does not list the open files.
type fakeProcs struct {
	files, links map[string]string
	dirs         map[string][]string
}

func (fakeProcs) PIDs() ([]int, error) { return []int{7}, nil }

func (p fakeProcs) ReadFile(_ int, name string) ([]byte, error) {
	if s, ok := p.files[name]; ok {
		return []byte(s), nil
	}
	return nil, fs.ErrNotExist
}

func (p fakeProcs) ReadLink(_ int, name string) (string, error) {
	switch s, ok := p.links[name]; {
	case !ok:
		return "", fs.ErrNotExist
	case s == "":
		return "", fs.ErrPermission
	default:
		return s, nil
	}
}

func (p fakeProcs) ReadDir(_ int, name string) ([]string, error) {
	if p.dirs == nil {
		return nil, errors.ErrUnsupported
	}
	return p.dirs[name], nil
}

// TestDescriptors checks the order of the descriptors, one that closed since
// the list was read, and one that no user can read.
func TestDescriptors(t *testing.T) {
	r := New(fakeProcs{
		dirs:  map[string][]string{"fd": {"0", "10", "2", "3", "x", "-1"}, "task/8/fd": {"5"}},
		links: map[string]string{"fd/0": "/dev/null", "fd/2": "pipe:[5]", "fd/10": "", "task/8/fd/5": "/x"},
	})
	got, err := r.Descriptors(7, 0)
	want := []Descriptor{{FD: 0, Target: "/dev/null"}, {FD: 2, Target: "pipe:[5]"}, {FD: 10, Err: fs.ErrPermission}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, %v, want %v", got, err, want)
	}
	if got, err := r.Descriptors(7, 8); err != nil || !reflect.DeepEqual(got, []Descriptor{{FD: 5, Target: "/x"}}) {
		t.Errorf("the thread gave %v, %v", got, err)
	}
	if _, err := New(fakeProcs{}).Descriptors(7, 0); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("a system without open files gave %v", err)
	}
}

// TestInfo checks the lines of a file fdinfo.
func TestInfo(t *testing.T) {
	r := New(fakeProcs{files: map[string]string{
		"fdinfo/3": "pos:\t12\nflags:\t0100002\ntfd: 5 events: 19\ntfd:       10 events: 1\nPid:\t-1\n", "fdinfo/4": "pos:\t1\n",
	}})
	in, err := r.Info(7, 0, 3)
	if err != nil || in.Pos != 12 || in.Flags != 0o100002 || !slices.Equal(in.Values("tfd"), []string{"5", "10"}) {
		t.Errorf("got %+v, %v", in, err)
	}
	if v, ok := in.Value("Pid"); !ok || v != "-1" {
		t.Errorf("Pid is %q, %v", v, ok)
	}
	if _, err := r.Info(7, 0, 4); err == nil {
		t.Error("a file without flags gave no error")
	}
}

// TestMaps checks that each file is there one time, and the names that the
// kernel changes.
func TestMaps(t *testing.T) {
	r := New(fakeProcs{files: map[string]string{"maps": strings.Join([]string{
		"1000-2000 r-xp 00000000 08:02 12                         /bin/a b",
		"2000-3000 r--p 00001000 08:02 12                         /bin/a b",
		"3000-4000 rw-p 00000000 00:00 0 ",
		"4000-5000 rw-p 00000000 00:00 0                          [heap]",
		"5000-6000 rw-s 00000000 00:1f 9                          /tmp/x\\012y (deleted)",
		"6000-7000 rw-s 00000000 00:00 0                          /one",
		"7000-8000 rw-s 00000000 00:00 0                          /two",
		"a line of another kind /x",
	}, "\n")}})
	want := []Map{
		{Major: 8, Minor: 2, Inode: 12, Path: "/bin/a b"}, {Minor: 31, Inode: 9, Path: "/tmp/x\ny", Deleted: true}, {Path: "/one"}, {Path: "/two"},
	}
	if got, err := r.Maps(7, 0); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v\nwant %+v", got, err, want)
	}
	if got := r.MappedFiles(7); !slices.Equal(got, []string{"/bin/a b", "/tmp/x\ny", "/one", "/two"}) {
		t.Errorf("the files are %q", got)
	}
}

// TestRegions checks that each part of a file is there, with its place.
func TestRegions(t *testing.T) {
	r := New(fakeProcs{files: map[string]string{"task/8/maps": strings.Join([]string{
		"7fff1000-7fff2000 r-xp 00000000 08:02 12                         /bin/a b",
		"7fff2000-7fff4000 rw-s 0001c000 08:02 12                         /bin/a b (deleted)",
		"7fff4000-7fff5000 rw-p 00000000 00:00 0                          [heap]",
	}, "\n")}})
	a, b := Map{Major: 8, Minor: 2, Inode: 12, Path: "/bin/a b"}, Map{Major: 8, Minor: 2, Inode: 12, Path: "/bin/a b", Deleted: true}
	want := []Region{
		{Map: a, Start: 0x7fff1000, End: 0x7fff2000, Mode: "r-xp"}, {Map: b, Start: 0x7fff2000, End: 0x7fff4000, Offset: 0x1c000, Mode: "rw-s"},
	}
	if got, err := r.Regions(7, 8); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v\nwant %+v", got, err, want)
	}
	if _, err := r.Regions(7, 0); err == nil {
		t.Error("a process without maps gave no error")
	}
}

// TestLines checks the lines of fdinfo with more than one word.
func TestLines(t *testing.T) {
	in, err := ParseInfo([]byte("flags:\t02\nlock:\t1: A\nlock:\t2: B c\nlocker: x\n"))
	if got := in.Lines("lock:"); err != nil || !slices.Equal(got, []string{"\t1: A", "\t2: B c"}) {
		t.Errorf("got %q, %v", got, err)
	}
}

// mapsOnly is a part Procs that gives the maps of files alone.
type mapsOnly struct{ fakeProcs }

func (mapsOnly) FileMaps(int) ([]byte, error) { return []byte("1-2 r-xp 0 00:00 0 /quick\n"), nil }

// TestFileMaps checks that Maps takes the faster way of a system.
func TestFileMaps(t *testing.T) {
	if got := New(mapsOnly{}).MappedFiles(7); !slices.Equal(got, []string{"/quick"}) {
		t.Errorf("the files are %q", got)
	}
}

// TestMounts checks the escapes and the fields of mountinfo.
func TestMounts(t *testing.T) {
	r := New(fakeProcs{files: map[string]string{
		"mountinfo": "36 35 98:0 /mnt1 /mnt\\040two rw,noatime master:1 - nfs4 host:/a\\134b rw\n37 35 0:5 / /p rw - proc proc rw\nshort line\n",
	}})
	want := []Mount{
		{ID: 36, Major: 98, Point: "/mnt two", Type: "nfs4", Source: `host:/a\b`}, {ID: 37, Minor: 5, Point: "/p", Type: "proc", Source: "proc"},
	}
	if got, err := r.Mounts(7); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v\nwant %+v", got, err, want)
	}
}

// TestSocketInode checks the target of the link of a socket.
func TestSocketInode(t *testing.T) {
	for target, want := range map[string]uint64{"socket:[12]": 12, "socket:[]": 0, "pipe:[12]": 0, "/socket:[1]": 0} {
		if got, ok := SocketInode(target); got != want || ok != (want != 0) {
			t.Errorf("%s gave %d, %v", target, got, ok)
		}
	}
}
