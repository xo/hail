package parallel

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// logHeader is the first line of the file of --joblog.
const logHeader = "Seq\tHost\tStarttime\tJobRuntime\tSend\tReceive\tExitval\tSignal\tCommand\n"

// logged is a line of the file of --joblog.
type logged struct {
	seq    int
	failed bool
	cmd    string
}

// readLog reads the file name of --joblog. A file that does not exist has no
// lines. A job with several lines counts as its last one says.
func readLog(inv *applet.Invocation, name string) ([]logged, error) {
	f, err := inv.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, cannotOpen(name, err)
	}
	defer f.Close()
	var out []logged
	at := map[int]int{}
	r := &recordReader{in: bufio.NewReaderSize(f, 64*1024), end: []byte("\n")}
	for {
		line, ok, err := r.next()
		if err != nil {
			return nil, fmt.Errorf("reading %q: %w", name, err)
		}
		if !ok {
			return out, nil
		}
		c := strings.SplitN(line, "\t", 9)
		if len(c) < 9 {
			continue
		}
		seq, err := strconv.Atoi(c[0])
		if err != nil {
			continue // the header
		}
		l := logged{seq: seq, failed: c[6] != "0" || c[7] != "0", cmd: strings.ReplaceAll(c[8], "\x00", "\n")}
		if i, ok := at[seq]; ok {
			out[i] = l
			continue
		}
		at[seq] = len(out)
		out = append(out, l)
	}
}

// openLog opens the file of --joblog and writes its header.
func (p *run) openLog() error {
	name, more := strings.CutPrefix(p.o.joblog, "+")
	more = more || p.o.resume || p.o.resumeFailed || p.o.retryFailed
	flag := vfs.O_WRONLY | vfs.O_CREATE | vfs.O_APPEND
	if !more {
		flag |= vfs.O_TRUNC
	}
	f, err := p.inv.OpenFile(name, flag, 0o666)
	if err != nil {
		return cannotOpen(name, err)
	}
	p.log = f
	if fi, err := f.Stat(); err == nil && fi.Size() > 0 {
		return nil
	}
	_, err = io.WriteString(f, logHeader)
	return err
}

// writeLog writes the line of the job j.
func (p *run) writeLog(j *job) error {
	if p.log == nil {
		return nil
	}
	code, sig := j.status()
	_, err := fmt.Fprintf(p.log, "%d\t:\t%.3f\t%10.3f\t%d\t%d\t%d\t%d\t%s\n",
		j.seq, seconds(j.start.UnixNano()), j.end.Sub(j.start).Seconds(), j.sent, j.received, code, sig,
		strings.ReplaceAll(j.cmd, "\n", "\x00"))
	if err != nil {
		return fmt.Errorf("writing %q: %w", strings.TrimPrefix(p.o.joblog, "+"), err)
	}
	return nil
}

// seconds returns the nanoseconds ns as seconds.
func seconds(ns int64) float64 {
	return float64(ns) / 1e9
}
