package zip

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// This file holds the applet zipinfo, which unzip -Z runs too. The layout
// of the listings and the messages follow ZipInfo 3.00 in the source of
// Info-ZIP UnZip 6.00, which is under the Info-ZIP license:
//
// Copyright (c) 1990-2009 Info-ZIP.  All rights reserved.
//
// This software is provided "as is," without warranty of any kind, express
// or implied. In no event shall Info-ZIP or its contributors be held liable
// for any direct, indirect, incidental, special or consequential damages
// arising out of the use of or inability to use this software.
//
// The file LICENSE.infozip holds the whole license. This file is not a
// release of Info-ZIP. It is a new program in Go.

// The formats of the listing of zipinfo, from the flags -1, -2, -s, -m, -l
// and -v.
const (
	// infoUnset follows no flag, and infoNegated a flag after "-", as in
	// --s.
	infoUnset   = -1
	infoNegated = -2
	// infoNone follows -h or -t alone, which list no member.
	infoNone    = 0
	infoNames   = 1
	infoNames2  = 2
	infoShort   = 3
	infoMedium  = 4
	infoLong    = 5
	infoVerbose = 10
)

// The statuses of zipinfo that unzip does not have. infoDir is not a
// status: it marks an archive that is a folder.
const (
	statusEOF = 51
	infoDir   = -1
)

// infoOptions holds what the flags of zipinfo ask for.
type infoOptions struct {
	format int
	// header, totals and comment are -h, -t and -z.
	header, totals, comment bool
	decimal                 bool
	fold                    bool
	// inFolder is -W: a wildcard does not match "/".
	inFolder bool
	// escape is the number of -U: 1 shows every name in UTF-8 with
	// escapes, and 2 takes no name in UTF-8.
	escape  int
	archive string
	include []string
	exclude []string
	// every is true when the command line has no name and no -x.
	every bool
}

// informer runs one command line of zipinfo.
type informer struct {
	ctx context.Context
	inv *applet.Invocation
	o   *infoOptions
	out *bufio.Writer
	loc *time.Location
	utf bool
	// noEnd is true after a file that is not an archive.
	noEnd bool
}

// runZipinfo runs zipinfo.
func runZipinfo(ctx context.Context, inv *applet.Invocation) applet.Result {
	return zipinfo(ctx, inv, inv.Args[1:])
}

// zipinfoSpec returns the flags of zipinfo, for its help.
func zipinfoSpec() applet.Spec {
	short := func(c string) []ox.Option {
		return []ox.Option{ox.Short(c), ox.ShortOnly()}
	}
	return applet.Spec{
		Usage:    "list the members of a zip archive and their attributes",
		Operands: "FILE[.zip] [NAME]... [-x NAME...]",
		Status:   statusUsage,
		Flags: ox.Flags().
			Bool("names", "write only the names, one on each line", short("1")...).
			Bool("names-more", "write only the names, and what -h, -t and -z ask for", short("2")...).
			Bool("short", "write a short line for each member, which is the default", short("s")...).
			Bool("medium", "add the part that compression saved", short("m")...).
			Bool("long", "add the compressed size", short("l")...).
			Bool("verbose", "write every field of each member", short("v")...).
			Bool("header", "write the name, the size and the number of members of the archive", short("h")...).
			Bool("totals", "write the sums of the sizes", short("t")...).
			Bool("decimal", "write each time in digits that sort", short("T")...).
			Bool("comment", "write the comment of the archive", short("z")...).
			Bool("ignore-case", "match the names without case", short("C")...).
			Bool("folder", "let no wildcard match a /", short("W")...).
			Bool("escape", "write every character that is not ASCII as an escape, -UU to take no name in UTF-8", short("U")...).
			Bool("more", "do nothing; use a pager", short("M")...).
			Bool("exclude", "leave out the members that match the names after it", short("x")...),
	}
}

// zipinfo runs zipinfo with the arguments args.
func zipinfo(ctx context.Context, inv *applet.Invocation, args []string) applet.Result {
	if len(args) == 1 {
		switch args[0] {
		case "--help":
			help(inv, inv.Stdout, zipinfoSpec())
			return applet.Exit(0)
		case "--version":
			inv.WriteVersion()
			return applet.Exit(0)
		}
	}
	args = append(infoEnv(inv), args...)
	i := &informer{ctx: ctx, inv: inv, out: bufio.NewWriterSize(inv.Stdout, 32*1024), loc: inv.Zone()}
	o, res, ok := i.parse(args)
	if !ok {
		return res
	}
	i.o = o
	i.utf = inv.UTF8() && o.escape != 1
	status := i.archives()
	if err := i.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(status)
}

// infoEnv returns the arguments of the variable ZIPINFO, or of ZIPINFOOPT
// when ZIPINFO is empty. A word in double quotes can hold spaces, and a
// backslash in it takes the next character as it is.
func infoEnv(inv *applet.Invocation) []string {
	const space = " \t\n\v\f\r"
	v := strings.TrimLeft(inv.Env.Get("ZIPINFO"), space)
	if v == "" {
		v = strings.TrimLeft(inv.Env.Get("ZIPINFOOPT"), space)
	}
	var args []string
	for v != "" {
		if v[0] != '"' {
			n := strings.IndexAny(v, space)
			if n < 0 {
				n = len(v)
			}
			args, v = append(args, v[:n]), strings.TrimLeft(v[n:], space)
			continue
		}
		var b []byte
		n := 1
		for ; n < len(v) && v[n] != '"'; n++ {
			if v[n] == '\\' && n+1 < len(v) {
				n++
			}
			b = append(b, v[n])
		}
		args, v = append(args, string(b)), strings.TrimLeft(v[min(n+1, len(v)):], space)
	}
	return args
}

// parse reads the arguments args: flags, the archive, and then names and
// the names of -x. A "-" before a letter in a word of flags takes the flag
// back, as in --t for no totals.
func (i *informer) parse(args []string) (*infoOptions, applet.Result, bool) {
	bad := func() (*infoOptions, applet.Result, bool) {
		help(i.inv, i.inv.Stderr, zipinfoSpec())
		return nil, applet.Exit(statusUsage), false
	}
	o := &infoOptions{format: infoUnset}
	// The listings -s, -m and -l have the header and the totals by
	// default, -v has the header, and -2 has neither.
	header, totals := true, true
	header2, totals2 := false, false
	var askHeader, askTotals bool
	for ; len(args) > 0 && strings.HasPrefix(args[0], "-"); args = args[1:] {
		neg := 0
		for k := 1; k < len(args[0]); k++ {
			c := args[0][k]
			on := neg == 0
			format := func(f int) {
				if o.format = f; !on {
					o.format = infoNegated
				}
			}
			switch c {
			case '-':
				neg++
				continue
			case '1':
				format(infoNames)
			case '2':
				format(infoNames2)
			case 's':
				format(infoShort)
			case 'm':
				format(infoMedium)
			case 'l':
				format(infoLong)
			case 'v':
				format(infoVerbose)
			case 'h':
				header, header2 = on, on
				if on {
					askHeader = true
					o.format = max(o.format, infoNone)
				}
			case 't':
				totals, totals2 = on, on
				if on {
					askTotals = true
					o.format = max(o.format, infoNone)
				}
			case 'C':
				o.fold = on
			case 'T':
				o.decimal = on
			case 'W':
				o.inFolder = on
			case 'z':
				o.comment = on
			case 'U':
				if on {
					o.escape++
				} else {
					o.escape = max(o.escape-neg, 0)
				}
			case 'M':
			case 'Z':
				continue
			default:
				return bad()
			}
			neg = 0
		}
	}
	if len(args) == 0 {
		help(i.inv, i.inv.Stdout, zipinfoSpec())
		return nil, applet.Exit(0), false
	}
	o.archive, args = args[0], args[1:]
	names := len(args) > 0
	if o.format < 0 || names && o.format == infoNone {
		o.format = infoShort
	}
	switch o.format {
	case infoNone, infoNames2:
		o.header, o.totals = header2, totals2
	case infoNames:
		o.comment = false
	case infoVerbose:
		o.header, o.totals = header, totals2
	default:
		o.header = header && (!names || askHeader)
		o.totals = totals && (!names || askTotals)
	}
	if !i.names(o, args) {
		return nil, applet.Exit(statusUsage), false
	}
	return o, applet.Result{}, true
}

// names reads the arguments after the archive: names, -x and the names to
// leave out, and -d with its folder, which zipinfo warns of. It returns
// false after an error, which it reports.
func (i *informer) names(o *infoOptions, args []string) bool {
	list := &o.include
	dir, excluding := false, false
	for k := 0; k < len(args); k++ {
		a := args[k]
		switch {
		case !dir && strings.HasPrefix(a, "-d"):
			dir = true
			if a == "-d" {
				if k++; k == len(args) {
					fmt.Fprintf(i.inv.Stderr, "error:  must specify directory to which to extract with -d option\n")
					return false
				}
			}
		case a == "-x" && !excluding:
			excluding = true
			list = &o.exclude
		default:
			*list = append(*list, a)
		}
	}
	if dir {
		fmt.Fprintf(i.inv.Stderr, "caution:  not extracting; -d ignored\n")
	}
	o.every = len(o.include) == 0 && len(o.exclude) == 0
	return true
}

// warn writes a message to the standard error, after the messages before
// it on the standard output. In a listing with the totals, zipinfo writes
// its messages to the standard output.
func (i *informer) warn(format string, args ...any) {
	if i.o.totals {
		fmt.Fprintf(i.out, format, args...)
		return
	}
	_ = i.out.Flush()
	fmt.Fprintf(i.inv.Stderr, format, args...)
}

// isWild reports whether s holds a wildcard.
func isWild(s string) bool {
	return strings.ContainsAny(s, "*?[")
}

// expand returns the files that the archive of the command line names. A
// file of that name comes before a wildcard. found is false when a
// wildcard matches nothing, and then the name itself comes back. zipinfo
// takes the files in the order of the folder, and hail sorts them.
func (i *informer) expand() []string {
	name := i.o.archive
	if !isWild(name) {
		return []string{name}
	}
	if _, err := i.inv.Stat(name); err == nil {
		return []string{name}
	}
	dir, pat := path.Split(name)
	at := dir
	if at == "" {
		at = "."
	}
	fsys, rel, err := i.inv.Resolve(at)
	if err != nil {
		return []string{name}
	}
	entries, err := fs.ReadDir(fsys, rel)
	if err != nil {
		return []string{name}
	}
	var names []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") && !strings.HasPrefix(pat, ".") {
			continue
		}
		if match(pat, e.Name()) {
			names = append(names, dir+e.Name())
		}
	}
	if len(names) == 0 {
		return []string{name}
	}
	return names
}

// archives lists each archive of the command line, and returns the status.
func (i *informer) archives() int {
	var ok, warned, lost, missing, dirs int
	status := 0
	names := i.expand()
	last := ""
	for _, name := range names {
		if i.ctx.Err() != nil {
			return status
		}
		if last != "" && ok+lost+warned+missing > 0 {
			fmt.Fprintln(i.out)
		}
		last = name
		s := i.archive(name, false)
		switch s {
		case 0:
			ok++
		case statusWarn:
			warned++
		case infoDir:
			dirs++
			continue
		case statusNoZip:
			missing++
		default:
			lost++
		}
		status = max(status, s)
	}
	if ok+warned+lost == 0 && dirs+missing == 1 {
		// zipinfo tries the suffixes after the name, and then reports
		// what is wrong.
		missing, dirs = 0, 0
		s := i.archive(last+".zip", false)
		if s == statusNoZip || s == infoDir {
			if s == infoDir {
				dirs++
			}
			s = i.archive(last+".ZIP", true)
		}
		switch s {
		case 0:
			ok++
		case statusWarn:
			warned++
		case infoDir:
			dirs++
			s = statusNoZip
		case statusNoZip:
		default:
			lost++
		}
		status = s
	}
	if isWild(i.o.archive) {
		i.summary(ok, warned, lost, missing, dirs)
	}
	return status
}

// summary writes the counts of the archives of a wildcard.
func (i *informer) summary(ok, warned, lost, missing, dirs int) {
	plural := func(n int, one, many string) string {
		if n == 1 {
			return one
		}
		return many
	}
	if missing+lost+warned > 0 || ok != 1 {
		i.warn("\n")
	}
	if ok > 1 || ok == 1 && dirs+missing+lost+warned > 0 {
		i.warn("%d archive%s successfully processed.\n", ok, plural(ok, " was", "s were"))
	}
	if warned > 0 {
		i.warn("%d archive%s had warnings but no fatal errors.\n", warned, plural(warned, "", "s"))
	}
	if lost > 0 {
		i.warn("%d archive%s had fatal errors.\n", lost, plural(lost, "", "s"))
	}
	if missing > 0 {
		i.warn("%d file%s had no zipfile directory.\n", missing, plural(missing, "", "s"))
	}
	switch {
	case dirs == 1:
		i.warn("1 \"zipfile\" was a directory.\n")
	case dirs > 0:
		i.warn("%d \"zipfiles\" were directories.\n", dirs)
	}
	if ok+lost+warned == 0 {
		i.warn("No zipfiles found.\n")
	}
}

// archive lists the archive name, and returns its status, or infoDir for a
// folder. final is true for the last name that zipinfo tries, which
// reports an archive that is missing.
func (i *informer) archive(name string, final bool) int {
	missing := func(status int) int {
		if !final {
			return status
		}
		n := i.o.archive
		if i.noEnd {
			i.warn("zipinfo:  cannot find zipfile directory in one of %s or\n          %s.zip, and cannot find %s, period.\n", n, n, name)
		} else {
			i.warn("zipinfo:  cannot find or open %s, %s.zip or %s.\n", n, n, name)
		}
		return status
	}
	fi, err := i.inv.Stat(name)
	switch {
	case err != nil:
		return missing(statusNoZip)
	case fi.IsDir():
		return missing(infoDir)
	}
	r, size, closeIt, err := openArchive(i.inv, name, fi)
	if err != nil {
		i.warn("error:  cannot open zipfile [ %s ]\n        %s\n", name, applet.ErrorText(err))
		return statusNoZip
	}
	defer closeIt()
	if i.o.header {
		fmt.Fprintf(i.out, "Archive:  %s\n", name)
	}
	end, err := readEnd(r, size)
	if err != nil {
		i.warn("[%s]\n"+noEndText, name)
		if fi.Mode()&0o100 != 0 {
			i.warn("note:  %s may be a plain executable, not an archive\n", name)
		}
		if final {
			return statusError
		}
		i.noEnd = true
		return statusNoZip
	}
	return i.directory(name, r, size, end)
}

// noEndText says that a file has no record of the end of the central
// directory.
const noEndText = "  End-of-central-directory signature not found.  Either this file is not\n" +
	"  a zipfile, or it constitutes one disk of a multi-part archive.  In the\n" +
	"  latter case the central directory and zipfile comment will be found on\n" +
	"  the last disk(s) of this archive.\n"

// notBinaryText is the advice after an archive that is damaged.
const notBinaryText = "  (please check that you have transferred or created the zipfile in the\n" +
	"  appropriate BINARY mode and that you have compiled UnZip properly)\n"

// openArchive opens the archive name, whose information is fi, and returns
// a reader of it, its size and a function that closes it.
func openArchive(inv *applet.Invocation, name string, fi fs.FileInfo) (io.ReaderAt, int64, func(), error) {
	f, err := inv.Open(name)
	if err != nil {
		return nil, 0, nil, err
	}
	closeIt := func() { _ = f.Close() }
	if ra, ok := f.(io.ReaderAt); ok && fi.Mode().IsRegular() {
		return ra, fi.Size(), closeIt, nil
	}
	defer closeIt()
	b, err := io.ReadAll(f)
	if err != nil {
		return nil, 0, nil, err
	}
	return bytes.NewReader(b), int64(len(b)), func() {}, nil
}

// directory lists the archive r of the size size, whose end is end, and
// returns the status.
func (i *informer) directory(name string, r io.ReaderAt, size int64, end *endRecord) int {
	status := i.comment(end)
	switch end.read64(r) {
	case zip64Bad:
		i.warn("[%s]\nfatal error: read failure while seeking for End-of-centdir-64 signature.\n  This zipfile is corrupt.\n", name)
		return i.lost(name, statusError)
	case zip64Moved:
		i.warn("[%s]\nerror: End-of-centdir-64 signature not where expected (prepended bytes?)\n  (attempting to process anyway)\n", name)
	}
	expect := int64(end.dirOff + end.dirSize)
	i.end(end, size, expect)
	switch {
	case end.disk > end.dirDisk:
		i.warn("\n   [%s]:\n     Zipfile is disk %d of a multi-disk archive, and this is not the disk on\n     which the central zipfile directory begins (disk %d).\n", name, end.disk, end.dirDisk)
		return statusNoMatch
	case end.disk < end.dirDisk:
		i.warn("\nwarning [%s]:  end-of-central-directory record claims this\n  is disk %d but that the central directory starts on disk %d; this is a\n  contradiction.  Attempting to process anyway.\n", name, end.disk, end.dirDisk)
		status = statusWarn
	}
	// skew counts the bytes before the archive.
	skew := end.at - expect
	start := int64(end.dirOff)
	switch {
	case skew < 0:
		i.warn("error [%s]:  missing %d bytes in zipfile\n  (attempting to process anyway)\n", name, -skew)
		status = statusError
	case skew > 0 && start == 0 && end.dirSize != 0:
		i.warn("error [%s]:  NULL central directory offset\n  (attempting to process anyway)\n", name)
		start, skew = skew, 0
		status = statusError
	case skew > 0:
		s := "s"
		if skew == 1 {
			s = ""
		}
		i.warn("warning [%s]:  %d extra byte%s at beginning or within zipfile\n  (attempting to process anyway)\n", name, skew, s)
		status = statusWarn
	}
	if expect == 0 && end.dirSize == 0 {
		indent := ""
		if i.o.format == infoVerbose {
			indent = "\n  "
		}
		fmt.Fprintf(i.out, "%sEmpty zipfile.\n", indent)
		return max(status, statusWarn)
	}
	at, ok := start+skew, false
	if at < 0 {
		i.warn("error [%s]:  attempt to seek before beginning of zipfile\n%s", name, notBinaryText)
		return statusFormat
	}
	var sig [4]byte
	if readFull(r, sig[:], at) == nil && bytes.Equal(sig[:], entrySig) {
		ok = true
	}
	if !ok {
		if readFull(r, sig[:], start) != nil || !bytes.Equal(sig[:], entrySig) {
			i.warn("error [%s]:  start of central directory not found;\n  zipfile corrupt.\n%s", name, notBinaryText)
			// Info-ZIP reads blocks of 8 kB. A block after the end of the
			// file gives a status of its own.
			if start-start%8192 >= size {
				return statusEOF
			}
			return statusFormat
		}
		i.warn("error [%s]:  reported length of central directory is\n  %d bytes too long (Atari STZip zipfile?  J.H.Holm ZIPSPLIT 1.1\n  zipfile?).  Compensating...\n", name, -skew)
		at = start
		status = statusError
	}
	return max(status, i.entries(bufio.NewReaderSize(io.NewSectionReader(r, at, size-at), 32*1024), end))
}

// lost returns the status of an archive whose records are damaged. zipinfo
// takes such a file as one that is not an archive, and tries the next name.
func (i *informer) lost(name string, status int) int {
	if strings.HasSuffix(name, ".ZIP") && name != i.o.archive {
		return status
	}
	i.noEnd = true
	return statusNoZip
}

// comment writes the comment of the archive, for -v and -z, and returns the
// status.
func (i *informer) comment(end *endRecord) int {
	switch {
	case i.o.format == infoVerbose && len(end.comment) == 0:
		fmt.Fprint(i.out, "There is no zipfile comment.\n")
	case i.o.format == infoVerbose:
		fmt.Fprintf(i.out, "The zipfile comment is %d bytes long and contains the following text:\n", len(end.comment))
		fmt.Fprint(i.out, "======================== zipfile comment begins ==========================\n")
		i.text(end.comment, end.cut)
		fmt.Fprint(i.out, "========================= zipfile comment ends ===========================\n")
		if end.cut {
			fmt.Fprint(i.out, "\n  The zipfile comment is truncated.\n")
			return statusWarn
		}
	case i.o.comment && len(end.comment) > 0:
		i.text(end.comment, end.cut)
		if end.cut {
			i.warn("\ncaution:  zipfile comment truncated\n")
			return statusWarn
		}
	}
	return 0
}

// text writes a comment. It leaves out each carriage return and Ctrl-S,
// shows an escape character as ^[, and ends the last line, except when the
// file cuts the comment.
func (i *informer) text(b []byte, cut bool) {
	if n := bytes.IndexByte(b, 0); n >= 0 {
		b = b[:n]
	}
	last := byte('\n')
	for _, c := range b {
		switch c {
		case '\r', 0x13:
			continue
		case 0x1b:
			_, _ = i.out.WriteString("^[")
		default:
			_ = i.out.WriteByte(c)
		}
		last = c
	}
	if last != '\n' && !cut {
		_ = i.out.WriteByte('\n')
	}
}

// end writes the record of the end of the archive: a line with -h, and
// every field with -v. size is the size of the file, and expect the offset
// that the record must have.
func (i *informer) end(end *endRecord, size, expect int64) {
	if i.o.format != infoVerbose {
		if i.o.header {
			fmt.Fprintf(i.out, "Zip file size: %d bytes, number of entries: %d\n", size, end.total)
		}
		return
	}
	entries := func(n uint64) string {
		if n == 1 {
			return "entry"
		}
		return "entries"
	}
	fmt.Fprint(i.out, "\nEnd-of-central-directory record:\n-------------------------------\n\n")
	fmt.Fprintf(i.out, "  Zip archive file size:               %11d (%016Xh)\n", size, size)
	fmt.Fprintf(i.out, "  Actual end-cent-dir record offset:   %11d (%016Xh)\n", end.at, end.at)
	fmt.Fprintf(i.out, "  Expected end-cent-dir record offset: %11d (%016Xh)\n", uint64(expect), uint64(expect))
	fmt.Fprint(i.out, "  (based on the length of the central directory and its expected offset)\n\n")
	if end.disk == 0 {
		fmt.Fprint(i.out, "  This zipfile constitutes the sole disk of a single-part archive; its\n")
		fmt.Fprintf(i.out, "  central directory contains %d %s.\n", end.total, entries(end.total))
		fmt.Fprintf(i.out, "  The central directory is %d (%016Xh) bytes long,\n", end.dirSize, end.dirSize)
		fmt.Fprint(i.out, "  and its (expected) offset in bytes from the beginning of the zipfile\n")
		fmt.Fprintf(i.out, "  is %d (%016Xh).\n\n", end.dirOff, end.dirOff)
		return
	}
	is := "are"
	if end.here == 1 {
		is = "is"
	}
	fmt.Fprintf(i.out, "  This zipfile constitutes disk %d of a multi-part archive.  The central\n", uint64(end.disk)+1)
	fmt.Fprintf(i.out, "  directory starts on disk %d at an offset within that archive part\n", uint64(end.dirDisk)+1)
	fmt.Fprintf(i.out, "  of %d (%016Xh) bytes.  The entire\n", end.dirOff, end.dirOff)
	fmt.Fprintf(i.out, "  central directory is %d (%016Xh) bytes long.\n", end.dirSize, end.dirSize)
	fmt.Fprintf(i.out, "  %d of the archive entries %s contained within this zipfile volume,\n", end.here, is)
	fmt.Fprintf(i.out, "  out of a total of %d %s.\n\n", end.total, entries(end.total))
}

// entries lists the entries of the central directory that r gives, and
// returns the status.
func (i *informer) entries(r *bufio.Reader, end *endRecord) int {
	o := i.o
	included, excluded := make([]bool, len(o.include)), make([]bool, len(o.exclude))
	status := 0
	var members, size, csize uint64
	// next is the offset after the data of the entry before, or 0 when it
	// is not known.
	var next uint64
	n := uint64(1)
	for ; ; n++ {
		if i.ctx.Err() != nil {
			return status
		}
		e, err := readEntry(r)
		if errors.Is(err, errNoEntry) {
			mask := uint64(0xffff)
			if end.zip64 {
				mask = ^uint64(0)
			}
			if (n-1)&mask != end.total {
				i.warn("error:  expected central file header signature not found (file #%d).\n%s", n, notBinaryText)
				status = statusFormat
			}
			break
		}
		if err != nil {
			status = statusEOF
			break
		}
		if n == 1 && e.offset == 4 {
			// An archive that was split starts with 4 bytes of its own.
			next = 4
		}
		if !o.every && !i.selected(e.rawName, included, excluded) {
			next = 0
			continue
		}
		if e.badZip64 {
			i.warn("warning:  extra field (type: 0x%04x) corrupt.  Continuing...\n", extraZip64)
			status = statusWarn
		}
		if len(e.extra) > 0 && o.escape < 2 {
			i.unicode(e)
		}
		switch o.format {
		case infoNames, infoNames2:
			i.name(e.name)
		case infoShort, infoMedium, infoLong:
			i.short(e)
		case infoVerbose:
			fmt.Fprintf(i.out, "\nCentral directory entry #%d:\n---------------------------\n\n", n)
			next = i.verbose(e, next)
		}
		members++
		size += e.size
		csize += e.csize
		if e.encrypted() {
			csize -= encryptHeader
		}
	}
	if status > statusWarn {
		return status
	}
	if o.totals {
		p := permille(size, csize)
		sign, s := "", "s"
		if p < 0 {
			sign, p = "-", -p
		}
		if members == 1 {
			s = ""
		}
		fmt.Fprintf(i.out, "%d file%s, %d bytes uncompressed, %d bytes compressed:  %s%d.%d%%\n", members, s, size, csize, sign, p/10, p%10)
	}
	for k, p := range o.include {
		if !included[k] {
			i.warn("caution: filename not matched:  %s\n", p)
		}
	}
	for k, p := range o.exclude {
		if !excluded[k] {
			i.warn("caution: excluded filename not matched:  %s\n", p)
		}
	}
	sig, _ := r.Peek(4)
	if !bytes.Equal(sig, endSig) && !end.needed && !(end.zip64 && bytes.Equal(sig, end64Sig)) {
		i.warn("\nnote:  didn't find end-of-central-dir signature at end of central dir.\n")
		status = statusWarn
	}
	if members == 0 {
		status = statusNoMatch
	}
	if o.format == infoVerbose {
		fmt.Fprintln(i.out)
	}
	return status
}

// unicode gives e its name in UTF-8, when it has one. Outside a UTF-8
// locale, and with -U, the name shows a character that is not ASCII as an
// escape. As in Info-ZIP, only an entry with extra data has such a name.
func (i *informer) unicode(e *dirEntry) {
	name, ok := e.unicodeName()
	if e.warning != "" {
		i.warn("\nwarning:  %s\n", e.warning)
	}
	switch {
	case !ok:
	case i.utf:
		e.name = name
	default:
		e.name = escapeName(name)
	}
}

// selected reports whether the names of the command line select the member
// name. It marks the names that match in included and excluded.
func (i *informer) selected(name string, included, excluded []bool) bool {
	find := func(list []string, seen []bool) bool {
		for k, p := range list {
			if i.match(p, name) {
				seen[k] = true
				return true
			}
		}
		return false
	}
	if len(i.o.include) > 0 && !find(i.o.include, included) {
		return false
	}
	return !find(i.o.exclude, excluded)
}

// match reports whether the name name matches the wildcard p, with -C and
// -W.
func (i *informer) match(p, name string) bool {
	if i.o.fold {
		p, name = strings.ToLower(p), strings.ToLower(name)
	}
	if !i.o.inFolder {
		return match(p, name)
	}
	// Without a "/", each part of the name matches its part of p.
	ps, ns := strings.Split(p, "/"), strings.Split(name, "/")
	if len(ps) != len(ns) {
		return false
	}
	for k := range ps {
		if !match(ps[k], ns[k]) {
			return false
		}
	}
	return true
}

// name writes the name s on a line, with each control character as ^ and a
// letter.
func (i *informer) name(s string) {
	for k := 0; k < len(s); k++ {
		if s[k] < ' ' {
			_ = i.out.WriteByte('^')
			_ = i.out.WriteByte(s[k] + '@')
			continue
		}
		_ = i.out.WriteByte(s[k])
	}
	_ = i.out.WriteByte('\n')
}
