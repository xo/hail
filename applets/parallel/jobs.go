package parallel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/signame"
)

// job is one job.
type job struct {
	seq, slot int
	args      []string
	// columns holds the column of each argument in its row.
	columns []int
	// blank is true for a job of --pipe without arguments, whose replacement
	// strings give an empty text.
	blank bool
	// cmd is the command line, and tag the start of each line of output.
	cmd, tag string
	dir      string
	// dirGoes is true when the directory goes away after the job.
	dirGoes bool
	// text is an output that parallel makes itself, as for --dry-run.
	text string
	// shown is true when -v wrote the command line already, and mute when
	// parallel writes nothing for the job.
	shown, mute bool

	// tries counts the runs.
	tries      int
	start, end time.Time
	// limit is when --timeout ends the job, or zero.
	limit time.Time
	// res is how the job ended, and startErr the error of a job that did
	// not start.
	res      applet.Result
	startErr error
	// lost is true for a job that parallel ended itself, timedOut for one
	// that --timeout ended, and again for one that runs again later.
	lost, timedOut, again bool
	// final is true when the job does not run again.
	final   bool
	signals chan syscall.Signal
	kill    *killer
	stopped bool
	task    *applet.Task

	out, err *capture
	lines    [2]*liner
	// files holds the names of the files of --results.
	files [3]string
	block *block
	// extra is the temporary file of --cat or the named pipe of --fifo.
	extra *capture
	// sent and received count the bytes of the input and the output.
	sent, received int64
	// remove holds the files that go away after the job.
	remove []string
}

// failed reports whether the job failed.
func (j *job) failed() bool {
	return j.lost || j.startErr != nil || j.res.Status != 0
}

// status returns the exit status and the signal of the job for --joblog.
func (j *job) status() (code, sig int) {
	switch {
	case j.lost:
		return -1, 15
	case j.res.Signal != 0:
		return j.res.Status, int(j.res.Signal)
	}
	return j.res.Status, 0
}

// rest closes the files of the job until its turn.
func (j *job) rest() {
	j.out.rest()
	j.err.rest()
	for _, l := range j.lines {
		if l != nil && l.spill != nil {
			l.spill.end()
			l.spill.rest()
		}
	}
}

// send sends the signal sig to the job.
func (j *job) send(sig syscall.Signal) {
	select {
	case j.signals <- sig:
	default:
	}
}

// killStep is a step of --term-seq: a signal, and the wait after it.
type killStep struct {
	sig  syscall.Signal
	wait time.Duration
}

// parseTermSeq reads the value of --term-seq.
func parseTermSeq(s string) ([]killStep, error) {
	bad := &usageError{fmt.Sprintf("the value %q of --term-seq is not a list of signals and milliseconds", s)}
	var out []killStep
	f := strings.Split(s, ",")
	for i := 0; i < len(f); i += 2 {
		sig, ok := signame.Parse(strings.TrimSpace(f[i]))
		if !ok {
			return nil, bad
		}
		st := killStep{sig: sig}
		if i+1 < len(f) {
			ms, err := strconv.ParseFloat(strings.TrimSpace(f[i+1]), 64)
			if err != nil || !(ms >= 0) || ms > 1e9 {
				return nil, bad
			}
			st.wait = time.Duration(ms * float64(time.Millisecond))
		}
		out = append(out, st)
	}
	return out, nil
}

// killer ends a job with the steps of --term-seq.
type killer struct {
	steps []killStep
	// next is the time of the next step, or, after the last one, the time at
	// which parallel no longer waits for the job.
	next time.Time
}

// environment returns the variables of every job.
func (p *run) environment() applet.Environ {
	own := map[string]string{
		"PARALLEL_PID":           strconv.Itoa(p.inv.PID()),
		"PARALLEL_SSHLOGIN":      ":",
		"PARALLEL_SSHHOST":       ":",
		"PARALLEL_HOSTGROUPS":    "",
		"PARALLEL_ARGHOSTGROUPS": "",
		"PARALLEL_RSYNC_OPTS":    "-rlDzR",
		"PARALLEL_REMOTE_TMPDIR": "/tmp",
		"PARALLEL_TMP":           "",
		"PARALLEL_SEQ":           "",
		"PARALLEL_JOBSLOT":       "",
		"PARALLEL_JOBSLOT0":      "",
	}
	for _, name := range []string{"PARALLEL_RSYNC_OPTS", "PARALLEL_REMOTE_TMPDIR"} {
		if v, ok := p.inv.Env.Lookup(name); ok {
			own[name] = v
		}
	}
	if p.o.slotVar != "" {
		own[p.o.slotVar] = ""
	}
	var out applet.Environ
	for _, v := range p.inv.Env {
		name, _, _ := strings.Cut(v, "=")
		if _, ok := own[name]; !ok {
			out = append(out, v)
		}
	}
	for _, name := range []string{"PARALLEL_PID", "PARALLEL_SSHLOGIN", "PARALLEL_SSHHOST", "PARALLEL_RSYNC_OPTS", "PARALLEL_REMOTE_TMPDIR"} {
		out = append(out, name+"="+own[name])
	}
	return out
}

// jobEnv returns the variables of the job j.
func (p *run) jobEnv(j *job) applet.Environ {
	env := append(p.env[:len(p.env):len(p.env)],
		"PARALLEL_SEQ="+strconv.Itoa(j.seq),
		"PARALLEL_JOBSLOT="+strconv.Itoa(j.slot),
		"PARALLEL_JOBSLOT0="+strconv.Itoa(j.slot-1))
	if p.o.slotVar != "" {
		env = append(env, p.o.slotVar+"="+strconv.Itoa(j.slot-1))
	}
	if j.block != nil && j.block.name != "" {
		env = append(env, "PARALLEL_TMP="+p.nativeName(j.block.name))
	}
	return env
}

// prepare opens the outputs of j before a run.
func (p *run) prepare(j *job) (err error) {
	j.received = 0
	switch {
	case p.o.mode == outDirect && (p.o.results == "" || p.table != nil) && !p.o.files:
		return nil
	case p.o.results != "" && p.table == nil:
		return p.openResults(j)
	case p.o.mode == outLine && !p.o.files && p.table == nil:
		if j.lines[0] == nil {
			p.liners(j)
		}
		if p.o.verbose > 0 && !j.shown {
			j.shown = true
			_, _ = io.WriteString(j.lines[0], j.cmd+"\n")
			j.lines[0].n = 0
		}
		return nil
	}
	nameless := !p.o.keepOrder
	if p.o.files {
		if j.out, err = p.tempCapture(".par", false); err == nil {
			j.out.keep = true
			j.err, err = p.tempCapture("", nameless)
		}
		return err
	}
	if j.out, err = p.tempCapture("", nameless); err == nil {
		j.err, err = p.tempCapture("", nameless)
	}
	return err
}

// drop removes the outputs of a run that parallel does not write.
func (j *job) drop() {
	if j.out != nil {
		j.out.keep = false
	}
	j.out.remove()
	j.err.remove()
	j.out, j.err = nil, nil
}

// noMore reports whether the error err says that the system can start no more
// processes now.
func noMore(err error) bool {
	for _, e := range []error{syscall.EAGAIN, syscall.EMFILE, syscall.ENFILE, syscall.ENOMEM} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// execute runs the job j once. It runs in a task of its own.
func (p *run) execute(j *job) {
	child := *p.inv
	child.Env = p.jobEnv(j)
	if j.dir != "" {
		child.Dir = j.dir
	}
	child.Stdin = p.null
	if p.terminal != nil {
		child.Stdin = p.terminal
	}
	var in *feeder
	if j.block != nil {
		if in, j.startErr = p.feed(j, &child); j.startErr != nil {
			return
		}
	}
	switch {
	case j.lines[0] != nil:
		child.Stdout, child.Stderr = j.lines[0], j.lines[1]
	case j.out != nil:
		child.Stdout, child.Stderr = j.out.file, j.err.file
	default:
		child.Stdout, child.Stderr = p.direct, p.directErr
	}
	// A job can leave a child behind, which does not hold the job.
	attr := applet.ProcAttr{NewGroup: p.terminal == nil, Signals: j.signals, Arg0: p.shell.name, Leave: true}
	argv := p.shell.argv(j.cmd)
	if p.o.niceSet {
		// A process that is not a shell has no starter that sets the
		// niceness of a child, so nice does it. It becomes the shell.
		nice := p.inv.SelfOf("nice")
		if nice == nil {
			nice = []string{"nice"}
		}
		argv = append(append(nice, "-n", strconv.Itoa(p.o.nice), "--"), argv...)
	}
	ctx := context.WithoutCancel(p.ctx)
	if r, ok := p.inv.Runner.(applet.AttrRunner); ok {
		j.res, j.startErr = r.RunAttr(ctx, &child, argv, attr)
	} else {
		j.res, j.startErr = p.inv.Runner.Run(ctx, &child, argv)
	}
	if in != nil {
		p.fed(j, in, &child)
	}
	if j.startErr != nil {
		j.res = applet.Exit(statusNoStart)
		if errors.Is(j.startErr, fs.ErrNotExist) {
			j.res = applet.Exit(statusNoShell)
		}
	}
	if j.out != nil {
		j.out.end()
		j.err.end()
		j.received = j.out.size
	} else if j.lines[0] != nil {
		p.out.mu.Lock()
		j.received = j.lines[0].n
		p.out.mu.Unlock()
	}
}

// The statuses of a job whose shell did not start.
const (
	statusNoStart = 126
	statusNoShell = 127
)

// runJob runs the job j in a task, writes its output, and tells the loop.
func (p *run) runJob(j *job) {
	j.task = applet.Go(func() {
		defer func() { p.ended <- j }()
		if j.text == "" {
			p.execute(j)
		}
		p.settle(j)
	})
}

// settle decides whether j runs again, and writes its output when it does
// not.
func (p *run) settle(j *job) {
	p.mu.Lock()
	now := p.inv.Now()
	j.end = now
	switch {
	case j.startErr != nil && noMore(j.startErr) && p.busy > 1:
		j.again = true
	case j.failed() && !p.over && (p.o.retries == 0 || j.tries < p.o.retries):
		j.again = true
	}
	again, mute := j.again, p.over && j.lost && !j.timedOut
	p.mu.Unlock()
	if again {
		j.drop()
		return
	}
	j.final, j.mute = true, j.mute || mute
	p.out.finish(j)
	for _, name := range j.remove {
		_ = removeFile(p.inv, name)
	}
}
