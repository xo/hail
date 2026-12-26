package btop

import (
	"bytes"
	"cmp"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
)

// The names of the times of a processor in /proc/stat, in their order.
var cpuFields = [...]string{"user", "nice", "system", "idle", "iowait", "irq", "softirq", "steal", "guest", "guest_nice"}

// ticks holds the times of a processor.
type ticks [len(cpuFields)]uint64

// total returns the whole time. The time of a guest is also in user.
func (t *ticks) total() uint64 {
	var n uint64
	for _, v := range t[:8] {
		n += v
	}
	return n
}

// idle returns the time without work.
func (t *ticks) idle() uint64 {
	return t[3] + t[4]
}

// since returns a-b, or 0 for a counter that went back.
func since(a, b uint64) uint64 {
	if a < b {
		return 0
	}
	return a - b
}

// share returns the part of the time from old to t, in percent, that the
// processor worked.
func (t *ticks) share(old *ticks) float64 {
	all := since(t.total(), old.total())
	if all == 0 {
		return 0
	}
	return min(max(100-float64(since(t.idle(), old.idle()))*100/float64(all), 0), 100)
}

// cpuState is what btop knows about the processors.
type cpuState struct {
	total ticks
	cores []ticks
	// hist holds the history of the total under "total", and those of the
	// fields.
	hist     map[string]*history
	coreHist []*history
	coreTemp []*history
	temp     history
	load     string
	uptime   time.Duration
	machine  applet.Machine
	// step is the time that all processors gave between the last two
	// samples, in ticks.
	step uint64
	// percent is the use now.
	percent float64
}

// memory is one kind of memory.
type memory struct {
	name string
	v    float64
	hist history
}

// memState is what btop knows about the memory, in bytes.
type memState struct {
	total, swapTotal float64
	// kinds holds Used, Available, Cached and Free, and swap the Used and
	// Free of the swap.
	kinds [4]memory
	swap  [2]memory
}

// collector reads the system, one sample at a time.
type collector struct {
	inv *applet.Invocation
	cfg *config
	// at is the time of the last sample, and elapsed the time since the one
	// before, in seconds. n counts the samples.
	at      time.Time
	elapsed float64
	n       int

	cpu   cpuState
	mem   memState
	disks diskState
	net   netState
	procs procState

	// noARC and noCounters say that the system lacks a source, so that
	// btop asks once.
	noARC, noCounters bool
	machineAt         time.Time
}

// newCollector returns a collector without a sample.
func newCollector(inv *applet.Invocation, cfg *config) *collector {
	c := &collector{inv: inv, cfg: cfg}
	c.cpu.hist = map[string]*history{"total": {}}
	for _, f := range cpuFields {
		c.cpu.hist[f] = &history{}
	}
	for i, n := range []string{"Used", "Available", "Cached", "Free"} {
		c.mem.kinds[i].name = n
	}
	for i, n := range []string{"Used", "Free"} {
		c.mem.swap[i].name = n
	}
	c.disks.list = make(map[string]*disk)
	c.net.list = make(map[string]*iface)
	c.procs.all = make(map[int]*process)
	c.procs.users = make(map[int]string)
	c.procs.closed = make(map[int]bool)
	c.procs.page = 4096
	return c
}

// errNoProcs is the error of a system on which hail cannot read processes.
var errNoProcs = errors.New("hail cannot read the processes of this system")

// check reports whether the system gives what btop needs.
func (c *collector) check() error {
	if c.inv.Host.Procs == nil {
		return errNoProcs
	}
	if _, err := c.inv.Host.Procs.ReadFile(0, "stat"); err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			return errNoProcs
		}
		return err
	}
	return nil
}

// sample reads the system for the boxes that show.
func (c *collector) sample() {
	now := c.inv.Now()
	c.elapsed = 0
	if c.n > 0 {
		c.elapsed = now.Sub(c.at).Seconds()
	}
	c.at = now
	c.readCPU()
	if c.cfg.shown("mem") {
		c.readMemory()
		if c.cfg.on("show_disks") {
			c.readDisks()
		}
	} else if c.mem.total == 0 {
		// The box proc shows a part of the memory.
		c.readMemory()
	}
	if c.cfg.shown("net") {
		c.readNets()
	}
	if c.cfg.shown("proc") {
		c.readProcs()
	}
	c.n++
}

// read returns the file name of /proc, or nothing.
func (c *collector) read(name string) []byte {
	b, err := c.inv.Host.Procs.ReadFile(0, name)
	if err != nil {
		return nil
	}
	return b
}

// parseTicks reads the times in the line of a processor.
func parseTicks(f [][]byte) ticks {
	var t ticks
	for i := range t {
		if i < len(f) {
			t[i] = parseUint(f[i])
		}
	}
	return t
}

// parseUint reads the digits at the start of b.
func parseUint(b []byte) uint64 {
	var n uint64
	for _, c := range b {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + uint64(c-'0')
	}
	return n
}

// maxCores bounds the processors that btop keeps.
const maxCores = 4096

// readCPU reads the times of the processors, the load and the uptime.
func (c *collector) readCPU() {
	s := &c.cpu
	old, oldCores := s.total, s.cores
	var cores []ticks
	for line := range bytes.Lines(c.read("stat")) {
		if !bytes.HasPrefix(line, []byte("cpu")) {
			break
		}
		f := bytes.Fields(line)
		if string(f[0]) == "cpu" {
			s.total = parseTicks(f[1:])
		} else if len(cores) < maxCores {
			cores = append(cores, parseTicks(f[1:]))
		}
	}
	s.cores = cores
	if c.n > 0 {
		s.step = since(s.total.total(), old.total())
		s.percent = s.total.share(&old)
		s.hist["total"].push(s.percent)
		for i, f := range cpuFields {
			v := 0.0
			if s.step > 0 {
				v = min(float64(since(s.total[i], old[i]))*100/float64(s.step), 100)
			}
			s.hist[f].push(v)
		}
	}
	for len(s.coreHist) < len(cores) {
		s.coreHist = append(s.coreHist, &history{})
		s.coreTemp = append(s.coreTemp, &history{})
	}
	if c.n > 0 {
		for i := range cores {
			if i < len(oldCores) {
				s.coreHist[i].push(cores[i].share(&oldCores[i]))
			}
		}
	}
	s.load = ""
	if f := strings.Fields(string(c.read("loadavg"))); len(f) >= 3 && !s.machine.NoLoad {
		s.load = strings.Join(f[:3], " ")
	}
	if f := strings.Fields(string(c.read("uptime"))); len(f) > 0 {
		sec, _ := strconv.ParseFloat(f[0], 64)
		s.uptime = time.Duration(sec * float64(time.Second))
	}
	c.readMachine()
}

// machineWait is the shortest time between two reads of the speed and of the
// temperatures. The kernel measures some of them again at each read, which
// costs more than all the rest of a sample.
const machineWait = time.Second

// readMachine reads the speed, the temperatures and the battery.
func (c *collector) readMachine() {
	if c.inv.Host.Counters == nil || !c.cfg.shown("cpu") || c.n > 0 && c.at.Sub(c.machineAt) < machineWait {
		return
	}
	c.machineAt = c.at
	m, err := c.inv.Host.Counters.Machine()
	if err != nil {
		return
	}
	c.cpu.machine = m
	if m.NoLoad {
		c.cpu.load = ""
	}
	if t, ok := c.sensor(); ok {
		c.cpu.temp.push(t.Celsius)
	}
	for i := range c.cpu.coreTemp {
		if t, ok := c.coreTemperature(i); ok {
			c.cpu.coreTemp[i].push(t)
		}
	}
}

// sensor returns the temperature of the processors as a whole.
func (c *collector) sensor() (applet.Temperature, bool) {
	temps := c.cpu.machine.Temps
	if len(temps) == 0 {
		return applet.Temperature{}, false
	}
	if name := c.cfg.text("cpu_sensor"); name != "Auto" {
		for _, t := range temps {
			if t.Sensor == name {
				return t, true
			}
		}
	}
	// The part that is not a core is the package.
	for _, t := range temps {
		if t.Core < 0 {
			return t, true
		}
	}
	return slices.MaxFunc(temps, func(a, b applet.Temperature) int { return cmp.Compare(a.Celsius, b.Celsius) }), true
}

// coreTemperature returns the temperature of the processor i. The option
// cpu_core_map comes first. Then the processors take the cores in turn, as
// the second thread of a core has the number of the first one plus the
// number of cores.
func (c *collector) coreTemperature(i int) (float64, bool) {
	var cores []applet.Temperature
	for _, t := range c.cpu.machine.Temps {
		if t.Core >= 0 {
			cores = append(cores, t)
		}
	}
	if len(cores) == 0 {
		return 0, false
	}
	slices.SortStableFunc(cores, func(a, b applet.Temperature) int { return a.Core - b.Core })
	for _, m := range strings.Fields(c.cfg.text("cpu_core_map")) {
		from, to, _ := strings.Cut(m, ":")
		if from == strconv.Itoa(i) {
			if n, err := strconv.Atoi(to); err == nil && n >= 0 && n < len(cores) {
				return cores[n].Celsius, true
			}
		}
	}
	return cores[i%len(cores)].Celsius, true
}

// readMemory reads meminfo, which counts in KiB.
func (c *collector) readMemory() {
	vals := make(map[string]float64)
	for line := range bytes.Lines(c.read("meminfo")) {
		k, v, ok := bytes.Cut(line, []byte(":"))
		if ok {
			vals[string(k)] = float64(parseUint(bytes.TrimSpace(v))) * 1024
		}
	}
	m := &c.mem
	m.total, m.swapTotal = vals["MemTotal"], vals["SwapTotal"]
	free, cached := vals["MemFree"], vals["Cached"]
	available, ok := vals["MemAvailable"]
	if !ok {
		available = free + cached
	}
	if arc, least, ok := c.readARC(); ok && c.cfg.on("zfs_arc_cached") {
		cached += arc
		available += max(arc-least, 0)
	}
	available = min(available, m.total)
	for i, v := range [4]float64{m.total - available, available, cached, free} {
		m.kinds[i].v = v
		m.kinds[i].hist.push(part(v, m.total))
	}
	for i, v := range [2]float64{m.swapTotal - vals["SwapFree"], vals["SwapFree"]} {
		m.swap[i].v = v
		m.swap[i].hist.push(part(v, m.swapTotal))
	}
}

// part returns v in percent of all.
func part(v, all float64) float64 {
	if all <= 0 {
		return 0
	}
	return min(max(v*100/all, 0), 100)
}

// readARC returns the size of the cache of ZFS on Linux, and the least size
// that it keeps.
func (c *collector) readARC() (size, least float64, ok bool) {
	if c.noARC {
		return 0, 0, false
	}
	b := c.read("spl/kstat/zfs/arcstats")
	if b == nil {
		c.noARC = true
		return 0, 0, false
	}
	for line := range bytes.Lines(b) {
		f := bytes.Fields(line)
		if len(f) < 3 {
			continue
		}
		switch string(f[0]) {
		case "size":
			size, ok = float64(parseUint(f[2])), true
		case "c_min":
			least = float64(parseUint(f[2]))
		}
	}
	return size, least, ok
}
