//go:build !(linux && !wasip2) && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly

package applet

// systemNetConfig is the part NetConfig of a system without rtnetlink. It
// fails with an error that wraps errors.ErrUnsupported.
type systemNetConfig = noNetConfig
