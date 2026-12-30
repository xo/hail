//go:build !unix || wasip2

package syntax

import "time"

// testStart is a time before the first call of usedTime.
var testStart = time.Now()

// usedTime returns the time on the clock, on a system where the tests do not
// read the time of the processor.
func usedTime() time.Duration {
	return time.Since(testStart)
}
