package pmap

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of pmap and compares the answers with pmap of
// procps-ng.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Pmap)
}

// The files of the process 123 in memory. The field 28 of stat, the start
// of the stack, falls in the map that maps names [stack].
const (
	stat = "123 (cat) S 1 123 123 0 -1 4194304 1 0 0 0 0 0 0 0 20 0 1 0 1 1 1 1 1 1 140737488347000 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0\n"
	maps = "555555554000-555555556000 r--p 00000000 00:1b 100                        /usr/bin/cat\n" +
		"555555556000-55555555a000 r-xp 00002000 00:1b 100                        /usr/bin/cat\n" +
		"555555560000-555555581000 rw-p 00000000 00:00 0                          [heap]\n" +
		"7ffff7fc0000-7ffff7fc4000 r--s 00000000 00:05 7                          /dev/shm/a b\n" +
		"7ffffffde000-7ffffffff000 rw-p 00000000 00:00 0                          [stack]\n"
	smaps = "555555554000-555555556000 r--p 00000000 00:1b 100                        /usr/bin/cat\n" +
		"Size:                  8 kB\nRss:                   8 kB\nShared_Dirty:          0 kB\nPrivate_Dirty:         0 kB\n" +
		"555555556000-55555555a000 r-xp 00002000 00:1b 100                        /usr/bin/cat\n" +
		"Size:                 16 kB\nRss:                  12 kB\nShared_Dirty:          0 kB\nPrivate_Dirty:         0 kB\n" +
		"555555560000-555555581000 rw-p 00000000 00:00 0                          [heap]\n" +
		"Size:                132 kB\nRss:                   4 kB\nShared_Dirty:          0 kB\nPrivate_Dirty:         4 kB\n" +
		"7ffff7fc0000-7ffff7fc4000 r--s 00000000 00:05 7                          /dev/shm/a b\n" +
		"Size:                 16 kB\nRss:                  16 kB\nShared_Dirty:          8 kB\nPrivate_Dirty:         0 kB\n" +
		"7ffffffde000-7ffffffff000 rw-p 00000000 00:00 0                          [stack]\n" +
		"Size:                132 kB\nRss:                  12 kB\nShared_Dirty:          0 kB\nPrivate_Dirty:        12 kB\n"
)

// TestMaps writes the maps of the process 123 in the formats of pmap.
func TestMaps(t *testing.T) {
	mem := vfs.NewMem()
	if err := mem.Mkdir("proc", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := mem.Mkdir("proc/123", 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"stat": stat, "maps": maps, "smaps": smaps, "cmdline": "cat\x00-\x00"} {
		f, err := vfs.OpenFile(mem, "proc/123/"+name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(data))
		f.Close()
	}
	tests := []struct {
		args   []string
		want   string
		status int
	}{
		{nil, "123:   cat -\n" +
			"0000555555554000      8K r---- cat\n" +
			"0000555555556000     16K r-x-- cat\n" +
			"0000555555560000    132K rw---   [ anon ]\n" +
			"00007ffff7fc0000     16K r--s- a b\n" +
			"00007ffffffde000    132K rw---   [ stack ]\n" +
			" total              304K\n", 0},
		{[]string{"-x"}, "123:   cat -\n" +
			"Address           Kbytes     RSS   Dirty Mode  Mapping\n" +
			"0000555555554000       8       8       0 r---- cat\n" +
			"0000555555556000      16      12       0 r-x-- cat\n" +
			"0000555555560000     132       4       4 rw---   [ anon ]\n" +
			"00007ffff7fc0000      16      16       8 r--s- a b\n" +
			"00007ffffffde000     132      12      12 rw---   [ stack ]\n" +
			"---------------- ------- ------- ------- \n" +
			"total kB             304      52      24\n", 0},
		{[]string{"-d"}, "123:   cat -\n" +
			"Address           Kbytes Mode  Offset           Device    Mapping\n" +
			"0000555555554000       8 r---- 0000000000000000 000:0001b cat\n" +
			"0000555555556000      16 r-x-- 0000000000002000 000:0001b cat\n" +
			"0000555555560000     132 rw--- 0000000000000000 000:00000   [ anon ]\n" +
			"00007ffff7fc0000      16 r--s- 0000000000000000 000:00005 a b\n" +
			"00007ffffffde000     132 rw--- 0000000000000000 000:00000   [ stack ]\n" +
			"mapped: 304K    writeable/private: 264K    shared: 16K\n", 0},
		{[]string{"-q", "-p", "123", "99999999"}, "123:   cat -\n" +
			"0000555555554000      8K r---- /usr/bin/cat\n" +
			"0000555555556000     16K r-x-- /usr/bin/cat\n" +
			"0000555555560000    132K rw---   [ anon ]\n" +
			"00007ffff7fc0000     16K r--s- /dev/shm/a b\n" +
			"00007ffffffde000    132K rw---   [ stack ]\n", 42},
		{[]string{"-k", "-q"}, "123:   cat -\n" +
			"0000555555554000      8K r---- cat\n" +
			"0000555555556000     16K r-x-- cat\n" +
			"0000555555560000    132K rw--- [heap]\n" +
			"00007ffff7fc0000     16K r--s- a b\n" +
			"00007ffffffde000    132K rw--- [stack]\n", 0},
	}
	for _, test := range tests {
		args := test.args
		if len(args) == 0 || args[len(args)-1][0] == '-' {
			args = append(args, "123")
		}
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"pmap"}, args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
			Host: applet.Host{Procs: &applet.FileProcs{FS: mem}},
		}
		st := Pmap.Run(context.Background(), inv).Status
		if out.String() != test.want || st != test.status {
			t.Errorf("%v: got\n%s, %d; want\n%s, %d", args, out.String(), st, test.want, test.status)
		}
	}
}
