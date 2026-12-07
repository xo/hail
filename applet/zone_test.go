package applet

import (
	"io"
	"testing"
	"time"

	"github.com/xo/hail/vfs"
)

// TestZone reads the time zone of TZ through the file system.
func TestZone(t *testing.T) {
	mem := vfs.NewMem()
	write := func(name string, data []byte) {
		t.Helper()
		for _, dir := range []string{"etc", "z"} {
			_ = mem.Mkdir(dir, 0o755)
		}
		f, err := mem.OpenFile(name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(f, string(data)); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	summer := time.Date(2020, 7, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		env  Environ
		want string
	}{
		{nil, "UTC +0000"},
		{Environ{"TZ="}, "UTC +0000"},
		{Environ{"TZ=EST5EDT"}, "EDT -0400"},
		{Environ{"TZ=<+03>-3"}, "+03 +0300"},
		{Environ{"TZ=Foo/Bar"}, "Foo +0000"},
		{Environ{"TZ=Asia/Tokyo"}, "JST +0900"},
		{Environ{"TZ=Asia/Tokyo", "TZDIR=/z"}, "JST +0900"},
		{Environ{"TZ=Local"}, "Local +0000"},
		{Environ{"TZ=:Here", "TZDIR=/z"}, "HRE +0200"},
		{Environ{"TZ=/z/Here"}, "HRE +0200"},
	}
	for i, test := range tests {
		if i == len(tests)-2 {
			write("z/Here", tzif("HRE", 7200, "HRE-2"))
		}
		inv := &Invocation{FS: mem, Dir: "/", Env: test.env}
		if got := summer.In(inv.Zone()).Format("MST -0700"); got != test.want {
			t.Errorf("%q: %s, want %s", test.env, got, test.want)
		}
	}
	write("etc/localtime", tzif("LOC", 3600, "LOC-1"))
	inv := &Invocation{FS: mem, Dir: "/"}
	if got := summer.In(inv.Zone()).Format("MST -0700"); got != "LOC +0100" {
		t.Errorf("/etc/localtime: %s", got)
	}
}
