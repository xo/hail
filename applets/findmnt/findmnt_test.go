package findmnt

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// table is a table of mounts, with a folder, a mount on another one and a
// mount of a folder.
const table = `25 1 0:23 / / rw,relatime shared:1 - btrfs /dev/mapper/root rw,ssd,subvol=/@
26 25 0:47 / /proc rw,nosuid,nodev,noexec,relatime shared:2 - proc proc rw
30 25 8:1 / /boot rw,relatime shared:6 - vfat /dev/sda1 rw,errors=remount-ro
31 25 0:23 /@home /w ro,relatime master:7 propagate_from:3 - btrfs /dev/mapper/root rw,subvol=/@home
33 31 0:52 / /w/a rw unbindable - tmpfs one rw
34 33 0:53 / /w/a ro - tmpfs two rw,size=4k
35 31 0:54 / /w/x\040y rw - nfs4 host:/z rw,vers=4.2
`

// fstab is a list of file systems for --fstab.
const fstab = `# a comment
UUID=1234-ABCD	/	ext4	rw,noauto,relatime 0 2
/dev/hail-none /w/a/ btrfs subvol=@,ssd
LABEL=x\040y /w/none ext4
tmpfs /w tmpfs size=1G,x-systemd.foo 0
/dev/bad /w ext4 rw x
`

// tree holds the files of the tests.
var tree = []applettest.File{
	{Path: "mi", Data: table}, {Path: "fstab", Data: fstab}, {Path: "a", Dir: true}, {Path: "a/b", Dir: true},
	{Path: "la", Link: "a"}, {Path: "d", Dir: true}, {Path: "d/10.fstab", Data: "/dev/ten /10 ext4\n"},
	{Path: "d/9.fstab", Data: "/dev/nine /9 ext4\n"}, {Path: "d/other", Data: "/dev/no /no ext4\n"},
	{Path: "loop", Data: "5 6 0:1 / /l1 rw - a b rw\n6 5 0:1 / /l2 rw - a b rw\n"},
	{Path: "esc", Data: "5 1 0:1 / /\\033[1m rw - tmpfs a\\012b rw\nbad\n"},
	{Path: "empty"},
}

// answer runs findmnt with the arguments args on the files of tree.
func answer(t *testing.T, args string) *applettest.Answer {
	t.Helper()
	c := &applettest.Case{Name: args, Args: append([]string{"findmnt"}, strings.Fields(args)...), Files: tree}
	got, err := applettest.Run(Findmnt, c)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// TestGolden runs the cases of findmnt and compares the answers with those of
// util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Findmnt)
}

func TestFindmnt(t *testing.T) {
	for _, test := range []struct {
		args   string
		want   string
		status int
	}{
		{"-F mi -o TARGET,SOURCE", `TARGET     SOURCE
/          /dev/mapper/root
|-/proc    proc
|-/boot    /dev/sda1
` + "`-/w       /dev/mapper/root[/@home]\n  |-/w/a   one\n  | `-/w/a two\n  `-/w/x y host:/z\n", 0},
		// The calls of genfstab.
		{"-Recvruno SOURCE,TARGET,FSTYPE,OPTIONS,FSROOT -F mi /w", `/dev/mapper/root /w btrfs ro,relatime,subvol=/@home /@home
one /w/a tmpfs rw /
two /w/a tmpfs ro,size=4k /
host:/z /w/x\x20y nfs4 rw,vers=4.2 /
`, 0},
		{"-funcevo TARGET -F mi /dev/mapper/root", "/\n", 0},
		{"-F mi -no TARGET one /w/a", "/w/a\n", 0},
		{"-F mi one /w", "", 1},
		// A path that is no mount, a link and a missing file.
		{"-F mi -no SOURCE -T la/b", "one\ntwo\n", 0},
		{"-F mi -no SOURCE la", "one\ntwo\n", 0},
		{"-F mi -no SOURCE -C la", "", 1},
		{"-F mi -no SOURCE -M a/b", "", 1},
		{"-F mi -no SOURCE -T none", "", 1},
		{"-F mi -no SOURCE -d backward /w/a", "two\none\n", 0},
		{"-F mi -no SOURCE -U /w/a", "two\n", 0},
		{"-F mi -no SOURCE --shadowed", "one\n", 0},
		{"-F mi -no TARGET 8:1", "/boot\n", 0},
		{"-F mi -no TARGET -l -t nobtrfs,tmpfs", "/proc\n/boot\n/w/x y\n", 0},
		{"-F mi -no TARGET -l -i -t btrfs", "/proc\n/boot\n/w/a\n/w/a\n/w/x y\n", 0},
		{"-F mi -no TARGET -l -O ro,size", "/w/a\n", 0},
		{"-F mi -no TARGET -l -O +noexec", "/proc\n", 0},
		{"-F mi -no TARGET -l -t such", "", 1},
		{"-F mi -no TARGET -l --real", "/\n/boot\n/w\n/w/x y\n", 0},
		{"-F mi -Pyo MAJ:MIN,PROPAGATION,OPT-FIELDS,ID /w", `MAJ_MIN="0:23" PROPAGATION="private,slave" OPT_FIELDS="master:7 propagate_from:3" ID="31"` + "\n", 0},
		{"-F mi -Jo ID,SOURCES,TID -M /boot", `{
   "filesystems": [
      {
         "id": 30,
         "sources": [
             "/dev/sda1"
         ],
         "tid": null
      }
   ]
}
`, 0},
		{"-F mi --vfs-all -no VFS-OPTIONS /w", "ro,exec,suid,dev,async,loud,nomand,atime,noiversion,diratime,relatime,nostrictatime,nolazytime,symfollow\n", 0},
		// The filters, with the answers of util-linux.
		{"-F mi -o TARGET,ID -Q ID>26&&FSTYPE!='tmpfs'", "TARGET   ID\n/boot    30\n/w       31\n`-/w/x y 35\n", 0},
		{"-F mi -n -l -o TARGET -Q TARGET=~'a$'", "/w/a\n/w/a\n", 0},
		{"-F mi -n -r -o TARGET -Q PROPAGATION=='shared' /", "/\n", 0},
		{"-F mi -n -l -Q ID==99", "", 1},
		{"-F mi -n -Q ID==99", "", 0},
		{"-F mi -Q TARGET==5", "findmnt: failed to apply filter: Invalid argument\n", 1},
		{"-F mi -Q FOO", "findmnt: unknown column: FOO\nfindmnt: failed to initialize filter\n", 1},
		{"-F mi -Q ID==", "findmnt: failed to parse \"ID==\": syntax error, unexpected end of file\n", 1},
		// util-linux never ends here.
		{"-F mi -n -f -Q ID==99 /w", "", 1},
		// A circle ends, and no control character reaches the output.
		{"-F loop -no TARGET", "/l1\n`-/l2\n", 0},
		{"-F esc -no TARGET,SOURCE", "findmnt: esc: parse error at line 2 -- ignored\n/\\x1b[1m a\\x0ab\n", 0},
		{"-s -F fstab -ro TARGET,SOURCE,FREQ,PASSNO,VFS-OPTIONS,FS-OPTIONS", `findmnt: fstab: parse error at line 6 -- ignored
TARGET SOURCE FREQ PASSNO VFS-OPTIONS FS-OPTIONS
/ UUID=1234-ABCD 0 2 rw,relatime ` + `
/w/a/ /dev/hail-none 0 0  subvol=@,ssd
/w/none LABEL=x\x20y 0 0  ` + `
/w tmpfs 0 0  size=1G
`, 0},
		{"-s -F fstab -no SOURCE /w/la", "findmnt: fstab: parse error at line 6 -- ignored\n/dev/hail-none\n", 0},
		{"-s -F fstab -no SOURCE -e -M /", "findmnt: fstab: parse error at line 6 -- ignored\n\n", 0},
		{"-s -F d -no SOURCE", "/dev/nine\n/dev/ten\n", 0},
		{"-s -F empty", "findmnt: can't read empty: The file is empty\n", 1},
		{"-F none", "findmnt: can't read none: No such file or directory\n", 1},
		{"-o ACTION", "findmnt: ACTION column is requested, but --poll is not enabled\n", 0},
		{"--poll", "findmnt: --poll is not supported by this findmnt\n", 1},
		{"-pn", "findmnt: --poll is not supported by this findmnt\n", 1},
		{"-kn -F mi -o TARGET /boot", "/boot\n", 0},
		{"-s -k", "findmnt: options --fstab and -k cannot be combined\n", 1},
	} {
		t.Run(test.args, func(t *testing.T) {
			got := answer(t, test.args)
			if out := got.Stderr + got.Stdout; out != test.want || got.Status != test.status {
				t.Errorf("status %d\n%s\nwant %d\n%s", got.Status, out, test.status, test.want)
			}
		})
	}
}

func TestVerify(t *testing.T) {
	got := answer(t, "-x -F fstab")
	want := `/
   [W] unreachable: UUID=1234-ABCD
/w/a/
   [E] wrong order: /w/a/ specified before /w
   [W] unreachable source: /dev/hail-none: No such file or directory
   [W] cannot detect on-disk filesystem type (No such file or directory)
/w/none
   [E] wrong order: /w/none specified before /w
   [E] unreachable on boot required target: No such file or directory
   [E] unreachable on boot required source: LABEL=x y
`
	if got.Stdout != want || got.Status != 1 {
		t.Errorf("status %d\n%s\nwant\n%s", got.Status, got.Stdout, want)
	}
	if want := "\n1 parse error, 4 errors, 3 warnings\n"; !strings.HasSuffix(got.Stderr, want) {
		t.Errorf("stderr = %q", got.Stderr)
	}
}

// fakeMounts is a table of mounts for the tests.
type fakeMounts []applet.MountPoint

func (m fakeMounts) Mounts() ([]applet.MountPoint, error) { return m, nil }

// TestHostMounts runs findmnt on a system that gives its mounts by a call.
func TestHostMounts(t *testing.T) {
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: []string{"findmnt", "-o", "TARGET,SOURCE,ID,OPTIONS"}, Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: vfs.NewMem(), Dir: "/", Applet: "findmnt", Direct: true,
		Host: applet.Host{Mounts: fakeMounts{
			{Source: "/dev/disk1", Target: "/", Type: "apfs", ReadOnly: true, Options: "local"},
			{Source: "devfs", Target: "/dev", Type: "devfs"},
			{Source: "/dev/disk2", Target: "/Volumes/x", Type: "apfs"},
			{Source: "h:/y", Target: "/Volumes/x/y", Type: "nfs", Remote: true},
		}},
	}
	if res := run(context.Background(), inv); res.Status != 0 || stderr.Len() > 0 {
		t.Fatalf("status %d, %s", res.Status, stderr.String())
	}
	want := `TARGET             SOURCE     ID OPTIONS
/                  /dev/disk1    ro,local
|-/dev             devfs         rw
` + "`-/Volumes/x       /dev/disk2    rw\n  `-/Volumes/x/y   h:/y          rw\n"
	want = strings.ReplaceAll(want, "/Volumes/x/y   h:/y ", "/Volumes/x/y h:/y ")
	if strings.Join(strings.Fields(stdout.String()), " ") != strings.Join(strings.Fields(want), " ") {
		t.Errorf("got\n%s\nwant\n%s", stdout.String(), want)
	}
}
