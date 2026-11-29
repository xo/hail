package interp

// This file follows src/timing.rs of brush-core, and the part of
// src/interp.rs that reports the time of a pipeline. As in brush, the
// report has a fixed format, and TIMEFORMAT does not change it.

import (
	"fmt"
	"io"
	"time"
)

// stopwatch holds the times when a pipeline started.
type stopwatch struct {
	wall      time.Time
	user, sys time.Duration
}

// startStopwatch starts timing a pipeline.
func startStopwatch() stopwatch {
	user, sys := cpuTimes()
	return stopwatch{wall: time.Now(), user: user, sys: sys}
}

// report prints the times since the start of w on the standard error of s,
// as bash prints them for time, or for time -p when posix is true. The
// times of the processor count hail and its children.
func (w stopwatch) report(s *Shell, posix bool) {
	user, sys := cpuTimes()
	wall, user, sys := time.Since(w.wall), user-w.user, sys-w.sys
	var text string
	if posix {
		text = fmt.Sprintf("real %s\nuser %s\nsys %s\n", posixDuration(wall), posixDuration(user), posixDuration(sys))
	} else {
		text = fmt.Sprintf("\nreal\t%s\nuser\t%s\nsys\t%s\n", longDuration(wall), longDuration(user), longDuration(sys))
	}
	_, _ = io.WriteString(s.files.writer(2), text)
}

// longDuration formats d as bash does by default, such as 0m1.250s.
func longDuration(d time.Duration) string {
	ms := d.Milliseconds()
	return fmt.Sprintf("%dm%d.%03ds", ms/60000, ms/1000%60, ms%1000)
}

// posixDuration formats d as time -p does, such as 1.25.
func posixDuration(d time.Duration) string {
	ms := d.Milliseconds()
	return fmt.Sprintf("%d.%02d", ms/1000, ms%1000/10)
}
