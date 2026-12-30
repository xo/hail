package parallel

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
)

// longestLine is the most bytes of a command line, with its NUL. Linux takes
// 128 KiB for one argument, and the shell gets the command line as one
// argument. Windows takes 32767 characters for all arguments.
func longestLine() int {
	if runtime.GOOS == "windows" {
		return 32000
	}
	return 128 * 1024
}

// fullLine is the size of a command line that -X, -m and --xargs fill, when
// -s does not give one.
func fullLine() int {
	return min(longestLine()/2, 64*1024)
}

// batch holds the arguments of one job, or a barrier.
type batch struct {
	rows    [][]string
	barrier bool
}

// args returns the arguments of b in one list.
func (b *batch) args() []string {
	if len(b.rows) == 1 {
		return b.rows[0]
	}
	var out []string
	for _, r := range b.rows {
		out = append(out, r...)
	}
	return out
}

// columns returns the column of each argument in its row, from 1.
func (b *batch) columns() []int {
	var out []int
	for _, r := range b.rows {
		for i := range r {
			out = append(out, i+1)
		}
	}
	return out
}

// batcher puts the arguments of the feed together for each job.
type batcher struct {
	o    *options
	feed *feed
	r    *replacer
	cmd  *template
	jobs func() int

	// limit is the most rows of a job, or 0. fill is true for the options
	// that take as many as fit.
	limit int
	fill  bool
	// max is the size that a command line does not reach.
	max int
	// fixed is the length of the command without arguments, and spots the
	// number of the places that get every argument.
	fixed, spots int
	measured     bool
	queue        []*batch
	ended        bool
	count        int
	counted      bool
	taken        int
}

// newBatcher returns the batcher of the command cmd.
func newBatcher(o *options, f *feed, r *replacer, cmd *template, jobs func() int) *batcher {
	b := &batcher{o: o, feed: f, r: r, cmd: cmd, jobs: jobs, limit: 1}
	switch {
	case o.maxArgsSet:
		b.limit = max(o.maxArgs, 1)
	case o.maxLinesSet:
		b.limit = max(o.maxLines, 1)
	case o.context || o.many || o.xargs:
		b.limit = 0
	}
	b.fill = o.context || o.many || o.xargs
	b.max = longestLine()
	if b.fill || b.limit > 1 {
		b.max = fullLine()
	}
	if o.maxChars > 0 {
		b.max = min(o.maxChars, longestLine())
	}
	return b
}

// empty reports whether the options insert no argument, as -N0 does.
func (b *batcher) empty() bool {
	return b.o.maxArgsSet && b.o.maxArgs == 0 || !b.o.maxArgsSet && b.o.maxLinesSet && b.o.maxLines == 0
}

// size returns the length of the command for the arguments args.
func (b *batcher) size(args []string) (int, error) {
	return b.length(&row{args: args, seq: b.taken + 1, slot: max(b.jobs(), 1)})
}

// length returns the length of the command for the row w.
func (b *batcher) length(w *row) (int, error) {
	s, err := b.r.render(b.cmd, w)
	if errors.Is(err, errSkip) {
		return 0, nil
	}
	return len(s), err
}

// measure fills fixed and spots.
func (b *batcher) measure() (err error) {
	if b.measured {
		return nil
	}
	b.measured = true
	for _, w := range b.cmd.words {
		for _, s := range w.segments {
			if s.repeat {
				b.spots++
				continue
			}
			for i := range s.pieces {
				b.spots += b2i(s.pieces[i].every())
			}
		}
	}
	b.fixed, err = b.length(&row{seq: b.taken + 1, slot: max(b.jobs(), 1), bare: true})
	return err
}

// next returns the arguments of the next job, or nil at the end.
func (b *batcher) next() (*batch, error) {
	if len(b.queue) == 0 {
		if err := b.read(); err != nil {
			return nil, err
		}
	}
	if len(b.queue) == 0 {
		return nil, nil
	}
	bt := b.queue[0]
	b.queue = b.queue[1:]
	if !bt.barrier {
		b.taken++
	}
	return bt, nil
}

// read reads the arguments of one job, or of the last jobs, into the queue.
func (b *batcher) read() error {
	if b.ended {
		return nil
	}
	var rows [][]string
	size := 0
	for b.limit == 0 || len(rows) < b.limit {
		it, ok, err := b.feed.next()
		if err != nil {
			return err
		}
		if !ok {
			b.ended = true
			break
		}
		if it.barrier {
			if len(rows) > 0 {
				b.feed.unread([]item{it})
				break
			}
			b.queue = append(b.queue, &batch{barrier: true})
			return nil
		}
		if b.empty() {
			b.queue = append(b.queue, &batch{rows: [][]string{nil}})
			return nil
		}
		if b.limit != 1 {
			more, err := b.cost(it.args)
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				size = b.fixed - b.spots // no blank before the first one
			}
			if len(rows) > 0 && size+more >= b.max {
				b.feed.unread([]item{it})
				break
			}
			size += more
		}
		rows = append(rows, it.args)
	}
	if len(rows) == 0 {
		return nil
	}
	n := len(rows)
	spread := (b.o.context || b.o.many) && !b.o.xargs
	if spread && !b.ended && len(rows) == b.limit {
		// A full job can be the last one.
		it, ok, err := b.feed.next()
		if err != nil {
			return err
		}
		if b.ended = !ok; ok {
			b.feed.unread([]item{it})
		}
	}
	if spread && b.ended {
		// The jobs that can run at once share the last arguments.
		jobs := max(b.jobs(), 1)
		n = (n + jobs - 1) / jobs
	}
	for len(rows) > 0 {
		n = min(n, len(rows))
		b.queue = append(b.queue, &batch{rows: rows[:n:n]})
		rows = rows[n:]
	}
	return nil
}

// cost returns how much longer the arguments args make a command line that
// has arguments already.
func (b *batcher) cost(args []string) (int, error) {
	if err := b.measure(); err != nil {
		return 0, err
	}
	n, err := b.size(args)
	return n - b.fixed + b.spots, err
}

// tooLong returns the error of a command line of n bytes for rows.
func (b *batcher) tooLong(n int, rows [][]string) error {
	bt := &batch{rows: rows}
	args := strings.Join(bt.args(), " ")
	if len(args) > 50 {
		args = cutText(args, 50) + "..."
	}
	return fmt.Errorf("Command line too long (%d >= %d) at input 0: %s", n, b.max, args)
}

// total returns the number of jobs. It reads every argument when --total-jobs
// does not give the number.
func (b *batcher) total() (int, error) {
	if b.o.totalJobs > 0 {
		return b.o.totalJobs, nil
	}
	if b.counted {
		return b.count, nil
	}
	// An expression that asks for the number while the arguments go to the
	// jobs gets 1.
	b.count, b.counted = 1, true
	for !b.ended {
		if err := b.read(); err != nil {
			return 0, err
		}
	}
	n := b.taken
	for _, bt := range b.queue {
		n += b2i(!bt.barrier)
	}
	b.count = n
	return n, nil
}
