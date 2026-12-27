// Package ulopt reads the command line of an applet that follows a program
// of util-linux, such as column, look and rename. util-linux writes the
// messages of getopt with the name in argv[0], and the line that points to
// --help with the short name of the program, as in "Try 'column --help'
// for more information.". It reads numbers as the functions strtoul_or_err
// and strtou32_or_err of util-linux read them.
package ulopt

import (
	"bytes"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
)

// Parse reads the arguments of inv as [applet.Invocation.Parse] does, with
// -h for --help and -V for --version, as util-linux takes them. After a
// usage error it names the program by its short name in the line that
// points to --help.
func Parse(inv *applet.Invocation, s applet.Spec) ([]string, applet.Result, bool) {
	if s.HelpShort == "" {
		s.HelpShort = "h"
	}
	if s.VersionShort == "" {
		s.VersionShort = "V"
	}
	var msg bytes.Buffer
	sub := *inv
	sub.Stderr = &msg
	operands, res, ok := sub.Parse(s)
	text := msg.Bytes()
	const try = " --help' for more information.\n"
	if !ok && res.Status != 0 && bytes.HasSuffix(text, []byte(try)) {
		// Name the program by its short name in the last line.
		text = text[:bytes.LastIndexByte(text[:len(text)-1], '\n')+1]
		text = append(text, "Try '"+inv.ShortName()+try...)
	}
	_, _ = inv.Stderr.Write(text)
	return operands, res, ok
}

// Usage writes the message of format and args after the short name of the
// program, then the line that points to --help, as warnx and errtryhelp of
// util-linux write them, and returns the status 1.
func Usage(inv *applet.Invocation, format string, args ...any) applet.Result {
	inv.Errorf(format, args...)
	_, _ = io.WriteString(inv.Stderr, "Try '"+inv.ShortName()+" --help' for more information.\n")
	return applet.Exit(1)
}

// Uint reads s as a decimal number of at most max, as ul_strtou64 of
// util-linux reads it: blanks may lead, a sign may lead the digits, and
// nothing may follow them. It fails with syscall.ERANGE for a negative
// number or a number above max, and with syscall.EINVAL for anything else
// that is not a number.
func Uint(s string, max uint64) (uint64, error) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	neg := false
	switch {
	case strings.HasPrefix(t, "-"):
		neg = true
		t = t[1:]
	case strings.HasPrefix(t, "+"):
		t = t[1:]
	}
	var n uint64
	over := false
	i := 0
	for ; i < len(t) && t[i] >= '0' && t[i] <= '9'; i++ {
		d := uint64(t[i] - '0')
		if n > (math.MaxUint64-d)/10 {
			over = true
		}
		n = n*10 + d
	}
	// strtoimax and strtoumax report a number out of range before the
	// caller finds the bytes after it.
	switch {
	case i == 0:
		return 0, syscall.EINVAL
	case over, neg && n != 0:
		return 0, syscall.ERANGE
	case i < len(t):
		return 0, syscall.EINVAL
	case n > max:
		return 0, syscall.ERANGE
	}
	return n, nil
}

// NumberError writes the message of a bad number s, as the functions
// strtoul_or_err and strtou32_or_err of util-linux write it: "column:
// invalid columns argument: 'x'", with the text of the error after it for
// a number out of range.
func NumberError(inv *applet.Invocation, what, s string, err error) {
	if errors.Is(err, syscall.ERANGE) {
		inv.Errorf("%s: '%s': %s", what, s, applet.ErrorText(err))
		return
	}
	inv.Errorf("%s: '%s'", what, s)
}

// Size reads s as a number of bytes, as strtosize of util-linux reads it. A
// suffix such as K, KiB or kb follows the number, where KB is 1000. A fraction
// is only good with a suffix, as in 1.5K. It fails with syscall.ERANGE for a
// number that is too large, and with syscall.EINVAL for one that it cannot
// read.
func Size(s string) (uint64, error) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	t = strings.TrimPrefix(t, "+")
	end := strings.IndexFunc(t, func(r rune) bool { return r < '0' || r > '9' })
	base := 10
	switch {
	case len(t) > 2 && (t[:2] == "0x" || t[:2] == "0X"):
		base, t = 16, t[2:]
		end = strings.IndexFunc(t, func(r rune) bool { return !strings.ContainsRune("0123456789abcdefABCDEF", r) })
	case len(t) > 1 && t[0] == '0' && t[1] >= '0' && t[1] <= '9':
		base = 8
		end = strings.IndexFunc(t, func(r rune) bool { return r < '0' || r > '7' })
	}
	if end < 0 {
		end = len(t)
	}
	n, err := strconv.ParseUint(t[:end], base, 64)
	if errors.Is(err, strconv.ErrRange) {
		return 0, syscall.ERANGE
	}
	if err != nil {
		return 0, syscall.EINVAL
	}
	t = t[end:]
	fraction := ""
	if strings.HasPrefix(t, ".") {
		t = t[1:]
		end := strings.IndexFunc(t, func(r rune) bool { return r < '0' || r > '9' })
		if end < 0 {
			// No suffix follows.
			return 0, syscall.EINVAL
		}
		fraction, t = t[:min(end, 18)], t[end:]
	}
	if t == "" {
		return n, nil
	}
	power := strings.IndexByte("KMGTPEZY", strings.ToUpper(t[:1])[0]) + 1
	unit := uint64(1024)
	switch t[1:] {
	case "", "iB", "ib":
	case "B", "b":
		unit = 1000
	default:
		return 0, syscall.EINVAL
	}
	if power == 0 {
		return 0, syscall.EINVAL
	}
	size := uint64(1)
	for range power {
		if size > math.MaxUint64/unit {
			return 0, syscall.ERANGE
		}
		size *= unit
	}
	if n > math.MaxUint64/size {
		return 0, syscall.ERANGE
	}
	n *= size
	if fraction != "" {
		// The digits after the point are a number, so this cannot fail.
		f, _ := strconv.ParseFloat("0."+fraction, 64)
		n += uint64(f * float64(size))
	}
	return n, nil
}
