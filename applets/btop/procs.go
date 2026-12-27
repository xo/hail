package btop

import (
	"bytes"
	"cmp"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applets/internal/proc"
)

// process is what btop knows about a process.
type process struct {
	pid, ppid     int
	name, command string
	user          string
	state         byte
	threads, nice int
	// pages is the resident memory in pages.
	pages uint64
	// start is the time of the start after that of the system, in ticks.
	start, used uint64
	// mem is the memory in bytes.
	mem float64
	// cpu is the use now, and average the use since the start, in percent.
	cpu, average float64
	hist         history
	reads        int
	seen, dead   bool

	// The place in the tree. The sums hold the children too.
	depth        int
	prefix       string
	children     []*process
	parent       *process
	sumCPU       float64
	sumMem       float64
	sumThreads   int
	sumAverage   float64
	hidden, mark bool
}

// procState is what btop knows about the processes.
type procState struct {
	all   map[int]*process
	users map[int]string
	// list holds the processes in the order of the screen.
	list []*process
	// page is the size of a page that the files of the processes count in.
	page float64
	// closed holds the processes whose children the tree hides.
	closed map[int]bool
	// tree says that the list is a tree, whose branches btop closed as the
	// options say.
	tree   bool
	paused bool
	// filter is the text of the filter, which stands for good only after
	// the user ends it.
	filter string
	// detail is the process of the box of the details.
	detail *detail
}

// detail holds what btop shows about one process.
type detail struct {
	pid           int
	p             *process
	mem           history
	read, written uint64
	// counted says that the system gives read and written.
	counted bool
}

// The numbers of the fields of stat after the name, from 0 for the state.
const (
	statState   = 0
	statParent  = 1
	statUser    = 11
	statSystem  = 12
	statNice    = 16
	statThreads = 17
	statStart   = 19
	statRSS     = 21
	// tickRate is how many ticks a second has in /proc.
	tickRate = 100
)

// readStat reads the file stat of a process into p.
func (p *process) readStat(b []byte) bool {
	open, end := bytes.IndexByte(b, '('), bytes.LastIndexByte(b, ')')
	if open < 0 || end < open {
		return false
	}
	if name := b[open+1 : end]; string(name) != p.name {
		// A process that runs another program has a new name.
		p.name, p.reads = string(name), 0
	}
	n := 0
	for rest := b[end+1:]; n <= statRSS; n++ {
		rest = bytes.TrimLeft(rest, " ")
		if len(rest) == 0 {
			return false
		}
		f := rest
		if i := bytes.IndexByte(rest, ' '); i >= 0 {
			f, rest = rest[:i], rest[i:]
		} else {
			rest = nil
		}
		switch n {
		case statState:
			p.state = f[0]
		case statParent:
			p.ppid = int(parseUint(f))
		case statUser:
			p.used = parseUint(f)
		case statSystem:
			p.used += parseUint(f)
		case statNice:
			p.nice, _ = strconv.Atoi(string(f))
		case statThreads:
			p.threads = int(parseUint(f))
		case statStart:
			p.start = parseUint(f)
		case statRSS:
			p.pages = parseUint(f)
		}
	}
	return true
}

// maxCommand is the most bytes of a command line that btop keeps.
const maxCommand = 1000

// describe reads the command line and the user of p. btop reads them twice
// after the start of a program, because a new process still has those of its
// parent.
func (c *collector) describe(p *process) {
	if p.reads >= 2 {
		return
	}
	p.reads++
	procs := c.inv.Host.Procs
	b, _ := procs.ReadFile(p.pid, "cmdline")
	b = bytes.TrimRight(b[:min(len(b), maxCommand)], "\x00")
	p.command = string(bytes.ReplaceAll(b, []byte{0}, []byte{' '}))
	if p.command == "" {
		p.command = p.name
	}
	uid := -1
	b, _ = procs.ReadFile(p.pid, "status")
	for line := range bytes.Lines(b) {
		if v, ok := bytes.CutPrefix(line, []byte("Uid:")); ok {
			// The second number is the effective user.
			if f := bytes.Fields(v); len(f) > 1 && f[1][0] != '-' {
				uid = int(parseUint(f[1]))
			}
		} else if v, ok := bytes.CutPrefix(line, []byte("VmRSS:")); ok {
			c.learnPage(parseUint(bytes.TrimSpace(v))<<10, p.pages)
			break
		}
	}
	if uid < 0 {
		// Not every user of Windows has a number.
		p.user = proc.Account(procs, p.pid)
	} else {
		p.user = c.userName(uid)
	}
}

// learnPage finds the size of a page from the size of a process in bytes and
// in pages. An arm64 machine can have pages of 16 or 64 KiB. The two numbers
// differ a little, because the process goes on between the two reads.
func (c *collector) learnPage(size, pages uint64) {
	const enough = 256
	if pages < enough {
		return
	}
	for _, page := range []uint64{4 << 10, 16 << 10, 64 << 10} {
		if n := pages * page; size > n/2 && size < n*2 {
			c.procs.page = float64(page)
			return
		}
	}
}

// userName returns the name of the user uid, or its number.
func (c *collector) userName(uid int) string {
	if uid < 0 {
		return "?"
	}
	if n, ok := c.procs.users[uid]; ok {
		return n
	}
	n := strconv.Itoa(uid)
	if h := c.inv.Host.Users; h != nil {
		if u, err := h.LookupUser("", uid, true); err == nil && u.Name != "" {
			n = u.Name
		}
	}
	c.procs.users[uid] = n
	return n
}

// readProcs reads the processes and puts them in order.
func (c *collector) readProcs() {
	s := &c.procs
	pids, err := c.inv.Host.Procs.PIDs()
	if err != nil {
		return
	}
	for _, p := range s.all {
		p.seen = false
	}
	cores := max(len(c.cpu.cores), 1)
	for _, pid := range pids {
		b, err := c.inv.Host.Procs.ReadFile(pid, "stat")
		if err != nil {
			continue
		}
		p := s.all[pid]
		if p == nil {
			p = &process{pid: pid}
		}
		used, start := p.used, p.start
		if !p.readStat(b) {
			continue
		}
		if known := s.all[pid] != nil; known && start != p.start {
			// The number has a new process.
			q := &process{pid: pid}
			q.readStat(b)
			p, known = q, false
			s.all[pid] = p
		} else if !known {
			s.all[pid] = p
		} else if c.cpu.step > 0 {
			p.cpu = min(float64(since(p.used, used))*100/float64(c.cpu.step), 100)
			if c.cfg.on("proc_per_core") {
				p.cpu *= float64(cores)
			}
		}
		p.seen, p.dead = true, false
		p.average = 0
		if age := c.cpu.uptime.Seconds()*tickRate - float64(p.start); age > 0 {
			p.average = float64(p.used) * 100 / age
		}
		p.hist.push(min(p.cpu, 100))
		c.describe(p)
		p.mem = float64(p.pages) * s.page
	}
	for pid, p := range s.all {
		if p.seen {
			continue
		}
		p.dead = true
		if !c.cfg.on("keep_dead_proc_usage") {
			p.cpu, p.mem, p.threads = 0, 0, 0
		}
		if !s.paused {
			delete(s.all, pid)
			delete(s.closed, pid)
		}
	}
	c.readDetail()
	if !s.paused {
		c.arrange()
	}
}

// readDetail reads what the box of the details shows beside the list.
func (c *collector) readDetail() {
	d := c.procs.detail
	if d == nil {
		return
	}
	if p := c.procs.all[d.pid]; p != nil && (d.p == nil || p.start == d.p.start) {
		d.p = p
	} else if d.p != nil {
		d.p.dead = true
	}
	if d.p == nil || d.p.dead {
		return
	}
	d.mem.push(d.p.mem)
	b, err := c.inv.Host.Procs.ReadFile(d.pid, "io")
	d.counted = err == nil
	for line := range bytes.Lines(b) {
		if v, ok := bytes.CutPrefix(line, []byte("read_bytes: ")); ok {
			d.read = parseUint(v)
		} else if v, ok := bytes.CutPrefix(line, []byte("write_bytes: ")); ok {
			d.written = parseUint(v)
		}
	}
}

// age returns how long p runs.
func (c *collector) age(p *process) time.Duration {
	return max(c.cpu.uptime-time.Duration(p.start)*time.Second/tickRate, 0)
}

// matcher returns the test of the filter: a part of the number, the name,
// the command line or the user, or a regular expression after "!". A regular
// expression that is not complete finds nothing.
func matcher(filter string) func(p *process) bool {
	if filter == "" {
		return func(*process) bool { return true }
	}
	if s, ok := strings.CutPrefix(filter, "!"); ok {
		re, err := regexp.Compile(s)
		if err != nil {
			return func(*process) bool { return false }
		}
		return func(p *process) bool {
			return re.MatchString(p.name) || re.MatchString(p.command) || re.MatchString(p.user) || re.MatchString(strconv.Itoa(p.pid))
		}
	}
	filter = strings.ToLower(filter)
	return func(p *process) bool {
		return strings.Contains(strings.ToLower(p.name), filter) || strings.Contains(strings.ToLower(p.command), filter) ||
			strings.Contains(strings.ToLower(p.user), filter) || strings.Contains(strconv.Itoa(p.pid), filter)
	}
}

// kernelParent is the process of Linux whose children are the threads of the
// kernel.
const kernelParent = 2

// arrange puts the processes that show in the list, in the order of the
// options.
func (c *collector) arrange() {
	s := &c.procs
	match := matcher(s.filter)
	kernel := c.cfg.on("proc_filter_kernel") && s.all[kernelParent] != nil && s.all[kernelParent].name == "kthreadd"
	s.list = s.list[:0]
	for _, p := range s.all {
		p.hidden = kernel && (p.pid == kernelParent || p.ppid == kernelParent)
		p.mark = !p.hidden && match(p)
		p.children, p.parent, p.depth, p.prefix = p.children[:0], nil, 0, ""
		p.sumCPU, p.sumMem, p.sumThreads, p.sumAverage = p.cpu, p.mem, p.threads, p.average
	}
	if c.cfg.on("proc_tree") {
		c.arrangeTree()
		return
	}
	s.tree = false
	for _, p := range s.all {
		if p.mark {
			s.list = append(s.list, p)
		}
	}
	slices.SortFunc(s.list, c.order())
}

// order returns the function that compares two processes. The largest number
// comes first, and names go up.
func (c *collector) order() func(a, b *process) int {
	key := c.cfg.text("proc_sorting")
	number := func(f func(p *process) float64) func(a, b *process) int {
		return func(a, b *process) int { return cmp.Compare(f(b), f(a)) }
	}
	text := func(f func(p *process) string) func(a, b *process) int {
		return func(a, b *process) int { return strings.Compare(strings.ToLower(f(a)), strings.ToLower(f(b))) }
	}
	var f func(a, b *process) int
	switch key {
	case "pid":
		f = func(a, b *process) int { return a.pid - b.pid }
	case "program":
		f = text(func(p *process) string { return p.name })
	case "arguments":
		f = text(func(p *process) string { return p.command })
	case "threads":
		f = number(func(p *process) float64 { return float64(p.sumThreads) })
	case "user":
		f = text(func(p *process) string { return p.user })
	case "memory":
		f = number(func(p *process) float64 { return p.sumMem })
	case "cpu direct":
		f = number(func(p *process) float64 { return p.sumCPU })
	default:
		// A process that is busy now goes to the top. The others stay in
		// the order of their whole life, so that the list is calm.
		const busy = 10
		f = number(func(p *process) float64 {
			v := p.sumAverage
			if p.sumCPU >= busy {
				v += 1000 + p.sumCPU
			}
			return v
		})
	}
	sign := 1
	if c.cfg.on("proc_reversed") {
		sign = -1
	}
	return func(a, b *process) int {
		return cmp.Or(sign*f(a, b), a.pid-b.pid)
	}
}

// arrangeTree puts the processes under their parents.
func (c *collector) arrangeTree() {
	s := &c.procs
	var roots []*process
	// The order of the numbers makes each circle of parents break at the same
	// process every time.
	for _, pid := range slices.Sorted(maps.Keys(s.all)) {
		p := s.all[pid]
		if p.hidden {
			continue
		}
		if q := s.all[p.ppid]; q != nil && q != p && !q.hidden && !loops(p, q) {
			p.parent = q
			q.children = append(q.children, p)
		} else {
			roots = append(roots, p)
		}
	}
	if !s.tree {
		s.tree = true
		if n := c.cfg.number("proc_tree_auto_collapse"); n > 0 {
			for _, p := range s.all {
				if len(p.children) >= n {
					s.closed[p.pid] = true
				}
			}
		}
	}
	for _, p := range roots {
		c.sum(p)
	}
	compare := c.order()
	slices.SortFunc(roots, compare)
	for _, p := range roots {
		c.place(p, "", "", false, compare)
	}
}

// loops reports whether p is above q. A number that the system gave twice
// can make a circle of parents.
func loops(p, q *process) bool {
	for ; q != nil; q = q.parent {
		if q == p {
			return true
		}
	}
	return false
}

// sum adds the use of the children to p, for a branch that is closed and for
// the option proc_aggregate.
func (c *collector) sum(p *process) {
	add := c.cfg.on("proc_aggregate") || c.procs.closed[p.pid]
	for _, q := range p.children {
		if c.procs.closed[p.pid] {
			// A child that does not show gives all that it has.
			c.sumAll(q)
		} else {
			c.sum(q)
		}
		if add {
			p.sumCPU += q.sumCPU
			p.sumMem += q.sumMem
			p.sumThreads += q.sumThreads
			p.sumAverage += q.sumAverage
		}
	}
}

// sumAll adds the use of all processes below p to p.
func (c *collector) sumAll(p *process) {
	for _, q := range p.children {
		c.sumAll(q)
		p.sumCPU += q.sumCPU
		p.sumMem += q.sumMem
		p.sumThreads += q.sumThreads
		p.sumAverage += q.sumAverage
	}
}

// place adds p and the processes below it to the list. first and rest are
// the lines before p and before those below it. A process shows when the
// filter finds it or one above it.
func (c *collector) place(p *process, first, rest string, found bool, compare func(a, b *process) int) {
	s := &c.procs
	found = found || p.mark
	slices.SortFunc(p.children, compare)
	if found {
		p.prefix = first
		s.list = append(s.list, p)
		if s.closed[p.pid] {
			return
		}
	} else {
		first, rest = "", ""
	}
	for i, q := range p.children {
		switch {
		case !found:
			c.place(q, "", "", false, compare)
		case i == len(p.children)-1:
			c.place(q, rest+" └─", rest+"   ", found, compare)
		default:
			c.place(q, rest+" ├─", rest+" │ ", found, compare)
		}
	}
}
