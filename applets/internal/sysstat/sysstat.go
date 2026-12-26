// Package sysstat holds what the applets iostat and mpstat share: the first
// line of their reports, the reader of /proc/stat, the colors and the wait
// between two reports. Both follow the programs of sysstat (D47, D51).
package sysstat

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
)

// Options holds the options that both programs have.
type Options struct {
	// Interval is the time between two reports in seconds, or 0 for one
	// report since the start of the system. Count is the number of the
	// reports, or 0 for reports without an end.
	Interval, Count int
	// Decimals is the number of decimal places.
	Decimals int
	JSON     bool
	// Epoch writes a time as the seconds since 1970.
	Epoch bool

	numbers int
}

// New returns the options without an argument.
func New() Options {
	return Options{Decimals: 2}
}

// Number reads the operand s as the interval or the count. isNumber is false
// when s is not a number. ok is false when the reference does not take the
// number.
func (o *Options) Number(s string) (isNumber, ok bool) {
	if strings.Trim(s, "0123456789") != "" {
		return false, true
	}
	// A number that is too large stands for the largest one.
	n, err := strconv.ParseInt("0"+s, 10, 32)
	if err != nil {
		n = math.MaxInt32
	}
	o.numbers++
	switch {
	case o.numbers == 1:
		o.Interval = int(n)
		return true, true
	case o.numbers == 2 && o.Interval > 0 && n > 0:
		o.Count = int(n)
		return true, true
	}
	return true, false
}

// Decimal reads --dec=N. ok is false when s is not that option.
func (o *Options) Decimal(s string) (ok bool) {
	n, ok := strings.CutPrefix(s, "--dec=")
	if !ok || len(n) != 1 || n[0] < '0' || n[0] > '2' {
		return false
	}
	o.Decimals = int(n[0] - '0')
	return true
}

// Host describes the system in the first line of a report.
type Host struct {
	applet.Uname
	// CPUs is the number of processors, with those that do not run.
	CPUs int
}

// ReadHost describes the system.
func ReadHost(inv *applet.Invocation) (Host, error) {
	var h Host
	if inv.Host.System == nil {
		return h, fmt.Errorf("reading the name of the system: %w", errors.ErrUnsupported)
	}
	var err error
	if h.Uname, err = inv.Host.System.Uname(); err != nil {
		return h, err
	}
	for _, name := range Names(inv, "/sys/devices/system/cpu") {
		if n, ok := numbered(name, "cpu"); ok {
			h.CPUs = max(h.CPUs, n+1)
		}
	}
	if h.CPUs == 0 {
		if _, h.CPUs, err = inv.Host.System.NumCPU(); err != nil {
			return h, err
		}
	}
	return h, nil
}

// Names returns the names in the folder dir, or nil when it cannot read it.
func Names(inv *applet.Invocation, dir string) []string {
	fsys, rel, err := inv.Resolve(dir)
	if err != nil {
		return nil
	}
	entries, err := fs.ReadDir(fsys, rel)
	if err != nil {
		return nil
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names
}

// numbered returns N for the name prefixN.
func numbered(name, prefix string) (int, bool) {
	s, ok := strings.CutPrefix(name, prefix)
	if !ok || s == "" || strings.Trim(s, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.ParseUint(s, 10, 16)
	return int(n), err == nil
}

// Proc returns the file /proc/name, as the part Procs of the host gives it.
func Proc(inv *applet.Invocation, name string) ([]byte, error) {
	if inv.Host.Procs == nil {
		return nil, fmt.Errorf("cannot open /proc/%s: %w", name, errors.ErrUnsupported)
	}
	b, err := inv.Host.Procs.ReadFile(0, name)
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return nil, &FileError{Name: "/proc/" + name, Err: err}
	}
	return b, nil
}

// FileError is the error of a file that a report needs.
type FileError struct {
	Name string
	Err  error
}

func (e *FileError) Error() string {
	return "Cannot open " + e.Name + ": " + applet.ErrorText(e.Err)
}

func (e *FileError) Unwrap() error {
	return e.Err
}

// Uptime returns the time since the start of the system, in hundredths of a
// second.
func Uptime(inv *applet.Invocation) (uint64, error) {
	b, err := Proc(inv, "uptime")
	if err == nil {
		first, _, _ := strings.Cut(string(b), " ")
		sec, frac, _ := strings.Cut(strings.TrimSpace(first), ".")
		s, err1 := strconv.ParseUint(sec, 10, 48)
		c, err2 := strconv.ParseUint((frac + "00")[:2], 10, 8)
		if err1 == nil && err2 == nil {
			return s*100 + c, nil
		}
	}
	return 0, errors.New("Cannot read /proc/uptime") //nolint:staticcheck // The message of the reference.
}

// The indexes of a [Times], in the order of /proc/stat.
const (
	User = iota
	Nice
	System
	Idle
	IOWait
	IRQ
	SoftIRQ
	Steal
	Guest
	GuestNice
	numTimes
)

// Times holds the times of a processor in each state, in ticks. User holds
// Guest, and Nice holds GuestNice.
type Times [numTimes]uint64

// Add returns the sums of t and u.
func (t Times) Add(u Times) Times {
	for i := range t {
		t[i] += u[i]
	}
	return t
}

// Since returns the times from prev to t, and their sum. A counter that goes
// back, as that of IOWait can, gives 0.
func (t Times) Since(prev Times) (d Times, total uint64) {
	for i := range t {
		d[i] = Diff(t[i], prev[i])
		if i != Guest && i != GuestNice {
			total += d[i]
		}
	}
	return d, total
}

// Diff returns cur - prev, or 0 when the counter went back.
func Diff(cur, prev uint64) uint64 {
	return cur - min(prev, cur)
}

// Percent returns n as a part of total in percent.
func Percent(n, total uint64) float64 {
	if total == 0 {
		return 0
	}
	return float64(n) / float64(total) * 100
}

// Rate returns n for each second of a time in hundredths of a second.
func Rate(n, centis uint64) float64 {
	return float64(n) / float64(max(centis, 1)) * 100
}

// Stat holds what the reports show of /proc/stat.
type Stat struct {
	Total Times
	// CPUs holds the times of each processor that runs.
	CPUs map[int]Times
	// Interrupts is the number of all interrupts.
	Interrupts uint64
}

// ReadStat reads /proc/stat.
func ReadStat(inv *applet.Invocation) (Stat, error) {
	s := Stat{CPUs: make(map[int]Times)}
	b, err := Proc(inv, "stat")
	if err != nil {
		return s, err
	}
	for line := range strings.Lines(string(b)) {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		var t Times
		for i, v := range f[1:min(len(f), numTimes+1)] {
			t[i], _ = strconv.ParseUint(v, 10, 64)
		}
		if n, ok := numbered(f[0], "cpu"); ok {
			s.CPUs[n] = t
		} else if f[0] == "cpu" {
			s.Total = t
		} else if f[0] == "intr" {
			s.Interrupts = t[0]
		}
	}
	return s, nil
}

// Clean returns s without control characters, which a terminal acts on
// (D82).
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r >= 0x7f && r < 0xa0 {
			return '?'
		}
		return r
	}, s)
}

// iso reports whether S_TIME_FORMAT asks for the times of ISO 8601.
func iso(inv *applet.Invocation) bool {
	return inv.Env.Get("S_TIME_FORMAT") == "ISO"
}

// Date returns the date of the first line.
func Date(inv *applet.Invocation) string {
	now := inv.Now().In(inv.Zone())
	if iso(inv) {
		return now.Format("2006-01-02")
	}
	return now.Format("01/02/06")
}

// Time returns the time t for a report. day asks for the date too, which
// S_TIME_FORMAT can change.
func (o *Options) Time(inv *applet.Invocation, t time.Time, day bool) string {
	t = t.In(inv.Zone())
	switch {
	case o.Epoch:
		return strconv.FormatInt(t.Unix(), 10)
	case day && iso(inv):
		return t.Format("2006-01-02T15:04:05-0700")
	case day:
		return t.Format("01/02/06 15:04:05")
	}
	return t.Format("15:04:05")
}

// Begin writes the first line of the text, or the start of the JSON.
func (o *Options) Begin(w *bufio.Writer, inv *applet.Invocation, h Host) {
	name, release, node, machine := Clean(h.Sysname), Clean(h.Release), Clean(h.Nodename), Clean(h.Machine)
	if !o.JSON {
		fmt.Fprintf(w, "%s %s (%s) \t%s \t_%s_\t(%d CPU)\n", name, release, node, Date(inv), machine, h.CPUs)
		return
	}
	w.WriteString("{\"sysstat\": {\n\t\"hosts\": [\n\t\t{\n")
	for _, f := range [][2]string{{"nodename", node}, {"sysname", name}, {"release", release}, {"machine", machine}} {
		fmt.Fprintf(w, "\t\t\t\"%s\": %s,\n", f[0], Quote(f[1]))
	}
	fmt.Fprintf(w, "\t\t\t\"number-of-cpus\": %d,\n\t\t\t\"date\": \"%s\",\n\t\t\t\"statistics\": [\n", h.CPUs, Date(inv))
}

// End writes the end of the JSON.
func (o *Options) End(w *bufio.Writer) {
	if o.JSON {
		w.WriteString("\n\t\t\t]\n\t\t}\n\t]\n}}\n")
	}
}

// Quote returns s as a string of JSON. A name of a device or of an interrupt
// is a plain text.
func Quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(strings.ToValidUTF8(Clean(s), "?")) + `"`
}

// Pause waits between the reports, and ends the wait at Ctrl-C.
type Pause struct {
	inv   *applet.Invocation
	ctx   context.Context
	next  time.Time
	close func()
}

// errInterrupted is the cause of a wait that Ctrl-C ends.
var errInterrupted = errors.New("interrupted")

// NewPause starts to catch Ctrl-C. The caller calls Close.
func NewPause(ctx context.Context, inv *applet.Invocation) *Pause {
	p := &Pause{inv: inv, next: inv.Now()}
	ctx, cancel := context.WithCancelCause(ctx)
	p.ctx = ctx
	ch, stop := inv.CatchSignals(applet.SIGINT)
	done := make(chan struct{})
	task := applet.Go(func() {
		select {
		case <-ch:
			cancel(errInterrupted)
		case <-done:
		}
	})
	p.close = func() {
		stop()
		close(done)
		task.Wait()
		cancel(nil)
	}
	return p
}

// Close stops the catch of Ctrl-C.
func (p *Pause) Close() {
	p.close()
}

// Wait waits until sec seconds after the end of the last wait. goOn is false
// after Ctrl-C. The error is that of a context that ended in another way.
func (p *Pause) Wait(sec int) (goOn bool, err error) {
	step := time.Duration(sec) * time.Second
	p.next = p.next.Add(step)
	now := p.inv.Now()
	// The clock of the system can jump.
	if d := p.next.Sub(now); d <= 0 || d > step {
		p.next = now.Add(step)
	}
	err = p.inv.Sleep(p.ctx, p.next.Sub(now))
	if errors.Is(context.Cause(p.ctx), errInterrupted) {
		return false, nil
	}
	return err == nil, err
}
