// The pager in this package follows text-utils/more.c of util-linux
// 2.42.4, which is under this license:
//
// Copyright (C) 1980 The Regents of the University of California.
// All rights reserved.
//
// Redistribution and use in source and binary forms are permitted
// provided that the above copyright notice and this paragraph are
// duplicated in all such forms and that any documentation,
// advertising materials, and other materials related to such
// distribution and use acknowledge that the software was developed
// by the University of California, Berkeley.  The name of the
// University may not be used to endorse or promote products derived
// from this software without specific prior written permission.
// THIS SOFTWARE IS PROVIDED ``AS IS'' AND WITHOUT ANY EXPRESS OR
// IMPLIED WARRANTIES, INCLUDING, WITHOUT LIMITATION, THE IMPLIED
// WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE.

// Package more is the applet more, which follows more of util-linux
// 2.42.4 (D47, D51, W126). It shows files, or its standard input, one
// screen at a time on a terminal, and reads its keys from the terminal on
// its standard error. When its standard output is not a terminal, it
// copies its input as cat does, with a header before each file.
//
// more never runs a program (D56). The keys ! and v, and the command :!,
// give the message of util-linux in its secure mode: "Command not
// available in secure mode".
package more

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// More is the applet more.
var More = &applet.Command{Name: "more", Run: run}

// envName is the name of the program in the messages about the variable
// MORE, as util-linux gives it to getopt.
const envName = "MORE environment variable"

// run runs more.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	p := newPager(ctx, inv)
	if inv.ShortName() == "page" {
		// more of util-linux clears the screen when it runs as page.
		p.noScroll = true
	}
	_, posix := inv.Env.Lookup("POSIXLY_CORRECT")
	p.exitOnEOF = !posix
	if s, ok := inv.Env.Lookup("MORE"); ok {
		args := append([]string{envName}, strings.FieldsFunc(s, func(r rune) bool {
			return r == ' ' || r == '\n' || r == '\t'
		})...)
		if _, res, ok := p.argscan(args); !ok {
			return res
		}
	}
	names, res, ok := p.argscan(inv.Args)
	if !ok {
		return res
	}
	p.names = names
	return p.main()
}

// argscan reads the arguments args, whose first is the name of the
// program: first -NUM, +NUM and +/PATTERN anywhere, and then the options.
// It returns the names of the files. ok is false when more must end with
// the result res.
func (p *pager) argscan(args []string) (names []string, res applet.Result, ok bool) {
	inv := p.inv
	rest := make([]string, 0, len(args))
	for _, a := range args {
		switch {
		case len(a) > 1 && a[0] == '-' && digits(a[1:]):
			n, err := parseSigned(a, -1<<15, 1<<15-1)
			if err != nil {
				return nil, numberError(inv, "failed to parse number", a, err), false
			}
			p.linesPerScreen = abs(int(n))
			continue
		case len(a) > 1 && a[0] == '+' && digits(a[1:]):
			n, err := parseSigned(a, -1<<31, 1<<31-1)
			if err != nil {
				return nil, numberError(inv, "failed to parse number", a, err), false
			}
			p.nextJump = int(n) - 1
			continue
		case strings.HasPrefix(a, "+/"):
			p.nextSearch = a[2:]
			p.searchAtStart = true
			continue
		}
		rest = append(rest, a)
	}
	lines := func(_ *ox.Context, s string) error {
		n, err := parseUnsigned(s, 1<<16-1)
		if err != nil {
			numberError(inv, "argument error", s, err)
			return &applet.Stop{Status: 1}
		}
		p.linesPerScreen = int(n)
		return nil
	}
	// The messages of getopt name the program as rest[0] gives it, and
	// the line after them names more, as util-linux writes them.
	var msg bytes.Buffer
	sub := *inv
	sub.Args = rest
	sub.Stderr = &msg
	names, res, ok = sub.Parse(applet.Spec{
		Usage:        "show files one screen at a time on a terminal",
		Operands:     "FILE...",
		HelpShort:    "h",
		VersionShort: "V",
		LongOptions:  []string{"silent", "logical", "no-pause", "print-over", "clean-print", "exit-on-eof", "squeeze", "plain", "lines", "version", "help"},
		Flags: ox.Flags().
			Hook("silent", "show how to go on in place of a bell", func(*ox.Context) { p.suppressBell = true }, ox.Short("d")).
			Hook("logical", "count the lines of the file, not the lines of the screen", func(*ox.Context) { p.foldLongLines = false }, ox.Short("f")).
			Hook("no-pause", "do not stop after a form feed", func(*ox.Context) { p.stopAfterFormfeed = false }, ox.Short("l")).
			Hook("print-over", "do not scroll: draw each screen from the top, and clear the end of each line", func(*ox.Context) { p.clearLineEnds = true }, ox.Short("c")).
			Hook("clean-print", "do not scroll: clear the screen, and then draw it", func(*ox.Context) { p.noScroll = true }, ox.Short("p")).
			Hook("exit-on-eof", "end at the end of the last file", func(*ox.Context) { p.exitOnEOF = true }, ox.Short("e")).
			Hook("squeeze", "show a run of blank lines as one", func(*ox.Context) { p.squeezeSpaces = true }, ox.Short("s")).
			Hook("plain", "do nothing, as in util-linux", func(*ox.Context) {}, ox.Short("u")).
			Var("lines", "show NUMBER lines on each screen", ox.HookT, ox.Default(lines), ox.Short("n"), ox.Spec("NUMBER")),
	})
	if !ok && res.Status != 0 && bytes.HasSuffix(msg.Bytes(), []byte(" --help' for more information.\n")) {
		// Drop the line of ox that points to --help, and name more in it.
		text := msg.Bytes()
		text = text[:bytes.LastIndexByte(text[:len(text)-1], '\n')+1]
		msg.Reset()
		msg.Write(text)
		msg.WriteString("Try '" + inv.ShortName() + " --help' for more information.\n")
	}
	_, _ = inv.Stderr.Write(msg.Bytes())
	return names, res, ok
}

// digits reports whether s holds only decimal digits, and at least one.
func digits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// abs returns the absolute value of n.
func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// numberError writes the error err of the number s after the text what,
// as util-linux writes it, and returns the status 1.
func numberError(inv *applet.Invocation, what, s string, err error) applet.Result {
	if errors.Is(err, syscall.ERANGE) {
		inv.Errorf("%s: '%s': %s", what, s, applet.ErrorText(err))
	} else {
		inv.Errorf("%s: '%s'", what, s)
	}
	return applet.Exit(1)
}

// cSpace reports whether c is a blank that strtol(3) skips.
func cSpace(c byte) bool {
	return c == ' ' || c >= '\t' && c <= '\r'
}

// parseSigned reads s as util-linux reads a signed number in base 10, as
// strtoimax(3) reads it, and refuses a number outside low and high with
// ERANGE, and text after the number with EINVAL.
func parseSigned(s string, low, high int64) (int64, error) {
	t := strings.TrimLeftFunc(s, func(r rune) bool { return r < 0x80 && cSpace(byte(r)) })
	neg := false
	if t != "" && (t[0] == '+' || t[0] == '-') {
		neg = t[0] == '-'
		t = t[1:]
	}
	if !digits(t) {
		return 0, syscall.EINVAL
	}
	n, err := strconv.ParseInt(t, 10, 64)
	if neg {
		n = -n
	}
	if err != nil || n < low || n > high {
		return 0, syscall.ERANGE
	}
	return n, nil
}

// parseUnsigned reads s as strtou16_or_err of util-linux reads it: a
// number of base 10 after blanks, with no sign of minus, up to high.
func parseUnsigned(s string, high uint64) (uint64, error) {
	t := strings.TrimLeftFunc(s, func(r rune) bool { return r < 0x80 && cSpace(byte(r)) })
	neg := false
	if t != "" && (t[0] == '+' || t[0] == '-') {
		neg = t[0] == '-'
		t = t[1:]
	}
	if !digits(t) {
		return 0, syscall.EINVAL
	}
	n, err := strconv.ParseUint(t, 10, 64)
	switch {
	case neg && strings.Trim(t, "0") != "":
		// util-linux refuses a negative number as out of range.
		return 0, syscall.ERANGE
	case err != nil || n > high:
		return 0, syscall.ERANGE
	}
	return n, nil
}

// errExit ends more, as more_exit of util-linux does, from inside the
// pager.
var errExit = errors.New("more: exit")

// writeAll writes s to w, and keeps no error, as more ignores the errors of
// its messages.
func writeAll(w io.Writer, s string) {
	_, _ = io.WriteString(w, s)
}
