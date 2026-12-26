package applet

import "time"

// systemZone returns the part Zone of Windows, which has no /etc/localtime.
func systemZone() SystemZone {
	return windowsZone{}
}

type windowsZone struct{}

// SystemZone returns the zone that Go reads from Windows. It has the rules of
// this year for every year. Go takes the
// abbreviations from a table, because Windows has only long names, such as
// Eastern Standard Time. Go does not read TZ on Windows.
func (windowsZone) SystemZone() *time.Location {
	return time.Local
}
