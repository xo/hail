//go:build unix && !wasip2 && !darwin && !dragonfly && !freebsd && !netbsd && !openbsd

package applet

// processor returns "", because uname(2) is all that the system says.
func processor() string {
	return ""
}
