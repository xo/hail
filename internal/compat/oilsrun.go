package compat

// This file compares the answers of a shell to the spec tests of Oils with
// the answers of the pinned bash (D34). The expectations in the files of
// Oils only label a case, such as a case that Oils marks N-I for bash.

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

// OilsRun is the answer of one shell to one case.
type OilsRun struct {
	// Stdout and Stderr are what the shell printed, with the folder of the
	// run in place of $RUN (OilsSuite.Run).
	Stdout, Stderr []byte
	// Status is the exit status, or -1 when a signal ended the shell.
	Status int
	// Signal names the signal that ended the shell, or is "".
	Signal string
	// TimedOut is true when the case ran past its time limit.
	TimedOut bool
	// Err is set when the case could not run.
	Err error
}

// OilsResult holds the answers to one case: two of the pinned bash, which
// show whether bash answers the same each time, and one of the shell under
// test.
type OilsResult struct {
	// Ref and Again are the two answers of the pinned bash.
	Ref, Again OilsRun
	// Got is the answer of the shell under test.
	Got OilsRun
}

// OilsVerdict is how the answer of the shell compares with bash.
type OilsVerdict int

// The verdicts of a case.
const (
	// OilsSame is a case that the shell answers as bash does.
	OilsSame OilsVerdict = iota
	// OilsDiffers is a case that the shell answers in another way, or
	// that could not run.
	OilsDiffers
	// OilsTimedOut is a case that ran past its time limit under the shell.
	OilsTimedOut
	// OilsUnstable is a case that bash answers in two ways in two runs,
	// such as a case that prints a process ID, or that ran past its time
	// limit under bash. It does not count.
	OilsUnstable
)

// String names the verdict, as the report prints it.
func (v OilsVerdict) String() string {
	switch v {
	case OilsSame:
		return "same"
	case OilsDiffers:
		return "differs"
	case OilsTimedOut:
		return "timed out"
	case OilsUnstable:
		return "unstable"
	}
	return "verdict " + strconv.Itoa(int(v))
}

// oilsDiffLines is the most lines that the diff of one output shows.
const oilsDiffLines = 20

// Verdict compares the answer of the shell with the first answer of bash.
// It compares the output and the exit status, and the errors too when
// stderr is true. It returns the verdict, and for a case that is not the
// same, why, with a short diff.
func (r OilsResult) Verdict(stderr bool) (OilsVerdict, string) {
	switch {
	case r.Ref.Err != nil:
		return OilsUnstable, "bash could not run the case: " + r.Ref.Err.Error()
	case r.Ref.TimedOut:
		return OilsUnstable, "the case ran past its time limit under bash"
	case !r.Ref.same(r.Again, stderr):
		return OilsUnstable, "bash answered in two ways:\n" + r.Ref.diff(r.Again, stderr)
	case r.Got.Err != nil:
		return OilsDiffers, "the case could not run: " + r.Got.Err.Error()
	case r.Got.TimedOut:
		return OilsTimedOut, "the case ran past its time limit"
	case !r.Ref.same(r.Got, stderr):
		return OilsDiffers, r.Ref.diff(r.Got, stderr)
	}
	return OilsSame, ""
}

// same reports whether the run o answers as r does.
func (r OilsRun) same(o OilsRun, stderr bool) bool {
	return r.Err == nil && o.Err == nil && r.TimedOut == o.TimedOut &&
		r.Status == o.Status && r.Signal == o.Signal &&
		bytes.Equal(r.Stdout, o.Stdout) && (!stderr || bytes.Equal(r.Stderr, o.Stderr))
}

// diff returns how the run o differs from r, the reference.
func (r OilsRun) diff(o OilsRun, stderr bool) string {
	var why []string
	if o.Err != nil {
		why = append(why, "error: "+o.Err.Error())
	}
	if o.TimedOut != r.TimedOut {
		why = append(why, "one run ran past its time limit")
	}
	if r.Status != o.Status || r.Signal != o.Signal {
		why = append(why, fmt.Sprintf("status: bash %s, got %s", r.status(), o.status()))
	}
	if !bytes.Equal(r.Stdout, o.Stdout) {
		why = append(why, "stdout:\n"+ShortDiff(r.Stdout, o.Stdout, oilsDiffLines))
	}
	if !bytes.Equal(r.Stderr, o.Stderr) {
		label := "stderr"
		if !stderr {
			label += ", which does not count"
		}
		why = append(why, label+":\n"+ShortDiff(r.Stderr, o.Stderr, oilsDiffLines))
	}
	return strings.Join(why, "\n")
}

// status returns the exit status of the run, or the signal that ended it.
func (r OilsRun) status() string {
	if r.Signal != "" {
		return "signal " + r.Signal
	}
	return strconv.Itoa(r.Status)
}
