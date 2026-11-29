//go:build !darwin && !dragonfly && !freebsd && !netbsd && !openbsd

package interp

// sysSignalTexts is empty: the texts of the signals are those of Linux
// (signalTexts).
var sysSignalTexts map[string]string

// signalTextNumber is false: strsignal gives the text alone.
const signalTextNumber = false
