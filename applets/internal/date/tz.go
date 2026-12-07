package date

import (
	"time"

	"github.com/xo/hail/applet"
)

// ZoneDir is the folder of the time zone files, when TZDIR does not name
// another.
const ZoneDir = applet.ZoneDir

// LoadZone returns the time zone that the value tz of TZ names, as glibc
// reads it. It is [applet.LoadZone]: read gives every zone file, and no
// file of the system or database of Go is read. An applet with an
// invocation calls [applet.Invocation.Zone] instead.
func LoadZone(tz string, set bool, read func(string) ([]byte, error), dir string) *time.Location {
	return applet.LoadZone(tz, set, read, dir)
}
