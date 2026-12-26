package ping

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// stats holds the counts and the times of the answers.
type stats struct {
	// sent, received, repeats, corrupted and errors count the requests
	// and their answers. received leaves out the repeats.
	sent, received, repeats, corrupted, errors int
	// got holds the number of each request that has a reply.
	got seqSet
	// acked is the number of the newest request that has an answer, and
	// pipe the most requests that were on their way at one time.
	acked uint16
	pipe  int

	// timing says that the replies have a time. The times are in
	// microseconds, as iputils counts them.
	timing            bool
	shortest, longest time.Duration
	sum, sum2         float64
	// average is the weighted average of the times: each new time counts
	// for one eighth.
	average float64

	// limited says that the destination is an address of many hosts.
	limited bool
}

// seqSet is a set of the numbers of requests.
type seqSet [65536 / 64]uint64

func (s *seqSet) has(n uint16) bool { return s[n/64]&(1<<(n%64)) != 0 }
func (s *seqSet) add(n uint16)      { s[n/64] |= 1 << (n % 64) }
func (s *seqSet) clear(n uint16)    { s[n/64] &^= 1 << (n % 64) }

// acknowledge counts the answer to the request seq for the number of
// requests that are on their way.
func (s *stats) acknowledge(seq uint16) {
	newest := uint16(s.sent)
	if behind := newest - seq; behind < 1<<15 {
		s.pipe = max(s.pipe, int(behind)+1)
		if newest-s.acked > behind {
			s.acked = seq
		}
	}
}

// inFlight returns the number of requests that are on their way.
func (s *stats) inFlight() int {
	if n := uint16(s.sent) - s.acked; n < 1<<15 {
		return int(n)
	}
	return s.sent - s.received - s.errors
}

// time counts the time d of a reply.
func (s *stats) time(d time.Duration) {
	us := float64(d / time.Microsecond)
	if s.sum2 == 0 && s.sum == 0 && s.received+s.repeats <= 1 || d < s.shortest {
		s.shortest = d
	}
	s.longest = max(s.longest, d)
	s.sum += us
	s.sum2 += us * us
	if s.average == 0 {
		s.average = us
	} else {
		s.average += (us - s.average) / 8
	}
}

// mean returns the average time and the standard deviation, in
// microseconds.
func (s *stats) mean() (avg, dev float64) {
	n := float64(s.received + s.repeats)
	avg = s.sum / n
	return avg, math.Sqrt(max(s.sum2/n-avg*avg, 0))
}

// lost returns the share of the requests without an answer, in percent, as
// %g of C writes it.
func (s *stats) lost() string {
	return fmt.Sprintf("%.6g", float64(s.sent-s.received)*100/float64(s.sent))
}

// ms returns a time in microseconds as milliseconds with three digits after
// the point. It cuts the rest, as iputils does.
func ms(us float64) string {
	n := int64(us)
	return fmt.Sprintf("%d.%03d", n/1000, n%1000)
}

// finish writes the statistics.
func (p *pinger) finish() {
	var b strings.Builder
	fmt.Fprintf(&b, "\n--- %s ping statistics ---\n", p.host)
	fmt.Fprintf(&b, "%d packets transmitted, %d received", p.sent, p.received)
	if p.repeats > 0 {
		fmt.Fprintf(&b, ", +%d duplicates", p.repeats)
	}
	if p.corrupted > 0 {
		fmt.Fprintf(&b, ", +%d corrupted", p.corrupted)
	}
	if p.errors > 0 {
		fmt.Fprintf(&b, ", +%d errors", p.errors)
	}
	total := p.last.Sub(p.start)
	if p.sent > 0 {
		fmt.Fprintf(&b, ", %s%% packet loss, time %dms", p.lost(), total.Milliseconds())
	}
	b.WriteString("\n")
	comma := ""
	if p.received > 0 && p.timing {
		avg, dev := p.mean()
		fmt.Fprintf(&b, "rtt min/avg/max/mdev = %s/%s/%s/%s ms", ms(us(p.shortest)), ms(avg), ms(us(p.longest)), ms(dev))
		comma = ", "
	}
	if p.pipe > 1 {
		fmt.Fprintf(&b, "%spipe %d", comma, p.pipe)
		comma = ", "
	}
	if p.received > 0 && (p.interval == 0 || p.o.flood || p.o.adaptive) && p.sent > 1 {
		fmt.Fprintf(&b, "%sipg/ewma %s/%s ms", comma, ms(us(total)/float64(p.sent-1)), ms(p.average))
	}
	p.printf("%s\n", b.String())
}

// us returns d in microseconds.
func us(d time.Duration) float64 {
	return float64(d / time.Microsecond)
}

// status writes the short line of SIGQUIT to the standard error.
func (p *pinger) status() {
	var b strings.Builder
	loss := "0"
	if p.sent > 0 {
		loss = fmt.Sprint((p.sent - p.received) * 100 / p.sent)
	}
	fmt.Fprintf(&b, "\r%d/%d packets, %s%% loss", p.received, p.sent, loss)
	if p.received > 0 && p.timing {
		avg, _ := p.mean()
		fmt.Fprintf(&b, ", min/avg/ewma/max = %s/%s/%s/%s ms", ms(us(p.shortest)), ms(avg), ms(p.average), ms(us(p.longest)))
	}
	_, _ = fmt.Fprintln(p.inv.Stderr, b.String())
}
