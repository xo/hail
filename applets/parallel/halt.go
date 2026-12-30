package parallel

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

// halt is the value of --halt.
type halt struct {
	// when is "" for never, "soon" or "now".
	when string
	// why is "fail", "success" or "done".
	why string
	// n is the number of the jobs, or, with percent, their percentage.
	n       float64
	percent bool
	// reached is true once enough jobs ended in this way, and first is the
	// status of the first of them.
	reached bool
	first   int
	counted int
}

// parseHalt reads the value of --halt.
func parseHalt(s string) (*halt, error) {
	h := &halt{why: "fail", n: 1}
	switch s {
	case "", "never", "0":
		return h, nil
	case "1":
		s = "soon,fail=1"
	case "2":
		s = "now,fail=1"
	case "-1":
		s = "soon,success=1"
	case "-2":
		s = "now,success=1"
	default:
		if n, ok := strings.CutSuffix(s, "%"); ok && !strings.Contains(s, ",") {
			s = "soon,fail=" + n + "%"
		}
	}
	when, why, ok := strings.Cut(s, ",")
	if when != "soon" && when != "now" {
		return nil, errors.New("--halt must have 'never', 'soon', or 'now'.")
	}
	h.when = when
	h.why, why, _ = strings.Cut(why, "=")
	if !ok || h.why != "fail" && h.why != "success" && h.why != "done" {
		return nil, errors.New("--halt " + when + " must be followed by ,success or ,fail or ,done.")
	}
	n, percent := strings.CutSuffix(why, "%")
	v, err := strconv.ParseFloat(n, 64)
	if err != nil || !(v > 0) || v > maxInt || !percent && v != math.Trunc(v) {
		return nil, errors.New("--halt " + when + "," + h.why + " must be followed by =number or =percent%.")
	}
	h.n, h.percent = v, percent
	return h, nil
}

// counts reports whether a job that failed or not counts.
func (h *halt) counts(failed bool) bool {
	return h.when != "" && (h.why == "done" || (h.why == "fail") == failed)
}

// add counts a job with the status status. It reports whether parallel stops
// now. total is the number of all jobs.
func (h *halt) add(status, total int) bool {
	if h.counted++; h.counted == 1 {
		h.first = status
	}
	enough := float64(h.counted) >= h.n
	if h.percent {
		enough = total > 0 && 100*float64(h.counted)/float64(total) >= h.n
	}
	if !enough || h.reached {
		return false
	}
	h.reached = true
	return true
}

// status returns the exit status of parallel after failed of total jobs
// failed.
func (h *halt) status(failed, total int) int {
	switch {
	case h.when != "" && h.why == "success" && h.reached:
		return 0
	case h.when != "" && h.percent:
		if total < 1 {
			return 0
		}
		return min(int(math.Ceil(100*float64(failed)/float64(total))), 100)
	case h.reached && h.n == 1:
		return h.first
	}
	return min(failed, 101)
}

// word returns what a message says about a job that counts.
func (h *halt) word() string {
	switch h.why {
	case "fail":
		return "failed"
	case "success":
		return "succeeded"
	}
	return "finished"
}
