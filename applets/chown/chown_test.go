package chown

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of chown and compares the answers with GNU
// chown.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Chown)
}

// TestGoldenChgrp runs the cases of chgrp and compares the answers with GNU
// chgrp.
func TestGoldenChgrp(t *testing.T) {
	applettest.Golden(t, Chgrp)
}

// fakeUsers is a database of users for the tests.
type fakeUsers struct{}

// users and groups are the entries of fakeUsers.
var (
	users = []applet.User{
		{Name: "root", UID: 0, GID: 0},
		{Name: "ken", UID: 1000, GID: 1000},
		{Name: "bob", UID: 1001, GID: 1001},
		{Name: "a.b", UID: 1002, GID: 998},
	}
	groups = []applet.Group{
		{Name: "root", GID: 0},
		{Name: "wheel", GID: 998},
		{Name: "ken", GID: 1000},
		{Name: "bob", GID: 1001},
	}
)

// IDs returns the IDs of root.
func (fakeUsers) IDs() (applet.IDs, error) {
	return applet.IDs{}, nil
}

// LookupUser finds a user of users.
func (fakeUsers) LookupUser(name string, uid int, byID bool) (applet.User, error) {
	for _, u := range users {
		if byID && u.UID == uid || !byID && u.Name == name {
			return u, nil
		}
	}
	return applet.User{}, fmt.Errorf("user %q: %w", name, applet.ErrNotFound)
}

// LookupGroup finds a group of groups.
func (fakeUsers) LookupGroup(name string, gid int, byID bool) (applet.Group, error) {
	for _, g := range groups {
		if byID && g.GID == gid || !byID && g.Name == name {
			return g, nil
		}
	}
	return applet.Group{}, fmt.Errorf("group %q: %w", name, applet.ErrNotFound)
}

func TestParseOwner(t *testing.T) {
	// big is the largest ID. A system of 32 bits holds it in an int as -2,
	// which chown(2) reads as the same ID.
	big := uint64(1<<32 - 2)
	tests := []struct {
		spec string
		want Owner
		warn bool
		err  error
	}{
		{"", Owner{UID: -1, GID: -1}, false, nil},
		{":", Owner{UID: -1, GID: -1}, false, nil},
		{"ken", Owner{UID: 1000, GID: -1, User: "ken"}, false, nil},
		{"ken:", Owner{UID: 1000, GID: 1000, User: "ken", Group: "ken"}, false, nil},
		{"ken:wheel", Owner{UID: 1000, GID: 998, User: "ken", Group: "wheel"}, false, nil},
		{":wheel", Owner{UID: -1, GID: 998, Group: "wheel"}, false, nil},
		{"1001", Owner{UID: 1001, GID: -1, User: "1001"}, false, nil},
		{"+998", Owner{UID: 998, GID: -1, User: "998"}, false, nil},
		{"5000:+77", Owner{UID: 5000, GID: 77, User: "5000", Group: "77"}, false, nil},
		{"4294967294", Owner{UID: int(big), GID: -1, User: "4294967294"}, false, nil},
		{"ken.wheel", Owner{UID: 1000, GID: 998, User: "ken", Group: "wheel"}, true, nil},
		{"ken.", Owner{UID: 1000, GID: 1000, User: "ken", Group: "ken"}, true, nil},
		{".wheel", Owner{UID: -1, GID: 998, Group: "wheel"}, true, nil},
		{"a.b", Owner{UID: 1002, GID: -1, User: "a.b"}, false, nil},
		{"a.b:", Owner{UID: 1002, GID: 998, User: "a.b", Group: "wheel"}, false, nil},
		{"5000:", Owner{}, false, ErrInvalidSpec},
		{"nosuch", Owner{}, false, ErrInvalidUser},
		{"nosuch.x", Owner{}, false, ErrInvalidUser},
		{"+ken", Owner{}, false, ErrInvalidUser},
		{"4294967295", Owner{}, false, ErrInvalidUser},
		{"-1", Owner{}, false, ErrInvalidUser},
		{"0x10", Owner{}, false, ErrInvalidUser},
		{"ken:nosuch", Owner{}, false, ErrInvalidGroup},
		{"ken:ken:x", Owner{}, false, ErrInvalidGroup},
		{":+wheel", Owner{}, false, ErrInvalidGroup},
	}
	for _, test := range tests {
		got, warn, err := ParseOwner(fakeUsers{}, test.spec)
		if test.err != nil {
			if !errors.Is(err, test.err) {
				t.Errorf("ParseOwner(%q): got error %v, want %v", test.spec, err, test.err)
			}
			continue
		}
		if err != nil || got != test.want || warn != test.warn {
			t.Errorf("ParseOwner(%q) = %+v, %t, %v, want %+v, %t", test.spec, got, warn, err, test.want, test.warn)
		}
	}
}

// run runs cmd with args in a file system whose user is root, with the
// files files, and with the owner of each file set by owners, a map from a
// path to "UID:GID". It returns the standard output, the standard error,
// the status and the file system.
func run(t *testing.T, cmd *applet.Command, files []applettest.File, owners map[string][2]int, args ...string) (string, string, int, *vfs.Mem) {
	t.Helper()
	mem := vfs.NewMemAs(0, 0, nil)
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := applettest.MakeTree(mem, "w", files, 0o022); err != nil {
		t.Fatal(err)
	}
	for p, o := range owners {
		if err := mem.Lchown("w/"+p, o[0], o[1]); err != nil {
			t.Fatal(err)
		}
	}
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args:   args,
		Stdin:  strings.NewReader(""),
		Stdout: &stdout,
		Stderr: &stderr,
		FS:     mem,
		Dir:    "/w",
		Env:    applet.Environ(nil),
		Umask:  0o022,
		Host:   applet.Host{Users: fakeUsers{}},
		Applet: cmd.Name,
		Direct: true,
	}
	res := cmd.Run(context.Background(), inv)
	return stdout.String(), stderr.String(), res.Status, mem
}

// owner returns the owner and the group of the file p of mem, as "UID:GID".
func owner(t *testing.T, mem *vfs.Mem, p string) string {
	t.Helper()
	info, err := mem.Lstat("w/" + p)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := vfs.StatOf(info)
	if !ok {
		t.Fatalf("%s: no owner", p)
	}
	return fmt.Sprintf("%d:%d", st.UID, st.GID)
}

// tree is the tree of the tests of TestChange.
var tree = []applettest.File{
	{Path: "f", Data: "x"},
	{Path: "g", Data: "y"},
	{Path: "d", Dir: true},
	{Path: "d/a", Data: "z"},
	{Path: "d/e", Dir: true},
	{Path: "d/e/b", Data: "w"},
	{Path: "d/l", Link: "../g"},
	{Path: "l", Link: "f"},
	{Path: "ld", Link: "d"},
}

func TestChange(t *testing.T) {
	tests := []struct {
		name   string
		cmd    *applet.Command
		args   []string
		owners map[string][2]int
		stdout string
		stderr string
		status int
		// want maps a path to its owner after the run, as "UID:GID".
		want map[string]string
	}{
		{
			name:   "owner and group",
			cmd:    Chown,
			args:   []string{"chown", "-v", "ken:wheel", "f"},
			stdout: "changed ownership of 'f' from root:root to ken:wheel\n",
			want:   map[string]string{"f": "1000:998", "g": "0:0"},
		},
		{
			name:   "owner alone",
			cmd:    Chown,
			args:   []string{"chown", "-v", "ken", "f", "g"},
			owners: map[string][2]int{"g": {1000, 0}},
			stdout: "changed ownership of 'f' from root to ken\nownership of 'g' retained as ken\n",
			want:   map[string]string{"f": "1000:0", "g": "1000:0"},
		},
		{
			name:   "group alone",
			cmd:    Chown,
			args:   []string{"chown", "-v", ":wheel", "f"},
			stdout: "changed ownership of 'f' from root:root to :wheel\n",
			want:   map[string]string{"f": "0:998"},
		},
		{
			name:   "the login group",
			cmd:    Chown,
			args:   []string{"chown", "-c", "bob:", "f", "g"},
			owners: map[string][2]int{"g": {1001, 1001}},
			stdout: "changed ownership of 'f' from root:root to bob:bob\n",
			want:   map[string]string{"f": "1001:1001", "g": "1001:1001"},
		},
		{
			name:   "numbers",
			cmd:    Chown,
			args:   []string{"chown", "-v", "5000:+998", "f"},
			stdout: "changed ownership of 'f' from root:root to 5000:998\n",
			want:   map[string]string{"f": "5000:998"},
		},
		{
			name:   "a dot",
			cmd:    Chown,
			args:   []string{"chown", "ken.wheel", "f"},
			stderr: "chown: warning: '.' should be ':': 'ken.wheel'\n",
			want:   map[string]string{"f": "1000:998"},
		},
		{
			name: "a link is followed",
			cmd:  Chown,
			args: []string{"chown", "ken", "l"},
			want: map[string]string{"f": "1000:0", "l": "0:0"},
		},
		{
			name: "a link itself",
			cmd:  Chown,
			args: []string{"chown", "-h", "ken", "l"},
			want: map[string]string{"f": "0:0", "l": "1000:0"},
		},
		{
			name:   "from that matches",
			cmd:    Chown,
			args:   []string{"chown", "-v", "--from=bob", "ken", "f", "g"},
			owners: map[string][2]int{"g": {1001, 0}},
			stdout: "ownership of 'f' retained as root\nchanged ownership of 'g' from bob to ken\n",
			want:   map[string]string{"f": "0:0", "g": "1000:0"},
		},
		{
			name:   "from with a group",
			cmd:    Chown,
			args:   []string{"chown", "-v", "--from=:wheel", "ken:ken", "f", "g"},
			owners: map[string][2]int{"g": {0, 998}},
			stdout: "ownership of 'f' retained as root:root\nchanged ownership of 'g' from root:wheel to ken:ken\n",
			want:   map[string]string{"f": "0:0", "g": "1000:1000"},
		},
		{
			name:   "a reference file",
			cmd:    Chown,
			args:   []string{"chown", "-v", "--reference=g", "f"},
			owners: map[string][2]int{"g": {1001, 998}},
			stdout: "changed ownership of 'f' from root:root to bob:wheel\n",
			want:   map[string]string{"f": "1001:998"},
		},
		{
			name: "a recursive walk changes links themselves",
			cmd:  Chown,
			args: []string{"chown", "-R", "ken", "d", "ld"},
			want: map[string]string{"d": "1000:0", "d/a": "1000:0", "d/e/b": "1000:0", "d/l": "1000:0", "g": "0:0", "ld": "1000:0"},
		},
		{
			name: "a recursive walk with L",
			cmd:  Chown,
			args: []string{"chown", "-RL", "ken", "ld"},
			want: map[string]string{"d": "1000:0", "d/a": "1000:0", "d/l": "0:0", "g": "1000:0", "ld": "0:0"},
		},
		{
			name: "a recursive walk with H",
			cmd:  Chown,
			args: []string{"chown", "-RH", "ken", "ld"},
			want: map[string]string{"d": "1000:0", "d/a": "1000:0", "d/l": "0:0", "g": "1000:0", "ld": "0:0"},
		},
		{
			name:   "a recursive walk goes after the entries",
			cmd:    Chown,
			args:   []string{"chown", "-Rc", "bob", "d"},
			stdout: "changed ownership of 'd/l' from root to bob\nchanged ownership of 'd/e/b' from root to bob\nchanged ownership of 'd/e' from root to bob\nchanged ownership of 'd/a' from root to bob\nchanged ownership of 'd' from root to bob\n",
		},
		{
			name:   "chgrp",
			cmd:    Chgrp,
			args:   []string{"chgrp", "-v", "wheel", "f", "g"},
			owners: map[string][2]int{"g": {1000, 998}},
			stdout: "changed group of 'f' from root to wheel\ngroup of 'g' retained as wheel\n",
			want:   map[string]string{"f": "0:998", "g": "1000:998"},
		},
		{
			name:   "chgrp by number",
			cmd:    Chgrp,
			args:   []string{"chgrp", "-c", "+1000", "f"},
			stdout: "changed group of 'f' from root to 1000\n",
			want:   map[string]string{"f": "0:1000"},
		},
		{
			name:   "chgrp with a reference file",
			cmd:    Chgrp,
			args:   []string{"chgrp", "-v", "--reference=g", "f"},
			owners: map[string][2]int{"g": {1001, 1001}},
			stdout: "changed group of 'f' from root to bob\n",
			want:   map[string]string{"f": "0:1001"},
		},
		{
			name:   "chgrp from",
			cmd:    Chgrp,
			args:   []string{"chgrp", "-v", "--from=ken", "wheel", "f"},
			stdout: "ownership of 'f' retained as root\n",
			want:   map[string]string{"f": "0:0"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			stdout, stderr, status, mem := run(t, test.cmd, tree, test.owners, test.args...)
			if stdout != test.stdout || stderr != test.stderr || status != test.status {
				t.Errorf("got %q, %q, %d, want %q, %q, %d", stdout, stderr, status, test.stdout, test.stderr, test.status)
			}
			for p, want := range test.want {
				if got := owner(t, mem, p); got != want {
					t.Errorf("%s: owner %s, want %s", p, got, want)
				}
			}
		})
	}
}

// TestChangeDenied runs chown as a user other than root, which cannot give
// a file away.
func TestChangeDenied(t *testing.T) {
	mem := vfs.NewMemAs(1000, 1000, []int{998})
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := applettest.MakeTree(mem, "w", []applettest.File{{Path: "f", Data: "x"}}, 0o022); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args:   []string{"chown", "-v", "root", "f"},
		Stdout: &stdout,
		Stderr: &stderr,
		FS:     mem,
		Dir:    "/w",
		Env:    applet.Environ(nil),
		Host:   applet.Host{Users: fakeUsers{}},
		Applet: "chown",
	}
	res := Chown.Run(context.Background(), inv)
	if res.Status != 1 {
		t.Errorf("status %d, want 1", res.Status)
	}
	if want := "chown: changing ownership of 'f': Operation not permitted\n"; stderr.String() != want {
		t.Errorf("stderr %q, want %q", stderr.String(), want)
	}
	if want := "failed to change ownership of 'f' from ken to root\n"; stdout.String() != want {
		t.Errorf("stdout %q, want %q", stdout.String(), want)
	}
	// A group of the user is allowed.
	inv.Args = []string{"chgrp", "wheel", "f"}
	stdout.Reset()
	stderr.Reset()
	if res := Chgrp.Run(context.Background(), inv); res.Status != 0 || stderr.Len() != 0 {
		t.Errorf("chgrp wheel: status %d, %q", res.Status, stderr.String())
	}
	info, err := mem.Stat("w/f")
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := vfs.StatOf(info); st.GID != 998 || info.Mode()&fs.ModePerm != 0o644 {
		t.Errorf("after chgrp: gid %d, mode %v", st.GID, info.Mode())
	}
}

// TestRootLink runs chown -R --preserve-root on symbolic links that lead to
// the root directory. GNU chown refuses to go into the root through a link
// that -H or -L follows, and hail does the same.
func TestRootLink(t *testing.T) {
	const refused = "chown: it is dangerous to operate recursively on '%s' (same as '/')\n" +
		"chown: use --no-preserve-root to override this failsafe\n"
	for _, test := range []struct {
		name, want string
		args       []string
	}{
		{"the operand with -H", fmt.Sprintf(refused, "l"), []string{"-R", "-H", "--preserve-root", "@", "l"}},
		{"the operand with -L", fmt.Sprintf(refused, "l"), []string{"-R", "-L", "--preserve-root", "@", "l"}},
		{"a link in a folder with -L", fmt.Sprintf(refused, "d/r"), []string{"-R", "-L", "--preserve-root", "@", "d"}},
		{"a link in a folder with -H", "", []string{"-R", "-H", "--preserve-root", "@", "d"}},
		{"a loop with -L", "", []string{"-R", "-L", "--preserve-root", "@", "loop"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			mem := vfs.NewMem()
			tree := []applettest.File{
				{Path: "w", Dir: true},
				{Path: "w/l", Link: "/"},
				{Path: "w/d", Dir: true},
				{Path: "w/d/r", Link: "/"},
				{Path: "w/loop", Dir: true},
				{Path: "w/loop/up", Link: "."},
			}
			if err := applettest.MakeTree(mem, ".", tree, 0o022); err != nil {
				t.Fatal(err)
			}
			args := []string{"chown"}
			for _, a := range test.args {
				if a == "@" {
					a = ":"
				}
				args = append(args, a)
			}
			var out bytes.Buffer
			inv := &applet.Invocation{
				Args: args, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
				FS: mem, Dir: "/w", Env: applet.Environ(nil), Umask: 0o022, Applet: "chown",
			}
			res := Chown.Run(context.Background(), inv)
			if want := min(len(test.want), 1); res.Status != want || out.String() != test.want {
				t.Errorf("status %d, output %q, want %d and %q", res.Status, out.String(), want, test.want)
			}
		})
	}
}
