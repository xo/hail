package parallel

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/signame"
	"github.com/xo/hail/applets/internal/moreutils"
	"github.com/xo/hail/vfs"
)

// run is one run of parallel.
type run struct {
	ctx context.Context
	inv *applet.Invocation
	o   *options

	// single is true for sem, which runs one job without arguments and gives
	// it the standard input.
	single bool

	shell   *shell
	env     applet.Environ
	rep     *replacer
	feedObj *feed
	batches *batcher
	// blocks gives the blocks of --pipe and --pipe-part, or is nil.
	blocks func() (*block, error)
	// logged holds the jobs of --retry-failed.
	logged []logged
	// feedNames holds the names of the arguments of --header.
	feedNames []string
	// done holds the numbers of the jobs that --resume leaves out.
	done map[int]bool

	cmd, tag, wd, results *template
	filters               []*template
	templates             [][2]*template

	out       *printer
	table     *table
	direct    io.Writer
	directErr io.Writer
	null      io.Reader
	// in is the standard input of --pipe.
	in io.Reader
	// terminal is the terminal of --tty, or nil. asks reads the answers of
	// -p.
	terminal io.ReadCloser
	asks     *bufio.Reader
	temp     string
	temps    tempFiles
	log      vfs.File
	closers  []io.Closer

	halt     *halt
	termSeq  []killStep
	delay    time.Duration
	autoWait bool
	timeout  time.Duration
	// timeoutPart is the timeout as a part of the median of times.
	timeoutPart float64
	times       []time.Duration

	slotSpec slotSpec
	maxJobs  int
	autoJobs float64
	maxLoad  float64
	swapNext time.Time
	swapBusy bool

	// The state of the loop.
	slots     []*job
	busy      int
	seq       int
	retry     []*job
	fetching  bool
	fetcher   *applet.Task
	fetched   chan fetched
	ended     chan *job
	noMore    bool
	barrier   bool
	stopping  bool
	aborted   bool
	nextStart time.Time
	nextCheck time.Time
	nextPause time.Time
	needTotal bool
	total     int
	doneCount int
	failCount int
	lastEnd   time.Time
	progress  progress
	err       error

	// mu guards over, busy and the fields lost, timedOut and again of a
	// job.
	mu sync.Mutex
	// over is true when parallel ends its jobs.
	over bool
}

// fetched is what the task that reads the arguments gives to the loop.
type fetched struct {
	job     *job
	barrier bool
	end     bool
	hold    verdict
	total   int
	err     error
}

// message writes a line of parallel to the standard error.
func (p *run) message(format string, args ...any) {
	s := moreutils.Shown(p.inv, 2, fmt.Sprintf(format, args...))
	_, _ = io.WriteString(stderr{p.out}, "parallel: "+s+"\n")
}

// warn writes a warning.
func (p *run) warn(format string, args ...any) {
	p.message("Warning: "+format, args...)
}

// showCommand returns the command line cmd for a message.
func (p *run) showCommand(cmd string) string {
	return moreutils.Shown(p.inv, 2, cmd) + "\n"
}

// setup reads the options and opens the files.
func (p *run) setup(operands []string) error {
	o := p.o
	var err error
	if p.halt, err = parseHalt(o.halt); err != nil {
		return err
	}
	if p.termSeq, err = parseTermSeq(o.termSeq); err != nil {
		return err
	}
	if err := p.setTimes(); err != nil {
		return err
	}
	if (o.resume || o.resumeFailed) && o.joblog == "" && o.results == "" {
		return errors.New("--resume and --resume-failed require --joblog or --results.")
	}
	if o.retryFailed && o.joblog == "" {
		return errors.New("--retry-failed requires --joblog.")
	}
	for _, s := range o.sshLogins {
		for _, host := range strings.Split(s, ",") {
			n, name, ok := strings.Cut(host, "/")
			if !ok {
				n, name = "", host
			}
			if name != ":" {
				return &absentError{option: "-S " + host, reason: reasonRemote}
			}
			if n != "" && !o.jobsSet {
				o.jobs, o.jobsSet = n, true
			}
		}
	}
	if p.inv.Runner == nil && !o.dryRun && o.shellQuote == 0 {
		return moreutils.ErrNoRunner
	}
	if err := p.setSlots(); err != nil {
		return err
	}
	if o.load != "" {
		if p.maxLoad, err = p.parseSlots(o.load); err != nil {
			return &usageError{fmt.Sprintf("the value %q of --load is not a number", o.load)}
		}
		p.maxLoad = max(p.maxLoad, 0.01)
	}
	if p.shell, err = findShell(p.inv); err != nil {
		return err
	}
	p.temp = p.tempDir()
	p.env = p.environment()
	if o.tty && !o.modeSet {
		o.mode = outDirect
	}
	if o.tty || o.openTTY {
		// Without a terminal, the jobs run as they do without the option.
		if t, err := moreutils.OpenTerminal(p.inv); err == nil {
			p.closers = append(p.closers, t.In)
			p.terminal = t.In
		}
	}
	if null, err := p.inv.Open("/dev/null"); err == nil {
		p.closers = append(p.closers, null)
		p.null = null
	} else {
		p.null = strings.NewReader("")
	}
	if p.single {
		p.null = p.inv.Stdin
	}
	p.direct, p.directErr = moreutils.ShareWriter(p.inv.Stdout), moreutils.ShareWriter(p.inv.Stderr)
	if o.cat || o.fifo {
		o.pipe = o.pipe || !o.pipePart
	}
	if o.dryRun || o.shellQuote > 0 {
		// The order of the output is that of the arguments.
		o.keepOrder, o.verbose = true, 0
		o.mode = outGroup
	}
	if o.retryFailed {
		p.rep = &replacer{quoter: &p.shell.quoter}
		p.logged, err = readLog(p.inv, strings.TrimPrefix(o.joblog, "+"))
		if err != nil {
			return err
		}
		p.logged = slices.DeleteFunc(p.logged, func(l logged) bool { return !l.failed })
		o.tag = false
		return p.openLog()
	}
	if err := p.setSources(operands); err != nil {
		return err
	}
	if p.table, err = p.openTable(); err != nil {
		return err
	}
	if p.table != nil && p.table.w != nil {
		p.closers = append(p.closers, p.table.w)
	}
	p.out.table = p.table
	if o.resume || o.resumeFailed {
		if err := p.readDone(); err != nil {
			return err
		}
	}
	if o.joblog != "" && !o.dryRun && o.shellQuote == 0 {
		if err := p.openLog(); err != nil {
			return err
		}
	}
	p.needTotal = o.eta || o.bar || p.halt.percent || p.rep.usesTotal
	return nil
}

// setTimes reads the options with times.
func (p *run) setTimes() error {
	o := p.o
	if o.delay != "" {
		text, auto := strings.CutSuffix(o.delay, "auto")
		d, err := durationValue("--delay", text)
		if err != nil || d < 0 {
			return &usageError{fmt.Sprintf("the value %q of --delay is not a time", o.delay)}
		}
		p.delay, p.autoWait = d, auto
	}
	if o.timeout == "" {
		return nil
	}
	bad := errors.New("--timeout must be seconds or percentage.")
	if n, ok := strings.CutSuffix(o.timeout, "%"); ok {
		f, err := strconv.ParseFloat(n, 64)
		if err != nil || !(f > 0) || f > 1e9 {
			return bad
		}
		p.timeoutPart = f / 100
		return nil
	}
	d, err := parseDuration(o.timeout)
	if err != nil || d < 0 {
		return bad
	}
	p.timeout = d
	return nil
}

// setSources reads the command and opens the sources of the arguments.
func (p *run) setSources(operands []string) error {
	o := p.o
	command, sources := splitSources(o, operands)
	p.rep = &replacer{
		quoter: &p.shell.quoter, now: p.inv.Now, zone: p.inv.Zone(), perl: newPerlHelper(p.ctx, p.inv),
		warn: p.warn, warned: map[string]bool{},
		maxJobs: p.slotCount,
		total: func() int {
			n, err := p.countJobs()
			if err != nil {
				p.setErr(err)
			}
			return n
		},
	}
	if err := p.rep.define(o); err != nil {
		return err
	}
	for i, s := range o.match {
		if n, ok := strings.CutPrefix(s, "+"); ok {
			if k, err := strconv.Atoi(n); err == nil && k > 0 && k <= len(o.match) && k != i+1 && !strings.HasPrefix(o.match[k-1], "+") {
				s = o.match[k-1]
			}
		}
		re, err := userRegexp(s)
		if err != nil {
			return err
		}
		if s == "" {
			re = nil
		}
		p.rep.match = append(p.rep.match, re)
	}
	if p.single {
		return p.setTemplates(command, false)
	}
	piped := o.pipe || o.pipePart
	var parts []string
	if o.pipePart {
		// The files are the data, and the lists are arguments.
		var rest []*source
		for _, s := range sources {
			if s.file == "" {
				rest = append(rest, s)
				continue
			}
			parts = append(parts, s.file)
		}
		if sources = rest; len(parts) == 0 {
			return errors.New("--pipe-part is incompatible with the standard input. Use --pipe-part with -a or ::::.")
		}
	}
	if len(sources) == 0 && !piped {
		sources = []*source{{file: "-"}}
		if p.inv.IsTerminal(0) {
			p.warn("parallel reads its arguments from the terminal. Ctrl-D ends them.")
		}
	}
	var err error
	fo := *o
	if piped {
		fo.headerSet, fo.maxLinesSet = false, false // they belong to the data
	}
	if p.feedObj, err = newFeed(p.inv, &fo, sources, p.warn); err != nil {
		return err
	}
	p.feedNames = p.feedObj.names
	p.rep.setNames(p.feedNames)
	if err := p.setTemplates(command, piped); err != nil {
		return err
	}
	if piped {
		fo.maxArgsSet, fo.context, fo.many, fo.xargs = false, false, false, true
	}
	p.batches = newBatcher(&fo, p.feedObj, p.rep, p.cmd, func() int { return p.maxJobs })
	switch {
	case o.pipePart:
		s, err := p.newParter(parts)
		if err != nil {
			return err
		}
		p.blocks = s.next
	case o.pipe:
		p.in = p.inv.Stdin
		s, err := p.newSplitter()
		if err != nil {
			return err
		}
		p.blocks = s.next
	}
	return nil
}

// setTemplates reads the command and the other texts with replacement
// strings.
func (p *run) setTemplates(command []string, piped bool) error {
	o, r := p.o, p.rep
	// -X, -N and -L repeat the word around a replacement string, and -n, -l,
	// -m and --xargs put the arguments together inside the word.
	context := o.context || o.maxArgsSet && o.maxReplace || !o.maxArgsSet && o.maxLinesSet && !o.joinLines && !o.many && !o.xargs
	if o.cat || o.fifo {
		// {} is the name of the file.
		r.defs = slices.DeleteFunc(r.defs, func(d *definition) bool { return d.tag == o.replaceStr })
		r.defs = append([]*definition{native(o.replaceStr, true, func(c *scope) {
			c.cur, c.plain = str(`"$PARALLEL_TMP"`), true
		})}, r.defs...)
	}
	p.cmd = &template{}
	var err error
	if o.quote {
		for _, w := range command {
			if err := r.add(p.cmd, w, context, true); err != nil {
				return err
			}
		}
	} else {
		s := strings.Join(command, " ")
		if len(command) == 0 && !piped {
			s = o.replaceStr
		}
		if p.cmd.plain, err = r.startsPlain(s); err != nil {
			return err
		}
		p.cmd.plain = p.cmd.plain || p.single
		if err := r.add(p.cmd, s, context, false); err != nil {
			return err
		}
	}
	if !p.cmd.found && !piped && !p.single {
		if err := r.add(p.cmd, o.replaceStr, context, false); err != nil {
			return err
		}
	}
	if len(command) == 0 && piped {
		return errors.New("--pipe and --pipe-part need a command.")
	}
	plain := func(s string) *template {
		t, terr := r.newTemplate(s, false, true)
		if err == nil {
			err = terr
		}
		return t
	}
	tag := o.tagString
	if tag == "" {
		tag = o.replaceStr
	}
	if o.tag {
		if p.tag, err = r.newTemplate(tag, context, true); err != nil {
			return err
		}
	}
	if o.workDir != "" && o.workDir != "." && o.workDir != "..." {
		p.wd = plain(o.workDir)
	}
	if o.results != "" {
		p.results = plain(o.results)
	}
	for _, f := range o.filter {
		p.filters = append(p.filters, plain(f))
	}
	for _, t := range o.templates {
		file, name, ok := strings.Cut(t, "=")
		if !ok {
			return errors.New("--template must be FILE=NAME.")
		}
		text, terr := readWhole(p.inv, file)
		if terr != nil {
			return terr
		}
		p.templates = append(p.templates, [2]*template{plain(text), plain(name)})
	}
	return err
}

// maxTemplate is the largest file of --template.
const maxTemplate = 16 << 20

// readWhole reads the file name.
func readWhole(inv *applet.Invocation, name string) (string, error) {
	f, err := inv.Open(name)
	if err != nil {
		return "", cannotOpen(name, err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxTemplate+1))
	if err == nil && len(b) > maxTemplate {
		err = fmt.Errorf("it is larger than %d bytes", maxTemplate)
	}
	if err != nil {
		return "", fmt.Errorf("reading %q: %w", name, err)
	}
	return string(b), nil
}

// readDone finds the jobs that --resume leaves out.
func (p *run) readDone() error {
	p.done = map[int]bool{}
	if p.o.joblog == "" {
		return nil // the files of --results tell, one by one
	}
	list, err := readLog(p.inv, strings.TrimPrefix(p.o.joblog, "+"))
	for _, l := range list {
		p.done[l.seq] = !p.o.resumeFailed || !l.failed
	}
	return err
}

// setErr keeps the first error that ends parallel.
func (p *run) setErr(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err == nil {
		p.err = err
	}
}

// fetch reads the arguments of the next job, whose slot is slot. It runs in a
// task of its own, because the arguments can come slowly.
func (p *run) fetch(slot int) (f fetched) {
	if p.needTotal {
		p.needTotal = false
		n, err := p.countJobs()
		if err != nil {
			return fetched{err: err}
		}
		p.total = n
	}
	f.total = p.total
	if p.limited() {
		v, err := p.checkLimits()
		if err != nil || v != goOn {
			return fetched{hold: v, err: err, total: p.total}
		}
	}
	for f.err == nil && p.ctx.Err() == nil {
		j, barrier, err := p.nextJob(slot)
		f.err = err
		if j == nil && !barrier || err != nil {
			f.end = true
			return f
		}
		if barrier {
			f.barrier = true
			return f
		}
		ok, err := p.build(j)
		if f.err = err; ok && err == nil {
			f.job = j
			return f
		}
		p.out.skip(j.seq)
	}
	f.end = true
	return f
}

// countJobs returns the number of jobs.
func (p *run) countJobs() (int, error) {
	switch {
	case p.o.totalJobs > 0:
		return p.o.totalJobs, nil
	case p.o.retryFailed:
		return len(p.logged), nil
	case p.single:
		return 1, nil
	case p.blocks != nil:
		return 0, nil // the input does not tell it
	}
	return p.batches.total()
}

// nextJob returns a job with the next arguments, or a barrier. It returns
// neither at the end.
func (p *run) nextJob(slot int) (j *job, barrier bool, err error) {
	j = &job{slot: slot, signals: make(chan syscall.Signal, 16)}
	if p.o.retryFailed {
		if len(p.logged) == 0 {
			return nil, false, nil
		}
		j.seq, j.cmd = p.logged[0].seq, p.logged[0].cmd
		p.logged = p.logged[1:]
		return j, false, nil
	}
	if p.single {
		if p.seq > 0 {
			return nil, false, nil
		}
		p.seq, j.seq, j.args = 1, 1, []string{""}
		return j, false, nil
	}
	if p.blocks != nil {
		b, err := p.blocks()
		if b == nil || err != nil {
			return nil, false, err
		}
		j.block, j.blank = b, true
	}
	b, err := p.batches.next()
	switch {
	case err != nil:
		return nil, false, err
	case b == nil && p.blocks == nil:
		return nil, false, nil
	case b != nil && b.barrier:
		return nil, true, nil
	case b != nil:
		j.args, j.columns, j.blank = b.args(), b.columns(), false
	}
	p.seq++
	j.seq = p.seq
	return j, false, nil
}

// build makes the command line of j and its other texts. ok is false for a
// job that does not run.
func (p *run) build(j *job) (ok bool, err error) {
	if p.o.retryFailed {
		return true, nil
	}
	if p.done[j.seq] {
		return false, nil
	}
	w := &row{args: j.args, seq: j.seq, slot: j.slot}
	if j.blank {
		w.args = []string{""}
	}
	texts := []struct {
		t   *template
		set *string
	}{{p.cmd, &j.cmd}, {p.tag, &j.tag}, {p.wd, &j.dir}}
	for _, t := range texts {
		if t.t == nil {
			continue
		}
		if *t.set, err = p.rep.render(t.t, w); err != nil {
			if errors.Is(err, errSkip) {
				err = nil
			}
			return false, err
		}
	}
	if p.batches != nil && p.batches.max > 0 && len(j.cmd) >= p.batches.max {
		return false, p.batches.tooLong(len(j.cmd), [][]string{j.args})
	}
	for _, t := range p.filters {
		if ok, err := p.passes(t, w); err != nil || !ok {
			return false, err
		}
	}
	if p.o.dryRun {
		j.text = j.cmd + "\n"
		return true, nil
	}
	if p.o.shellQuote > 0 {
		j.text = j.cmd
		for range p.o.shellQuote {
			j.text = p.shell.quoter.quote(j.text)
		}
		j.text += "\n"
		return true, nil
	}
	if p.o.results != "" && p.table == nil {
		if j.files[0], j.files[1], j.files[2], err = p.resultPath(j); err != nil {
			return false, err
		}
		if p.o.resume {
			if _, err := p.inv.Stat(j.files[2]); err == nil {
				return false, nil
			}
		}
	}
	if p.o.interactive {
		if yes, err := p.ask(j.cmd); err != nil || !yes {
			return false, err
		}
	}
	if err := p.setDir(j); err != nil {
		return false, err
	}
	for _, t := range p.templates {
		if err := p.fillTemplate(t, j, w); err != nil {
			return false, err
		}
	}
	return true, nil
}

// passes reports whether the job w passes the filter t.
func (p *run) passes(t *template, w *row) (bool, error) {
	s, err := p.rep.render(t, w)
	if errors.Is(err, errSkip) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	x, err := parseExpr(s)
	if err != nil {
		if p.o.plus && len(t.words) == 1 && len(t.words[0].segments) == 1 && len(t.words[0].segments[0].pieces) == 1 {
			return true, nil // {uniq} or {choose_k} alone, which did not skip
		}
		return false, fmt.Errorf("the filter %q is not an expression that hail reads", s)
	}
	c := &scope{arg: w.args, seq: w.seq, slot: w.slot, total: p.rep.total, maxJobs: p.maxJobs, quoter: p.rep.quoter, now: p.rep.now, zone: p.rep.zone}
	v := x.run(c)
	return v.Bool() && !c.skip, nil
}

// ask asks on the terminal whether to run cmd.
func (p *run) ask(cmd string) (bool, error) {
	if p.asks == nil {
		t, err := moreutils.OpenTerminal(p.inv)
		if err != nil {
			return false, cannotOpen("/dev/tty", errors.Unwrap(err))
		}
		p.closers = append(p.closers, t.In)
		p.asks = bufio.NewReader(t.In)
	}
	_, _ = io.WriteString(stderr{p.out}, moreutils.Shown(p.inv, 2, cmd)+" ?...")
	line, err := p.asks.ReadSlice('\n')
	if err != nil && len(line) == 0 {
		return false, nil
	}
	return line[0] == 'y' || line[0] == 'Y', nil
}

// setDir makes the directory of the job j.
func (p *run) setDir(j *job) error {
	if p.o.workDir == "..." {
		host := "local"
		if p.inv.Host.System != nil {
			if u, err := p.inv.Host.System.Uname(); err == nil && u.Nodename != "" {
				host = resultName(u.Nodename)
			}
		}
		j.dir = fmt.Sprintf("%s/tmp/%s-%d-%d", parallelHome(p.inv), host, p.inv.PID(), j.seq)
		j.dirGoes = p.o.cleanup
	}
	if j.dir == "" {
		return nil
	}
	j.dir = p.inv.Abs(j.dir)
	return makeDirs(p.inv, j.dir)
}

// fillTemplate writes a file of --template for the job j.
func (p *run) fillTemplate(t [2]*template, j *job, w *row) error {
	text, err := p.rep.render(t[0], w)
	if err != nil {
		return err
	}
	name, err := p.rep.render(t[1], w)
	if err != nil {
		return err
	}
	f, err := p.inv.OpenFile(name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
	if err != nil {
		return cannotOpen(name, err)
	}
	_, err = io.WriteString(f, text)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("writing %q: %w", name, plainError{err})
	}
	if p.o.cleanup {
		j.remove = append(j.remove, name)
	}
	return nil
}

// parallelHome returns the folder of the files of parallel.
func parallelHome(inv *applet.Invocation) string {
	if dir := inv.Env.Get("PARALLEL_HOME"); dir != "" {
		return strings.TrimRight(dir, "/")
	}
	return strings.TrimRight(inv.Env.Get("HOME"), "/") + "/.parallel"
}

// signals holds the signals that parallel acts on.
type signals struct {
	usr1, usr2 syscall.Signal
	ch         <-chan os.Signal
	stop       func()
}

// catchSignals starts to catch the signals of parallel.
func (p *run) catchSignals() *signals {
	s := &signals{}
	list := p.inv.Unignored(syscall.SIGINT, syscall.SIGTERM, applet.SIGHUP)
	if sig, ok := signame.Parse("USR1"); ok {
		s.usr1 = sig
		list = append(list, sig)
	}
	if sig, ok := signame.Parse("USR2"); ok {
		s.usr2 = sig
		list = append(list, sig)
	}
	s.ch, s.stop = p.inv.CatchSignals(list...)
	return s
}

// holdTime is how long parallel waits before it looks at the limits again.
const holdTime = 500 * time.Millisecond

// loop starts the jobs and waits for them.
func (p *run) loop() applet.Result {
	p.fetched = make(chan fetched, 1)
	p.ended = make(chan *job, 1)
	p.progress = progress{p: p, on: p.o.progress || p.o.bar, begin: p.inv.Now()}
	sigs := p.catchSignals()
	defer sigs.stop()
	ctxDone := p.ctx.Done()
	for {
		p.start()
		p.progress.show()
		if p.busy == 0 && !p.fetching && (p.noMore || p.stopping) && (len(p.retry) == 0 || p.stopping) {
			break
		}
		if p.busy == 0 && p.stopping {
			break // the task that reads the arguments does not count
		}
		wake, stop := p.sleepUntil(p.wake())
		select {
		case f := <-p.fetched:
			p.take(f)
		case j := <-p.ended:
			p.finish(j)
		case sig := <-sigs.ch:
			p.signal(sigs, sig)
		case <-ctxDone:
			ctxDone = nil
			p.abort(nil)
		case <-wake:
		}
		stop()
		p.tick()
		if p.aborted && p.killed() {
			break
		}
		if err := p.out.failed(); err != nil && !p.aborted {
			p.abort(nil)
		}
	}
	return p.close()
}

// lastWait is the least time that parallel waits for a job after the last
// signal. The runner sends the signal in a task of its own, and a parallel that
// ends before that leaves the job alive. A job that ends stops the wait.
const lastWait = 2 * time.Second

// killed reports whether every step of --term-seq is over for each job, so
// that parallel does not wait longer for a job that no signal ends.
func (p *run) killed() bool {
	now := p.inv.Now()
	for _, j := range p.slots {
		if j != nil && (j.kill == nil || len(j.kill.steps) > 0 || now.Before(j.kill.next)) {
			return false
		}
	}
	return true
}

// start starts jobs while slots are free.
func (p *run) start() {
	for !p.stopping && !p.fetching && p.out.failed() == nil {
		if p.busy >= p.slotCount() || p.barrier && p.busy > 0 {
			return
		}
		p.barrier = false
		now := p.inv.Now()
		if now.Before(p.nextStart) || now.Before(p.nextCheck) {
			return
		}
		slot := p.freeSlot()
		if len(p.retry) > 0 {
			j := p.retry[0]
			p.retry = p.retry[1:]
			j.slot = slot
			p.launch(j)
			continue
		}
		if p.noMore {
			return
		}
		p.rereadSlots()
		if p.busy >= p.slotCount() {
			return
		}
		p.fetching = true
		if p.o.dryRun || p.o.shellQuote > 0 {
			// Nothing else runs, so the loop has no need of a task.
			p.take(p.fetch(slot))
			continue
		}
		p.fetcher = applet.Go(func() {
			f := fetched{end: true}
			defer func() { p.fetched <- f }()
			f = p.fetch(slot)
		})
	}
}

// freeSlot returns the lowest slot that is free.
func (p *run) freeSlot() int {
	for i, j := range p.slots {
		if j == nil {
			return i + 1
		}
	}
	p.slots = append(p.slots, nil)
	return len(p.slots)
}

// take acts on what the task that reads the arguments gave.
func (p *run) take(f fetched) {
	p.fetching = false
	p.total = f.total
	if p.fetcher != nil && f.err == nil {
		f.err = p.fetcher.Wait() // a panic
	}
	switch {
	case f.err != nil:
		p.setErr(f.err)
		p.noMore = true
		p.stopping = true
	case f.end:
		p.noMore = true
	case f.barrier:
		p.barrier = true
	case f.hold != goOn:
		p.nextCheck = p.inv.Now().Add(holdTime)
		if f.hold == endYoungest {
			p.endYoungest()
		}
	case p.stopping:
		p.out.skip(f.job.seq) // a signal came while the arguments did
	default:
		p.launch(f.job)
	}
}

// launch starts the job j in its slot.
func (p *run) launch(j *job) {
	now := p.inv.Now()
	p.slots[j.slot-1] = j
	p.mu.Lock()
	p.busy++
	j.tries++
	j.lost, j.timedOut, j.again, j.kill, j.stopped = false, false, false, nil, false
	p.mu.Unlock()
	for len(j.signals) > 0 {
		<-j.signals
	}
	j.start = now
	if p.delay > 0 {
		p.nextStart = now.Add(p.delay)
	}
	j.limit = time.Time{}
	if d := p.jobLimit(); d > 0 {
		j.limit = now.Add(d)
	}
	p.progress.arg = strings.Join(j.args, " ")
	if j.text == "" {
		if err := p.prepare(j); err != nil {
			p.setErr(err)
			p.stopping, p.noMore = true, true
			j.drop()
			p.release(j)
			return
		}
		if p.o.mode == outDirect && p.o.verbose > 0 && !j.shown {
			j.shown = true
			_, _ = io.WriteString(p.direct, j.cmd+"\n")
		}
	}
	if p.o.trace && !p.o.interactive {
		_, _ = io.WriteString(stderr{p.out}, p.showCommand(j.cmd))
	}
	p.runJob(j)
}

// release frees the slot of j.
func (p *run) release(j *job) {
	p.slots[j.slot-1] = nil
	p.mu.Lock()
	p.busy--
	p.mu.Unlock()
}

// jobLimit returns the time that a job can take, or 0.
func (p *run) jobLimit() time.Duration {
	if p.timeoutPart == 0 {
		return p.timeout
	}
	if len(p.times) < 3 {
		return 0
	}
	return time.Duration(float64(p.times[len(p.times)/2]) * p.timeoutPart)
}

// finish acts on the end of the job j.
func (p *run) finish(j *job) {
	p.release(j)
	if err := j.task.Wait(); err != nil { // a panic
		p.setErr(err)
		p.end()
		return
	}
	if j.again && !p.over {
		if j.startErr != nil && noMore(j.startErr) {
			p.warn("The system starts no more processes. parallel goes on with %d jobs at once.", max(p.busy, 1))
			p.maxJobs = max(p.busy, 1)
			p.autoJobs = min(p.autoJobs, float64(p.maxJobs))
			j.tries--
		} else {
			p.tune(j)
		}
		if j.failed() && j.lost && !j.timedOut {
			j.tries-- // --memfree ended it, and it starts again
		}
		p.retry = append(p.retry, j)
		return
	}
	if j.dirGoes {
		_ = removeTree(p.inv, j.dir, 0)
	}
	if j.text != "" {
		return
	}
	if j.startErr != nil {
		p.message("Error: Cannot run %s: %s", p.shell.path, applet.ErrorText(j.startErr))
	}
	if j.lost && !j.timedOut {
		return // parallel ended it, and it does not count
	}
	p.doneCount++
	p.lastEnd = j.end
	p.failCount += b2i(j.failed())
	p.tune(j)
	if !j.failed() && p.timeoutPart > 0 && len(p.times) < maxTimes {
		d := j.end.Sub(j.start)
		i, _ := slices.BinarySearch(p.times, d)
		p.times = slices.Insert(p.times, i, d)
	}
	if err := p.writeLog(j); err != nil {
		p.setErr(err)
		p.stopping = true
	}
	p.checkHalt(j)
}

// maxTimes is the most times of jobs that --timeout N% keeps.
const maxTimes = 10000

// tune changes the wait of --delay and the number of -j that end in auto.
func (p *run) tune(j *job) {
	if p.autoWait {
		if j.failed() {
			p.delay = min(p.delay*13/10, maxDuration)
		} else {
			p.delay = p.delay * 9 / 10
		}
	}
	if p.slotSpec.auto {
		if j.failed() {
			p.autoJobs = max(p.autoJobs*0.9, 1)
		} else {
			p.autoJobs = min(p.autoJobs*1.02, float64(p.maxJobs))
		}
	}
}

// checkHalt acts on --halt after the end of the job j.
func (p *run) checkHalt(j *job) {
	h := p.halt
	if !h.counts(j.failed()) || p.over {
		return
	}
	if !p.single {
		p.message("This job %s:", h.word())
		_, _ = io.WriteString(stderr{p.out}, p.showCommand(j.cmd))
	}
	code, _ := j.status()
	if !h.add(code&0xff, p.total) {
		return
	}
	p.stopping = true
	if h.when == "now" {
		p.end()
		return
	}
	if p.busy > 0 {
		p.message("Starting no more jobs. Waiting for %d jobs to finish.", p.busy)
	}
}

// end ends every job.
func (p *run) end() {
	p.stopping = true
	p.mu.Lock()
	p.over = true
	p.mu.Unlock()
	for _, j := range p.slots {
		if j != nil {
			p.kill(j)
		}
	}
	p.tick()
}

// kill starts to end the job j.
func (p *run) kill(j *job) {
	if j.kill != nil {
		return
	}
	p.mu.Lock()
	j.lost = true
	p.mu.Unlock()
	j.kill = &killer{steps: p.termSeq}
	p.pause(j, false)
}

// endYoungest ends the job that started last, which runs again later.
func (p *run) endYoungest() {
	var last *job
	for _, j := range p.slots {
		if j != nil && (last == nil || j.start.After(last.start)) {
			last = j
		}
	}
	if last == nil || last.kill != nil || p.busy < 2 {
		return
	}
	p.mu.Lock()
	last.again = true
	p.mu.Unlock()
	p.kill(last)
}

// later returns the later one of two times.
func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// abort ends parallel. sig is the signal that ends it, or nil.
func (p *run) abort(sig os.Signal) {
	if p.aborted {
		// A second signal does not wait.
		for _, j := range p.slots {
			if j != nil {
				j.send(syscall.SIGKILL)
				j.kill = &killer{next: p.inv.Now().Add(lastWait)}
			}
		}
		return
	}
	p.aborted = true
	p.out.stop()
	p.end()
}

// signal acts on the signal sig.
func (p *run) signal(s *signals, sig os.Signal) {
	switch sig {
	case syscall.SIGINT, syscall.SIGTERM:
		p.abort(sig)
	case applet.SIGHUP:
		if p.stopping {
			return
		}
		p.stopping = true
		p.message("SIGHUP received. No new jobs will be started.")
		p.message("Waiting for these %d jobs to finish. Send SIGTERM to stop now.", p.busy)
		p.listJobs()
	case s.usr1:
		p.listJobs()
	case s.usr2:
		p.progress.on = !p.progress.on
	}
}

// listJobs writes the command lines of the jobs that run.
func (p *run) listJobs() {
	for _, j := range p.slots {
		if j != nil {
			p.message("%s", j.cmd)
		}
	}
}

// pausePeriod is how often --memsuspend looks at the memory.
const pausePeriod = time.Second

// tick does what the time asks for: the end of jobs that ran too long, the
// steps of --term-seq, and --memsuspend.
func (p *run) tick() {
	now := p.inv.Now()
	for _, j := range p.slots {
		if j == nil {
			continue
		}
		if j.kill == nil && !j.limit.IsZero() && !now.Before(j.limit) {
			p.warn("This job was killed because it timed out:")
			p.warn("%s", j.cmd)
			p.mu.Lock()
			j.timedOut = true
			p.mu.Unlock()
			p.kill(j)
		}
		for k := j.kill; k != nil && len(k.steps) > 0 && !now.Before(k.next); {
			j.send(k.steps[0].sig)
			k.next = now.Add(k.steps[0].wait)
			if k.steps = k.steps[1:]; len(k.steps) == 0 {
				k.next = later(k.next, now.Add(lastWait))
			}
		}
	}
	if p.o.memSuspend > 0 && p.busy > 0 && !p.over && !now.Before(p.nextPause) {
		p.nextPause = now.Add(pausePeriod)
		if err := p.suspend(); err != nil {
			p.setErr(err)
			p.end()
		}
	}
}

// wake returns when the loop has something to do though nothing happens, or
// the zero time.
func (p *run) wake() time.Time {
	var at time.Time
	first := func(t time.Time) {
		if !t.IsZero() && (at.IsZero() || t.Before(at)) {
			at = t
		}
	}
	now := p.inv.Now()
	if !p.stopping && !p.fetching && p.busy < p.slotCount() {
		if p.nextStart.After(now) {
			first(p.nextStart)
		}
		if p.nextCheck.After(now) {
			first(p.nextCheck)
		}
	}
	for _, j := range p.slots {
		if j == nil {
			continue
		}
		if j.kill == nil {
			first(j.limit)
		} else if len(j.kill.steps) > 0 || j.kill.next.After(now) {
			first(j.kill.next)
		}
	}
	if p.progress.on && p.busy > 0 {
		first(p.progress.next)
	}
	if p.o.memSuspend > 0 && p.busy > 0 {
		first(p.nextPause)
	}
	return at
}

// close ends the run and returns its result.
func (p *run) close() applet.Result {
	if p.aborted {
		p.leave()
		if err := p.out.failed(); err != nil {
			return p.writeFailed(err)
		}
		if p.ctx.Err() != nil {
			return applet.Canceled(p.ctx)
		}
		return applet.Exit(statusError)
	}
	p.out.flush()
	p.progress.end()
	p.clean()
	if err := p.out.failed(); err != nil {
		return p.writeFailed(err)
	}
	p.mu.Lock()
	err := p.err
	p.mu.Unlock()
	if err != nil {
		p.message("Error: %s", err)
		return applet.Exit(statusError)
	}
	return applet.Exit(p.halt.status(p.failCount, p.total))
}

// writeFailed returns the result after the error err of an output.
func (p *run) writeFailed(err error) applet.Result {
	var we *writeError
	if errors.As(err, &we) {
		return p.inv.WriteError(we.err)
	}
	p.message("Error: %s", err)
	return applet.Exit(statusError)
}

// leave waits for the tasks after an abort. A whole process ends without the
// tasks that still wait, for example for a reader of the output.
func (p *run) leave() {
	for !p.inv.Whole && p.busy > 0 {
		j := <-p.ended
		p.release(j)
	}
	if !p.inv.Whole && p.fetching {
		<-p.fetched
	}
	p.temps.clear()
	if p.busy == 0 && !p.fetching {
		p.clean()
	}
}

// clean closes the files and ends perl.
func (p *run) clean() {
	p.temps.clear()
	if p.fetching {
		return // the task that reads the arguments still uses them
	}
	if p.rep != nil && p.rep.perl != nil {
		p.rep.perl.stop()
	}
	if p.feedObj != nil {
		p.feedObj.close()
	}
	if p.log != nil {
		if err := p.log.Close(); err != nil {
			p.setErr(fmt.Errorf("writing %q: %w", p.o.joblog, plainError{err}))
		}
		p.log = nil
	}
	for _, c := range p.closers {
		_ = c.Close()
	}
	p.closers = nil
}

// removeTree removes the folder dir and what is in it. It follows no link.
func removeTree(inv *applet.Invocation, dir string, depth int) error {
	fsys, name, err := inv.Resolve(dir)
	if err != nil {
		return err
	}
	list, err := fs.ReadDir(fsys, name)
	if err != nil {
		return err
	}
	for _, e := range list {
		p := dir + "/" + e.Name()
		if e.IsDir() && depth < maxTree {
			err = removeTree(inv, p, depth+1)
		} else {
			err = removeFile(inv, p)
		}
		if err != nil {
			return err
		}
	}
	return vfs.Remove(fsys, name)
}

// maxTree is the most levels of a folder that removeTree goes down.
const maxTree = 1000
