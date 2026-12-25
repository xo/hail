package applet

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

// This file turns the buffer of the messages of macOS and of the BSD
// systems into the form of syslog(2) of Linux. It is plain code, so that
// its tests run on every system.

// kernelPriority is the priority of a message without one: the facility
// kern and the level notice, as syslogd of NetBSD takes it. The function
// printf of these kernels writes no priority. Only log(9) and the messages
// that a program writes to the console have one.
const kernelPriority = 5

// linuxMessages returns the messages of the buffer raw as syslog(2) gives
// them, "<pri>[seconds.microseconds] text". raw holds the lines of a kernel
// that writes them in one of these forms:
//
//   - FreeBSD writes "text" or "<pri>text", and after it sets
//     kern.msgbuf_show_timestamp, "<pri>[1] text" or
//     "<pri>[1.000000] text".
//   - NetBSD writes "[   1.0000000] text", or "<pri>[   1.0000000] text".
//     kern.log_ts_prec sets the number of digits, from 0 to 9.
//   - DragonFly BSD and OpenBSD write "text" or "<pri>text".
//   - macOS writes "text" or "[    1.000000]: text", and drops the
//     priority.
//
// A part of the buffer that the kernel did not use yet holds zeros, which
// linuxMessages drops.
func linuxMessages(raw []byte) []byte {
	raw = bytes.ReplaceAll(raw, []byte{0}, nil)
	raw = bytes.TrimSuffix(raw, []byte("\n"))
	if len(raw) == 0 {
		return nil
	}
	var b bytes.Buffer
	for line := range strings.SplitSeq(string(raw), "\n") {
		line = strings.TrimSuffix(line, "\r")
		pri, line := cutPriority(line)
		b.WriteString("<" + strconv.Itoa(pri) + ">")
		if sec, usec, rest, ok := cutTime(line); ok {
			fmt.Fprintf(&b, "[%5d.%06d] ", sec, usec)
			line = rest
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.Bytes()
}

// cutPriority cuts "<pri>" from the start of line. It returns
// [kernelPriority] when line has none.
func cutPriority(line string) (int, string) {
	if rest, ok := strings.CutPrefix(line, "<"); ok {
		if num, text, ok := strings.Cut(rest, ">"); ok && isDecimal(num) {
			if n, err := strconv.ParseUint(num, 10, 31); err == nil {
				return int(n), text
			}
		}
	}
	return kernelPriority, line
}

// cutTime cuts "[seconds.fraction] " or "[seconds.fraction]: " from the
// start of line. The fraction can have any number of digits, or none.
func cutTime(line string) (sec int64, usec int, rest string, ok bool) {
	in, ok := strings.CutPrefix(line, "[")
	if !ok {
		return 0, 0, line, false
	}
	stamp, text, ok := strings.Cut(in, "]")
	if !ok {
		return 0, 0, line, false
	}
	whole, frac, _ := strings.Cut(strings.TrimLeft(stamp, " "), ".")
	if !isDecimal(whole) || frac != "" && !isDecimal(frac) {
		return 0, 0, line, false
	}
	sec, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, 0, line, false
	}
	text = strings.TrimPrefix(text, ":")
	return sec, microseconds(frac), strings.TrimPrefix(text, " "), true
}

// microseconds returns the microseconds of the digits frac after a decimal
// point. The first digit counts tenths, whatever the number of digits is:
// NetBSD writes 7 of them, so 2.2770000 is 2 seconds and 277000
// microseconds. Digits past the sixth are dropped.
func microseconds(frac string) int {
	n := 0
	for i := range 6 {
		n *= 10
		if i < len(frac) {
			n += int(frac[i] - '0')
		}
	}
	return n
}

// isDecimal reports whether s holds only decimal digits, and at least one.
func isDecimal(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}
