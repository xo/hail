package mtr

import (
	"fmt"
	"math"
	"net/netip"
	"slices"
	"strings"
	"time"
)

// keep is how many times of each router mtr keeps for its charts.
const keep = 256

// noAnswer is the time of a request that has no answer.
const noAnswer = -1

// hop holds what mtr knows of one router.
type hop struct {
	// addr is the address that answered last, and addrs holds each address
	// in the order in which it came.
	addr  netip.Addr
	addrs []netip.Addr
	// failure says why the way ends at the router, or is empty.
	failure string

	sent, received int
	// waiting is true while the last request has no answer and can still get
	// one. The loss does not count it.
	waiting bool
	// The times are in microseconds.
	last, best, worst float64
	mean, squares     float64
	geometric         float64
	// jitter is the change from one time to the next, jitterMean its mean,
	// jitterWorst its largest value, and spread the jitter of RFC 1889.
	jitter, jitterMean, jitterWorst, spread float64
	// times holds the time of the last requests, or noAnswer.
	times []int64
}

// send counts a request.
func (h *hop) send() {
	h.sent++
	h.waiting = true
	if len(h.times) == keep {
		h.times = append(h.times[:0], h.times[1:]...)
	}
	h.times = append(h.times, noAnswer)
}

// meet takes the address a, which answered. It keeps at most paths of them,
// and reports whether a is new.
func (h *hop) meet(a netip.Addr, paths int) bool {
	h.addr = a
	if slices.Contains(h.addrs, a) {
		return false
	}
	if len(h.addrs) < paths {
		h.addrs = append(h.addrs, a)
	}
	return true
}

// answer counts the answer to the request index, which took rtt.
func (h *hop) answer(index int, rtt time.Duration) {
	us := rtt.Microseconds()
	if i := index - (h.sent - len(h.times)); i >= 0 && i < len(h.times) {
		h.times[i] = us
	}
	if index == h.sent-1 {
		h.waiting = false
	}
	v := float64(us)
	h.received++
	n := float64(h.received)
	if h.received == 1 {
		h.last, h.best, h.worst, h.mean, h.geometric = v, v, v, v, v
		return
	}
	h.jitter = math.Abs(v - h.last)
	h.last = v
	h.best, h.worst = min(h.best, v), max(h.worst, v)
	// The mean and the squares of the distances, after Welford.
	d := v - h.mean
	h.mean += d / n
	h.squares += d * (v - h.mean)
	h.geometric = math.Pow(h.geometric, (n-1)/n) * math.Pow(v, 1/n)
	h.jitterMean += (h.jitter - h.jitterMean) / n
	h.jitterWorst = max(h.jitterWorst, h.jitter)
	// RFC 1889, section A.8, in whole numbers with four bits after the
	// point.
	h.spread += h.jitter - math.Floor((h.spread+8)/16)
}

// lost returns the number of the requests that have no answer.
func (h *hop) lost() int { return max(h.done()-h.received, 0) }

// done returns the number of the requests that have an answer or will get
// none.
func (h *hop) done() int {
	if h.waiting {
		return h.sent - 1
	}
	return h.sent
}

// loss returns the part of the requests that have no answer, in thousandths
// of a percent.
func (h *hop) loss() int {
	if h.done() == 0 {
		return 0
	}
	return 100000 * h.lost() / h.done()
}

// deviation returns the standard deviation of the times.
func (h *hop) deviation() float64 {
	if h.received < 2 {
		return 0
	}
	return math.Sqrt(h.squares / float64(h.received-1))
}

// field is a column of the output.
type field struct {
	// key names the field for -o, title is its title, and about says what
	// it holds.
	key          byte
	title, about string
	width        int
	// count gives a whole number, and time a time in microseconds. Both
	// are nil for the loss, which is a percentage, and for the space.
	count func(h *hop) int
	time  func(h *hop) float64
}

// fields holds each field, in the order of the help.
var fields = []field{
	{key: ' ', about: "an empty column", width: 1},
	{key: 'L', title: "Loss%", about: "the requests with no answer, in percent", width: 6},
	{key: 'D', title: "Drop", about: "the requests with no answer", width: 5, count: (*hop).lost},
	{key: 'R', title: "Rcv", about: "the answers", width: 6, count: func(h *hop) int { return h.received }},
	{key: 'S', title: "Snt", about: "the requests", width: 6, count: func(h *hop) int { return h.sent }},
	{key: 'N', title: "Last", about: "the last time, in ms", width: 6, time: func(h *hop) float64 { return h.last }},
	{key: 'B', title: "Best", about: "the shortest time", width: 6, time: func(h *hop) float64 { return h.best }},
	{key: 'A', title: "Avg", about: "the mean time", width: 6, time: func(h *hop) float64 { return h.mean }},
	{key: 'W', title: "Wrst", about: "the longest time", width: 6, time: func(h *hop) float64 { return h.worst }},
	{key: 'V', title: "StDev", about: "the standard deviation of the times", width: 6, time: (*hop).deviation},
	{key: 'G', title: "Gmean", about: "the geometric mean of the times", width: 6, time: func(h *hop) float64 { return h.geometric }},
	{key: 'J', title: "Jttr", about: "the change from the time before", width: 5, time: func(h *hop) float64 { return h.jitter }},
	{key: 'M', title: "Javg", about: "the mean of these changes", width: 5, time: func(h *hop) float64 { return h.jitterMean }},
	{key: 'X', title: "Jmax", about: "the largest change", width: 5, time: func(h *hop) float64 { return h.jitterWorst }},
	{key: 'I', title: "Jint", about: "the jitter between arrivals, after RFC 1889", width: 5, time: func(h *hop) float64 { return h.spread }},
}

// The orders of the fields: that of the start, and that of the jitter.
const (
	defaultOrder = "LS NABWV"
	jitterOrder  = "DR AGJMXI"
	// maxOrder is the most fields that -o takes.
	maxOrder = 20
)

// findField returns the field with the key key.
func findField(key byte) (field, bool) {
	for _, f := range fields {
		if f.key == key {
			return f, true
		}
	}
	return field{}, false
}

// orderOf returns the fields of the order order, whose keys parse checked.
func orderOf(order string) []field {
	var fs []field
	for i := range len(order) {
		if f, ok := findField(order[i]); ok {
			fs = append(fs, f)
		}
	}
	return fs
}

// header returns the titles of the fields fs as one line.
func header(fs []field) string {
	var b strings.Builder
	for _, f := range fs {
		fmt.Fprintf(&b, "%*s", f.width, f.title)
	}
	return b.String()
}

// row returns the values of h for the fields fs as one line. A value that is
// too wide loses its last characters, as in mtr.
func (h *hop) row(fs []field) string {
	var b strings.Builder
	for _, f := range fs {
		b.WriteString(h.cell(f))
	}
	return b.String()
}

// cell returns the value of h for the field f, as wide as the field.
func (h *hop) cell(f field) string {
	var s string
	switch {
	case f.key == ' ':
		s = " "
	case f.count != nil:
		s = fmt.Sprintf(" %*d", f.width-1, f.count(h))
	case f.time != nil:
		s = fmt.Sprintf(" %*.1f", f.width-1, f.time(h)/1000)
	default:
		s = fmt.Sprintf(" %4.1f%%", float64(h.loss())/1000)
	}
	return s[:min(len(s), f.width)]
}
