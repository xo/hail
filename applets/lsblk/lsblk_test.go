package lsblk

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of lsblk and compares the answers with
// util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Lsblk)
}

// sysroot is the folder of the tree of testdata/sysroot.yaml in memSys.
const sysroot = "/root"

// memSys returns a file system in memory with the tree of
// testdata/sysroot.yaml under dir, and the nodes of /dev that the host of
// the recordings had: nvme0n1, its first two partitions, zram0, dm-0 and
// null.
func memSys(t *testing.T, dir string) *vfs.Mem {
	t.Helper()
	buf, err := os.ReadFile(filepath.Join("testdata", "sysroot.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var files []applettest.File
	if err := yaml.Unmarshal(buf, &files); err != nil {
		t.Fatal(err)
	}
	mem := vfs.NewMemAs(0, 0, nil)
	dir = strings.TrimPrefix(dir, "/")
	if dir == "" {
		dir = "."
	} else if err := mem.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := applettest.MakeTree(mem, dir, files, 0o022); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"dev", "etc"} {
		if err := mem.Mkdir(d, 0o755); err != nil && !os.IsExist(err) {
			t.Fatal(err)
		}
	}
	writeFile(t, mem, "/etc/passwd", "root:x:0:0::/root:/bin/sh\n")
	writeFile(t, mem, "/etc/group", "root:x:0:\ndisk:x:995:\n")
	for _, n := range []struct {
		name     string
		maj, min uint64
	}{{"nvme0n1", 259, 0}, {"nvme0n1p1", 259, 1}, {"nvme0n1p2", 259, 2}, {"zram0", 252, 0}, {"dm-0", 253, 0}} {
		p := "/dev/" + n.name
		// With the tree at the root, the node takes the place of the
		// file of the properties.
		_ = mem.Remove(strings.TrimPrefix(p, "/"))
		if err := mem.Mknod(strings.TrimPrefix(p, "/"), fs.ModeDevice|0o660, makedev(n.maj, n.min)); err != nil {
			t.Fatal(err)
		}
		if err := mem.Lchown(strings.TrimPrefix(p, "/"), 0, 995); err != nil {
			t.Fatal(err)
		}
	}
	if err := mem.Mknod("dev/null", fs.ModeDevice|fs.ModeCharDevice|0o666, makedev(1, 3)); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
	return mem
}

// makedev returns the device number of Linux of maj and min.
func makedev(maj, min uint64) uint64 {
	return min&0xff | maj&0xfff<<8 | (min&^0xff)<<12 | (maj&^0xfff)<<32
}

// writeFile writes the file name of mem.
func writeFile(t *testing.T, mem *vfs.Mem, name, data string) {
	t.Helper()
	f, err := vfs.OpenFile(mem, strings.TrimPrefix(name, "/"), vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(data)); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

// runLsblk runs lsblk on the file system mem with the variables env. With TERM
// in env, the output is a terminal.
func runLsblk(mem *vfs.Mem, env []string, args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"lsblk"}, args...), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: mem, Dir: "/", Env: slices.Concat(applet.Environ{"LC_ALL=C"}, applettest.NumericEnv(mem), env),
		Host: applet.Host{Users: &applet.FileUsers{FS: mem, Process: &applet.IDs{}}},
	}
	if inv.Env.Get("TERM") != "" {
		inv.FS = applettest.System(mem)
		inv.Host.Terms = applettest.NewTerms(applet.WinSize{Rows: 24, Cols: 200}, &stdout)
	}
	st := Lsblk.Run(context.Background(), inv).Status
	return stdout.String(), stderr.String(), st
}

// words splits line into words at the blanks, with the quotes of a shell
// around a word with blanks.
func words(line string) []string {
	var list []string
	var b strings.Builder
	in, quote := false, false
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case c == '\'':
			quote, in = !quote, true
		case c == ' ' && !quote:
			if in {
				list = append(list, b.String())
				b.Reset()
			}
			in = false
		default:
			b.WriteByte(c)
			in = true
		}
	}
	if in {
		list = append(list, b.String())
	}
	return list
}

// TestListings compares what lsblk writes for the tree of
// testdata/sysroot.yaml with what lsblk of util-linux 2.42.4 wrote for the
// same files. Line N of testdata/cases.txt holds the flags and the
// operands, after variables of the environment such as LC_ALL=C.UTF-8, and
// testdata/caseNNN.out the standard output, a line with the status and the
// standard error. The help and the version of hail differ, so no case
// asks for them.
func TestListings(t *testing.T) {
	testCases(t, "cases.txt", "case")
}

// TestFilters does the same for the filters and the counters, with
// testdata/filters.txt and testdata/filterNNN.out, which TestRecordFilters
// writes. A line with TERM runs on a terminal.
func TestFilters(t *testing.T) {
	testCases(t, "filters.txt", "filter")
}

// testCases runs the lines of the file list in testdata, and compares the
// answer to line N with the file of prefix and N.
func testCases(t *testing.T, list, prefix string) {
	mem := memSys(t, sysroot)
	for i, line := range readLines(t, list) {
		name := fmt.Sprintf("%s%03d", prefix, i+1)
		t.Run(name, func(t *testing.T) {
			want, err := os.ReadFile(filepath.Join("testdata", name+".out"))
			if err != nil {
				t.Fatal(err)
			}
			env, args := splitCase(line)
			stdout, stderr, st := runLsblk(mem, env, append([]string{"--sysroot", sysroot}, args...)...)
			got := fmt.Sprintf("%s--- status %d\n%s", stdout, st, stderr)
			if got != string(want) {
				t.Errorf("lsblk %s:\ngot:\n%s\nwant:\n%s", line, got, want)
			}
		})
	}
}

// splitCase returns the variables and the arguments of a line of cases.
func splitCase(line string) (env, args []string) {
	args = words(line)
	for len(args) > 0 && strings.Contains(args[0], "=") && !strings.HasPrefix(args[0], "-") {
		env, args = append(env, args[0]), args[1:]
	}
	return env, args
}

// TestUdev reads the system at the root, with the properties of the
// database of udev and the nodes of /dev, as lsblk does without --sysroot.
func TestUdev(t *testing.T) {
	mem := memSys(t, "/")
	for _, d := range []string{"run", "run/udev", "run/udev/data"} {
		if err := mem.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, mem, "/run/udev/data/b8:0", "S:disk/by-id/wwn-0x5002538e40a1b2c3\n"+
		"S:disk/by-id/ata-Samsung_SSD_860_EVO_250GB_S3Z9NB0K123456X\nS:disk/by-path/pci-0000:00:17.0-ata-1\n"+
		"E:ID_MODEL=Samsung_SSD_860_EVO_250GB\nE:ID_MODEL_ENC=Samsung\\x20SSD\\x20\\x20860\\x20\n"+
		"E:ID_SERIAL=Samsung_SSD_860_EVO_250GB_S3Z9NB0K123456X\nE:ID_SERIAL_SHORT=S3Z9NB0K123456X\n"+
		"E:ID_WWN=0x5002538e40a1b2c3\nE:ID_WWN_WITH_EXTENSION=0x5002538e40a1b2c3-ext\n"+
		"E:ID_PART_TABLE_TYPE=gpt\nE:ID_FS_LABEL=plain\n")
	writeFile(t, mem, "/run/udev/data/b8:1", "E:ID_FS_TYPE=vfat\nE:ID_FS_LABEL_ENC=EFI\\x20boot\n"+
		"E:ID_PART_ENTRY_SCHEME=gpt\nE:ID_PART_ENTRY_TYPE=C12A7328-F81F-11D2-BA4B-00A0C93EC93B\n")
	_ = mem.Remove("dev/sda")
	if err := mem.Mknod("dev/sda", fs.ModeDevice|0o640, makedev(8, 0)); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, st := runLsblk(mem, nil, "-P", "-o", "NAME,MODEL,SERIAL,WWN,ID-LINK,ID,PTTYPE,LABEL,FSTYPE,PARTTYPENAME,MODE,OWNER,GROUP", "-I", "8", "-d", "/dev/sda", "/dev/nvme0n1")
	want := `NAME="sda" MODEL="Samsung SSD 860" SERIAL="S3Z9NB0K123456X" WWN="0x5002538e40a1b2c3-ext" ` +
		`ID-LINK="wwn-0x5002538e40a1b2c3" ID="0x5002538e40a1b2c3" PTTYPE="gpt" LABEL="" FSTYPE="" PARTTYPENAME="" ` +
		`MODE="brw-r-----" OWNER="root" GROUP="root"` + "\n" +
		`NAME="nvme0n1" MODEL="WD_BLACK SN850X 4000GB                  " SERIAL="23456789ABCD        " WWN="" ` +
		`ID-LINK="" ID="" PTTYPE="" LABEL="" FSTYPE="" PARTTYPENAME="" MODE="brw-rw----" OWNER="root" GROUP="disk"` + "\n"
	if stdout != want || stderr != "" || st != 0 {
		t.Errorf("got %d %q, %q\nwant %q", st, stdout, stderr, want)
	}
	stdout, _, _ = runLsblk(mem, nil, "-n", "-r", "-o", "NAME,LABEL,PARTTYPENAME", "-I", "8", "/dev/sda")
	if want := "sda  \nsda1 EFI\\x20boot EFI\\x20System\nsda2  \n"; stdout != want {
		t.Errorf("got %q, want %q", stdout, want)
	}
}

// TestNoSys checks lsblk on a system without /sys and without the part Blocks
// of the host: it fails without --sysroot, and finds no device with it.
func TestNoSys(t *testing.T) {
	mem := vfs.NewMem()
	stdout, stderr, st := runLsblk(mem, nil)
	if stdout != "" || stderr != "lsblk: No such file or directory\n" && !strings.HasPrefix(stderr, "lsblk: ") || st != exitAllFailed {
		t.Errorf("got %d %q, %q", st, stdout, stderr)
	}
	stdout, stderr, st = runLsblk(mem, nil, "--sysroot", "/nonexistent", "-J")
	if want := "{\n   \"blockdevices\": [\n\n   ]\n}\n"; stdout != want || stderr != "" || st != 0 {
		t.Errorf("got %d %q, %q", st, stdout, stderr)
	}
}

// TestUnsupported checks the flags that hail does not support.
func TestUnsupported(t *testing.T) {
	mem := vfs.NewMem()
	for _, args := range [][]string{{"-s"}, {"-x", "NAME"}, {"-w", "80"}, {"-M"}, {"-A"}, {"-T"}, {"-E", "NAME"}} {
		_, stderr, st := runLsblk(mem, nil, args...)
		if want := "lsblk: " + args[0] + " is not supported by this lsblk\n"; stderr != want || st != 1 {
			t.Errorf("%v: got %d %q, want %q", args, st, stderr, want)
		}
	}
}

// readLines returns the lines of the file name in testdata.
func readLines(t *testing.T, name string) []string {
	t.Helper()
	buf, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(buf), "\n"), "\n")
}

// TestNumeric checks the decimal sign of a locale with a comma. JSON keeps the
// point.
func TestNumeric(t *testing.T) {
	mem := memSys(t, "/")
	sizes := func(args ...string) string {
		stdout, stderr, st := runLsblk(mem, nil, append([]string{"-n", "-o", "SIZE"}, args...)...)
		if stderr != "" || st != 0 {
			t.Fatalf("%q: got status %d, %q", args, st, stderr)
		}
		return stdout
	}
	text, asJSON := sizes(), sizes("-J")
	if !strings.Contains(text, ".") || !strings.Contains(asJSON, ".") {
		t.Fatalf("no size has a point: %q", text)
	}
	applettest.CommaLocale(t, mem)
	if got, want := sizes(), strings.ReplaceAll(text, ".", ","); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := sizes("-J"); got != asJSON {
		t.Errorf("-J: got\n%s\nwant\n%s", got, asJSON)
	}
}
