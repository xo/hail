package parallel

import (
	"fmt"
	"io"
	"math"
	"strings"
	"time"

	"github.com/xo/hail/applets/internal/moreutils"
)

// progressPeriod is how often the progress changes while no job ends.
const progressPeriod = time.Second

// progress shows how far the jobs are.
type progress struct {
	p *run
	// on is true while the options or SIGUSR2 ask for the progress.
	on    bool
	begun bool
	last  string
	next  time.Time
	// arg holds the arguments of the job that started last.
	arg string
	// begin is the time of the first job.
	begin time.Time
}

// width returns the number of columns of the terminal.
func (g *progress) width() int {
	if ws, err := g.p.inv.TerminalSize(2); err == nil && ws.Cols > 0 {
		return int(ws.Cols)
	}
	return 80
}

// left returns the estimate of the time to the end, and the average time
// between the ends of two jobs.
func (g *progress) left(now time.Time) (left, average time.Duration, jobs int) {
	done := g.p.doneCount
	jobs = max(g.p.total-done, 0)
	if done == 0 {
		return 0, 0, jobs
	}
	average = g.p.lastEnd.Sub(g.begin) / time.Duration(done)
	return max(average*time.Duration(jobs)-now.Sub(g.p.lastEnd), 0), average, jobs
}

// text returns the text of the progress.
func (g *progress) text(now time.Time) string {
	p := g.p
	left, average, jobs := g.left(now)
	secs := int(math.Round(left.Seconds()))
	if p.o.bar {
		percent := 0.0
		if p.total > 0 {
			percent = min(100*float64(p.doneCount)/float64(p.total), 100)
		}
		arg := moreutils.Shown(p.inv, 2, g.arg)
		line := fmt.Sprintf("%d%% %d:%d=%ds %s", int(percent), p.doneCount, jobs, secs, arg)
		width := g.width() - 1
		line = cutText(line, width)
		line += strings.Repeat(" ", max(width-len(line), 0))
		n := len(cutText(line, int(float64(width)*percent/100)))
		// The first two lines are for zenity.
		return fmt.Sprintf("\r\r#%4d sec %s\r%.15g\r\x1b[7m%s\x1b[0m%s\x1b[0m", secs, cutText(arg, width), percent, line[:n], line[n:])
	}
	// The third number is the part of the jobs that this computer started,
	// and there is no other one.
	s := fmt.Sprintf("local:%d/%d/100%%/%.1fs ", p.busy, p.doneCount, average.Seconds())
	if p.o.eta {
		s = fmt.Sprintf("ETA: %ds Left: %d AVG: %.2fs  1:%d/%d/100%%", secs, jobs, average.Seconds(), p.busy, p.doneCount)
	}
	return "\r" + cutText(s, g.width()-1) + "\x1b[K"
}

// show writes the progress when it changed or when a second passed.
func (g *progress) show() {
	p := g.p
	if !g.on || p.busy+p.doneCount == 0 {
		return
	}
	now := p.inv.Now()
	if !g.begun {
		g.begun = true
		if !p.o.bar {
			head := "\nComputers / CPU threads / Max jobs to run\n1:local / %d / %d\n\nComputer:jobs running/jobs completed/%%of started jobs"
			if !p.o.eta {
				head += "/Average seconds to complete"
			}
			_, _ = fmt.Fprintf(stderr{p.out}, head+"\n", cpuCount(p.inv, ""), p.slotCount())
		}
	}
	g.next = now.Add(progressPeriod)
	if s := g.text(now); s != g.last {
		g.last = s
		_, _ = io.WriteString(stderr{p.out}, s)
	}
}

// end writes the last state and ends its line.
func (g *progress) end() {
	if g.begun {
		g.show()
		_, _ = io.WriteString(stderr{g.p.out}, "\n")
	}
}
