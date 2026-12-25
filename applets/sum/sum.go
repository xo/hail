// Package sum holds the applets that print and check checksums: md5sum,
// sha1sum, sha224sum, sha256sum, sha384sum, sha512sum, b2sum, sum and
// cksum. They follow the programs of the same names in GNU coreutils (D47,
// D51). cksum -a sm3 is not here, because Go has no SM3. The package also
// holds shasum, which follows the program of the Perl module Digest::SHA.
package sum

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/ox"
)

// Md5sum is the applet md5sum.
var Md5sum = digestCommand("md5sum", algoMD5, "MD5 (128 bits)")

// Sha1sum is the applet sha1sum.
var Sha1sum = digestCommand("sha1sum", algoSHA1, "SHA1 (160 bits)")

// Sha224sum is the applet sha224sum.
var Sha224sum = digestCommand("sha224sum", algoSHA224, "SHA224 (224 bits)")

// Sha256sum is the applet sha256sum.
var Sha256sum = digestCommand("sha256sum", algoSHA256, "SHA256 (256 bits)")

// Sha384sum is the applet sha384sum.
var Sha384sum = digestCommand("sha384sum", algoSHA384, "SHA384 (384 bits)")

// Sha512sum is the applet sha512sum.
var Sha512sum = digestCommand("sha512sum", algoSHA512, "SHA512 (512 bits)")

// B2sum is the applet b2sum.
var B2sum = digestCommand("b2sum", algoBLAKE2b, "BLAKE2b")

// Cksum is the applet cksum.
var Cksum = &applet.Command{Name: "cksum", Run: runCksum}

// Sum is the applet sum.
var Sum = &applet.Command{Name: "sum", Run: runSum}

// options holds what the flags ask for.
type options struct {
	d digest
	// cksum is true for cksum, which tags its lines by default and takes
	// --base64 and --raw.
	cksum bool
	// perl is true for shasum, whose names, messages and lines of a check
	// differ from those of GNU.
	perl bool

	check   bool
	tagged  bool
	tagFlag bool
	binary  int // -1 when neither -b nor -t is given, 1 for -b, 0 for -t
	zero    bool
	b64     bool
	raw     bool
	length  string
	lenSet  bool
	algoArg string
	algoSet bool

	ignoreMissing bool
	strict        bool
	// statusOnly, warn and quiet are --status, --warn and --quiet of a
	// check. In the GNU programs each replaces the others.
	statusOnly, warn, quiet bool
	// modeFlag names the last of these flags, without its dashes.
	modeFlag string
}

// digestCommand returns the command name, which prints the digest of the
// algorithm a.
func digestCommand(name string, a *algo, what string) *applet.Command {
	return &applet.Command{Name: name, Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		o := &options{d: digest{a: a, bits: a.size}, binary: -1}
		flags := ox.Flags().
			Hook("binary", "read in binary mode", func(*ox.Context) { o.binary = 1 }, ox.Short("b")).
			Bool("check", "read checksums from the FILEs and check them", ox.Short("c"), ox.Bind(&o.check))
		order := []string{"binary", "check"}
		if a == algoBLAKE2b {
			flags = flags.String("length", "the length of the digest in bits, a multiple of 8 up to 512", ox.Short("l"), ox.Spec("BITS"), ox.BindSet(&o.length, &o.lenSet))
			order = append(order, "length")
		}
		flags = flags.
			Hook("tag", "print a checksum in the style of BSD", func(*ox.Context) { o.tagged, o.tagFlag = true, true }).
			Hook("text", "read in text mode, the default", func(*ox.Context) { o.binary = 0 }, ox.Short("t")).
			Bool("zero", "end each line with NUL, not newline, and do not escape names", ox.Short("z"), ox.Bind(&o.zero))
		order = append(order, "tag", "text", "zero")
		flags, order = checkFlags(flags, order, o)
		files, res, ok := inv.Parse(applet.Spec{
			Usage:       "print or check " + what + " checksums",
			Operands:    "[FILE]...",
			Flags:       flags,
			LongOptions: append(order, "help", "version"),
		})
		if !ok {
			return res
		}
		return run(ctx, inv, o, files)
	}}
}

// checkFlags adds the flags that apply to a check to flags.
func checkFlags(flags *ox.FlagSet, order []string, o *options) (*ox.FlagSet, []string) {
	setMode := func(name string) func(*ox.Context) {
		return func(*ox.Context) {
			o.statusOnly, o.warn, o.quiet = name == "status", name == "warn", name == "quiet"
			o.modeFlag = name
		}
	}
	flags = flags.
		Bool("ignore-missing", "do not fail or report for a missing file", ox.Bind(&o.ignoreMissing)).
		Hook("quiet", "do not print OK for each file that matches", setMode("quiet")).
		Hook("status", "print nothing, and give the result in the status only", setMode("status")).
		Bool("strict", "fail on a line that is not a checksum", ox.Bind(&o.strict)).
		Hook("warn", "warn about each line that is not a checksum", setMode("warn"), ox.Short("w"))
	return flags, append(order, "ignore-missing", "quiet", "status", "strict", "warn")
}

// runCksum runs cksum.
func runCksum(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{d: digest{a: algoCRC, bits: 0}, binary: -1, cksum: true, tagged: true}
	flags := ox.Flags().
		String("algorithm", "the algorithm of the digest: bsd, sysv, crc, crc32b, md5, sha1, sha224, sha256, sha384, sha512, sha2, sha3 or blake2b", ox.Short("a"), ox.Spec("TYPE"), ox.BindSet(&o.algoArg, &o.algoSet)).
		Bool("base64", "print digests in base64, not in hexadecimal", ox.Bind(&o.b64)).
		Bool("check", "read checksums from the FILEs and check them", ox.Short("c"), ox.Bind(&o.check)).
		String("length", "the length of the digest in bits: a multiple of 8 up to 512 for blake2b, and 224, 256, 384 or 512 for sha2 and sha3", ox.Short("l"), ox.Spec("BITS"), ox.BindSet(&o.length, &o.lenSet)).
		Bool("raw", "print the digest as raw bytes", ox.Bind(&o.raw)).
		Hook("tag", "print a checksum in the style of BSD, the default", func(*ox.Context) { o.tagged, o.tagFlag = true, true }).
		Hook("untagged", "print the digest first, without the name of the algorithm", func(*ox.Context) { o.tagged = false }).
		Bool("zero", "end each line with NUL, not newline, and do not escape names", ox.Short("z"), ox.Bind(&o.zero))
	order := []string{"algorithm", "base64", "check", "length", "raw", "tag", "untagged", "zero"}
	flags, order = checkFlags(flags, order, o)
	flags = flags.
		Hook("debug", "say which implementation runs", func(*ox.Context) {}).
		Hook("binary", "read in binary mode, with --untagged", func(*ox.Context) { o.binary = 1 }, ox.Short("b")).
		Hook("text", "read in text mode, with --untagged", func(*ox.Context) { o.binary = 0 }, ox.Short("t"))
	order = append(order, "debug", "binary", "text")
	files, res, ok := inv.Parse(applet.Spec{
		Usage:    "print or check checksums, by default the 32 bit CRC",
		Operands: "[FILE]...",
		Flags:    flags,
		// The table of long options of cksum lists the names in an
		// order of its own.
		LongOptions: []string{"algorithm", "base64", "check", "length", "raw", "tag", "untagged",
			"zero", "warn", "binary", "text", "debug", "ignore-missing", "quiet", "status", "strict", "help", "version"},
	})
	if !ok {
		return res
	}
	if o.algoSet {
		var found *algo
		for _, a := range algos() {
			if a.name == o.algoArg {
				found = a
			}
		}
		if found == nil {
			u := inv.UTF8()
			var b strings.Builder
			fmt.Fprintf(&b, "invalid argument %s for %s\nValid arguments are:", applet.Quote(o.algoArg, u), applet.Quote("--algorithm", u))
			for _, a := range algos() {
				fmt.Fprintf(&b, "\n  - %s", applet.Quote(a.name, u))
			}
			return inv.Usage(1, "%s", b.String())
		}
		o.d = digest{a: found, bits: found.size}
	}
	return run(ctx, inv, o, files)
}

// run checks the flags of o, and then prints or checks the checksums of
// the files files.
func run(ctx context.Context, inv *applet.Invocation, o *options, files []string) applet.Result {
	a := o.d.a
	if o.lenSet {
		if res, ok := setLength(inv, o); !ok {
			return res
		}
	}
	switch {
	case o.b64 && o.raw:
		return inv.Usage(1, "--base64 and --raw are mutually exclusive")
	case o.check && a.legacy && o.algoSet:
		inv.Errorf("--check is not supported with --algorithm={bsd,sysv,crc,crc32b}")
		return applet.Exit(1)
	case o.zero && o.check:
		return inv.Usage(1, "the --zero option is not supported when verifying checksums")
	case o.tagFlag && o.check:
		return inv.Usage(1, "the --tag option is meaningless when verifying checksums")
	case o.binary >= 0 && o.check:
		return inv.Usage(1, "the --binary and --text options are meaningless when verifying checksums")
	case o.binary == 0 && o.tagged && o.cksum:
		return inv.Usage(1, "--text mode is only supported with --untagged")
	case o.binary == 0 && o.tagged && !o.cksum:
		return inv.Usage(1, "--tag does not support --text mode")
	case !o.check && o.ignoreMissing:
		return inv.Usage(1, "the --ignore-missing option is meaningful only when verifying checksums")
	case !o.check && o.modeFlag != "":
		return inv.Usage(1, "the --%s option is meaningful only when verifying checksums", o.modeFlag)
	case !o.check && o.strict:
		return inv.Usage(1, "the --strict option is meaningful only when verifying checksums")
	case o.lenSet && a.bits == nil:
		inv.Errorf("--length is only supported with --algorithm blake2b, sha2, or sha3")
		return applet.Exit(1)
	case o.raw && len(files) > 1:
		inv.Errorf("the --raw option is not supported with multiple files")
		return applet.Exit(1)
	case !o.check && o.d.bits == 0 && !a.legacy:
		inv.Errorf("--algorithm=%s requires specifying --length 224, 256, 384, or 512", a.name)
		return applet.Exit(1)
	case !o.check && a == algoSM3:
		inv.Errorf("the algorithm sm3 is not supported")
		return applet.Exit(1)
	}
	return runFiles(ctx, inv, o, files)
}

// runFiles prints or checks the checksums of the files files, or of the
// standard input without files.
func runFiles(ctx context.Context, inv *applet.Invocation, o *options, files []string) applet.Result {
	named := len(files) > 0
	if !named {
		files = []string{"-"}
	}
	out := bufio.NewWriterSize(inv.Stdout, 64*1024)
	s := &summer{inv: inv, o: o, out: out, stdin: inv.Stdin, names: quotestyle.Output(inv, o.zero || o.perl)}
	ok := true
	for _, name := range files {
		if ctx.Err() != nil {
			break
		}
		var err error
		if o.check {
			err = s.checkFile(ctx, name)
		} else {
			err = s.printFile(ctx, name, named)
		}
		var we *writeError
		var se *statusError
		switch {
		case errors.As(err, &we):
			return inv.WriteError(we.err)
		case errors.As(err, &se):
			if err := out.Flush(); err != nil {
				return inv.WriteError(err)
			}
			return applet.Exit(se.status)
		case err != nil:
			ok = false
		}
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if !ok {
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// setLength reads -l into o.d.bits, and writes the error of a bad length.
func setLength(inv *applet.Invocation, o *options) (applet.Result, bool) {
	a := o.d.a
	q := applet.Quote(o.length, inv.UTF8())
	s := strings.TrimLeft(o.length, " \t\n\v\f\r")
	s = strings.TrimPrefix(s, "+")
	if strings.HasPrefix(s, "-") {
		inv.Errorf("invalid length: %s", q)
		inv.Errorf("length is not a multiple of 8")
		return applet.Exit(1), false
	}
	if s == "" || strings.Trim(s, "0123456789") != "" {
		inv.Errorf("invalid length: %s", q)
		return applet.Exit(1), false
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		n = ^uint64(0)
	}
	if a.bits == nil {
		// cksum says that -l does not apply after it reads the flags.
		return applet.Result{}, true
	}
	switch {
	case a == algoBLAKE2b && n > 512:
		inv.Errorf("invalid length: %s", q)
		inv.Errorf("maximum digest length for %s is 512 bits", applet.Quote("BLAKE2b", inv.UTF8()))
		return applet.Exit(1), false
	case a == algoBLAKE2b && n%8 != 0:
		inv.Errorf("invalid length: %s", q)
		inv.Errorf("length is not a multiple of 8")
		return applet.Exit(1), false
	case a == algoBLAKE2b:
		if n == 0 {
			n = 512
		}
	case n != 224 && n != 256 && n != 384 && n != 512:
		inv.Errorf("invalid length: %s", q)
		inv.Errorf("digest length for %s must be 224, 256, 384, or 512", applet.Quote(a.display, inv.UTF8()))
		return applet.Exit(1), false
	}
	o.d.bits = int(n)
	return applet.Result{}, true
}

// writeError is an error of a write to the standard output.
type writeError struct {
	err error
}

func (e *writeError) Error() string {
	return e.err.Error()
}

// statusError is an error that ends the applet at once with a status,
// after its message.
type statusError struct {
	status int
}

func (e *statusError) Error() string {
	return "status " + strconv.Itoa(e.status)
}

// summer prints and checks checksums.
type summer struct {
	inv *applet.Invocation
	o   *options
	out *bufio.Writer
	// names quotes the names of the files in the output.
	names *quotestyle.Quoter
	// shown names the algorithm of the last line that was a checksum,
	// which GNU names in the message of a line that is not.
	shown string
	// stdin is the standard input. A check of shasum that reads its list
	// from the standard input reads the file "-" of the list from there too.
	stdin io.Reader
	// buf holds what copyCtx reads, for every file.
	buf []byte
}

// error writes the error err of a file. shasum writes the name as it is,
// and the GNU programs quote it.
func (s *summer) error(err error) {
	var pe *fs.PathError
	if s.o.perl && errors.As(err, &pe) {
		s.inv.Errorf("%s: %s", pe.Path, applet.ErrorText(pe.Err))
		return
	}
	s.inv.Error(err)
}

// quote returns the file name name for a message or a line of a check.
func (s *summer) quote(name string) string {
	if s.o.perl {
		return name
	}
	return s.inv.QuoteFile(name)
}

// open opens the file name, or the standard input for "-", to read.
func (s *summer) open(name string) (io.Reader, func(), error) {
	if name == "-" {
		return s.stdin, func() {}, nil
	}
	f, err := s.inv.Open(name)
	if err != nil {
		return nil, nil, err
	}
	if fi, err := f.Stat(); err == nil && fi.IsDir() {
		f.Close()
		return nil, nil, &fs.PathError{Op: "read", Path: name, Err: syscall.EISDIR}
	}
	return f, func() { f.Close() }, nil
}

// hashFile returns the sum of the file name in the digest d, and the
// number of bytes that it read.
func (s *summer) hashFile(ctx context.Context, name string, d digest) ([]byte, uint64, error) {
	r, done, err := s.open(name)
	if err != nil {
		return nil, 0, err
	}
	defer done()
	h := d.newHash()
	if h == nil {
		return nil, 0, &fs.PathError{Op: "read", Path: name, Err: errors.ErrUnsupported}
	}
	if s.buf == nil {
		s.buf = make([]byte, readSize)
	}
	n, err := copyCtx(ctx, h, r, s.buf)
	if err != nil {
		var pe *fs.PathError
		if !errors.As(err, &pe) {
			err = &fs.PathError{Op: "read", Path: name, Err: err}
		}
		return nil, 0, err
	}
	if c, ok := h.(interface{ Count() uint64 }); ok {
		return h.Sum(nil), c.Count(), nil
	}
	return h.Sum(nil), n, nil
}

// readSize is the size of the reads of a file. A large read takes less
// time in the system for each byte.
const readSize = 256 << 10

// copyCtx copies r to the hash h through buf, and stops when ctx is done.
func copyCtx(ctx context.Context, h hash.Hash, r io.Reader, buf []byte) (uint64, error) {
	var n uint64
	for {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		m, err := r.Read(buf)
		h.Write(buf[:m])
		n += uint64(m)
		if err == io.EOF {
			return n, nil
		}
		if err != nil {
			return n, err
		}
	}
}

// printFile prints the checksum of the file name. named is true when the
// command line named files, so that a legacy sum prints the name.
func (s *summer) printFile(ctx context.Context, name string, named bool) error {
	o := s.o
	sum, size, err := s.hashFile(ctx, name, o.d)
	if err != nil {
		s.error(err)
		return err
	}
	end := byte('\n')
	if o.zero {
		end = 0
	}
	var b []byte
	switch {
	case o.raw:
		b = sum
		end = 0
	case o.d.a.legacy:
		b = legacyLine(o.d.a, sum, size)
		if named {
			b = append(append(b, ' '), s.names.Name(name)...)
		}
	default:
		text := hex.EncodeToString(sum)
		if o.b64 {
			text = base64.StdEncoding.EncodeToString(sum)
		}
		shown := s.names.Name(name)
		if e := o.escape(name); s.names.Style == quotestyle.Literal && !o.zero && e != name {
			b = append(b, '\\')
			shown = e
		}
		if o.tagged {
			b = fmt.Appendf(b, "%s (%s) = %s", o.d.tag(), shown, text)
		} else {
			mode := byte(' ')
			if o.binary == 1 {
				mode = '*'
			}
			if o.d.mode != 0 {
				mode = o.d.mode
			}
			b = fmt.Appendf(b, "%s %c%s", text, mode, shown)
		}
	}
	if !o.raw {
		b = append(b, end)
	}
	if _, err := s.out.Write(b); err != nil {
		return &writeError{err}
	}
	return nil
}

// legacyLine returns the number and the size of a legacy sum, as cksum and
// sum print them.
func legacyLine(a *algo, sum []byte, size uint64) []byte {
	switch a {
	case algoBSD:
		v := uint16(sum[0])<<8 | uint16(sum[1])
		return fmt.Appendf(nil, "%05d %5d", v, (size+1023)/1024)
	case algoSysV:
		v := uint16(sum[0])<<8 | uint16(sum[1])
		return fmt.Appendf(nil, "%d %d", v, (size+511)/512)
	}
	v := uint32(sum[0])<<24 | uint32(sum[1])<<16 | uint32(sum[2])<<8 | uint32(sum[3])
	return fmt.Appendf(nil, "%d %d", v, size)
}

// escape escapes the name name as the program of o does.
func (o *options) escape(name string) string {
	if o.perl {
		return perlEscaper.Replace(name)
	}
	return escape(name)
}

// escape escapes each backslash, newline and carriage return in the name
// name, as the GNU programs do in a checksum line.
func escape(name string) string {
	r := strings.NewReplacer("\\", "\\\\", "\n", "\\n", "\r", "\\r")
	return r.Replace(name)
}

// runSum runs sum.
func runSum(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{d: digest{a: algoBSD, bits: 0}, binary: -1}
	files, res, ok := inv.Parse(applet.Spec{
		Usage:    "print the 16 bit checksum of BSD or of System V",
		Operands: "[FILE]...",
		Flags: ox.Flags().
			Hook("r", "use the sum of BSD in blocks of 1K, the default", func(*ox.Context) { o.d.a = algoBSD }, ox.Short("r"), ox.ShortOnly()).
			Hook("sysv", "use the sum of System V in blocks of 512 bytes", func(*ox.Context) { o.d.a = algoSysV }, ox.Short("s")),
	})
	if !ok {
		return res
	}
	return run(ctx, inv, o, files)
}
