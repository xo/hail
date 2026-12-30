package lscpu

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of lscpu and compares the answers with
// util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Lscpu)
}

// writeFile writes the file name of mem, and makes its folders.
func writeFile(t *testing.T, mem *vfs.Mem, name, data string) {
	t.Helper()
	name = strings.TrimPrefix(name, "/")
	for i, c := range name {
		if c != '/' {
			continue
		}
		if err := mem.Mkdir(name[:i], 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			t.Fatal(err)
		}
	}
	f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(data)); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

// readTree writes the files of the tree testdata/NAME.tree to mem, under dir.
// testdata/record.sh describes the form of a tree.
func readTree(t *testing.T, mem *vfs.Mem, dir, name string) {
	t.Helper()
	buf, err := os.ReadFile(filepath.Join("testdata", name+".tree"))
	if err != nil {
		t.Fatal(err)
	}
	file, text := "", ""
	for line := range strings.Lines(strings.ReplaceAll(string(buf), "\r\n", "\n")) {
		switch {
		case file != "":
			text += line
		case strings.HasPrefix(line, "#"):
		case strings.HasPrefix(line, "-- "):
			file = strings.Fields(line)[1]
		default:
			p, data, _ := strings.Cut(line, ": ")
			writeFile(t, mem, path.Join(dir, p), data)
		}
	}
	writeFile(t, mem, path.Join(dir, file), text)
}

// fakeSystem is a system whose machine is its text.
type fakeSystem string

func (s fakeSystem) Uname() (applet.Uname, error) {
	return applet.Uname{Sysname: "Linux", Machine: string(s)}, nil
}
func (fakeSystem) NumCPU() (int, int, error) { return 1, 1, nil }
func (fakeSystem) HostID() (uint32, error)   { return 0, nil }

// fakeCPUs is the part CPUs of a test.
type fakeCPUs struct {
	info      applet.CPUInfo
	err       error
	signature string
}

func (c fakeCPUs) CPUInfo() (applet.CPUInfo, error) { return c.info, c.err }
func (c fakeCPUs) Hypervisor() string               { return c.signature }

// runLscpu runs lscpu on the file system mem.
func runLscpu(mem *vfs.Mem, host applet.Host, args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"lscpu"}, args...), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: mem, Dir: "/", Env: append(applet.Environ{"LC_ALL=C.UTF-8"}, applettest.NumericEnv(mem)...), Host: host,
	}
	st := Lscpu.Run(context.Background(), inv).Status
	return stdout.String(), stderr.String(), st
}

// TestTrees compares the answers for the machines of testdata/*.tree with
// those of util-linux 2.42.4, which testdata/record.sh writes to
// testdata/golden.
func TestTrees(t *testing.T) {
	for _, name := range []string{"arm", "epyc", "hybrid", "mainframe", "riscv", "vm"} {
		t.Run(name, func(t *testing.T) {
			mem := vfs.NewMem()
			readTree(t, mem, "root", name)
			buf, err := os.ReadFile(filepath.Join("testdata", "golden", name+".txt"))
			if err != nil {
				t.Fatal(err)
			}
			const prompt = "$ lscpu "
			golden := strings.ReplaceAll(string(buf), "\r\n", "\n")
			cases := strings.Split("\n"+golden, "\n"+prompt)[1:]
			if len(cases) < 20 {
				t.Fatalf("got %d cases, want 20 or more", len(cases))
			}
			for i, c := range cases {
				flags, want, _ := strings.Cut(c, "\n")
				if i < len(cases)-1 {
					want += "\n"
				}
				args := append([]string{"--sysroot", "/root"}, strings.Fields(flags)...)
				stdout, stderr, st := runLscpu(mem, applet.Host{System: fakeSystem("x86_64")}, args...)
				if stdout != want || stderr != "" || st != 0 {
					t.Errorf("lscpu %s: got status %d, %q\n%s\nwant\n%s", flags, st, stderr, stdout, want)
				}
			}
		})
	}
}

// line returns the value of the line name of the summary text, and false when
// the summary has no such line.
func line(text, name string) (string, bool) {
	for l := range strings.Lines(text) {
		if rest, ok := strings.CutPrefix(l, name+":"); ok {
			return strings.TrimSpace(rest), true
		}
	}
	return "", false
}

// TestLive reads a tree as the files of the system itself, where lscpu looks
// for a hypervisor too.
func TestLive(t *testing.T) {
	for _, c := range []struct {
		name, machine, signature string
		files                    map[string]string
		vendor, kind             string
	}{
		{name: "none", machine: "x86_64"},
		{name: "kvm", machine: "x86_64", signature: "KVMKVMKVM", vendor: "KVM", kind: "full"},
		{name: "unknown", machine: "x86_64", signature: "HailHailHail"},
		{name: "wsl", files: map[string]string{"proc/sys/kernel/osrelease": "4.4.0-19041-Microsoft\n"}, vendor: "Windows Subsystem for Linux", kind: "container"},
		{name: "xen", files: map[string]string{"proc/xen/capabilities": ""}, vendor: "Xen", kind: "para"},
		{name: "xen host", files: map[string]string{"proc/xen/capabilities": "control_d\n"}, vendor: "Xen", kind: "none"},
		{name: "pci", files: map[string]string{"proc/bus/pci/devices": "0010\t80eebeef\t0\n"}, vendor: "Oracle", kind: "full"},
		{name: "vserver", files: map[string]string{"proc/self/status": "Name:\tx\nVxID: 3\n"}, vendor: "Linux-VServer", kind: "container"},
		{name: "virtualbox", files: map[string]string{"sys/firmware/dmi/tables/DMI": testDMI("innotek GmbH", 0xb3)}, vendor: "Innotek GmbH", kind: "full"},
	} {
		t.Run(c.name, func(t *testing.T) {
			mem := vfs.NewMem()
			readTree(t, mem, "/", "vm")
			for name, data := range c.files {
				writeFile(t, mem, name, data)
			}
			host := applet.Host{System: fakeSystem(c.machine), CPUs: fakeCPUs{err: applet.ErrCPUFiles, signature: c.signature}}
			stdout, stderr, st := runLscpu(mem, host)
			if stderr != "" || st != 0 {
				t.Fatalf("got status %d, %q", st, stderr)
			}
			vendor, _ := line(stdout, "Hypervisor vendor")
			kind, _ := line(stdout, "Virtualization type")
			if vendor != c.vendor || kind != c.kind {
				t.Errorf("got %q, %q, want %q, %q", vendor, kind, c.vendor, c.kind)
			}
		})
	}
}

// TestAt joins the names of files with the folder of a system.
func TestAt(t *testing.T) {
	for root, want := range map[string]string{"/": "/sys/x", "/root": "/root/sys/x", "/root/": "/root/sys/x", "tree": "tree/sys/x", "C:/tree": "C:/tree/sys/x"} {
		if got := (&sysfs{root: root}).at("/sys/x"); got != want {
			t.Errorf("%s: got %s, want %s", root, got, want)
		}
	}
}

// testDMI returns tables of SMBIOS with a system of maker and a processor of
// the family family.
func testDMI(maker string, family byte) string {
	system := append([]byte{1, 27, 1, 0, 1}, make([]byte, 22)...)
	cpu := append([]byte{4, 48, 2, 0}, make([]byte, 44)...)
	cpu[0x06], cpu[0x07], cpu[0x10], cpu[0x22] = family, 1, 2, 3
	copy(cpu[0x14:], []byte{0x88, 0x13, 0xb8, 0x0b})
	copy(cpu[0x28:], []byte{0x01, 0x01})
	return string(system) + maker + "\x00\x00" + string(cpu) + "Maker\x00Version\x00Part\x00\x00" + "\x7f\x04\x03\x00\x00\x00"
}

// TestBIOS checks the lines that the firmware of a system of ARM gives, as
// lscpu 2.42.4 wrote them for the same table.
func TestBIOS(t *testing.T) {
	for family, want := range map[byte]string{0xb3: "179", 0xfe: "257"} {
		mem := vfs.NewMem()
		readTree(t, mem, "/", "arm")
		writeFile(t, mem, "sys/firmware/dmi/tables/DMI", testDMI("Hail", family))
		host := applet.Host{System: fakeSystem("aarch64"), CPUs: fakeCPUs{err: applet.ErrCPUFiles}}
		stdout, stderr, st := runLscpu(mem, host)
		if stderr != "" || st != 0 {
			t.Fatalf("got status %d, %q", st, stderr)
		}
		for name, want := range map[string]string{
			"Vendor ID": "ARM", "BIOS Vendor ID": "Maker", "BIOS Model name": "Version Part CPU @ 5.0GHz", "BIOS CPU family": want,
		} {
			if got, _ := line(stdout, name); got != want {
				t.Errorf("%s: got %q, want %q", name, got, want)
			}
		}
	}
}

// TestDMIBounds reads a table of the firmware that stops at each byte.
func TestDMIBounds(t *testing.T) {
	table := []byte(testDMI("Hail", 0xb3))
	for n := range table {
		decodeDMI(table[:n])
	}
	if d := decodeDMI(table); d.systemMaker != "Hail" || d.cpuFamily != "179" {
		t.Errorf("got %+v", d)
	}
}

// TestHost checks what lscpu writes where the system has no files of Linux.
func TestHost(t *testing.T) {
	apple := applet.CPUInfo{
		Vendor: "Apple", Modes: "64-bit", Count: 8, Online: []int{0, 1, 2, 3, 4, 5, 6, 7},
		Kinds: []applet.CPUKind{
			{Name: "Apple M1 (Performance)", Threads: 1, Cores: 4, Sockets: 1},
			{Name: "Apple M1 (Efficiency)", Threads: 1, Cores: 4, Sockets: 1},
		},
		Caches: []applet.CPUCache{
			{Level: 1, Type: "Data", Size: 128 << 10, Line: 128, Count: 4},
			{Level: 1, Type: "Data", Size: 64 << 10, Line: 128, Count: 4},
			{Level: 2, Type: "Unified", Size: 12 << 20, Line: 128, Count: 1},
		},
	}
	placed := applet.CPUInfo{
		Vendor: "GenuineIntel", Family: "6", Count: 2, Online: []int{0, 1},
		Kinds: []applet.CPUKind{{Name: "Test", Threads: 2, Cores: 1, Sockets: 1, MHz: 2000}},
		CPUs:  []applet.LogicalCPU{{ID: 0}, {ID: 1}},
		Caches: []applet.CPUCache{
			{Level: 1, Type: "Data", Size: 32 << 10, CPUs: []int{0, 1}, Count: 1},
		},
	}
	for _, c := range []struct {
		name, machine string
		info          applet.CPUInfo
		args          []string
		want          string
	}{
		{"summary", "arm64", apple, nil, `Architecture:        arm64
CPU op-mode(s):      64-bit
Byte Order:          Little Endian
CPU(s):              8
On-line CPU(s) list: 0-7
Vendor ID:           Apple
Model name:          Apple M1 (Performance)
Thread(s) per core:  1
Core(s) per socket:  4
Socket(s):           1
Model name:          Apple M1 (Efficiency)
Thread(s) per core:  1
Core(s) per socket:  4
Socket(s):           1
L1d cache:           768 KiB (8 instances)
L2 cache:            12 MiB (1 instance)
`},
		{"table without places", "arm64", apple, []string{"-e", "-b"}, "CPU ONLINE\n  0    yes\n  1    yes\n  2    yes\n  3    yes\n  4    yes\n  5    yes\n  6    yes\n  7    yes\n"},
		{"table", "amd64", placed, []string{"-e"}, "CPU NODE SOCKET CORE L1d ONLINE       MHZ\n  0    0      0    0 0      yes 2000.0000\n  1    0      0    0 0      yes 2000.0000\n"},
		{"caches", "amd64", placed, []string{"-C=NAME,ALL-SIZE,WAYS"}, "NAME ALL-SIZE WAYS\nL1d       32K \n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			host := applet.Host{System: fakeSystem(c.machine), CPUs: fakeCPUs{info: c.info}}
			stdout, stderr, st := runLscpu(vfs.NewMem(), host, c.args...)
			if stdout != c.want || stderr != "" || st != 0 {
				t.Errorf("got status %d, %q\n%s\nwant\n%s", st, stderr, stdout, c.want)
			}
		})
	}
	host := applet.Host{CPUs: fakeCPUs{err: errors.ErrUnsupported}}
	if stdout, stderr, st := runLscpu(vfs.NewMem(), host); stdout != "" || st != 1 || !strings.HasPrefix(stderr, "lscpu: cannot read the processors: ") {
		t.Errorf("got status %d, %q, %q", st, stdout, stderr)
	}
}

// TestSystem runs lscpu on the system itself.
func TestSystem(t *testing.T) {
	host := applet.SystemHost()
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: []string{"lscpu"}, Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: vfs.OS(), Dir: "/", Env: applet.Environ{"LC_ALL=C"}, Host: host,
	}
	st := Lscpu.Run(context.Background(), inv).Status
	if _, err := host.CPUs.CPUInfo(); errors.Is(err, errors.ErrUnsupported) {
		if st != 1 || !strings.Contains(stderr.String(), runtime.GOOS) {
			t.Errorf("got status %d, %q", st, stderr.String())
		}
		return
	}
	if st != 0 || stderr.Len() > 0 {
		t.Fatalf("got status %d, %q", st, stderr.String())
	}
	t.Logf("lscpu:\n%s", stdout.String())
	for _, name := range []string{"Architecture", "CPU(s)", "Model name"} {
		if v, ok := line(stdout.String(), name); !ok || v == "" || v == "0" {
			t.Errorf("%s: got %q", name, v)
		}
	}
}

// TestSets checks the lists and the masks of processors.
func TestSets(t *testing.T) {
	for _, c := range [][3]string{
		{"", "", "0"},
		{"0", "0", "1"},
		{"0-1", "0,1", "3"},
		{"0-3,5", "0-3,5", "2f"},
		{"0,2,4,5,6,7", "0-4:2,5-7", "f5"},
		{"1,3,5,6,8,10,11", "1-5:2,6-10:2,11", "d6a"},
		{"0,64-66", "0,64-66", "70000000000000001"},
		{"3-1", "", "0"},
		{"x,2", "2", "4"},
		{"99999999", "", "0"},
	} {
		s := parseList(c[0])
		if s.list() != c[1] || s.mask() != c[2] {
			t.Errorf("%q: got %q, %q, want %q, %q", c[0], s.list(), s.mask(), c[1], c[2])
		}
		if got := parseMask(c[2]); got.list() != c[1] {
			t.Errorf("mask %q: got %q, want %q", c[2], got.list(), c[1])
		}
	}
	if s := parseMask("00000001,00000000\n"); s.list() != "32" {
		t.Errorf("got %q, want 32", s.list())
	}
}

// TestNumeric checks the decimal sign of a locale with a comma. JSON keeps the
// point.
func TestNumeric(t *testing.T) {
	mem := vfs.NewMem()
	readTree(t, mem, "root", "vm")
	host := applet.Host{System: fakeSystem("x86_64")}
	plain, _, _ := runLscpu(mem, host, "--sysroot", "/root")
	mhz, _, _ := runLscpu(mem, host, "--sysroot", "/root", "-e=CPU,MHZ")
	asJSON, _, _ := runLscpu(mem, host, "--sysroot", "/root", "-J")
	applettest.CommaLocale(t, mem)
	for _, tt := range []struct {
		args []string
		want string
	}{
		{nil, commas(plain)},
		{[]string{"-e=CPU,MHZ"}, commas(mhz)},
		{[]string{"-J"}, asJSON},
	} {
		stdout, stderr, st := runLscpu(mem, host, append([]string{"--sysroot", "/root"}, tt.args...)...)
		if stdout != tt.want || stderr != "" || st != 0 {
			t.Errorf("%q: got status %d, %q\n%s\nwant\n%s", tt.args, st, stderr, stdout, tt.want)
		}
	}
	if !strings.Contains(commas(plain), ",") || !strings.Contains(asJSON, ".") {
		t.Error("the machine has no number with a decimal sign")
	}
}

// commas returns the text with a comma in place of the point of each number,
// except in the name of a model, which is a text.
func commas(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if !strings.HasPrefix(line, "Model name:") {
			lines[i] = regexp.MustCompile(`(\d)\.(\d)`).ReplaceAllString(line, "$1,$2")
		}
	}
	return strings.Join(lines, "\n")
}
