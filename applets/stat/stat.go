// Package stat is the applet stat, which follows stat of GNU coreutils
// (D47, D51).
package stat

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/argmatch"
	"github.com/xo/hail/applets/internal/mode"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/applets/realpath"
	"github.com/xo/hail/internal/numeric"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Stat is the applet stat.
var Stat = &applet.Command{Name: "stat", Run: run}

// The formats of stat.
const (
	formatFile   = "  File: %N\n  Size: %-10s\tBlocks: %-10b IO Block: %-6o %F\n"
	formatDev    = "Device: %Hd,%Ld\tInode: %-11i Links: %h\n"
	formatRdev   = "Device: %Hd,%Ld\tInode: %-11i Links: %-5h Device type: %Hr,%Lr\n"
	formatOwner  = "Access: (%04a/%10.10A)  Uid: (%5u/%8U)   Gid: (%5g/%8G)\n"
	formatTimes  = "Access: %x\nModify: %y\nChange: %z\n Birth: %w\n"
	formatTerse  = "%n %s %b %f %u %g %D %i %h %t %T %X %Y %Z %W %o\n"
	formatFS     = "  File: %N\n    ID: %-8i Namelen: %-7l Type: %T\nBlock size: %-10s Fundamental block size: %S\nBlocks: Total: %-10b Free: %-10f Available: %a\nInodes: Total: %-10c Free: %d\n"
	formatFSTers = "%n %i %l %t %s %S %b %f %a %c %d\n"
)

// stater holds the state of one run of stat.
type stater struct {
	inv    *applet.Invocation
	out    *bufio.Writer
	follow bool
	loc    *time.Location
	// own is true for a format of the user.
	own bool
	// bad is true after a directive that ends the run.
	bad bool
	// newline is true for -c, which ends each format with a newline.
	newline bool
	// quoter quotes the names of %N, in the style of QUOTING_STYLE. It
	// is nil until stat quotes a name.
	quoter *quotestyle.Quoter
}

// quote returns the name p quoted as %N quotes it: in the style of
// QUOTING_STYLE, or shell-escape. The first call reads QUOTING_STYLE, and
// warns when its value is not valid, even empty.
func (s *stater) quote(p string) string {
	if s.quoter == nil {
		s.quoter = quotestyle.FromEnv(s.inv)
	}
	t, _ := s.quoter.Quote(p)
	return t
}

// run runs stat.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	s := &stater{inv: inv}
	var fsMode, terse, escapes bool
	// format is the value of the last of -c and --printf.
	var format string
	cached := func(_ *ox.Context, v string) error {
		words := []string{"default", "never", "always"}
		if i := argmatch.Match(v, words, nil); i < 0 {
			return argmatch.Fail(inv, 1, "--cached", v, i, words, nil)
		}
		return nil
	}
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:    "show the status of each FILE, or of its file system",
		Operands: "FILE...",
		Flags: ox.Flags().
			Bool("dereference", "follow a symbolic link", ox.Short("L"), ox.Bind(&s.follow)).
			Bool("file-system", "show the status of the file system", ox.Short("f"), ox.Bind(&fsMode)).
			Var("cached", "use the attributes in the cache as MODE says: always, never or default; hail has no cache", ox.HookT, ox.Default(cached), ox.Spec("MODE")).
			Var("format", "show FORMAT, and a newline after it, in place of the default", ox.HookT, ox.Default(func(_ *ox.Context, v string) {
				format, s.own, s.newline, escapes = v, true, true, false
			}), ox.Short("c"), ox.Spec("FORMAT")).
			Var("printf", "show FORMAT, which reads backslash escapes and ends with no newline", ox.HookT, ox.Default(func(_ *ox.Context, v string) {
				format, s.own, s.newline, escapes = v, true, false, true
			}), ox.Spec("FORMAT")).
			Bool("terse", "show the status in the terse form", ox.Short("t"), ox.Bind(&terse)),
	})
	if !ok {
		return res
	}
	if len(ops) == 0 {
		return inv.Usage(1, "missing operand")
	}
	s.loc = inv.Zone()
	s.out = bufio.NewWriter(inv.Stdout)
	status := 0
	for _, p := range ops {
		if ctx.Err() != nil {
			break
		}
		var ok bool
		if fsMode {
			ok = s.fileSystem(p, format, terse, escapes)
		} else {
			ok = s.file(p, format, terse, escapes)
		}
		if !ok {
			status = 1
		}
		if s.bad {
			break
		}
	}
	if err := s.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// file shows the status of the file p in the format f, or in the default
// format when the user gives none. It reports whether it passed.
func (s *stater) file(p, f string, terse, escapes bool) bool {
	inv := s.inv
	var info fs.FileInfo
	var err error
	if p == "-" {
		info, err = stdinInfo(inv)
	} else if s.follow {
		info, err = inv.Stat(p)
	} else {
		info, err = inv.Lstat(p)
	}
	if err != nil {
		s.out.Flush()
		inv.Errorf("cannot statx %s: %s", inv.QuoteAlways(p), applet.ErrorText(err))
		return false
	}
	// The terse format quotes the name, as %N does without the target
	// of a link.
	quoteName := false
	if !s.own {
		switch {
		case terse:
			f, quoteName = formatTerse, true
		case info.Mode()&(fs.ModeDevice|fs.ModeCharDevice) != 0:
			f = formatFile + formatRdev + formatOwner + formatTimes
		default:
			f = formatFile + formatDev + formatOwner + formatTimes
		}
	}
	st, _ := vfs.StatOf(info)
	if st == nil {
		st = &vfs.FileStat{UID: -1, GID: -1, Nlink: 1, Mtime: info.ModTime()}
	}
	fi := &fileInfo{s: s, p: p, info: info, st: st, quoteName: quoteName}
	s.format(f, escapes, fi.directive)
	return !s.bad
}

// stdinInfo returns the information of the standard input, for the operand
// "-".
func stdinInfo(inv *applet.Invocation) (fs.FileInfo, error) {
	if f, ok := inv.Stdin.(interface{ Stat() (fs.FileInfo, error) }); ok {
		return f.Stat()
	}
	return nil, errors.ErrUnsupported
}

// fileSystem shows the status of the file system of the file p. It reports
// whether it passed.
func (s *stater) fileSystem(p, f string, terse, escapes bool) bool {
	inv := s.inv
	fsys, name, err := inv.Resolve(p)
	var sf vfs.Statfs
	if err == nil {
		sf, err = vfs.StatFilesystem(fsys, name)
	}
	if err != nil {
		s.out.Flush()
		inv.Errorf("cannot read file system information for %s: %s", inv.QuoteAlways(p), applet.ErrorText(err))
		return false
	}
	// The default formats quote the name. A format of -c or --printf
	// has no %N for a file system.
	own := !s.own
	if own {
		f = formatFS
		if terse {
			f = formatFSTers
		}
	}
	s.format(f, escapes, func(b *output, flags string, conv byte) bool {
		switch conv {
		case 'n':
			if own && terse {
				str(b, flags, s.quote(p))
			} else {
				str(b, flags, p)
			}
		case 'N':
			if !own {
				return false
			}
			str(b, flags, s.quote(p))
		case 'i':
			str(b, flags, strconv.FormatUint(sf.ID, 16))
		case 'l':
			num(b, flags, uint64(sf.Namelen))
		case 't':
			str(b, flags, strconv.FormatInt(sf.Type, 16))
		case 'T':
			str(b, flags, TypeName(sf))
		case 's':
			num(b, flags, uint64(sf.Bsize))
		case 'S':
			frsize := sf.Frsize
			if frsize == 0 {
				frsize = sf.Bsize
			}
			num(b, flags, uint64(frsize))
		case 'b':
			num(b, flags, sf.Blocks)
		case 'f':
			num(b, flags, sf.Bfree)
		case 'a':
			num(b, flags, sf.Bavail)
		case 'c':
			num(b, flags, sf.Files)
		case 'd':
			num(b, flags, sf.Ffree)
		default:
			return false
		}
		return true
	})
	return true
}

// fsNames are the names of the types of file systems that stat -f knows.
var fsNames = map[int64]string{
	0x01021994: "tmpfs",
	0xef53:     "ext2/ext3",
	0x9123683e: "btrfs",
	0x58465342: "xfs",
	0x9fa0:     "proc",
	0x62656572: "sysfs",
	0x6969:     "nfs",
	0x794c7630: "overlayfs",
	0x4d44:     "msdos",
	0x2fc12fc1: "zfs",
	0xf2f52010: "f2fs",
	0x65735546: "fuseblk",
	0x73717368: "squashfs",
	0x858458f6: "ramfs",
	0x63677270: "cgroup2fs",
	0x1cd1:     "devpts",
	0x5346544e: "ntfs",
	0x9660:     "isofs",
	0x2011bab0: "exfat",
	0x6e736673: "nsfs",
	0xcafe4a11: "bpf_fs",
	0x64626720: "debugfs",
	0x74726163: "tracefs",
	0x73636673: "securityfs",
	0x42494e4d: "binfmt_misc",
	0x19800202: "mqueue",
	0x958458f6: "hugetlbfs",
	0x01161970: "gfs/gfs2",
	0xff534d42: "cifs",
	0x65735543: "fusectl",
	0x27e0eb:   "cgroupfs",
	0x6165676c: "pstorefs",
	0xde5e81e4: "efivarfs",
	0x50495045: "pipefs",
	0x534f434b: "sockfs",
}

// TypeName returns the name of the kind of the file system sf: the name
// that the system gives, as on macOS and the BSD systems, or else the name
// of its magic number.
func TypeName(sf vfs.Statfs) string {
	if sf.TypeName != "" {
		return sf.TypeName
	}
	return FSName(sf.Type)
}

// FSName returns the name of the type t of a file system, as stat -f
// shows it.
func FSName(t int64) string {
	if n, ok := fsNames[t]; ok {
		return n
	}
	return fmt.Sprintf("UNKNOWN (0x%x)", t)
}

// The conversions that format passes for %Hd, %Ld, %Hr and %Lr. No
// conversion of a format has these values.
const (
	convMajor byte = iota + 1
	convMinor
	convRmajor
	convRminor
	convQuoted
)

// directive writes the directive with the flags flags and the conversion
// conv to b. It returns false for a conversion that it does not know.
type directive func(b *output, flags string, conv byte) bool

// format writes the format f, with the directives that dir writes. With
// escapes, f reads backslash escapes, as --printf does.
func (s *stater) format(f string, escapes bool, dir directive) {
	b := output{numbers: s.numbers(f)}
	for i := 0; i < len(f); i++ {
		c := f[i]
		switch {
		case c == '\\' && escapes:
			i = s.escape(&b, f, i)
		case c != '%':
			b.WriteByte(c)
		case i+1 == len(f):
			b.WriteByte('%')
		case f[i+1] == '%':
			b.WriteByte('%')
			i++
		default:
			j := i + 1
			for j < len(f) && strings.IndexByte("-#+ 0'", f[j]) >= 0 {
				j++
			}
			for j < len(f) && f[j] >= '0' && f[j] <= '9' {
				j++
			}
			if j < len(f) && f[j] == '.' {
				j++
				for j < len(f) && f[j] >= '0' && f[j] <= '9' {
					j++
				}
			}
			flags := f[i+1 : j]
			if j == len(f) || f[j] == '%' {
				s.out.WriteString(b.String())
				s.out.Flush()
				s.inv.Errorf("%s: invalid directive", s.inv.Quote(f[i:min(j+1, len(f))]))
				s.bad = true
				return
			}
			conv := f[j]
			if conv == 'Q' && j+1 < len(f) && f[j+1] == 'n' {
				// %Qn is the name of the file, quoted.
				if !dir(&b, flags, convQuoted) {
					b.WriteString("?n")
				}
				i = j + 1
				continue
			}
			if (conv == 'H' || conv == 'L') && j+1 < len(f) && (f[j+1] == 'd' || f[j+1] == 'r') {
				// %Hd and %Ld are the major and the minor number of the
				// device, and %Hr and %Lr those of the device type.
				conv2 := convMajor
				switch {
				case conv == 'L' && f[j+1] == 'd':
					conv2 = convMinor
				case conv == 'H' && f[j+1] == 'r':
					conv2 = convRmajor
				case conv == 'L':
					conv2 = convRminor
				}
				if !dir(&b, flags, conv2) {
					b.WriteByte('?')
				}
				i = j + 1
				continue
			}
			if !dir(&b, flags, conv) {
				b.WriteByte('?')
			}
			i = j
		}
	}
	if s.newline {
		b.WriteByte('\n')
	}
	s.out.WriteString(b.String())
}

// escape writes the backslash escape of f at i to b, and returns the index
// of its last byte.
func (s *stater) escape(b *output, f string, i int) int {
	if i+1 == len(f) {
		s.out.WriteString(b.String())
		b.Reset()
		s.out.Flush()
		s.inv.Errorf("warning: backslash at end of format")
		b.WriteByte('\\')
		return i
	}
	c := f[i+1]
	switch {
	case c >= '0' && c <= '7':
		v, j := 0, i+1
		for ; j < len(f) && j < i+4 && f[j] >= '0' && f[j] <= '7'; j++ {
			v = v*8 + int(f[j]-'0')
		}
		b.WriteByte(byte(v))
		return j - 1
	case c == 'x' && i+2 < len(f) && isHex(f[i+2]):
		v, j := 0, i+2
		for ; j < len(f) && j < i+4 && isHex(f[j]); j++ {
			d, _ := strconv.ParseUint(f[j:j+1], 16, 8)
			v = v*16 + int(d)
		}
		b.WriteByte(byte(v))
		return j - 1
	}
	if e := strings.IndexByte(`abefnrtv"\`, c); e >= 0 {
		b.WriteByte("\a\b\x1b\f\n\r\t\v\"\\"[e])
		return i + 1
	}
	s.out.WriteString(b.String())
	b.Reset()
	s.out.Flush()
	s.inv.Errorf("warning: unrecognized escape '\\%c'", c)
	b.WriteByte(c)
	return i + 1
}

// isHex reports whether c is a hexadecimal digit.
func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// parseFlags splits the flags of a directive into the flags, the width and
// the precision. The precision is -1 when there is none.
func parseFlags(flags string) (string, int, int) {
	i := 0
	for i < len(flags) && strings.IndexByte("-#+ 0'", flags[i]) >= 0 {
		i++
	}
	fl := flags[:i]
	rest := flags[i:]
	ws, ps, dot := strings.Cut(rest, ".")
	width, _ := strconv.Atoi(ws)
	prec := -1
	if dot {
		prec, _ = strconv.Atoi(ps)
	}
	return fl, width, prec
}

// numbers returns the signs of the locale of numbers for the format f. Only a
// time with a fraction, and a number with the flag ', needs them.
func (s *stater) numbers(f string) numeric.Locale {
	if !strings.ContainsAny(f, "'.") {
		return numeric.Locale{}
	}
	return s.inv.Numbers()
}

// output is the text of a format, and the signs of the numbers in it.
type output struct {
	strings.Builder
	numbers numeric.Locale
}

// pad writes s to b in the width of flags, on the left with the flag -,
// and with zeros for a number with the flag 0.
func pad(b *output, fl string, width int, s string, number bool) {
	n := width - len(s)
	switch {
	case n <= 0:
		b.WriteString(s)
	case strings.Contains(fl, "-"):
		b.WriteString(s)
		b.WriteString(strings.Repeat(" ", n))
	case number && strings.Contains(fl, "0"):
		sign := ""
		if s != "" && (s[0] == '-' || s[0] == '+' || s[0] == ' ') {
			sign, s = s[:1], s[1:]
		}
		b.WriteString(sign + strings.Repeat("0", n) + s)
	default:
		b.WriteString(strings.Repeat(" ", n) + s)
	}
}

// str writes the text s with the flags flags, as %s of printf does.
func str(b *output, flags, s string) {
	fl, width, prec := parseFlags(flags)
	if prec >= 0 && prec < len(s) {
		s = s[:prec]
	}
	pad(b, fl, width, s, false)
}

// hex writes the number v in base 16 with the flags flags, as %x of printf
// does.
func hex(b *output, flags string, v uint64) {
	fl, width, prec := parseFlags(flags)
	s := strconv.FormatUint(v, 16)
	if len(s) < prec {
		s = strings.Repeat("0", prec-len(s)) + s
	}
	if strings.Contains(fl, "#") && v != 0 {
		if n := width - len(s) - 2; n > 0 && prec < 0 && strings.Contains(fl, "0") && !strings.Contains(fl, "-") {
			s = strings.Repeat("0", n) + s
		}
		s = "0x" + s
	}
	pad(b, fl, width, s, prec < 0)
}

// num writes the number v with the flags flags, as %u of printf does.
func num(b *output, flags string, v uint64) {
	snum(b, flags, strconv.FormatUint(v, 10), false)
}

// snum writes the digits s of a number with the flags flags. neg is true
// for a number below zero, whose digits s do not hold the sign.
func snum(b *output, flags, s string, neg bool) {
	fl, width, prec := parseFlags(flags)
	digits := len(s)
	if strings.Contains(fl, "'") {
		whole, frac := s, ""
		if i := strings.Index(s, b.numbers.Decimal()); i >= 0 {
			whole, frac = s[:i], s[i:]
		}
		s = b.numbers.Group(whole) + frac
	}
	if prec >= 0 && digits < prec {
		s = strings.Repeat("0", prec-digits) + s
	}
	if neg {
		// GNU stat shows the numbers without a sign, and ignores the
		// flags + and space.
		s = "-" + s
	}
	if prec >= 0 {
		fl = strings.ReplaceAll(fl, "0", "")
	}
	pad(b, fl, width, s, true)
}

// fileInfo is a file whose status stat shows.
type fileInfo struct {
	s    *stater
	p    string
	info fs.FileInfo
	st   *vfs.FileStat
	// quoteName quotes the name of %n, as the terse format does.
	quoteName bool
}

// major and minor return the major and the minor number of the device dev,
// as Linux splits it.
func major(dev uint64) uint64 {
	return dev>>8&0xfff | dev>>32&^0xfff
}

func minor(dev uint64) uint64 {
	return dev&0xff | dev>>12&^0xff
}

// rawMode returns the mode of info as st_mode holds it.
func rawMode(info fs.FileInfo) uint32 {
	m := info.Mode()
	v := mode.FromFileMode(m)
	switch {
	case m.IsDir():
		v |= 0o040000
	case m&fs.ModeSymlink != 0:
		v |= 0o120000
	case m&fs.ModeNamedPipe != 0:
		v |= 0o010000
	case m&fs.ModeSocket != 0:
		v |= 0o140000
	case m&fs.ModeCharDevice != 0:
		v |= 0o020000
	case m&fs.ModeDevice != 0:
		v |= 0o060000
	default:
		v |= 0o100000
	}
	return v
}

// typeChar returns the letter of the kind of the file of info, as ls -l
// shows it.
func typeChar(info fs.FileInfo) byte {
	m := info.Mode()
	switch {
	case m.IsDir():
		return 'd'
	case m&fs.ModeSymlink != 0:
		return 'l'
	case m&fs.ModeNamedPipe != 0:
		return 'p'
	case m&fs.ModeSocket != 0:
		return 's'
	case m&fs.ModeCharDevice != 0:
		return 'c'
	case m&fs.ModeDevice != 0:
		return 'b'
	}
	return '-'
}

// Kind returns the kind of the file of info, as %F of stat names it.
func Kind(info fs.FileInfo) string {
	m := info.Mode()
	switch {
	case m.IsRegular() && info.Size() == 0:
		return "regular empty file"
	case m.IsRegular():
		return "regular file"
	case m.IsDir():
		return "directory"
	case m&fs.ModeSymlink != 0:
		return "symbolic link"
	case m&fs.ModeNamedPipe != 0:
		return "fifo"
	case m&fs.ModeSocket != 0:
		return "socket"
	case m&fs.ModeCharDevice != 0:
		return "character special file"
	case m&fs.ModeDevice != 0:
		return "block special file"
	}
	return "weird file"
}

// directive writes a directive of a file.
func (fi *fileInfo) directive(b *output, flags string, conv byte) bool {
	inv := fi.s.inv
	st := fi.st
	switch conv {
	case 'n':
		if fi.quoteName {
			str(b, flags, fi.s.quote(fi.p))
		} else {
			str(b, flags, fi.p)
		}
	case convQuoted:
		str(b, flags, fi.s.quote(fi.p))
	case 'N':
		s := fi.s.quote(fi.p)
		if fi.info.Mode()&fs.ModeSymlink != 0 {
			if fsys, name, err := inv.Resolve(fi.p); err == nil {
				if t, err := fs.ReadLink(fsys, name); err == nil {
					s += " -> " + fi.s.quote(t)
				}
			}
		}
		str(b, flags, s)
	case 'a':
		fl, width, prec := parseFlags(flags)
		s := strconv.FormatUint(uint64(mode.FromFileMode(fi.info.Mode())), 8)
		if strings.Contains(fl, "#") && s[0] != '0' {
			s = "0" + s
		}
		if prec >= 0 && len(s) < prec {
			s = strings.Repeat("0", prec-len(s)) + s
		}
		pad(b, fl, width, s, true)
	case 'A':
		str(b, flags, string(typeChar(fi.info))+mode.String(mode.FromFileMode(fi.info.Mode())))
	case 'b':
		num(b, flags, uint64(st.Blocks))
	case 'B':
		num(b, flags, 512)
	case 'd':
		num(b, flags, st.Dev)
	case 'D':
		hex(b, flags, st.Dev)
	case convMajor:
		num(b, flags, major(st.Dev))
	case convMinor:
		num(b, flags, minor(st.Dev))
	case 'm':
		str(b, flags, fi.mountPoint())
	case convRmajor:
		num(b, flags, major(st.Rdev))
	case convRminor:
		num(b, flags, minor(st.Rdev))
	case 'r':
		num(b, flags, st.Rdev)
	case 't':
		hex(b, flags, major(st.Rdev))
	case 'T':
		hex(b, flags, minor(st.Rdev))
	case 'f':
		hex(b, flags, uint64(rawMode(fi.info)))
	case 'F':
		str(b, flags, Kind(fi.info))
	case 'g':
		snum(b, flags, strconv.Itoa(abs(st.GID)), st.GID < 0)
	case 'G':
		str(b, flags, fi.groupName())
	case 'h':
		num(b, flags, st.Nlink)
	case 'i':
		num(b, flags, st.Ino)
	case 'o':
		blk := st.Blksize
		if blk <= 0 {
			blk = 512
		}
		num(b, flags, uint64(blk))
	case 's':
		snum(b, flags, strconv.FormatInt(abs64(fi.info.Size()), 10), fi.info.Size() < 0)
	case 'u':
		snum(b, flags, strconv.Itoa(abs(st.UID)), st.UID < 0)
	case 'U':
		str(b, flags, fi.userName())
	case 'w':
		str(b, flags, "-")
	case 'W':
		snum(b, flags, "0", false)
	case 'x':
		str(b, flags, fi.s.human(st.Atime))
	case 'X':
		seconds(b, flags, st.Atime)
	case 'y':
		str(b, flags, fi.s.human(fi.info.ModTime()))
	case 'Y':
		seconds(b, flags, fi.info.ModTime())
	case 'z':
		str(b, flags, fi.s.human(st.Ctime))
	case 'Z':
		seconds(b, flags, st.Ctime)
	default:
		return false
	}
	return true
}

// abs returns the absolute value of v.
func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// abs64 returns the absolute value of v.
func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// human returns the time t as %x shows it, in the time zone of TZ.
func (s *stater) human(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.In(s.loc).Format("2006-01-02 15:04:05.000000000 -0700")
}

// seconds writes the time t as seconds after the Epoch, with the digits of
// the fraction that the precision of flags asks for: 9 for a "." alone.
func seconds(b *output, flags string, t time.Time) {
	fl, width, _ := parseFlags(flags)
	sec, nsec := t.Unix(), t.Nanosecond()
	neg := sec < 0
	frac := ""
	if _, ps, dot := strings.Cut(flags, "."); dot {
		prec := 9
		if ps != "" {
			prec, _ = strconv.Atoi(ps)
		}
		digits := min(prec, 9)
		div := 1
		for range 9 - digits {
			div *= 10
		}
		n := nsec / div
		if neg && nsec > 0 {
			// The nanoseconds count up from the second before, and the
			// digits count down from the second after, without the rest.
			n = 1e9/div - n
			if nsec%div != 0 {
				n--
			}
			if n > 0 {
				sec++
			}
		}
		if prec > 0 {
			frac = b.numbers.Decimal() + fmt.Sprintf("%0*d", digits, n) + strings.Repeat("0", prec-digits)
		}
	}
	s := strconv.FormatInt(abs64(sec), 10) + frac
	snum(b, fl+widthText(width), s, neg)
}

// widthText returns the width w as the text of a flag, or "" for 0.
func widthText(w int) string {
	if w == 0 {
		return ""
	}
	return strconv.Itoa(w)
}

// userName returns the name of the owner of the file, or UNKNOWN.
func (fi *fileInfo) userName() string {
	if users := fi.s.inv.Host.Users; users != nil && fi.st.UID >= 0 {
		if u, err := users.LookupUser("", fi.st.UID, true); err == nil {
			return u.Name
		}
	}
	return "UNKNOWN"
}

// groupName returns the name of the group of the file, or UNKNOWN.
func (fi *fileInfo) groupName() string {
	if users := fi.s.inv.Host.Users; users != nil && fi.st.GID >= 0 {
		if g, err := users.LookupGroup("", fi.st.GID, true); err == nil {
			return g.Name
		}
	}
	return "UNKNOWN"
}

// mountPoint returns the directory where the file system of the file is
// mounted: the highest directory above it on the same device.
func (fi *fileInfo) mountPoint() string {
	inv := fi.s.inv
	p, err := realpath.Canonicalize(inv, fi.p, realpath.Options{Missing: realpath.Existing})
	if err != nil {
		return "?"
	}
	info, err := inv.Stat(p)
	if err != nil {
		return "?"
	}
	st, ok := vfs.StatOf(info)
	if !ok {
		return "?"
	}
	if !info.IsDir() {
		p = path.Dir(p)
	}
	for p != "/" {
		up := path.Dir(p)
		pi, err := inv.Stat(up)
		if err != nil {
			break
		}
		ps, ok := vfs.StatOf(pi)
		if !ok || ps.Dev != st.Dev {
			break
		}
		p = up
	}
	return p
}
