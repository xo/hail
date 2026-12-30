package vfs

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io/fs"
	"runtime"
	"slices"
	"syscall"
	"testing"
)

// testACL is an ACL with an entry of each tag.
var testACL = ACL{
	{ACLUserObj, 6, 0}, {ACLUser, 7, 44001}, {ACLUser, 4, 44002}, {ACLGroupObj, 5, 0},
	{ACLGroup, 1, 44003}, {ACLMask, 5, 0}, {ACLOther, 0, 0},
}

// testXattr is testACL as an attribute of Linux.
var testXattr = []byte{
	2, 0, 0, 0,
	1, 0, 6, 0, 0xff, 0xff, 0xff, 0xff,
	2, 0, 7, 0, 0xe1, 0xab, 0, 0,
	2, 0, 4, 0, 0xe2, 0xab, 0, 0,
	4, 0, 5, 0, 0xff, 0xff, 0xff, 0xff,
	8, 0, 1, 0, 0xe3, 0xab, 0, 0,
	16, 0, 5, 0, 0xff, 0xff, 0xff, 0xff,
	32, 0, 0, 0, 0xff, 0xff, 0xff, 0xff,
}

func TestACLXattr(t *testing.T) {
	if b := testACL.marshalXattr(); !bytes.Equal(b, testXattr) {
		t.Errorf("marshalXattr = %x, want %x", b, testXattr)
	}
	if a, err := unmarshalXattr(testXattr); err != nil || !slices.Equal(a, testACL) {
		t.Errorf("unmarshalXattr = %v, %v", a, err)
	}
	change := func(at int, v byte) []byte {
		b := bytes.Clone(testXattr)
		b[at] = v
		return b
	}
	for _, test := range []struct {
		name string
		b    []byte
		want error
	}{
		{"nothing", nil, syscall.EINVAL},
		{"a short header", testXattr[:3], syscall.EINVAL},
		{"half an entry", testXattr[:len(testXattr)-1], syscall.EINVAL},
		{"another version", change(0, 3), syscall.ENOTSUP},
		{"an unknown tag", change(4, 64), syscall.EINVAL},
		{"too many rights", change(6, 8), syscall.EINVAL},
		{"no other", testXattr[:len(testXattr)-8], syscall.EINVAL},
		{"no owner", append(bytes.Clone(testXattr[:4]), testXattr[12:]...), syscall.EINVAL},
	} {
		if a, err := unmarshalXattr(test.b); err != test.want {
			t.Errorf("%s: %v, %v, want %v", test.name, a, err, test.want)
		}
	}
	if a, err := unmarshalXattr(testXattr[:4]); err != nil || len(a) != 0 {
		t.Errorf("no entries: %v, %v", a, err)
	}
}

func TestACLStruct(t *testing.T) {
	for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		b, err := testACL.marshalStruct(order)
		if err != nil || len(b) != aclSize {
			t.Fatalf("%v: %d bytes, %v", order, len(b), err)
		}
		// The second entry is at 24 + 16.
		want := make([]byte, 16)
		order.PutUint32(want, 2)
		order.PutUint32(want[4:], 44001)
		order.PutUint32(want[8:], 7)
		if got := b[40:56]; !bytes.Equal(got, want) {
			t.Errorf("%v: entry 1 = %x, want %x", order, got, want)
		}
		if order.Uint32(b) != 254 || order.Uint32(b[4:]) != 7 {
			t.Errorf("%v: header = %x", order, b[:8])
		}
		if a, err := unmarshalStruct(b, order); err != nil || !slices.Equal(a, testACL) {
			t.Errorf("%v: unmarshalStruct = %v, %v", order, a, err)
		}
		bad := bytes.Clone(b)
		order.PutUint32(bad[4:], 1<<31)
		if _, err := unmarshalStruct(bad, order); err != syscall.EINVAL {
			t.Errorf("%v: a count that is too large: %v", order, err)
		}
		if _, err := unmarshalStruct(b[:100], order); err != syscall.EINVAL {
			t.Errorf("%v: a short structure: %v", order, err)
		}
		if _, err := unmarshalStruct(b[:10], order); err != syscall.EINVAL {
			t.Errorf("%v: a short header: %v", order, err)
		}
		order.PutUint32(b[24:], 1<<16|1)
		if _, err := unmarshalStruct(b, order); err != syscall.EINVAL {
			t.Errorf("%v: a tag that is too large: %v", order, err)
		}
	}
	if _, err := make(ACL, 255).marshalStruct(binary.LittleEndian); err != syscall.ENOSPC {
		t.Errorf("255 entries: %v", err)
	}
}

func FuzzACL(f *testing.F) {
	f.Add(testXattr)
	if b, err := testACL.marshalStruct(binary.BigEndian); err == nil {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		if a, err := unmarshalXattr(b); err == nil {
			if again, err := unmarshalXattr(a.marshalXattr()); err != nil || !slices.Equal(a, again) {
				t.Errorf("%v came back as %v, %v", a, again, err)
			}
		}
		for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
			a, err := unmarshalStruct(b, order)
			if err != nil {
				continue
			}
			c, err := a.marshalStruct(order)
			if err != nil {
				t.Fatal(err)
			}
			if again, err := unmarshalStruct(c, order); err != nil || !slices.Equal(a, again) {
				t.Errorf("%v came back as %v, %v", a, again, err)
			}
		}
	})
}

func TestACLCheck(t *testing.T) {
	min := ModeACL(0o640)
	if min.Check() != -1 || !min.Minimal() || min.Mode() != 0o640 {
		t.Errorf("ModeACL(0640) = %v", min)
	}
	if testACL.Check() != -1 || testACL.Minimal() || testACL.Mode() != 0o650 {
		t.Errorf("testACL: %d, %v", testACL.Check(), testACL.Mode())
	}
	for _, test := range []struct {
		acl  ACL
		want int
	}{
		{nil, 0},
		{min[1:], 0},
		{min[:2], 2},
		{testACL[:5], 5},
		{append(slices.Clone(testACL[:5]), testACL[6]), 5},
		{append(slices.Clone(min), min[2]), 3},
		{ACL{min[0], min[0], min[1], min[2]}, 1},
		{ACL{min[0], testACL[2], testACL[1], testACL[3], testACL[5], testACL[6]}, 2},
	} {
		if got := test.acl.Check(); got != test.want {
			t.Errorf("Check of %v = %d, want %d", test.acl, got, test.want)
		}
	}
}

// needACLs returns the ACLs of the backend e. It skips the test where the
// backend, or the file system of the temporary folder, has none of POSIX. A
// backend of Linux, FreeBSD or NetBSD must give them.
func needACLs(t *testing.T, e env) ACLs {
	t.Helper()
	a, ok := ACLsOf(e.fsys)
	if !ok {
		switch runtime.GOOS {
		case "linux", "freebsd", "netbsd":
			t.Error("the backend has no ACLs")
		}
		t.Skip("hail reads no ACLs of this system")
	}
	writeFile(t, e.fsys, e.name("probe"), "", O_CREATE)
	switch _, err := a.GetACL(e.name("probe"), AccessACL, true); {
	case errors.Is(err, syscall.ENOTSUP), errors.Is(err, ErrOtherACL):
		t.Skipf("the file system of the temporary folder has no ACLs of POSIX: %v", err)
	case err != nil:
		t.Fatal(err)
	}
	return a
}

func TestACLs(t *testing.T) {
	forEach(t, func(t *testing.T, e env) {
		acls := needACLs(t, e)
		if err := Mkdir(e.fsys, e.name("d"), 0o755); err != nil {
			t.Fatal(err)
		}
		f := e.name("d", "f")
		writeFile(t, e.fsys, f, "x", O_CREATE)
		if err := Chmod(e.fsys, f, 0o640); err != nil {
			t.Fatal(err)
		}
		mode := func(name string) fs.FileMode {
			t.Helper()
			fi, err := fs.Stat(e.fsys, name)
			if err != nil {
				t.Fatal(err)
			}
			return fi.Mode().Perm()
		}
		// A file without an ACL gives none, or that of its mode.
		if a, err := acls.GetACL(f, AccessACL, true); err != nil || len(a) != 0 && !slices.Equal(a, ModeACL(0o640)) {
			t.Fatalf("the ACL of a new file = %v, %v", a, err)
		}
		if err := acls.SetACL(f, AccessACL, testACL, true); err != nil {
			t.Fatal(err)
		}
		if a, err := acls.GetACL(f, AccessACL, true); err != nil || !slices.Equal(a, testACL) || mode(f) != 0o650 {
			t.Fatalf("the ACL = %v, %v, mode %v", a, err, mode(f))
		}
		// chmod sets the mask.
		if err := Chmod(e.fsys, f, 0o721); err != nil {
			t.Fatal(err)
		}
		want := slices.Clone(testACL)
		want[0].Perm, want[5].Perm, want[6].Perm = 7, 2, 1
		if a, err := acls.GetACL(f, AccessACL, true); err != nil || !slices.Equal(a, want) {
			t.Errorf("the ACL after chmod = %v, %v", a, err)
		}
		if err := acls.SetACL(f, AccessACL, ModeACL(0o604), true); err != nil || mode(f) != 0o604 {
			t.Errorf("a minimal ACL: %v, mode %v", err, mode(f))
		}
		if a, err := acls.GetACL(f, AccessACL, true); err != nil || len(a) > 3 {
			t.Errorf("the ACL after a minimal one = %v, %v", a, err)
		}
		if err := acls.SetACL(f, AccessACL, testACL[:3], true); !errors.Is(err, syscall.EINVAL) {
			t.Errorf("an ACL that is wrong: %v", err)
		}
		if err := acls.SetACL(f, DefaultACL, testACL, true); err == nil {
			t.Error("a file took a default ACL")
		}
		if a, err := acls.GetACL(e.name("no"), AccessACL, true); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("a file that is not there: %v, %v", a, err)
		}

		// The entries of an open directory, and the directory itself.
		dir, err := OpenDir(e.fsys, e.name("d"))
		if err != nil {
			t.Fatal(err)
		}
		defer dir.Close()
		in, ok := ACLsOf(dir)
		if !ok {
			t.Fatal("an open directory has no ACLs")
		}
		if err := in.SetACL("f", AccessACL, testACL, false); err != nil {
			t.Fatal(err)
		}
		if a, err := in.GetACL("f", AccessACL, false); err != nil || !slices.Equal(a, testACL) {
			t.Errorf("the ACL of an entry = %v, %v", a, err)
		}
		if err := in.SetACL(".", DefaultACL, testACL, false); err != nil {
			t.Fatal(err)
		}
		if a, err := in.GetACL(".", DefaultACL, false); err != nil || !slices.Equal(a, testACL) {
			t.Errorf("the default ACL = %v, %v", a, err)
		}

		// A new file takes the default ACL, less the rights that its mode
		// does not have, and a new directory keeps it.
		g, s := e.name("d", "g"), e.name("d", "s")
		writeFile(t, e.fsys, g, "", O_CREATE)
		if err := Mkdir(e.fsys, s, 0o700); err != nil {
			t.Fatal(err)
		}
		want = slices.Clone(testACL)
		want[5].Perm = 0
		if a, err := acls.GetACL(g, AccessACL, true); err != nil || !slices.Equal(a, want) || mode(g) != 0o600 {
			t.Errorf("the ACL of a file in the directory = %v, %v, mode %v", a, err, mode(g))
		}
		if a, err := acls.GetACL(s, DefaultACL, true); err != nil || !slices.Equal(a, testACL) {
			t.Errorf("the default ACL of a directory in the directory = %v, %v", a, err)
		}
		if err := acls.SetACL(e.name("d"), DefaultACL, nil, true); err != nil {
			t.Error(err)
		}
		if a, err := acls.GetACL(e.name("d"), DefaultACL, true); err != nil || len(a) != 0 {
			t.Errorf("the default ACL after its removal = %v, %v", a, err)
		}
	})
}

// TestACLsLink checks that no operation reaches the file that a link names,
// unless follow is true.
func TestACLsLink(t *testing.T) {
	forEach(t, func(t *testing.T, e env) {
		acls := needACLs(t, e)
		needSymlink(t, e)
		writeFile(t, e.fsys, e.name("f"), "x", O_CREATE)
		if err := Symlink(e.fsys, "f", e.name("l")); err != nil {
			t.Fatal(err)
		}
		dir, err := OpenDir(e.fsys, e.name())
		if err != nil {
			t.Fatal(err)
		}
		defer dir.Close()
		in, ok := ACLsOf(dir)
		if !ok {
			t.Fatal("an open directory has no ACLs")
		}
		for _, test := range []struct {
			acls ACLs
			name string
		}{{acls, e.name("l")}, {in, "l"}} {
			if err := test.acls.SetACL(test.name, AccessACL, testACL, false); err == nil {
				t.Error("a link took an ACL")
			}
			if a, err := acls.GetACL(e.name("f"), AccessACL, true); err != nil || len(a) > 3 {
				t.Fatalf("the file behind the link has the ACL %v, %v", a, err)
			}
			if err := test.acls.SetACL(test.name, AccessACL, testACL, true); err != nil {
				t.Error(err)
			}
			if a, err := test.acls.GetACL(test.name, AccessACL, true); err != nil || !slices.Equal(a, testACL) {
				t.Errorf("the ACL through the link = %v, %v", a, err)
			}
			if err := acls.SetACL(e.name("f"), AccessACL, ModeACL(0o644), true); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// TestMemACLs checks who can use a file of a Mem by its ACL.
func TestMemACLs(t *testing.T) {
	m := NewMemAs(1000, 1000, nil)
	writeFile(t, m, "f", "x", O_CREATE)
	if err := m.SetACL("f", AccessACL, ACL{
		{ACLUserObj, 6, 0}, {ACLUser, 7, 2000}, {ACLUser, 0, 2001}, {ACLGroupObj, 0, 0},
		{ACLGroup, 4, 3000}, {ACLGroup, 2, 3001}, {ACLMask, 6, 0}, {ACLOther, 4, 0},
	}, true); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name        string
		uid         int
		groups      []int
		read, write bool
	}{
		{"the owner", 1000, nil, true, true},
		{"a named user", 2000, nil, true, true},
		{"a named user without rights", 2001, []int{3000}, false, false},
		{"the group", 2002, []int{1000}, false, false},
		{"a group", 2002, []int{3000}, true, false},
		{"two groups", 2002, []int{3000, 3001}, true, true},
		{"another user", 2002, nil, true, false},
		{"root", 0, nil, true, true},
	} {
		as := m.As(test.uid, 9, test.groups)
		for _, use := range []struct {
			flag int
			want bool
		}{{O_RDONLY, test.read}, {O_WRONLY, test.write}} {
			f, err := OpenFile(as, "f", use.flag, 0)
			if err == nil {
				f.Close()
			}
			if (err == nil) != use.want {
				t.Errorf("%s, flag %d: %v", test.name, use.flag, err)
			}
		}
	}
	if err := m.As(2000, 9, nil).SetACL("f", AccessACL, testACL, true); !errors.Is(err, syscall.EPERM) {
		t.Errorf("another user sets the ACL: %v", err)
	}
	b, err := m.Getxattr("f", "system.posix_acl_access", true)
	if err != nil || len(b) != 4+8*8 {
		t.Errorf("the attribute = %x, %v", b, err)
	}
	if err := m.Setxattr("f", "system.posix_acl_access", testXattr, true); err != nil {
		t.Error(err)
	}
	if a, err := m.GetACL("f", AccessACL, true); err != nil || !slices.Equal(a, testACL) {
		t.Errorf("the ACL from the attribute = %v, %v", a, err)
	}
	if err := m.Removexattr("f", "system.posix_acl_access", true); err != nil {
		t.Error(err)
	}
	if a, err := m.GetACL("f", AccessACL, true); err != nil || len(a) != 0 {
		t.Errorf("the ACL after the removal = %v, %v", a, err)
	}
}
