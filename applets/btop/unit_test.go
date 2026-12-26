package btop

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
)

// TestDecode takes keys and acts of the mouse out of bytes.
func TestDecode(t *testing.T) {
	for _, tt := range []struct {
		in   string
		last bool
		want event
		n    int
	}{
		{"a", false, event{key: "a"}, 1},
		{"é", false, event{key: "é"}, 2},
		{"\xc3", false, event{}, 0},
		{"\xc3", true, event{}, 1},
		{"\xff", false, event{}, 1},
		{"\r", false, event{key: "enter"}, 1},
		{"\x03", false, event{key: "ctrl-c"}, 1},
		{"\x12", false, event{key: "ctrl-r"}, 1},
		{"\x7f", false, event{key: "backspace"}, 1},
		{"\x1b", false, event{}, 0},
		{"\x1b", true, event{key: "escape"}, 1},
		{"\x1bx", false, event{key: "escape"}, 1},
		{"\x1b\x1b[A", false, event{key: "escape"}, 1},
		{"\x1b[", false, event{}, 0},
		{"\x1b[", true, event{key: "escape"}, 1},
		{"\x1b[A", false, event{key: "up"}, 3},
		{"\x1bOB", false, event{key: "down"}, 3},
		{"\x1b[[A", false, event{key: "f1"}, 4},
		{"\x1b[12~z", false, event{key: "f2"}, 5},
		{"\x1b[3~", false, event{key: "delete"}, 4},
		{"\x1b[99~", false, event{}, 5},
		{"\x1b[<0;10;5M", false, event{"click", 9, 4}, 10},
		{"\x1b[<0;10;5m", false, event{}, 10},
		{"\x1b[<64;1;1M", false, event{"wheelup", 0, 0}, 10},
		{"\x1b[<65;1;1M", false, event{"wheeldown", 0, 0}, 10},
		{"\x1b[<0;1M", false, event{}, 7},
		{"\x1b[<x;1;1M", false, event{}, 4},
		{"\x1b[" + strings.Repeat("1", 60), false, event{}, maxSequence},
	} {
		if ev, n := decode([]byte(tt.in), tt.last); ev != tt.want || n != tt.n {
			t.Errorf("decode(%q, %v) = %+v, %d, want %+v, %d", tt.in, tt.last, ev, n, tt.want, tt.n)
		}
	}
}

// FuzzDecode checks that decode always goes on at the end of the input.
func FuzzDecode(f *testing.F) {
	f.Add([]byte("\x1b[<0;1;1Ma\x1b"))
	f.Fuzz(func(t *testing.T, b []byte) {
		for len(b) > 0 {
			_, n := decode(b, true)
			if n <= 0 || n > len(b) {
				t.Fatalf("decode took %d of %q", n, b)
			}
			b = b[n:]
		}
	})
}

// TestConfig reads a file, changes it and writes it.
func TestConfig(t *testing.T) {
	m := newMachine(t)
	inv, _ := m.invocation(nil)
	const p = "/home/ann/btop.conf"
	c := newConfig(inv, p)
	if err := c.read(); err != nil {
		t.Fatal(err)
	}
	if !c.changed {
		t.Error("a file that is not there does not count as changed")
	}
	m.write("home/ann/btop.conf", header+"\n\n#* A comment\ncolor_theme = \"x y.theme\"\nupdate_ms=50\nproc_tree = True\nvim_keys = maybe\n"+
		"proc_sorting=\"memory\"\nnew_option = \"later\"\nshown_boxes = \"cpu gpu0 proc\"\nshown_gpus = \"amd\"\nno value\n")
	if err := c.read(); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"color_theme": "x y.theme", "update_ms": "100", "proc_tree": "true", "vim_keys": "false", "proc_sorting": "memory",
		"shown_boxes": "cpu gpu0 proc", "shown_gpus": "amd", "net_auto": "true",
	} {
		if got := c.text(name); got != want {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
	if err := c.save(); err != nil {
		t.Fatal(err)
	}
	b, err := m.mem.ReadFile("home/ann/btop.conf")
	if err != nil {
		t.Fatal(err)
	}
	// What hail writes gives the same options, and keeps those that it does
	// not know.
	d := newConfig(inv, p)
	d.parse(string(b))
	if !maps.Equal(c.vals, d.vals) || !slices.Equal(d.unknown, []string{`new_option = "later"`}) || d.changed {
		t.Errorf("the file gives %v, unknown %q, changed %v", d.vals, d.unknown, d.changed)
	}
	// A file that is right stays as it is, and so does one that the options
	// protect.
	const text = header + "\nsave_config_on_exit = true\n"
	m.write("home/ann/btop.conf", text)
	if err := d.read(); err != nil {
		t.Fatal(err)
	}
	if err := d.save(); err != nil {
		t.Fatal(err)
	}
	d.set("save_config_on_exit", "false")
	if err := d.save(); err != nil {
		t.Fatal(err)
	}
	if b, _ := m.mem.ReadFile("home/ann/btop.conf"); string(b) != text {
		t.Errorf("the file is now %q", b)
	}
	for _, o := range options {
		if v, ok := o.check(o.def); !ok || v != o.def {
			t.Errorf("the default of %s is no value of it", o.name)
		}
		if d.set(o.name, "a\"b\n") {
			t.Errorf("%s takes a quote", o.name)
		}
	}
}

// TestPresets reads the option presets.
func TestPresets(t *testing.T) {
	list, ok := parsePresets(defaultPresets)
	if !ok || len(list) != 3 || len(list[0]) != 2 || list[0][0] != (place{"cpu", true, "default"}) {
		t.Errorf("the default gives %+v, %v", list, ok)
	}
	for _, s := range []string{"cpu", "cpu:2:default", "cpu:0:dots", "disk:0:tty", "cpu:0:tty:1", strings.Repeat("cpu:0:tty ", 10)} {
		if _, ok := parsePresets(s); ok {
			t.Errorf("%q is a list of presets", s)
		}
	}
	u := newUI(t, newMachine(t), 100, 30)
	for _, want := range []string{"cpu mem net proc", "cpu proc", "cpu mem net", "cpu net", "cpu mem net proc"} {
		u.act(event{key: "p"})
		if got := u.cfg.text("shown_boxes"); got != want {
			t.Errorf("p shows %q, want %q", got, want)
		}
	}
	u.act(event{key: "P"})
	if u.preset != 3 {
		t.Errorf("P goes to the preset %d", u.preset)
	}
	u.cfg.set("disable_presets", "All")
	u.act(event{key: "p"})
	if u.preset != 3 {
		t.Error("p takes a preset although disable_presets is All")
	}
}

// TestTheme reads a theme and lowers its colors.
func TestTheme(t *testing.T) {
	for s, want := range map[string][3]int{"#102030": {16, 32, 48}, "#80": {128, 128, 128}, "1 2 3": {1, 2, 3}, " #fff000 ": {255, 240, 0}} {
		if got, ok := parseColor(s); !ok || got != want {
			t.Errorf("parseColor(%q) = %v, %v", s, got, ok)
		}
	}
	for _, s := range []string{"", "#12345", "#xyzxyz", "1 2", "1 2 256", "red", "-1 0 0"} {
		if _, ok := parseColor(s); ok {
			t.Errorf("parseColor(%q) gives a color", s)
		}
	}
	for _, tt := range []struct {
		rgb  [3]int
		d    depth
		want color
	}{
		{[3]int{1, 2, 3}, depthTrue, kindTrue | 0x010203},
		{[3]int{255, 0, 0}, depth256, kind256 | 196},
		{[3]int{0, 0, 0}, depth256, kind256 | 16},
		{[3]int{118, 118, 118}, depth256, kind256 | 243},
		{[3]int{250, 90, 90}, depth16, kind16 | 9},
		{[3]int{3, 3, 3}, depth16, kind16},
	} {
		if got := lower(tt.rgb, tt.d); got != tt.want {
			t.Errorf("lower(%v, %d) = %#x, want %#x", tt.rgb, tt.d, got, tt.want)
		}
	}
	m := newMachine(t)
	inv, _ := m.invocation(nil)
	m.write("themes/one.theme", "# a theme\ntheme[main_bg]=\"#000000\"\ntheme[main_fg]=\"#111111\"\ntheme[cpu_start]=\"#000000\"\ntheme[cpu_mid]=\"\"\ntheme[cpu_end]=\"#646464\"\ntheme[used_start]='#0a0a0a'\nbroken[\ntheme[title\n")
	m.write("themes/note.txt", "")
	dirs := []string{"/nosuch", "/themes"}
	if got := themes(inv, dirs); !slices.Equal(got, []string{"Default", "TTY", "one.theme"}) {
		t.Errorf("themes gives %q", got)
	}
	for _, name := range []string{"one", "one.theme", "/themes/one.theme", "/old/place/one.theme"} {
		th, err := loadTheme(inv, name, dirs, depthTrue)
		if err != nil {
			t.Fatal(err)
		}
		if g := th.grads["cpu"]; th.one["main_fg"] != kindTrue|0x111111 || g.at(0) != kindTrue || g.at(50) != kindTrue|0x323232 || g.at(100) != kindTrue|0x646464 || g.at(500) != g.at(100) || g.at(-1) != g.at(0) {
			t.Errorf("%s gives the colors %#x %#x %#x", name, g.at(0), g.at(50), g.at(100))
		}
		if th.one["title"] != lower([3]int{0xf2, 0xf4, 0xf7}, depthTrue) {
			t.Error("a color that the theme lacks is not that of the default")
		}
	}
	th, err := loadTheme(inv, "nosuch", dirs, depth16)
	if err == nil || th == nil || th.name != "Default" {
		t.Errorf("a theme that is not there gives %v", err)
	}
	for k, v := range defaultTheme {
		if _, ok := parseColor(v); !ok {
			t.Errorf("the default theme has the color %q for %s", v, k)
		}
		if _, ok := ttyTheme[k]; !ok && !strings.HasSuffix(k, "_mid") {
			t.Errorf("the theme TTY lacks %s", k)
		}
	}
	for _, tt := range []struct {
		term, colorterm string
		want            depth
	}{{"xterm", "", depth16}, {"xterm-256color", "", depth256}, {"xterm", "truecolor", depthTrue}, {"xterm-direct", "", depthTrue}, {"linux", "", depth16}} {
		if got := depthOf(tt.term, tt.colorterm); got != tt.want {
			t.Errorf("depthOf(%q, %q) = %d", tt.term, tt.colorterm, got)
		}
	}
}

// TestUnits writes sizes.
func TestUnits(t *testing.T) {
	for _, tt := range []struct {
		v                      float64
		size, short, ten, bits string
	}{
		{0, "0 Byte", "0B", "0 Byte", "0 bitps"},
		{999, "999 Byte", "999B", "999 Byte", "999 bitps"},
		{1000, "0.98 KiB", "1.0K", "1.00 KB", "0.98 Kibps"},
		{5.14 * (1 << 30), "5.14 GiB", "5.1G", "5.52 GB", "5.14 Gibps"},
		{46.9 * (1 << 30), "46.9 GiB", "47G", "50.4 GB", "46.9 Gibps"},
		{1023 * (1 << 20), "1.00 GiB", "1.0G", "1.07 GB", "1.00 Gibps"},
	} {
		if got := (units{}).size(tt.v); got != tt.size {
			t.Errorf("size(%v) = %q, want %q", tt.v, got, tt.size)
		}
		if got := (units{}).short(tt.v); got != tt.short {
			t.Errorf("short(%v) = %q, want %q", tt.v, got, tt.short)
		}
		if got := (units{ten: true}).size(tt.v); got != tt.ten {
			t.Errorf("size(%v) by 1000 = %q, want %q", tt.v, got, tt.ten)
		}
		if got := (units{}).bits(tt.v); got != tt.bits {
			t.Errorf("bits(%v) = %q, want %q", tt.v, got, tt.bits)
		}
	}
	for v, want := range map[float64]float64{10 << 10: 10 << 10, 10<<10 + 1: 20 << 10, 501 << 10: 1 << 20, 3 << 20: 5 << 20} {
		if got := (units{}).roundTop(v); got != want {
			t.Errorf("roundTop(%v) = %v, want %v", v, got, want)
		}
	}
}

// TestDevice finds the counters of the device of a mount.
func TestDevice(t *testing.T) {
	m := newMachine(t)
	inv, _ := m.invocation(nil)
	m.write("dev/mapper/x", "")
	if err := m.mem.Symlink("../dm-3", "dev/mapper/root"); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ source, disks, want string }{
		{"/dev/sda2", "sda sda2", "sda2"},
		{"/dev/mapper/root", "dm-3", "dm-3"},
		{"/dev/ada0p2", "ada0 cd0", "ada0"},
		{"/dev/nda0s1a", "nda0", "nda0"},
		{"/dev/wd0a", "wd0", "wd0"},
		{"/dev/sd1a", "sd1 sd0", "sd1"},
		{"/dev/nvme0n1p1", "nvme0n1", "nvme0n1"},
		{"/dev/ada1p2", "ada0", ""},
		{"zroot/ROOT", "ada0", ""},
		{"C:", "C: D:", "C:"},
	} {
		all := make(map[string]applet.DiskCounter)
		for _, d := range strings.Fields(tt.disks) {
			all[d] = applet.DiskCounter{Name: d}
		}
		if got := newCollector(inv, newConfig(inv, "")).device(tt.source, all); got != tt.want {
			t.Errorf("device(%q) with %q = %q, want %q", tt.source, tt.disks, got, tt.want)
		}
	}
}

// TestDisks chooses the file systems.
func TestDisks(t *testing.T) {
	for _, tt := range []struct {
		set  []string
		want string
	}{
		{nil, "/|/srv/data store"},
		{[]string{"disks_filter=/"}, "/"},
		{[]string{"disks_filter=exclude=/"}, "/srv/data store"},
		{[]string{"use_fstab=false"}, "/|/srv/data store"},
		{[]string{"use_fstab=false", "only_physical=false"}, "/|/proc|/srv/data store|/tmp"},
	} {
		m := newMachine(t)
		m.write("tmp/x", "")
		u := newUI(t, m, 100, 30, tt.set...)
		if got := strings.Join(u.c.disks.order, "|"); got != tt.want {
			t.Errorf("%q shows %q, want %q", tt.set, got, tt.want)
		}
	}
	// NetBSD names the file systems of the kernel in its table.
	m := newMachine(t)
	m.write("etc/fstab", "/dev/dk1 / ffs rw 1 1\nprocfs /proc procfs rw\n")
	u := newUI(t, m, 100, 30)
	if got := strings.Join(u.c.disks.order, "|"); got != "/" {
		t.Errorf("a table with /proc shows %q", got)
	}
}

// pids returns the numbers of the list.
func pids(u *ui) []int {
	var list []int
	for _, p := range u.c.procs.list {
		list = append(list, p.pid)
	}
	return list
}

// TestList sorts and filters the processes.
func TestList(t *testing.T) {
	for _, tt := range []struct {
		set    []string
		filter string
		want   []int
	}{
		{nil, "", []int{513, 514, 1200, 900, 512, 17, 1, 2, 300, 410}},
		{[]string{"proc_sorting=cpu direct", "proc_reversed=true"}, "", []int{1, 2, 300, 410, 17, 512, 900, 1200, 514, 513}},
		{[]string{"proc_sorting=pid"}, "", []int{1, 2, 17, 300, 410, 512, 513, 514, 900, 1200}},
		{[]string{"proc_sorting=memory"}, "S", []int{1200, 900, 1, 300, 410, 2}[:0]},
		{[]string{"proc_sorting=program"}, "ann", []int{410, 513, 514, 512, 1200}},
		{[]string{"proc_sorting=threads"}, "postgres", []int{900}},
		{[]string{"proc_filter_kernel=true", "proc_sorting=pid"}, "", []int{1, 300, 410, 512, 513, 514, 900, 1200}},
		{nil, "CC1", []int{513, 514}},
		{nil, "!^cc1$", []int{513, 514}},
		{nil, "![", nil},
		{[]string{"proc_tree=true", "proc_sorting=pid"}, "", []int{1, 300, 410, 512, 513, 514, 900, 1200, 2, 17}},
		{[]string{"proc_tree=true", "proc_sorting=pid"}, "make", []int{512, 513, 514}},
	} {
		u := newUI(t, newMachine(t), 100, 30, tt.set...)
		u.c.procs.filter = tt.filter
		u.c.arrange()
		if tt.filter == "S" {
			// Any letter of the name, the command line or the user counts,
			// in each case.
			for _, p := range u.c.procs.list {
				if !strings.Contains(strings.ToLower(p.name+p.command+p.user), "s") {
					t.Errorf("the filter finds %+v", p)
				}
			}
			continue
		}
		if got := pids(u); !slices.Equal(got, tt.want) {
			t.Errorf("%q with the filter %q gives %v, want %v", tt.set, tt.filter, got, tt.want)
		}
	}
}

// TestPage finds the size of a page.
func TestPage(t *testing.T) {
	for _, tt := range []struct {
		size, pages uint64
		want        float64
	}{
		{8000 << 10, 2000, 4096}, {7900 << 10, 2000, 4096}, {32000 << 10, 2000, 16384}, {130000 << 10, 2000, 65536},
		{640 << 10, 10, 4096}, {0, 2000, 4096}, {1 << 40, 2000, 4096},
	} {
		c := &collector{}
		c.procs.page = 4096
		if c.learnPage(tt.size, tt.pages); c.procs.page != tt.want {
			t.Errorf("%d bytes in %d pages give a page of %v", tt.size, tt.pages, c.procs.page)
		}
	}
}

// TestNoLoad hides the load of a system that has none.
func TestNoLoad(t *testing.T) {
	m := newMachine(t)
	u := newUI(t, m, 100, 30)
	u.inv.Host.Counters = noLoad{u.inv.Host.Counters}
	m.step(2e9)
	u.c.sample()
	u.draw()
	if strings.Contains(u.cv.text(), "Load") {
		t.Errorf("the load shows:\n%s", u.cv.text())
	}
}

// noLoad is a part Counters that says that the system has no load average.
type noLoad struct{ applet.Counters }

func (c noLoad) Machine() (applet.Machine, error) {
	m, err := c.Counters.Machine()
	m.NoLoad = true
	return m, err
}

// TestTree checks a circle of parents, and the sums of a closed branch.
func TestTree(t *testing.T) {
	m := newMachine(t)
	m.procs[600] = &fake{601, "a", "a", 0, 0, 1, 1}
	m.procs[601] = &fake{600, "b", "b", 0, 0, 1, 1}
	m.procs[602] = &fake{602, "c", "c", 0, 0, 1, 1}
	u := newUI(t, m, 100, 30, "proc_tree=true", "proc_tree_auto_collapse=2")
	if n := len(u.c.procs.closed); n != 2 {
		t.Errorf("%d branches are closed: %v", n, u.c.procs.closed)
	}
	u.act(event{key: "E"})
	u.act(event{key: "E"})
	if n := len(u.c.procs.closed); n != 0 {
		t.Errorf("E leaves %d branches closed", n)
	}
	if n := len(u.c.procs.list); n != 13 {
		t.Errorf("the tree shows %d processes", n)
	}
	p := u.c.procs.all[512]
	u.selected = slices.Index(u.c.procs.list, p)
	u.act(event{key: " "})
	if want := p.cpu + u.c.procs.all[513].cpu + u.c.procs.all[514].cpu; p.sumCPU != want || len(u.c.procs.list) != 11 {
		t.Errorf("the closed branch has the use %v of %v, and the list %d processes", p.sumCPU, want, len(u.c.procs.list))
	}
}

// TestPause keeps the list while processes come and go.
func TestPause(t *testing.T) {
	m := newMachine(t)
	u := newUI(t, m, 100, 30)
	u.act(event{key: "u"})
	before := pids(u)
	delete(m.procs, 513)
	if err := removeAll(m, "proc/513"); err != nil {
		t.Fatal(err)
	}
	m.procs[2000] = &fake{1, "new", "new", 0, 99, 1, 1}
	m.step(1e9)
	u.c.sample()
	if got := pids(u); !slices.Equal(got, before) {
		t.Errorf("the list is %v, was %v", got, before)
	}
	if p := u.c.procs.all[513]; p == nil || !p.dead || p.cpu != 0 {
		t.Errorf("the process that ended is %+v", p)
	}
	u.draw()
	u.selected = slices.Index(before, 513)
	u.act(event{key: "k"})
	u.act(event{key: "y"})
	if n, ok := u.menu.(*note); !ok || !strings.Contains(n.lines[0], "ended") || len(m.kills) > 0 {
		t.Errorf("a signal to a process that ended gives %+v, and sent %q", u.menu, m.kills)
	}
	u.menu = nil
	u.act(event{key: "u"})
	u.c.sample()
	if got := pids(u); slices.Contains(got, 513) || !slices.Contains(got, 2000) {
		t.Errorf("the list after the pause is %v", got)
	}
}

// removeAll removes the files of the folder dir, and dir.
func removeAll(m *machine, dir string) error {
	entries, err := m.mem.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := m.mem.Remove(dir + "/" + e.Name()); err != nil {
			return err
		}
	}
	return m.mem.Remove(dir)
}

// TestOptions changes options through the menu.
func TestOptions(t *testing.T) {
	m := newMachine(t)
	u := newUI(t, m, 100, 30)
	keys := func(keys ...string) {
		for _, k := range keys {
			u.act(event{key: k})
			u.draw()
		}
	}
	keys("o", "down", "enter")
	if u.cfg.on("theme_background") || u.cv.base.bg != 0 {
		t.Error("the menu does not turn off theme_background")
	}
	keys("end", "home", "right")
	if got := u.cfg.text("color_theme"); got != "TTY" || u.theme.name != "TTY" {
		t.Errorf("the theme is %q, and %q in use", got, u.theme.name)
	}
	keys("5", "down", "right")
	if got := u.cfg.text("proc_sorting"); got != "cpu direct" {
		t.Errorf("proc_sorting is %q", got)
	}
	keys("2")
	om := u.menu.(*optionsMenu)
	om.at = slices.IndexFunc(om.options(), func(o option) bool { return o.name == "custom_cpu_name" })
	keys("enter", "M", "y", "\x1b", "x", "backspace", "enter")
	if got := u.cfg.text("custom_cpu_name"); got != "My" {
		t.Errorf("custom_cpu_name is %q", got)
	}
	keys("escape")
	if u.menu != nil {
		t.Error("Escape does not close the menu")
	}
	if !strings.Contains(u.cv.text(), "┐My┌") {
		t.Errorf("the name does not show:\n%s", u.cv.text())
	}
	u.cfg.set("vim_keys", "true")
	keys("j", "j", "k")
	if u.selected != 0 || u.menu != nil {
		t.Errorf("the keys of vim chose %d", u.selected)
	}
	keys("K")
	if _, ok := u.menu.(*ask); !ok {
		t.Error("K does not ask for a signal")
	}
}

// TestPrintable replaces what changes the terminal.
func TestPrintable(t *testing.T) {
	c := &canvas{}
	c.resize(12, 1)
	c.put(0, 0, 12, "a\x1b\u009b\u202e\u0301\u200b漢\xff", style{})
	if got := c.text(); got != "a.....漢.\n" {
		t.Errorf("put gives %q", got)
	}
	// A wide character that loses a half leaves no half behind.
	c.put(7, 0, 1, "x", style{})
	if got := c.text(); got != "a..... x.\n" {
		t.Errorf("a character over a half gives %q", got)
	}
	c.put(11, 0, 2, "漢", style{})
	c.put(-1, 0, 2, "漢", style{})
}

// TestConsole tells the consoles of the systems from other terminals.
func TestConsole(t *testing.T) {
	for name, want := range map[string]bool{
		"/dev/tty1": true, "/dev/ttyv0": true, "/dev/ttyC0": true, "/dev/ttyE1": true,
		"/dev/pts/1": false, "/dev/ttys003": false, "/dev/ttyp0": false, "/dev/tty": false, "": false,
	} {
		if got := isConsole(name); got != want {
			t.Errorf("isConsole(%q) = %v", name, got)
		}
	}
}
