package mounts

import "testing"

// table is a part of /proc/self/mountinfo. The last line has no source.
const table = `25 1 0:23 / / rw,relatime shared:1 - btrfs /dev/mapper/root rw,subvol=/@
26 25 0:47 / /proc rw,nosuid shared:2 master:1 - proc proc rw
27 25 259:1048580 /a\040b /mnt\040x ro,nosuid - nfs4 host:/x rw,vers=4.2
28 27 0:50 / /mnt\040x rw - tmpfs none ro,size=4k
29 25 0:51 / /e rw - tmpfs  rw,mode=755
bad line
30 25 0:52 / /f rw - tmpfs
`

func TestParseMountinfo(t *testing.T) {
	list := ParseMountinfo(table)
	if len(list) != 5 {
		t.Fatalf("%d entries: %+v", len(list), list)
	}
	e := list[2]
	if e.ID != 27 || e.Parent != 25 || e.Major != 259 || e.Minor != 1048580 || e.Root != "/a b" || e.Target != "/mnt x" || e.Source != "host:/x" || e.Type != "nfs4" {
		t.Errorf("entry %+v", e)
	}
	// The value is that of makedev(3) of glibc.
	if got, want := e.Dev(), uint64(0x100010304); got != want {
		t.Errorf("Dev = %#x, want %#x", got, want)
	}
	if e := list[4]; e.Source != "" || e.Super != "rw,mode=755" {
		t.Errorf("entry without a source: %+v", e)
	}
	for i, want := range []string{"rw,relatime,subvol=/@", "rw,nosuid", "ro,nosuid,vers=4.2", "ro,size=4k", "rw,mode=755"} {
		if got := list[i].Options(); got != want {
			t.Errorf("options of %s = %q, want %q", list[i].Target, got, want)
		}
	}
	if e := At(list, "/mnt x"); e == nil || e.ID != 28 {
		t.Errorf("At does not return the mount on top: %+v", e)
	}
	if e := At(list, "/mnt"); e != nil {
		t.Errorf("At(/mnt) = %+v", e)
	}
	if e := Of(list, "/proc/1/fd"); e == nil || e.ID != 26 {
		t.Errorf("Of(/proc/1/fd) = %+v", e)
	}
	if e := Of(list, "/x"); e == nil || e.ID != 25 {
		t.Errorf("Of(/x) = %+v", e)
	}
	if e := Of(nil, "/x"); e != nil {
		t.Errorf("Of without a table = %+v", e)
	}
}

func TestParseMounts(t *testing.T) {
	list := ParseMounts("/dev/sda1 / ext4 rw,relatime 0 0\nhost:/x /mnt\\011x nfs ro 0 0\n\n")
	if len(list) != 2 || list[1].Target != "/mnt\tx" || list[1].Options() != "ro" || list[0].Source != "/dev/sda1" {
		t.Errorf("entries %+v", list)
	}
}

func TestUnescape(t *testing.T) {
	for in, want := range map[string]string{`a`: "a", `a\040b`: "a b", `\134`: `\`, `a\04`: `a\04`, `\999`: `\999`, `\`: `\`} {
		if got := Unescape(in); got != want {
			t.Errorf("Unescape(%q) = %q, want %q", in, got, want)
		}
	}
}
