package parallel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/signame"
)

// onWindows is true in a build for Windows.
const onWindows = runtime.GOOS == "windows"

// cpuCount returns the number of threads, cores or sockets of the computer,
// and at least 1.
func cpuCount(inv *applet.Invocation, kind string) int {
	threads := 1
	if inv.Host.System != nil {
		if usable, _, err := inv.Host.System.NumCPU(); err == nil {
			threads = max(usable, 1)
		}
	}
	if kind == "" || kind == "threads" {
		return threads
	}
	cores, sockets := topology(inv)
	if cores == 0 {
		cores, sockets = threads, 1
	}
	if kind == "cores" {
		return cores
	}
	return max(sockets, 1)
}

// topology returns the numbers of cores and of sockets, or 0 where the system
// does not say them.
func topology(inv *applet.Invocation) (cores, sockets int) {
	if inv.Host.CPUs != nil {
		if info, err := inv.Host.CPUs.CPUInfo(); err == nil {
			for _, k := range info.Kinds {
				cores += k.Cores * max(k.Sockets, 1)
				sockets = max(sockets, k.Sockets)
			}
			return cores, sockets
		} else if !errors.Is(err, applet.ErrCPUFiles) {
			return 0, 0
		}
	}
	const root = "/sys/devices/system/cpu"
	seenCores, seenSockets := map[string]bool{}, map[string]bool{}
	for i := range maxCPUs {
		dir := path.Join(root, "cpu"+strconv.Itoa(i), "topology")
		socket, err := readSmall(inv, path.Join(dir, "physical_package_id"))
		if err != nil {
			if i > 0 {
				if _, err := inv.Stat(path.Join(root, "cpu"+strconv.Itoa(i))); err == nil {
					continue // a processor that is off
				}
			}
			break
		}
		core, _ := readSmall(inv, path.Join(dir, "core_id"))
		seenSockets[socket] = true
		seenCores[socket+"/"+core] = true
	}
	return len(seenCores), len(seenSockets)
}

// maxCPUs is the most processors that parallel looks at.
const maxCPUs = 8192

// readSmall reads the start of the file name, without the blanks around it.
func readSmall(inv *applet.Invocation, name string) (string, error) {
	f, err := inv.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 64*1024))
	return strings.TrimSpace(string(b)), err
}

// slotSpec is the value of -j.
type slotSpec struct {
	text string
	// file is the name of the file that holds the value, or "".
	file string
	// auto is true for a number that changes with the results of the jobs.
	auto bool
}

// parseSlots computes the value v of -j or --load. 0 stands for no limit.
func (p *run) parseSlots(v string) (float64, error) {
	cpus := float64(cpuCount(p.inv, p.o.cpuKind))
	if v == "" {
		return cpus, nil
	}
	sign := v[0]
	body := v
	if sign == '+' || sign == '-' {
		body = v[1:]
	}
	body, percent := strings.CutSuffix(body, "%")
	n, err := parseNumber(body)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, errNotNumber
	}
	if percent {
		n = n * cpus / 100
	}
	switch sign {
	case '+':
		n = cpus + n
	case '-':
		n = cpus - n
	default:
		if n == 0 {
			return 0, nil
		}
	}
	return max(n, 1), nil
}

// setSlots reads the value of -j.
func (p *run) setSlots() error {
	v := p.o.jobs
	switch {
	case p.o.tty && !p.o.jobsSet:
		v = "1"
	case p.o.sem && !p.o.jobsSet:
		v = "1"
	}
	p.slotSpec = slotSpec{text: v}
	if rest, ok := strings.CutSuffix(v, "auto"); ok && rest != "" {
		p.slotSpec.text, p.slotSpec.auto = rest, true
	}
	n, err := p.parseSlots(p.slotSpec.text)
	if err != nil {
		text, ferr := readSmall(p.inv, v)
		if ferr != nil {
			return &usageError{fmt.Sprintf("the value %q of -j is neither a number of jobs nor a file that holds one", v)}
		}
		if n, err = p.parseSlots(text); err != nil {
			return &usageError{fmt.Sprintf("the file %q of -j holds no number of jobs", v)}
		}
		p.slotSpec.file = v
	}
	p.maxJobs = p.wholeSlots(n)
	p.autoJobs = float64(p.maxJobs)
	return nil
}

// jobFiles is the number of descriptors that a job takes, and ownFiles what
// parallel keeps for itself.
const (
	jobFiles = 6
	ownFiles = 64
)

// wholeSlots returns the number of slots for the value n of -j. 0 gives as
// many slots as the limit of open files allows.
func (p *run) wholeSlots(n float64) int {
	most := 1000
	if p.inv.Host.Limits != nil {
		if v, err := p.inv.Host.Limits.Limit(applet.OpenFiles); err == nil {
			most = int((min(v, 1<<20) - min(v, ownFiles)) / jobFiles)
		}
	}
	most = max(most, 1)
	if n == 0 {
		return most
	}
	return max(int(min(n, maxInt)), 1)
}

// slotCount returns the number of slots now.
func (p *run) slotCount() int {
	if p.slotSpec.auto {
		return max(int(p.autoJobs), 1)
	}
	return p.maxJobs
}

// rereadSlots reads the file of -j again.
func (p *run) rereadSlots() {
	if p.slotSpec.file == "" {
		return
	}
	if text, err := readSmall(p.inv, p.slotSpec.file); err == nil {
		if n, err := p.parseSlots(text); err == nil {
			p.maxJobs = p.wholeSlots(n)
		}
	}
}

// verdict says whether a job can start.
type verdict byte

// The verdicts.
const (
	// goOn lets the next job start.
	goOn verdict = iota
	// holdOn starts no job now.
	holdOn
	// endYoungest starts no job, and ends the job that started last. It
	// runs again later.
	endYoungest
)

// limited reports whether an option asks for a check before each job.
func (p *run) limited() bool {
	return p.o.load != "" || p.o.memFree > 0 || p.o.noSwap || p.o.limit != ""
}

// checkLimits decides whether the next job can start. It runs in the task that
// reads the arguments.
func (p *run) checkLimits() (verdict, error) {
	if p.o.load != "" {
		if busy, err := p.busyProcesses(); err != nil {
			return holdOn, fmt.Errorf("--load does not work here: %w", err)
		} else if busy >= p.maxLoad {
			return holdOn, nil
		}
	}
	if p.o.memFree > 0 {
		free, err := freeMemory(p.inv)
		if err != nil {
			return holdOn, fmt.Errorf("--memfree does not work here: %w", err)
		}
		if free < p.o.memFree/2 {
			return endYoungest, nil
		}
		if free < p.o.memFree {
			return holdOn, nil
		}
	}
	if p.o.noSwap {
		if busy, err := p.swaps(); err != nil {
			return holdOn, fmt.Errorf("--noswap does not work here: %w", err)
		} else if busy {
			return holdOn, nil
		}
	}
	if p.o.limit != "" {
		return p.runLimit()
	}
	return goOn, nil
}

// runLimit runs the command of --limit.
func (p *run) runLimit() (verdict, error) {
	name, arg, _ := strings.Cut(strings.TrimSpace(p.o.limit), " ")
	switch name {
	case "mem":
		n, err := parseSize(strings.TrimSpace(arg))
		if err != nil {
			return holdOn, fmt.Errorf("--limit mem needs a size")
		}
		free, err := freeMemory(p.inv)
		if err != nil {
			return holdOn, fmt.Errorf("--limit mem does not work here: %w", err)
		}
		switch {
		case free < n/2:
			return endYoungest, nil
		case free < n:
			return holdOn, nil
		}
		return goOn, nil
	case "load":
		n, err := p.parseSlots(strings.TrimSpace(arg))
		if err != nil {
			return holdOn, fmt.Errorf("--limit load needs a number")
		}
		busy, err := p.busyProcesses()
		if err != nil {
			return holdOn, fmt.Errorf("--limit load does not work here: %w", err)
		}
		if busy >= max(n, 0.01) {
			return holdOn, nil
		}
		return goOn, nil
	case "io":
		return holdOn, errors.New("hail does not have --limit io. A command of your own can take its place")
	}
	child := *p.inv
	child.Stdin, child.Env = p.null, p.env
	child.Stdout, child.Stderr = p.direct, p.directErr
	res, err := p.inv.Runner.Run(p.ctx, &child, p.shell.argv(p.o.limit))
	switch {
	case err != nil:
		return holdOn, fmt.Errorf("running the command of --limit: %w", plainError{err})
	case res.Status == 0:
		return goOn, nil
	case res.Status == 2:
		return endYoungest, nil
	}
	return holdOn, nil
}

// busyProcesses returns the number of the processes that run or wait for a
// disk, without parallel itself.
func (p *run) busyProcesses() (float64, error) {
	procs := p.inv.Host.Procs
	if procs == nil {
		return 0, errors.ErrUnsupported
	}
	pids, err := procs.PIDs()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, pid := range pids {
		if pid == p.inv.PID() {
			continue
		}
		b, err := procs.ReadFile(pid, "stat")
		if err != nil {
			continue
		}
		s := string(b)
		s = strings.TrimSpace(s[strings.LastIndexByte(s, ')')+1:])
		if s != "" && (s[0] == 'R' || s[0] == 'D') {
			n++
		}
	}
	return float64(n), nil
}

// freeMemory returns the bytes of memory that programs can take.
func freeMemory(inv *applet.Invocation) (int64, error) {
	f, err := procFields(inv, "meminfo")
	if err != nil {
		return 0, err
	}
	if n, ok := f["MemAvailable:"]; ok {
		return n * 1024, nil
	}
	n, ok := f["MemFree:"]
	if !ok {
		return 0, errors.ErrUnsupported
	}
	return (n + f["Buffers:"] + f["Cached:"]) * 1024, nil
}

// procFields reads the lines of a file of /proc: a name and a number.
func procFields(inv *applet.Invocation, name string) (map[string]int64, error) {
	if inv.Host.Procs == nil {
		return nil, errors.ErrUnsupported
	}
	b, err := inv.Host.Procs.ReadFile(0, name)
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); len(f) > 1 {
			if n, err := strconv.ParseInt(f[1], 10, 64); err == nil {
				out[f[0]] = n
			}
		}
	}
	return out, nil
}

// swapPeriod is how often --noswap looks at the counters.
const swapPeriod = 10 * time.Second

// swaps reports whether the computer swaps in and out. It compares the
// counters of one second, once in ten seconds.
func (p *run) swaps() (bool, error) {
	if now := p.inv.Now(); now.Before(p.swapNext) {
		return p.swapBusy, nil
	}
	a, err := procFields(p.inv, "vmstat")
	if err != nil {
		return false, err
	}
	if _, ok := a["pswpin"]; !ok {
		return false, errors.ErrUnsupported
	}
	if err := p.inv.Sleep(p.ctx, time.Second); err != nil {
		return true, nil
	}
	b, err := procFields(p.inv, "vmstat")
	if err != nil {
		return false, err
	}
	p.swapBusy = b["pswpin"] > a["pswpin"] && b["pswpout"] > a["pswpout"]
	p.swapNext = p.inv.Now().Add(swapPeriod)
	return p.swapBusy, nil
}

// suspend stops and continues jobs for --memsuspend. With less than twice the
// size free it stops the jobs that started last, one at each call, and it
// never stops the oldest job. With less than the size free it stops all
// others.
func (p *run) suspend() error {
	free, err := freeMemory(p.inv)
	if err != nil {
		return fmt.Errorf("--memsuspend does not work here: %w", err)
	}
	var list []*job
	for _, j := range p.slots {
		if j != nil {
			list = append(list, j)
		}
	}
	slices.SortFunc(list, func(a, b *job) int { return a.start.Compare(b.start) })
	switch {
	case len(list) == 0:
	case free < p.o.memSuspend:
		for _, j := range list[1:] {
			p.pause(j, true)
		}
		p.pause(list[0], false)
	case free < 2*p.o.memSuspend:
		for i := len(list) - 1; i > 0; i-- {
			if !list[i].stopped {
				p.pause(list[i], true)
				break
			}
		}
	default:
		for _, j := range list {
			if j.stopped {
				p.pause(j, false)
				break
			}
		}
	}
	return nil
}

// pause stops the job j, or lets it go on.
func (p *run) pause(j *job, stop bool) {
	if j.stopped == stop {
		return
	}
	j.stopped = stop
	name := "CONT"
	if stop {
		name = "STOP"
	}
	if sig, ok := signame.Parse(name); ok {
		j.send(sig)
	}
}

// sleepUntil returns a channel that closes at the time t, and a function that
// ends the wait. The channel is nil when t is zero.
func (p *run) sleepUntil(t time.Time) (<-chan struct{}, func()) {
	if t.IsZero() {
		return nil, func() {}
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(p.ctx))
	ch := make(chan struct{})
	task := applet.Go(func() {
		if d := t.Sub(p.inv.Now()); d > 0 && p.inv.Sleep(ctx, d) != nil {
			return
		}
		close(ch)
	})
	return ch, func() {
		cancel()
		_ = task.Wait()
	}
}
