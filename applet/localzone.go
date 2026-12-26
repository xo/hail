package applet

import "time"

// SystemZone gives the time zone of a system that keeps it in no file. The
// part is nil on a system with the file /etc/localtime, which
// [Invocation.LoadZone] reads.
type SystemZone interface {
	// SystemZone returns the time zone. The names of its times are
	// abbreviations, such as EST and EDT.
	SystemZone() *time.Location
}
