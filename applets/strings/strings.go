// Package strings is the applet strings, which follows strings of GNU
// binutils (D47, D51). It writes each run of printable characters in its
// input that is at least four characters long.
//
// strings scans the whole of each file. It does not read the sections of
// an object file, so -d scans the whole file too, and -T is taken and not
// used.
package strings

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Strings is the applet strings.
var Strings = &applet.Command{Name: "strings", Run: run}

// options are the options of strings.
type options struct {
	names     bool
	min       int64
	radix     byte
	white     bool
	encoding  byte
	unicode   byte
	separator string
}

// run runs strings.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{min: 4, encoding: 's', unicode: 'd', separator: "\n"}
	fail := func(format string, args ...any) error {
		inv.Errorf(format, args...)
		return &applet.Stop{Status: 1}
	}
	usage := func() error {
		return &applet.Stop{Status: 1, Usage: true}
	}
	var ignored bool
	var target string
	sub := *inv
	sub.Args = append(inv.Args[:1:1], digits(inv.Args[1:])...)
	files, res, ok := sub.Parse(applet.Spec{
		Usage:    "write the runs of printable characters in each FILE",
		Operands: "[FILE]...",
		LongOptions: []string{"all", "bytes", "data", "encoding", "help", "include-all-whitespace",
			"output-separator", "print-file-name", "radix", "target", "unicode", "version"},
		Flags: ox.Flags().
			Bool("all", "scan the whole file, which strings always does", ox.Short("a"), ox.Bind(&ignored)).
			Bool("data", "the same as --all", ox.Short("d"), ox.Bind(&ignored)).
			Bool("print-file-name", "write the name of the file before each string", ox.Short("f"), ox.Bind(&o.names)).
			Var("bytes", "write only runs of at least NUMBER characters", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) error {
					v, err := strconv.ParseInt(s, 10, 64)
					var ne *strconv.NumError
					switch {
					case errors.As(err, &ne) && errors.Is(ne.Err, strconv.ErrRange):
						return fail("minimum string length is too big: %s", s)
					case err != nil:
						return fail("invalid integer argument %s", s)
					case v < 0:
						return fail("minimum string length is too big: %s", s)
					case v == 0:
						return fail("minimum string length is too small: %s", s)
					}
					o.min = v
					return nil
				}), ox.Short("n"), ox.Spec("NUMBER")).
			Var("radix", "write the offset of each string in base o, d or x", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) error {
					if s != "o" && s != "d" && s != "x" {
						return usage()
					}
					o.radix = s[0]
					return nil
				}), ox.Short("t"), ox.Spec("RADIX")).
			Hook("o", "the same as --radix=o", func(*ox.Context) { o.radix = 'o' }, ox.Short("o"), ox.ShortOnly()).
			Bool("include-all-whitespace", "take every white space character as printable", ox.Short("w"), ox.Bind(&o.white)).
			String("target", "the format of the file, which strings does not use", ox.Short("T"), ox.Spec("BFDNAME"), ox.Bind(&target)).
			Var("encoding", "read characters as s for 7 bits, S for 8 bits, b or l for 16 bits, or B or L for 32 bits", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) error {
					if len(s) != 1 || !strings.ContainsRune("sSblBL", rune(s[0])) {
						return usage()
					}
					o.encoding = s[0]
					return nil
				}), ox.Short("e"), ox.Spec("ENCODING")).
			Var("unicode", "show UTF-8 characters as d (not printable), i (not printable), l (in the locale), x (hex), e (escapes) or h (escapes)", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) error {
					m, ok := unicodeMode(s)
					if !ok {
						return fail("invalid argument to -U/--unicode: %s", s)
					}
					o.unicode = m
					return nil
				}), ox.Short("U"), ox.Spec("MODE")).
			String("output-separator", "end each string with STRING, not a newline", ox.Short("s"), ox.Spec("STRING"), ox.Bind(&o.separator)),
	})
	if !ok {
		return res
	}
	out := bufio.NewWriterSize(inv.Stdout, 64*1024)
	sc := &scanner{o: &o, out: out}
	status := 0
	if len(files) == 0 {
		sc.name = "{standard input}"
		if err := sc.scan(ctx, inv.Stdin); err != nil {
			return sc.fail(ctx, inv, err)
		}
	}
	for _, name := range files {
		if ctx.Err() != nil {
			out.Flush()
			return applet.Canceled(ctx)
		}
		f, err := inv.Open(name)
		if err != nil {
			out.Flush()
			if errors.Is(err, fs.ErrNotExist) {
				inv.Errorf("'%s': No such file", name)
			} else {
				inv.Errorf("'%s': %s", name, applet.ErrorText(err))
			}
			status = 1
			continue
		}
		if fi, err := f.Stat(); err == nil && fi.IsDir() {
			f.Close()
			out.Flush()
			inv.Errorf("Warning: '%s' is a directory", name)
			status = 1
			continue
		}
		sc.name = name
		err = sc.scan(ctx, f)
		f.Close()
		if err != nil {
			return sc.fail(ctx, inv, err)
		}
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// digits turns -NUMBER into -n NUMBER, as binutils takes it. It leaves
// the value of a flag as it is.
func digits(args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return append(out, args[i:]...)
		case len(a) > 1 && a[0] == '-' && strings.Trim(a[1:], "0123456789") == "":
			out = append(out, "-n", a[1:])
			continue
		}
		out = append(out, a)
		if takesNext(a) && i+1 < len(args) {
			i++
			out = append(out, args[i])
		}
	}
	return out
}

// takesNext reports whether the flag a takes the next argument as its
// value.
func takesNext(a string) bool {
	if long, ok := strings.CutPrefix(a, "--"); ok {
		if long == "" || strings.Contains(long, "=") {
			return false
		}
		for _, name := range []string{"bytes", "radix", "target", "encoding", "unicode", "output-separator"} {
			if strings.HasPrefix(name, long) {
				return true
			}
		}
		return false
	}
	if len(a) < 2 || a[0] != '-' {
		return false
	}
	for j := 1; j < len(a); j++ {
		if strings.IndexByte("ntTeUs", a[j]) >= 0 {
			return j == len(a)-1
		}
	}
	return false
}

// unicodeMode reads the argument of --unicode, a name or its letter.
func unicodeMode(s string) (byte, bool) {
	modes := []struct {
		name   string
		letter byte
	}{{"default", 'd'}, {"locale", 'l'}, {"invalid", 'i'}, {"hex", 'x'}, {"escape", 'e'}, {"highlight", 'h'}}
	for _, m := range modes {
		if s == m.name || len(s) == 1 && s[0] == m.letter {
			return m.letter, true
		}
	}
	return 0, false
}

// scanner finds the strings of an input.
type scanner struct {
	o    *options
	out  *bufio.Writer
	name string
}

// fail reports err and returns the result.
func (sc *scanner) fail(ctx context.Context, inv *applet.Invocation, err error) applet.Result {
	if ctx.Err() != nil {
		sc.out.Flush()
		return applet.Canceled(ctx)
	}
	if werr := sc.out.Flush(); werr != nil {
		return inv.WriteError(werr)
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	inv.Errorf("%s: %s", sc.name, applet.ErrorText(err))
	return applet.Exit(1)
}

// width returns the size in bytes of a character of the encoding.
func (sc *scanner) width() int {
	switch sc.o.encoding {
	case 'b', 'l':
		return 2
	case 'B', 'L':
		return 4
	}
	return 1
}

// printable reports whether the character c is part of a string.
func (sc *scanner) printable(c uint32) bool {
	switch {
	case c >= 0x20 && c < 0x7f, c == '\t':
		return true
	case sc.o.white && (c == '\n' || c == '\r' || c == '\v' || c == '\f'):
		return true
	case sc.o.encoding == 'S' && c >= 0x80 && c <= 0xff:
		return true
	}
	return false
}

// scan writes the strings of r.
func (sc *scanner) scan(ctx context.Context, r io.Reader) error {
	br := bufio.NewReaderSize(r, 64*1024)
	w := sc.width()
	var off, start int64
	var run []byte
	var count int64
	started := false
	unit := make([]byte, 4)
	// one holds a character to show, so that showing it allocates nothing.
	var one [1]byte
	end := func() {
		if started {
			sc.out.WriteString(sc.o.separator)
		}
		run, count, started = run[:0], 0, false
	}
	for i := 0; ; i++ {
		if i%4096 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		var n int
		var err error
		if w == 1 {
			// One byte at a time, without the cost of io.ReadFull.
			if unit[0], err = br.ReadByte(); err == nil {
				n = 1
			}
		} else {
			n, err = io.ReadFull(br, unit[:w])
		}
		if n < w {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				end()
				return nil
			}
			return &fs.PathError{Op: "read", Path: sc.name, Err: err}
		}
		var c uint32
		switch sc.o.encoding {
		case 'b':
			c = uint32(unit[0])<<8 | uint32(unit[1])
		case 'l':
			c = uint32(unit[1])<<8 | uint32(unit[0])
		case 'B':
			c = uint32(unit[0])<<24 | uint32(unit[1])<<16 | uint32(unit[2])<<8 | uint32(unit[3])
		case 'L':
			c = uint32(unit[3])<<24 | uint32(unit[2])<<16 | uint32(unit[1])<<8 | uint32(unit[0])
		default:
			c = uint32(unit[0])
		}
		var show []byte
		size := int64(w)
		switch {
		case sc.printable(c):
			one[0] = byte(c)
			show = one[:]
		case w == 1 && c >= 0x80 && sc.o.unicode != 'd' && sc.o.unicode != 'i':
			show, size = sc.utf8(br, byte(c))
		}
		if show == nil {
			end()
			off += size
			continue
		}
		if count == 0 {
			start = off
		}
		off += size
		count++
		if started {
			sc.out.Write(show)
			continue
		}
		run = append(run, show...)
		if count >= sc.o.min {
			sc.prefix(start)
			sc.out.Write(run)
			started = true
		}
	}
}

// utf8 reads the rest of a UTF-8 character that starts with the byte c,
// and returns how to show it and its size, or nil when it is not valid.
func (sc *scanner) utf8(br *bufio.Reader, c byte) ([]byte, int64) {
	need := 0
	switch {
	case c&0xe0 == 0xc0:
		need = 1
	case c&0xf0 == 0xe0:
		need = 2
	case c&0xf8 == 0xf0:
		need = 3
	default:
		return nil, 1
	}
	rest, _ := br.Peek(need)
	seq := append([]byte{c}, rest...)
	r, size := utf8.DecodeRune(seq)
	if r == utf8.RuneError || size != need+1 {
		return nil, 1
	}
	br.Discard(need)
	switch sc.o.unicode {
	case 'l':
		// binutils writes only the first byte of the character here
		return []byte{c}, int64(size)
	case 'x':
		return fmt.Appendf(nil, "<0x%x>", seq), int64(size)
	}
	if r > 0xffff {
		return fmt.Appendf(nil, "\\U%08x", r), int64(size)
	}
	return fmt.Appendf(nil, "\\u%04x", r), int64(size)
}

// prefix writes the name of the file and the offset of a string, as the
// flags ask.
func (sc *scanner) prefix(start int64) {
	if sc.o.names {
		sc.out.WriteString(sc.name)
		sc.out.WriteString(": ")
	}
	switch sc.o.radix {
	case 'o':
		fmt.Fprintf(sc.out, "%7o ", start)
	case 'd':
		fmt.Fprintf(sc.out, "%7d ", start)
	case 'x':
		fmt.Fprintf(sc.out, "%7x ", start)
	}
}
