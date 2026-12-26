package btop

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

var update = flag.Bool("update", false, "write the screens in testdata again")

// TestMain lets the test binary start the children of a test (D6).
func TestMain(m *testing.M) {
	proc.RunStarter(os.Args)
	os.Exit(m.Run())
}

// TestGolden runs the cases of btop and compares the answers with btop
// 1.4.8.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Btop)
}

// wait is how long a test waits for the applet.
const wait = 20 * time.Second

// clock is a clock that moves only when the test moves it.
type clock struct {
	mu    sync.Mutex
	now   time.Time
	moved chan struct{}
}

func newClock() *clock {
	return &clock{now: time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC), moved: make(chan struct{})}
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	close(c.moved)
	c.moved = make(chan struct{})
}

func (c *clock) Sleep(ctx context.Context, d time.Duration) error {
	end := c.Now().Add(d)
	for {
		c.mu.Lock()
		now, moved := c.now, c.moved
		c.mu.Unlock()
		if !now.Before(end) {
			return nil
		}
		select {
		case <-moved:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// machine is a system in memory, whose counters grow with each step.
type machine struct {
	t     testing.TB
	mem   *vfs.Mem
	clock *clock
	n     int
	// laptop gives the machine a battery and sensors at the next step.
	laptop bool
	// busy holds the ticks of each processor, and sent the bytes that went
	// out.
	busy [4]int
	sent uint64
	// procs holds the processes, by their number.
	procs map[int]*fake

	mu    sync.Mutex
	kills []string
	nices []string
	// killErr is what a signal gives.
	killErr error
}

// fake is a process of machine. Each step gives it load ticks.
type fake struct {
	ppid             int
	name, args       string
	uid, load, pages int
	threads          int
}

// newMachine returns a system of four processors, two disks and three
// interfaces.
func newMachine(t testing.TB) *machine {
	m := &machine{t: t, mem: vfs.NewMem(), clock: newClock(), procs: map[int]*fake{
		1:    {0, "init", "/sbin/init", 0, 0, 2000, 1},
		2:    {0, "kthreadd", "", 0, 0, 0, 1},
		17:   {2, "kworker/0:1", "", 0, 1, 0, 1},
		300:  {1, "sshd", "sshd: /usr/bin/sshd -D", 0, 0, 1500, 1},
		410:  {300, "bash", "-bash", 1000, 0, 1200, 1},
		512:  {410, "make", "make -j4 all", 1000, 2, 3000, 1},
		513:  {512, "cc1", "/usr/lib/cc1 -O2 main.c", 1000, 180, 60000, 1},
		514:  {512, "cc1", "/usr/lib/cc1 -O2 util.c", 1000, 90, 50000, 1},
		900:  {1, "postgres", "/usr/bin/postgres -D /var/lib/data", 70, 12, 150000, 8},
		1200: {1, "web content", "/opt/browser --type=content --channel=3", 1000, 30, 400000, 42},
	}}
	m.write("etc/passwd", "root:x:0:0:root:/root:/bin/sh\nann:x:1000:1000::/home/ann:/bin/sh\npostgres:x:70:70::/:/bin/sh\n")
	m.write("etc/fstab", "# a comment\n/dev/sda2 / ext4 rw 0 1\n/dev/sdb1 /srv/data\\040store xfs rw 0 2\n/dev/sda3 none swap sw 0 0\n")
	m.write("proc/self/mounts", "/dev/sda2 / ext4 rw 0 0\nproc /proc proc rw 0 0\n/dev/sdb1 /srv/data\\040store xfs rw 0 0\nhost:/x /mnt/net nfs4 rw 0 0\ntmpfs /tmp tmpfs rw 0 0\n")
	m.write("proc/filesystems", "nodev\tproc\nnodev\ttmpfs\n\text4\n\txfs\nnodev\tnfs4\n")
	m.write("srv/data store/x", "")
	m.write("home/ann/x", "")
	m.write("proc/meminfo", "MemTotal:       16777216 kB\nMemFree:         4194304 kB\nMemAvailable:   10485760 kB\nCached:          6291456 kB\nSwapTotal:       8388608 kB\nSwapFree:        6291456 kB\n")
	m.write("proc/cpuinfo", "processor\t: 0\nmodel name\t: Example(R) Core(TM) X9 CPU @ 3.00GHz\ncpu MHz\t\t: 3000.000\n")
	m.step(0)
	return m
}

// write writes the file name.
func (m *machine) write(name, data string) {
	m.t.Helper()
	dir := ""
	for _, d := range strings.Split(path.Dir(name), "/") {
		dir = path.Join(dir, d)
		_ = m.mem.Mkdir(dir, 0o755)
	}
	f, err := vfs.OpenFile(m.mem, name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o644)
	if err != nil {
		m.t.Fatal(err)
	}
	if _, err := f.Write([]byte(data)); err != nil {
		m.t.Fatal(err)
	}
	f.Close()
}

// step moves the clock by d and the counters by one second of work.
func (m *machine) step(d time.Duration) {
	m.n++
	n := m.n
	var stat strings.Builder
	line := func(name string, i, busy int) {
		m.busy[i] += busy
		fmt.Fprintf(&stat, "%s %d 0 %d %d 0 0 0 0 0 0\n", name, 1000+m.busy[i]*3/4, 500+m.busy[i]/4, 100000+n*100-m.busy[i])
	}
	loads := []int{90 - 10*(n%3), 45, 20 + 5*(n%4), 2}
	m.sent += uint64(20000 + 7000*(n%3))
	fmt.Fprintf(&stat, "cpu %d 0 %d %d 0 0 0 0 0 0\n", 4000+n*120, 2000+n*40, 400000+n*240)
	for i, l := range loads {
		line("cpu"+strconv.Itoa(i), i, l)
	}
	m.write("proc/stat", stat.String())
	m.write("proc/uptime", fmt.Sprintf("%d.00 0.00\n", 180000+n))
	m.write("proc/loadavg", "1.50 0.75 0.25 3/200 1300\n")
	m.write("proc/diskstats", fmt.Sprintf("8 2 sda2 0 0 %d 0 0 0 %d 0 0 %d 0\n8 17 sdb1 0 0 0 0 0 0 0 0 0 0 0\n", n*4096, n*20480, n*350))
	for pid, p := range m.procs {
		dir := "proc/" + strconv.Itoa(pid) + "/"
		m.write(dir+"stat", fmt.Sprintf("%d (%s) S %d 1 1 0 -1 0 0 0 0 0 %d %d 0 0 20 0 %d 0 %d 1000 %d 0\n",
			pid, p.name, p.ppid, n*p.load/2, n*p.load-n*p.load/2, p.threads, 100*pid, p.pages))
		m.write(dir+"status", fmt.Sprintf("Name:\t%s\nUid:\t%d\t%d\t%d\t%d\n", p.name, p.uid, p.uid, p.uid, p.uid))
		m.write(dir+"cmdline", strings.ReplaceAll(p.args, " ", "\x00"))
		m.write(dir+"io", fmt.Sprintf("read_bytes: %d\nwrite_bytes: 4096\n", n*1<<20))
	}
	if m.laptop {
		m.write("sys/class/power_supply/BAT0/type", "Battery\n")
		m.write("sys/class/power_supply/BAT0/status", "Discharging\n")
		m.write("sys/class/power_supply/BAT0/capacity", "40\n")
		m.write("sys/class/power_supply/BAT0/energy_now", "20000000\n")
		m.write("sys/class/power_supply/BAT0/power_now", "10000000\n")
		m.write("sys/class/hwmon/hwmon1/name", "coretemp\n")
		m.write("sys/class/hwmon/hwmon1/temp1_label", "Package id 0\n")
		m.write("sys/class/hwmon/hwmon1/temp1_crit", "100000\n")
		m.write("sys/class/hwmon/hwmon1/temp1_input", fmt.Sprintf("%d\n", 40000+m.n*2000))
		for i := range 4 {
			f := fmt.Sprintf("sys/class/hwmon/hwmon1/temp%d_", i+2)
			m.write(f+"label", fmt.Sprintf("Core %d\n", i))
			m.write(f+"input", fmt.Sprintf("%d\n", 38000+m.n*2000+i*1000))
		}
	}
	m.clock.advance(d)
}

// Kill and SetPriority record what the applet asks for.
func (m *machine) Kill(pid int, sig syscall.Signal) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.kills = append(m.kills, fmt.Sprintf("%d %d", pid, int(sig)))
	return m.killErr
}

func (m *machine) Priority(int, int) (int, error) { return 0, nil }

func (m *machine) SetPriority(which, who, prio int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nices = append(m.nices, fmt.Sprintf("%d %d %d", which, who, prio))
	return nil
}

// netConfig lists the interfaces of a machine.
type netConfig struct {
	applet.NetConfig
	m *machine
}

func (c netConfig) Dump(kind applet.NetKind, _ int) (*applet.NetObjects, error) {
	n := uint64(c.m.n)
	if kind == applet.NetAddrs {
		return &applet.NetObjects{Addrs: []applet.Addr{
			{Index: 1, Local: netip.MustParseAddr("127.0.0.1")}, {Index: 2, Local: netip.MustParseAddr("192.0.2.15")},
		}}, nil
	}
	return &applet.NetObjects{Links: []applet.Link{
		{Index: 1, Name: "lo", Flags: 0x49, Stats: &applet.LinkStats{RxBytes: 10, TxBytes: 10}},
		{Index: 2, Name: "eth0", Flags: 0x1043, Stats: &applet.LinkStats{RxBytes: 5<<30 + n*150000, TxBytes: 1<<30 + c.m.sent}},
		{Index: 3, Name: "wlan0", Flags: 0x1003, Stats: &applet.LinkStats{}},
	}}, nil
}

// invocation returns an invocation of btop on m with the terminal con, or
// without a terminal.
func (m *machine) invocation(con *applettest.Console, args ...string) (*applet.Invocation, *bytes.Buffer) {
	var stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"btop"}, args...), Stdin: strings.NewReader(""), Stdout: &bytes.Buffer{}, Stderr: &stderr,
		FS: m.mem, Dir: "/", Env: applet.Environ{"LC_ALL=C.UTF-8", "TZ=UTC", "TERM=xterm-256color", "COLORTERM=truecolor", "HOME=/home/ann"},
		Host: applet.Host{
			Procs: &applet.FileProcs{FS: m.mem}, Clock: m.clock, Signals: m, Priority: m,
			Counters: &applet.FileCounters{FS: m.mem, Net: netConfig{m: m}},
			Users:    &applet.FileUsers{FS: m.mem, Process: &applet.IDs{UID: 1000, EUID: 1000}},
		},
	}
	if con != nil {
		inv.Stdin, inv.Stdout, inv.Host.Terms = con, con, con.Terms
	}
	return inv, &stderr
}

// newUI returns an ui on m of w columns and h rows, without a session, after
// some samples. set changes the options before the first one.
func newUI(t testing.TB, m *machine, w, h int, set ...string) *ui {
	t.Helper()
	inv, _ := m.invocation(nil)
	cfg := newConfig(inv, "")
	for _, s := range set {
		name, v, _ := strings.Cut(s, "=")
		if !cfg.set(name, v) {
			t.Fatalf("the option %s does not take %q", name, v)
		}
	}
	u := &ui{inv: inv, cfg: cfg, c: newCollector(inv, cfg), out: &bytes.Buffer{}, selected: -1, preset: -1, colors: depthTrue, zone: time.UTC}
	if err := u.look(); err != nil {
		t.Fatal(err)
	}
	u.resize(applet.WinSize{Rows: uint16(h), Cols: uint16(w)})
	for range 12 {
		u.c.sample()
		m.step(time.Second)
	}
	return u
}

// text returns the characters of the canvas, without the blanks at the end
// of the rows.
func (c *canvas) text() string {
	var b strings.Builder
	for y := range c.h {
		var line strings.Builder
		for _, cl := range c.cells[y*c.w : (y+1)*c.w] {
			if cl.r != 0 {
				line.WriteRune(cl.r)
			}
		}
		b.WriteString(strings.TrimRight(line.String(), " ") + "\n")
	}
	return b.String()
}

// TestScreens compares whole frames with the files in testdata.
func TestScreens(t *testing.T) {
	keys := func(keys ...string) func(u *ui) {
		return func(u *ui) {
			for _, k := range keys {
				u.act(event{key: k})
			}
		}
	}
	for _, tt := range []struct {
		name string
		w, h int
		set  []string
		do   func(u *ui)
	}{
		{"80x24", 80, 24, nil, nil},
		{"100x30", 100, 30, nil, nil},
		{"120x40", 120, 40, nil, nil},
		{"200x60", 200, 60, nil, nil},
		{"small", 60, 20, nil, nil},
		{"tiny", 9, 3, nil, nil},
		{"none", 60, 12, []string{"shown_boxes="}, nil},
		{"block", 100, 30, []string{"graph_symbol=block", "rounded_corners=false"}, nil},
		{"tty", 100, 30, []string{"force_tty=true"}, nil},
		{"preset1", 100, 30, nil, keys("p", "p")},
		{"left", 100, 30, []string{"cpu_bottom=true", "proc_left=true", "mem_below_net=true"}, nil},
		{"tree", 120, 40, nil, keys("e")},
		{"closed", 120, 40, nil, keys("e", "end", "up", "up", "up", "up", " ")},
		{"details", 120, 40, nil, keys("down", "enter")},
		{"io", 120, 40, nil, keys("i")},
		{"nodisks", 100, 30, []string{"show_disks=false", "mem_graphs=false"}, nil},
		{"filter", 100, 30, nil, keys("f", "c", "c", "1")},
		{"menu", 100, 30, nil, keys("m")},
		{"help", 100, 30, nil, keys("h")},
		{"options", 100, 30, nil, keys("o", "down", "down")},
		{"signals", 100, 30, nil, keys("down", "s")},
		{"kill", 100, 30, nil, keys("down", "k")},
		{"nice", 100, 30, nil, keys("down", "N", "up")},
		{"laptop", 120, 40, nil, nil},
		{"laptop80", 80, 24, []string{"temp_scale=fahrenheit"}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.name == "signals" && runtime.GOOS != "linux" {
				t.Skip("the system numbers the signals in its own way")
			}
			m := newMachine(t)
			m.laptop = strings.HasPrefix(tt.name, "laptop")
			u := newUI(t, m, tt.w, tt.h, tt.set...)
			if tt.do != nil {
				u.draw()
				tt.do(u)
			}
			u.draw()
			got := u.cv.text()
			name := filepath.Join("testdata", tt.name+".txt")
			if *update {
				if err := os.WriteFile(name, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			if w := strings.ReplaceAll(string(want), "\r\n", "\n"); got != w {
				t.Errorf("got:\n%s\nwant:\n%s", got, w)
			}
		})
	}
}

// TestSizes draws every frame and menu at many sizes, also very small ones.
func TestSizes(t *testing.T) {
	m := newMachine(t)
	for _, set := range [][]string{
		nil, {"force_tty=true", "proc_tree=true"}, {"shown_boxes=cpu"}, {"shown_boxes=mem net", "io_mode=true"}, {"shown_boxes=proc", "proc_per_core=true"},
		{"cpu_single_graph=true", "show_disks=false", "swap_disk=false", "base_10_sizes=true", "net_auto=false"},
	} {
		u := newUI(t, m, 80, 24, set...)
		menus := []menu{nil, &mainMenu{}, &helpMenu{top: 5}, &optionsMenu{tab: 1, at: 3}, &optionsMenu{editing: true, input: "x"},
			newSignalMenu(target{pid: 1}), &ask{sig: 9}, &niceMenu{}, &note{"error", []string{"a", "b"}}}
		for w := 1; w <= 240; w += 1 + w/12 {
			for h := 1; h <= 90; h += 1 + h/12 {
				u.resize(applet.WinSize{Rows: uint16(h), Cols: uint16(w)})
				u.menu = menus[(w+h)%len(menus)]
				u.c.procs.detail = nil
				if h%2 == 0 {
					u.c.procs.detail = &detail{pid: 513, p: u.c.procs.all[513]}
				}
				u.draw()
			}
		}
	}
}

// terminal is a model of a terminal that takes what btop sends.
type terminal struct {
	w, h, x, y int
	cells      []cell
	st         style
	alt, mouse bool
	hidden     bool
	// writes counts the characters.
	writes int
}

// feed takes the output s.
func (v *terminal) feed(t testing.TB, s string) {
	t.Helper()
	for len(s) > 0 {
		if s[0] != 0x1b {
			r := []rune(s)[0]
			if r < ' ' || r == 0x7f || r >= 0x80 && r < 0xa0 {
				t.Fatalf("the output has the control character %#x", r)
			}
			n := width(string(r))
			if v.x >= v.w || v.y >= v.h {
				t.Fatalf("the character %q is at %d,%d outside of %dx%d", r, v.x, v.y, v.w, v.h)
			}
			v.cells[v.y*v.w+v.x] = cell{r, v.st}
			if n == 2 {
				v.cells[v.y*v.w+v.x+1] = cell{0, v.st}
			}
			v.x += n
			v.writes++
			s = s[len(string(r)):]
			continue
		}
		end := strings.IndexFunc(s[2:], func(r rune) bool { return r >= 0x40 && r <= 0x7e }) + 3
		seq := s[1:end]
		s = s[end:]
		args := strings.Split(strings.TrimLeft(seq[1:len(seq)-1], "?"), ";")
		num := func(i int) int { n, _ := strconv.Atoi(args[i]); return n }
		switch c := seq[len(seq)-1]; {
		case c == 'H':
			v.y, v.x = num(0)-1, num(1)-1
		case c == 'J':
			v.cells = make([]cell, v.w*v.h)
		case c == 'm':
			v.sgr(args, num)
		case seq == "[?1049h" || seq == "[?1049l":
			v.alt = c == 'h'
		case seq == "[?25h" || seq == "[?25l":
			v.hidden = c == 'l'
		case seq == "[?1000h" || seq == "[?1000l":
			v.mouse = c == 'h'
		case seq == "[?1006h" || seq == "[?1006l" || seq == "[?2026h" || seq == "[?2026l":
		default:
			t.Fatalf("the output has the unknown sequence %q", seq)
		}
	}
}

// sgr takes the colors.
func (v *terminal) sgr(args []string, num func(int) int) {
	for i := 0; i < len(args); i++ {
		n := num(i)
		take := func() color {
			i += 2
			if num(i-1) == 5 {
				return color(kind256 | num(i))
			}
			i += 2
			return color(kindTrue | num(i-2)<<16 | num(i-1)<<8 | num(i))
		}
		switch {
		case n == 0:
			v.st = style{}
		case n == 1:
			v.st.attr |= bold
		case n == 9:
			v.st.attr |= strike
		case n == 38:
			v.st.fg = take()
		case n == 48:
			v.st.bg = take()
		case n >= 90 && n < 98:
			v.st.fg = color(kind16 | n - 82)
		case n >= 100:
			v.st.bg = color(kind16 | n - 92)
		case n >= 40:
			v.st.bg = color(kind16 | n - 40)
		case n >= 30:
			v.st.fg = color(kind16 | n - 30)
		}
	}
}

// TestFrames checks that the changes that btop sends give the same screen as
// the whole frame, and that they are small.
func TestFrames(t *testing.T) {
	for _, d := range []depth{depthTrue, depth256, depth16} {
		m := newMachine(t)
		m.procs[77] = &fake{1, "漢字 b\u0301 \x1b[31m\u202e", "a\tb 漢字漢字漢字漢字漢字漢字漢字漢字漢字漢字漢字", 1000, 400, 1 << 20, 1}
		u := newUI(t, m, 120, 40)
		u.colors = d
		if err := u.look(); err != nil {
			t.Fatal(err)
		}
		u.cv.resize(120, 40)
		v := &terminal{w: 120, h: 40}
		compare := func(what string) int {
			t.Helper()
			out := u.out.(*bytes.Buffer)
			out.Reset()
			u.draw()
			s := out.String()
			v.writes = 0
			v.feed(t, s)
			for i, c := range u.cv.cells {
				if v.cells[i] != c {
					t.Fatalf("depth %d, %s: the cell %d,%d is %+v, want %+v", d, what, i%120, i/120, v.cells[i], c)
				}
			}
			return len(s)
		}
		whole := compare("the first frame")
		if n := compare("the same frame"); n != 0 {
			t.Errorf("depth %d: the same frame again sends %d bytes", d, n)
		}
		for i := range 5 {
			u.c.sample()
			m.step(time.Second)
			if n := compare("frame " + strconv.Itoa(i)); n == 0 || n > whole/2 {
				t.Errorf("depth %d: the frame %d sends %d bytes, and the whole one %d", d, i, n, whole)
			}
		}
		u.act(event{key: "down"})
		if n := compare("a key"); n == 0 || n > whole/8 {
			t.Errorf("depth %d: a move of the selection sends %d bytes", d, n)
		}
		u.act(event{key: "e"})
		compare("the tree")
		u.act(event{key: "h"})
		compare("the help")
		u.act(event{key: "escape"})
		compare("the end of the help")
	}
}

// session runs btop in the background on a console.
type session struct {
	t      *testing.T
	m      *machine
	con    *applettest.Console
	cancel context.CancelFunc
	done   chan applet.Result
	stderr *bytes.Buffer
}

// start runs btop on a console of 100 columns and 30 rows. edit changes the
// invocation.
func start(t *testing.T, m *machine, edit func(inv *applet.Invocation), args ...string) *session {
	t.Helper()
	con := applettest.NewConsole(applet.WinSize{Rows: 30, Cols: 100})
	inv, stderr := m.invocation(con, args...)
	if edit != nil {
		edit(inv)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &session{t: t, m: m, con: con, cancel: cancel, done: make(chan applet.Result, 1), stderr: stderr}
	t.Cleanup(cancel)
	go func() {
		defer func() {
			if v := recover(); v != nil {
				s.done <- applet.Exit(255)
			}
		}()
		s.done <- Btop.Run(ctx, inv)
	}()
	return s
}

// keys types each key and waits until btop acted on it.
func (s *session) keys(keys ...string) {
	s.t.Helper()
	for _, k := range keys {
		s.con.Type(k)
		if err := s.con.WaitIdle(wait); err != nil {
			s.t.Fatal(err)
		}
	}
}

// screen returns the screen that the console shows.
func (s *session) screen(w, h int) (*terminal, string) {
	s.t.Helper()
	v := &terminal{w: w, h: h}
	out := s.con.Output()
	// The size of the window changed at the last whole frame.
	v.feedLast(s.t, out)
	c := canvas{w: w, h: h, cells: v.cells}
	return v, c.text()
}

// feedLast takes s from the last whole frame on, and the modes before it.
func (v *terminal) feedLast(t testing.TB, s string) {
	i := strings.LastIndex(s, "\x1b[2J")
	if i < 0 {
		v.cells = make([]cell, v.w*v.h)
		return
	}
	for _, m := range []string{"\x1b[?1049h", "\x1b[?25l", "\x1b[?1000h"} {
		if strings.Contains(s[:i], m) {
			v.feed(t, m)
		}
	}
	v.feed(t, s[i:])
}

// end waits for the end of btop, and checks the terminal and the status.
func (s *session) end(status int) string {
	s.t.Helper()
	select {
	case res := <-s.done:
		if status >= 0 && res.Status != status {
			s.t.Errorf("status %d, want %d, stderr %q", res.Status, status, s.stderr.String())
		}
	case <-time.After(wait):
		s.t.Fatal("btop did not end")
	}
	if mode, ok := s.con.Mode(); ok || s.con.Opened() {
		s.t.Errorf("the terminal still has the mode %+v", mode)
	}
	out := s.con.Output()
	if strings.Count(out, "\x1b[?1049h") != strings.Count(out, "\x1b[?1049l") || strings.Count(out, "\x1b[?25l") != strings.Count(out, "\x1b[?25h") {
		s.t.Error("btop did not leave its screen")
	}
	if strings.LastIndex(out, "\x1b[?1000l") < strings.LastIndex(out, "\x1b[?1000h") {
		s.t.Error("btop left the mouse on")
	}
	return out
}

// TestRun drives btop from its start to its end, with a signal, a new nice
// value, options and a resize.
func TestRun(t *testing.T) {
	m := newMachine(t)
	s := start(t, m, nil)
	if err := s.con.WaitOutput("Load avg: 1.50 0.75 0.25", wait); err != nil {
		t.Fatal(err)
	}
	m.step(time.Second)
	m.step(2 * time.Second)
	s.keys("\x1b[B")
	v, text := s.screen(100, 30)
	if !v.alt || !v.hidden || !v.mouse {
		t.Errorf("the terminal is in the mode %+v", v)
	}
	if !strings.Contains(text, "cc1") || !strings.Contains(text, "1/10") {
		t.Errorf("the screen shows:\n%s", text)
	}
	// The question comes first, and its first answer is no.
	s.keys("t", "\r", "t", "n", "t")
	if _, text := s.screen(100, 30); !strings.Contains(text, "Send signal: 15 (SIGTERM)") || !strings.Contains(text, "To PID: 513 (cc1)") {
		t.Errorf("the question shows:\n%s", text)
	}
	if len(m.kills) > 0 {
		t.Errorf("btop sent %q before the answer", m.kills)
	}
	s.keys("y")
	s.keys("k", "\x1b[D", "\r")
	s.keys("s", "1", "\r")
	s.keys("N", "7", "\r")
	m.mu.Lock()
	if got, want := strings.Join(m.kills, ","), "513 15,513 9,513 1"; got != want {
		t.Errorf("the signals are %q, want %q", got, want)
	}
	if got, want := strings.Join(m.nices, ","), "0 513 7"; got != want {
		t.Errorf("the nice values are %q, want %q", got, want)
	}
	m.killErr = syscall.EPERM
	m.mu.Unlock()
	s.keys("t", "y")
	if _, text := s.screen(100, 30); !strings.Contains(strings.ToLower(text), "operation not permitted") {
		t.Errorf("a signal that fails shows:\n%s", text)
	}
	s.keys("\r", "+", "3", "%")
	s.con.Resize(applet.WinSize{Rows: 24, Cols: 80})
	if err := s.con.WaitIdle(wait); err != nil {
		t.Fatal(err)
	}
	if _, text := s.screen(80, 24); strings.Contains(text, "net") || !strings.Contains(text, "2100ms") || !strings.Contains(text, "Mem%") {
		t.Errorf("the screen after the resize shows:\n%s", text)
	}
	s.con.Type("q")
	s.end(0)
	b, err := m.mem.ReadFile("home/ann/.config/btop/btop.conf")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{header + "\n", "\nupdate_ms = 2100\n", "\nshown_boxes = \"cpu mem proc\"\n", "\nproc_mem_bytes = false\n"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("btop.conf lacks %q", want)
		}
	}
	if fi, err := m.mem.Stat("home/ann/.config/btop/themes"); err != nil || !fi.IsDir() {
		t.Errorf("the folder of the themes: %v", err)
	}
}

// TestMouse clicks a process, a word in a border and a button.
func TestMouse(t *testing.T) {
	m := newMachine(t)
	u := newUI(t, m, 100, 30)
	u.draw()
	click := func(text string, dx int) {
		t.Helper()
		for y, l := range strings.Split(u.cv.text(), "\n") {
			if i := strings.Index(l, text); i >= 0 {
				b := fmt.Sprintf("\x1b[<0;%d;%dM", width(l[:i])+dx+1, y+1)
				ev, n := decode([]byte(b), false)
				if n != len(b) {
					t.Fatalf("decode took %d bytes of %q", n, b)
				}
				u.act(ev)
				u.draw()
				return
			}
		}
		t.Fatalf("the screen does not show %q:\n%s", text, u.cv.text())
	}
	click(" 900 postgres", 3)
	if p := u.chosen(); p == nil || p.pid != 900 {
		t.Fatalf("the click chose %+v", p)
	}
	click(" 900 postgres", 3)
	if d := u.c.procs.detail; d == nil || d.pid != 900 {
		t.Fatalf("the second click gives the details %+v", d)
	}
	click("hide", 0)
	if u.c.procs.detail != nil {
		t.Error("hide does not hide the details")
	}
	click("tree", 1)
	if !u.cfg.on("proc_tree") {
		t.Error("the click on tree does nothing")
	}
	click("ms +", 3)
	click("- 2100ms", 0)
	click("- 2000ms", 0)
	if n := u.cfg.number("update_ms"); n != 1900 {
		t.Errorf("the time is %d after + - -", n)
	}
	click("←b eth0", 1)
	if u.c.net.name == "eth0" {
		t.Error("b does not change the interface")
	}
	click("menu", 1)
	click("Quit", 1)
	if !u.quit {
		t.Error("the click on Quit does not end btop")
	}
	u.quit = false
	u.selected = -1
	u.act(event{key: "wheeldown"})
	u.act(event{key: "wheeldown"})
	if u.selected != 1 {
		t.Errorf("the wheel chose the process %d", u.selected)
	}
}

// bomb is a part Procs that panics after some reads.
type bomb struct {
	applet.Procs
	left int
}

func (b *bomb) PIDs() ([]int, error) {
	if b.left--; b.left < 0 {
		panic("bomb")
	}
	return b.Procs.PIDs()
}

// TestEnds checks the terminal after each way to end btop.
func TestEnds(t *testing.T) {
	t.Run("signal", func(t *testing.T) {
		s := start(t, newMachine(t), nil)
		if err := s.con.WaitIdle(wait); err != nil {
			t.Fatal(err)
		}
		s.cancel()
		s.end(-1)
	})
	t.Run("hangup", func(t *testing.T) {
		s := start(t, newMachine(t), nil)
		if err := s.con.WaitIdle(wait); err != nil {
			t.Fatal(err)
		}
		s.con.Hangup()
		select {
		case <-s.done:
		case <-time.After(wait):
			t.Fatal("btop goes on after the hang up")
		}
	})
	t.Run("panic", func(t *testing.T) {
		m := newMachine(t)
		s := start(t, m, func(inv *applet.Invocation) { inv.Host.Procs = &bomb{inv.Host.Procs, 1} })
		if err := s.con.WaitIdle(wait); err != nil {
			t.Fatal(err)
		}
		m.step(time.Second)
		s.end(255)
	})
	t.Run("stop", func(t *testing.T) {
		m := newMachine(t)
		s := start(t, m, nil)
		if err := s.con.WaitIdle(wait); err != nil {
			t.Fatal(err)
		}
		s.con.Stop()
		if err := s.con.WaitStopped(wait); err != nil {
			t.Fatal(err)
		}
		if out := s.con.Output(); !strings.HasSuffix(out, "\x1b[?1006l\x1b[?1000l\x1b[?25h\x1b[?1049l") {
			t.Errorf("a stop leaves the screen with %q", out[max(len(out)-60, 0):])
		}
		s.con.Continue()
		if err := s.con.WaitIdle(wait); err != nil {
			t.Fatal(err)
		}
		if v, text := s.screen(100, 30); !v.alt || !strings.Contains(text, "Load avg") {
			t.Errorf("the screen after the stop:\n%s", text)
		}
		s.con.Type("\x03")
		s.end(0)
	})
}

// TestNoTerminal checks the errors before the screen opens.
func TestNoTerminal(t *testing.T) {
	m := newMachine(t)
	con := applettest.NewConsole(applet.WinSize{Rows: 30, Cols: 100})
	for _, tt := range []struct {
		name string
		edit func(inv *applet.Invocation)
		con  *applettest.Console
		want string
	}{
		{"no terminal", func(*applet.Invocation) {}, nil, "No tty detected!"},
		{"no UTF-8", func(inv *applet.Invocation) { inv.Env = applet.Environ{"LC_ALL=C", "HOME=/home/ann"} }, con, "No UTF-8 locale detected!"},
		{"no processes", func(inv *applet.Invocation) { inv.Host.Procs = nil }, con, "btop: hail cannot read the processes of this system\n"},
		{"a system without /proc", func(inv *applet.Invocation) { inv.Host.Procs = lacking{} }, con, "btop: hail cannot read the processes of this system\n"},
	} {
		if tt.name == "no UTF-8" && runtime.GOOS == "windows" {
			continue
		}
		inv, stderr := m.invocation(tt.con)
		tt.edit(inv)
		if st := Btop.Run(context.Background(), inv).Status; st != 1 || !strings.Contains(stderr.String(), tt.want) {
			t.Errorf("%s: status %d, stderr %q", tt.name, st, stderr)
		}
	}
	if con.Output() != "" {
		t.Errorf("the terminal has %q", con.Output())
	}
}

// lacking is a part Procs that the system does not have.
type lacking struct{ applet.Procs }

func (lacking) ReadFile(int, string) ([]byte, error) { return nil, errors.ErrUnsupported }

// TestHost reads the system that runs the test and draws it.
func TestHost(t *testing.T) {
	inv := &applet.Invocation{Args: []string{"btop"}, FS: vfs.OS(), Dir: "/", Env: applet.Environ(os.Environ()), Host: applet.SystemHost(),
		Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	cfg := newConfig(inv, "")
	c := newCollector(inv, cfg)
	if err := c.check(); err != nil {
		if errors.Is(err, errNoProcs) {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	u := &ui{inv: inv, cfg: cfg, c: c, out: &bytes.Buffer{}, selected: -1, preset: -1, colors: depthTrue, zone: time.UTC}
	if err := u.look(); err != nil {
		t.Fatal(err)
	}
	u.resize(applet.WinSize{Rows: 50, Cols: 160})
	c.sample()
	// The test works for a while, so that the counters of its process move.
	n := 0
	for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); {
		n++
	}
	c.sample()
	u.draw()
	text := u.cv.text()
	t.Logf("after %d turns:\n%s", n, text)
	if len(c.cpu.cores) == 0 || c.cpu.step == 0 {
		t.Errorf("btop knows %d processors, which gave %d ticks", len(c.cpu.cores), c.cpu.step)
	}
	if c.cpu.percent <= 0 {
		t.Errorf("the processors work %v%%", c.cpu.percent)
	}
	if c.cpu.uptime <= 0 {
		t.Error("the system has no uptime")
	}
	if c.mem.total < 1<<24 || c.mem.kinds[0].v <= 0 {
		t.Errorf("the memory is %v bytes, with %v in use", c.mem.total, c.mem.kinds[0].v)
	}
	p := c.procs.all[os.Getpid()]
	switch {
	case p == nil:
		t.Error("the list lacks the process of the test")
	case p.cpu <= 0 || p.mem <= 0 || p.threads <= 0 || p.user == "" || p.command == "":
		t.Errorf("the process of the test is %+v", p)
	}
	if len(c.net.order) == 0 {
		t.Error("btop knows no network interface")
	}
}

// BenchmarkHost measures a sample of the system that runs it, and the frame.
func BenchmarkHost(b *testing.B) {
	inv := &applet.Invocation{Args: []string{"btop"}, FS: vfs.OS(), Dir: "/", Env: applet.Environ(os.Environ()), Host: applet.SystemHost(),
		Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	cfg := newConfig(inv, "")
	u := &ui{inv: inv, cfg: cfg, c: newCollector(inv, cfg), out: io.Discard, selected: -1, preset: -1, colors: depthTrue, zone: time.UTC}
	if err := u.c.check(); err != nil {
		b.Skip(err)
	}
	if err := u.look(); err != nil {
		b.Fatal(err)
	}
	u.resize(applet.WinSize{Rows: 40, Cols: 120})
	u.c.sample()
	b.Run("sample", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			u.c.machineAt = time.Time{}
			u.c.sample()
		}
	})
	b.Run("draw", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			for _, h := range u.c.cpu.hist {
				h.push(50)
			}
			u.draw()
		}
	})
}

// TestConfigFile starts btop with its files in several states.
func TestConfigFile(t *testing.T) {
	const own = "home/ann/.config/btop/btop.conf"
	for _, tt := range []struct {
		name, data string
		args       []string
		file       string
		// want is a line of the file at the end, and "" says that the file
		// is not there.
		want string
	}{
		{"the first run", "", nil, own, "update_ms = 2000"},
		{"-u stays", "", []string{"-u", "3000"}, own, "update_ms = 3000"},
		{"-p stays", "", []string{"-p", "1"}, own, `shown_boxes = "cpu proc"`},
		{"-c", "", []string{"-c", "/home/ann/x.conf"}, "home/ann/x.conf", "update_ms = 2000"},
		{"-c in a folder that is not there", "", []string{"-c", "/home/ann/no/x.conf"}, "home/ann/no/x.conf", ""},
		{"an option that btop does not write", "save_config_on_exit = false\n", []string{"-u", "3000"}, own, "save_config_on_exit = false"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newMachine(t)
			if tt.data != "" {
				m.write(tt.file, header+"\n"+tt.data)
			}
			s := start(t, m, nil, tt.args...)
			if err := s.con.WaitIdle(wait); err != nil {
				t.Fatal(err)
			}
			s.con.Type("q")
			s.end(0)
			b, err := m.mem.ReadFile(tt.file)
			switch {
			case tt.want == "":
				if !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("the file is %q, %v", b, err)
				}
			case err != nil:
				t.Error(err)
			case !slices.Contains(strings.Split(string(b), "\n"), tt.want):
				t.Errorf("the file lacks %q:\n%s", tt.want, b)
			}
		})
	}
}
