package chroot

import (
	"bytes"
	"context"
	"reflect"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"

	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/wrap/wraptest"
	"github.com/xo/hail/applets/truefalse"
)

// runner runs the programs of the cases as a user that is not root.
var runner = wraptest.User{Programs: applettest.Programs{"true": truefalse.True}}

// TestGolden runs the cases of chroot and compares the answers with GNU
// chroot.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Chroot, "chroot", runner)
}

// recorder is a runner that takes every setting, as root does, and keeps
// the program and the attributes.
type recorder struct {
	argv []string
	attr applet.ProcAttr
}

func (r *recorder) Run(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	return r.RunAttr(ctx, inv, argv, applet.ProcAttr{})
}

func (r *recorder) RunAttr(_ context.Context, _ *applet.Invocation, argv []string, attr applet.ProcAttr) (applet.Result, error) {
	r.argv, r.attr = argv, attr
	return applet.Exit(0), nil
}

// TestRoot gives the settings that root would get, from a database of
// users in memory.
func TestRoot(t *testing.T) {
	mem := vfs.NewMem()
	if err := mem.Mkdir("etc", 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"etc/passwd": "root:x:0:0::/root:/bin/sh\nann:x:1000:100::/home/ann:/bin/sh\n",
		"etc/group":  "root:x:0:\nusers:x:100:\nwheel:x:10:ann\naudio:x:20:bob,ann\n",
	} {
		f, err := mem.OpenFile(name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(data))
		_ = f.Close()
	}
	tests := []struct {
		args []string
		env  []string
		argv []string
		want proc.Settings
		err  string
	}{
		{[]string{"/r"}, nil, []string{"/bin/sh", "-i"}, proc.Settings{Root: "/r"}, ""},
		{[]string{"/r"}, []string{"SHELL=/bin/zsh"}, []string{"/bin/zsh", "-i"}, proc.Settings{Root: "/r"}, ""},
		{[]string{"--skip-chdir", "/", "x"}, nil, []string{"x"}, proc.Settings{Root: "/", KeepDir: true}, ""},
		{[]string{"--userspec=ann", "/r", "x"}, nil, []string{"x"}, proc.Settings{
			Root: "/r", SetUID: true, UID: 1000, SetGID: true, GID: 100, SetGroups: true, Groups: []int{100, 10, 20},
		}, ""},
		{[]string{"--userspec=ann:wheel", "--groups=audio,5", "/r", "x"}, nil, []string{"x"}, proc.Settings{
			Root: "/r", SetUID: true, UID: 1000, SetGID: true, GID: 10, SetGroups: true, Groups: []int{20, 5},
		}, ""},
		{[]string{"--userspec=:users", "/r", "x"}, nil, []string{"x"}, proc.Settings{Root: "/r", SetGID: true, GID: 100}, ""},
		{[]string{"--userspec=nobody", "/r", "x"}, nil, nil, proc.Settings{}, "chroot: invalid user: 'nobody'\n"},
		{[]string{"--groups=nogroup", "/r", "x"}, nil, nil, proc.Settings{}, "chroot: invalid group 'nogroup'\n"},
		{[]string{"--userspec=5000", "/r", "x"}, nil, nil, proc.Settings{}, "chroot: no group specified for unknown uid: 5000\n"},
	}
	for _, test := range tests {
		var out bytes.Buffer
		rec := &recorder{}
		inv := &applet.Invocation{
			Args: append([]string{"chroot"}, test.args...), Stdout: &out, Stderr: &out,
			Env: append(applet.Environ{"LC_ALL=C"}, test.env...), FS: mem, Dir: "/",
			Host: applet.Host{Users: &applet.FileUsers{FS: mem}}, Runner: rec,
		}
		res := Chroot.Run(context.Background(), inv)
		if test.err != "" {
			if res.Status != 125 || out.String() != test.err {
				t.Errorf("%q: got %d, %q; want %q", test.args, res.Status, out.String(), test.err)
			}
			continue
		}
		if res.Status != 0 || !reflect.DeepEqual(rec.argv, test.argv) || !reflect.DeepEqual(rec.attr.Settings, test.want) || !rec.attr.Replace {
			t.Errorf("%q: got %d, %q, %q, %+v; want %q, %+v", test.args, res.Status, out.String(), rec.argv, rec.attr.Settings, test.argv, test.want)
		}
	}
}
