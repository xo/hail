package mounts

import (
	"slices"
	"testing"
)

func TestParseFstab(t *testing.T) {
	list, bad := ParseFstab("# text\n\n/dev/a /a\\040b ext4 rw 1 2 # more\nnone\nUUID=1 / btrfs\r\n/dev/b /b ext4 rw x\n/dev/c /c ext4 rw 0 y\n\ttmpfs\t/t tmpfs size=1G 3")
	want := []FstabEntry{
		{Source: "/dev/a", Target: "/a b", Type: "ext4", Options: "rw", Freq: 1, Pass: 2},
		{Source: "UUID=1", Target: "/", Type: "btrfs"},
		{Source: "tmpfs", Target: "/t", Type: "tmpfs", Options: "size=1G", Freq: 3},
	}
	if !slices.Equal(list, want) || !slices.Equal(bad, []int{4, 6, 7}) {
		t.Errorf("got %+v, %v", list, bad)
	}
}

func TestSplitTag(t *testing.T) {
	for _, test := range []struct{ s, tag, value string }{
		{"UUID=1-2", "UUID", "1-2"}, {`LABEL="a b"`, "LABEL", "a b"}, {"PARTLABEL='x'", "PARTLABEL", "x"},
		{"LABEL=a=b", "LABEL", "a=b"}, {`LABEL="`, "LABEL", `"`}, {"UUID=", "", ""}, {"/dev/a=b", "", ""}, {"uuid=1", "", ""}, {"", "", ""},
	} {
		if tag, value, ok := SplitTag(test.s); tag != test.tag || value != test.value || ok != (test.tag != "") {
			t.Errorf("%q: %q %q %v", test.s, tag, value, ok)
		}
	}
}

func TestParseUdev(t *testing.T) {
	got := parseUdev("S:disk/by-id/x\nE:ID_FS_TYPE=vfat\nE:ID_FS_UUID=no\nE:ID_FS_UUID_ENC=12-AB\nE:ID_FS_LABEL_ENC=a\\x20b\\x2\nE:ID_PART_ENTRY_UUID=77\nE:ID_PART_ENTRY_NAME=EFI\\x20system\n")
	if want := (Properties{Type: "vfat", UUID: "12-AB", Label: `a b\x2`, PartUUID: "77", PartLabel: "EFI system"}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if got := udevName("a b/é"); got != `a\x20b\x2fé` {
		t.Errorf("the name of the link is %q", got)
	}
}

func TestPropagation(t *testing.T) {
	for _, test := range []struct{ line, fields, want string }{
		{"25 1 0:23 / / rw shared:1 master:2 - btrfs a rw", "shared:1 master:2", "shared,slave"},
		{"25 1 0:23 / / rw - btrfs a rw", "", "private"},
		{"25 1 0:23 / / rw master:3 propagate_from:2 - btrfs a rw", "master:3 propagate_from:2", "private,slave"},
		{"25 1 0:23 / / rw unbindable - btrfs a rw", "unbindable", "private,unbindable"},
		{"25 1 0:23 / / rw shared:1", "", "private"},
		{"25 1", "", "private"},
	} {
		fields := OptionalFields(test.line)
		if got := Propagation(fields); fields != test.fields || got != test.want {
			t.Errorf("%q: %q %q", test.line, fields, got)
		}
	}
}
