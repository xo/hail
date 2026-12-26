//go:build !windows

package applet

// systemZone returns nil, because the other systems have the file
// /etc/localtime. A system without it, such as a container or the browser, is
// in UTC.
func systemZone() SystemZone {
	return nil
}
