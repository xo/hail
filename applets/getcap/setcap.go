package getcap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"syscall"

	"github.com/xo/ox"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/caps"
	"github.com/xo/hail/applets/internal/octal"
	"github.com/xo/hail/vfs"
)

// Setcap is the applet setcap.
var Setcap = &applet.Command{Name: "setcap", Run: runSet}

// maxText is the longest text of capabilities on the standard input.
const maxText = 2048

// setter holds the options and the state of one run of setcap.
type setter struct {
	inv    *applet.Invocation
	known  int
	ttyOut bool
	ttyErr bool

	force, quiet, verify bool
	root                 uint32
}

// runSet runs setcap. The arguments are pairs of capabilities and a file,
// with options between them. Each pair takes effect before the next argument
// is read, and the first error ends the run.
func runSet(ctx context.Context, inv *applet.Invocation) applet.Result {
	s := &setter{inv: inv, ttyOut: inv.IsTerminal(1), ttyErr: inv.IsTerminal(2)}
	args := inv.Args[1:]
	if len(args) == 0 {
		return s.usage()
	}
	for len(args) > 0 {
		if err := ctx.Err(); err != nil {
			return applet.Exit(1)
		}
		arg := args[0]
		args = args[1:]
		if n, ok := options[arg]; ok {
			if n > len(args) {
				// The reference writes no line feed here.
				fmt.Fprint(inv.Stderr, "usage: .. -n <rootid> .. - rootid!=0 file caps")
				return applet.Exit(1)
			}
			if res, ok := s.option(append([]string{arg}, args[:n]...)); !ok {
				return res
			}
			args = args[n:]
			continue
		}
		if s.known == 0 {
			if err := supported(inv); err != nil {
				inv.Error(err)
				return applet.Exit(1)
			}
			s.known = known(inv)
		}
		// Without c, the capabilities go away.
		var c *caps.Caps
		if arg != "-r" {
			var ok bool
			if c, ok = s.parse(arg); !ok {
				return applet.Exit(1)
			}
		}
		if len(args) == 0 {
			return s.usage()
		}
		do := s.set
		if s.verify {
			do = s.compare
		}
		if !do(args[0], c) {
			return applet.Exit(1)
		}
		args = args[1:]
	}
	return applet.Exit(0)
}

// options holds the arguments that are options, with the number of their
// values. The reference takes each other argument as capabilities, and so
// "-qv" too. The argument -r stands in the place of capabilities.
var options = map[string]int{
	"-f": 0, "-h": 0, "-n": 1, "-q": 0, "-v": 0,
	"--force": 0, "--help": 0, "--license": 0, "--quiet": 0, "--rootid": 1, "--verify": 0, "--version": 0,
}

// The lines of a usage error.
const (
	setSynopsis = "usage: setcap [--license] [-f] [-h] [-n <rootid>] [-q] [-v] (-r|-|<caps>) <filename> [ ... (-r|-|<capsN>) <filenameN> ]"
	setHint     = "\n Note <filename> must be a regular (non-symlink) file."
)

// usage writes the lines of a usage error.
func (s *setter) usage() applet.Result {
	fmt.Fprintf(s.inv.Stderr, "%s\n%s\n", setSynopsis, setHint)
	return applet.Exit(1)
}

// option reads one option and its value. When ok is false, the run ends with
// res.
func (s *setter) option(args []string) (res applet.Result, ok bool) {
	sub := *s.inv
	sub.Args = append([]string{s.inv.Args[0]}, args...)
	_, res, ok = sub.Parse(applet.Spec{
		Usage:     "change the capabilities of files",
		Operands:  "{-r | - | CAPS} FILE...",
		HelpShort: "h",
		Synopsis:  setSynopsis,
		Hint:      setHint,
		Flags: ox.Flags().
			Bool("force", "set capabilities that Linux does not take as they are", ox.Bind(&s.force), ox.Short("f")).
			Var("rootid", "limit the capabilities to the user namespace whose root is the user UID", ox.HookT, ox.Default(func(_ *ox.Context, v string) error {
				n, ok := positive(v)
				if !ok {
					fmt.Fprintf(s.inv.Stderr, "bad ns rootid: want positive integer, got \"%s\"\n", octal.Escape(v, "", s.ttyErr))
					return &applet.Stop{Status: 1}
				}
				s.root = n
				return nil
			}), ox.Short("n"), ox.Spec("UID")).
			Bool("quiet", "write less", ox.Bind(&s.quiet), ox.Short("q")).
			Bool("remove", "remove the capabilities of FILE", ox.Short("r")).
			Bool("verify", "change nothing, and check that FILE has the capabilities CAPS", ox.Bind(&s.verify), ox.Short("v")).
			Hook("license", "show the version and exit", func(*ox.Context) error {
				s.inv.WriteVersion()
				return &applet.Stop{Status: 0}
			}),
	})
	return res, ok
}

// positive returns the number of a user in s, in a form of C. The number 0 is
// not one.
func positive(s string) (uint32, bool) {
	s = strings.TrimPrefix(strings.TrimLeft(s, " \t\n\v\f\r"), "+")
	n, size := caps.Uint(s)
	return uint32(n), n > 0 && n <= math.MaxUint32 && size == len(s)
}

// parse returns the capabilities in text, or in the standard input for "-". It
// returns false after a message.
func (s *setter) parse(text string) (*caps.Caps, bool) {
	if text == "-" {
		var ok bool
		if text, ok = s.readText(); !ok {
			return nil, false
		}
	}
	if strings.Trim(text, " \t\n\v\f\r") == "" {
		fmt.Fprintln(s.inv.Stderr, "empty space is an invalid capability, did you mean -r?")
		return nil, false
	}
	c, err := caps.Parse(text, s.known)
	if err != nil {
		fmt.Fprintf(s.inv.Stdout, "argument: %s\n", octal.Escape(text, "", s.ttyOut))
		fmt.Fprintf(s.inv.Stderr, "fatal error: %s\n", applet.ErrorText(syscall.EINVAL))
		s.usage()
		return nil, false
	}
	c.Root = s.root
	return &c, true
}

// readText reads capabilities from the standard input, up to a read that
// starts with an empty line. It returns false after a message.
func (s *setter) readText() (string, bool) {
	if !s.quiet {
		fmt.Fprintln(s.inv.Stderr, "Please enter caps for file [empty line to end]:")
	}
	buf := make([]byte, maxText)
	n := 0
	for n < len(buf) && s.inv.Stdin != nil {
		m, err := s.inv.Stdin.Read(buf[n:])
		if err != nil && err != io.EOF {
			fmt.Fprintln(s.inv.Stderr, "\n[Error - aborting]")
			return "", false
		}
		if m > 0 && buf[n] == '\n' || m == 0 && err == io.EOF {
			break
		}
		n += m
		if err == io.EOF {
			break
		}
	}
	if n == 0 {
		s.usage()
		return "", false
	}
	// A byte 0 ends the text, as in C.
	text, _, _ := strings.Cut(string(buf[:n]), "\x00")
	return text, true
}

// compare checks that the file p has the capabilities c, or none when c is
// nil. It returns false when it has not.
func (s *setter) compare(p string, c *caps.Caps) bool {
	if c == nil {
		c = new(caps.Caps)
	}
	var on caps.Caps
	fsys, name, err := s.inv.Resolve(p)
	if err == nil {
		on, err = read(fsys, name, true)
	}
	if err != nil && !noCaps(err) {
		// The reference takes such a file as one without capabilities, so it
		// says OK for -r and a file that is not there.
		fmt.Fprintf(s.inv.Stderr, "Failed to get capabilities of file '%s' (%s)\n", octal.Escape(p, "", s.ttyErr), applet.ErrorText(err))
		return false
	}
	shown := octal.Escape(p, "", s.ttyOut)
	if on.Permitted == c.Permitted && on.Inheritable == c.Inheritable && on.Effective == c.Effective && on.Root == s.root {
		if !s.quiet {
			fmt.Fprintf(s.inv.Stdout, "%s: OK\n", shown)
		}
		return true
	}
	if s.quiet {
		return false
	}
	text := ""
	if on.Root != s.root {
		text = fmt.Sprintf("nsowner[got=%d, want=%d],", int32(on.Root), int32(s.root))
	}
	text += shown + " differs in ["
	for _, d := range []struct {
		letter    string
		got, want caps.Set
	}{{"p", on.Permitted, c.Permitted}, {"i", on.Inheritable, c.Inheritable}, {"e", on.Effective, c.Effective}} {
		if d.got != d.want {
			text += d.letter
		}
	}
	fmt.Fprintf(s.inv.Stdout, "%s]\n", text)
	return false
}

// set gives the file p the capabilities c, or removes them when c is nil. It
// returns false after an error.
func (s *setter) set(p string, c *caps.Caps) bool {
	if c != nil && uneven(*c) {
		fmt.Fprint(s.inv.Stderr, "Error: under Linux, effective file capabilities must either be empty, or\n"+
			"       exactly match the union of selected permitted and inheritable bits.\n")
		if !s.force {
			return false
		}
	}
	shown := octal.Escape(p, "", s.ttyErr)
	err := s.write(p, c)
	switch {
	case err == nil:
		return true
	case errors.Is(err, syscall.EINVAL):
		fmt.Fprintf(s.inv.Stderr, "Invalid file '%s' for capability operation\n", shown)
	case errors.Is(err, vfs.ErrNoXattr) && c == nil:
		fmt.Fprintf(s.inv.Stderr, "File '%s' has no capability to remove\n", shown)
		return s.force
	default:
		fmt.Fprintf(s.inv.Stderr, "Failed to set capabilities on file '%s': %s\n", shown, applet.ErrorText(err))
	}
	return false
}

// write changes the capabilities of the file p. The file must be a regular
// file, and a symbolic link is not. write does not follow a link that takes the
// place of the file.
func (s *setter) write(p string, c *caps.Caps) error {
	info, err := s.inv.Lstat(p)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return syscall.EINVAL
	}
	fsys, name, err := s.inv.Resolve(p)
	if err != nil {
		return err
	}
	x, ok := vfs.XattrsOf(fsys)
	if !ok {
		return syscall.ENOTSUP
	}
	if c == nil {
		return x.Removexattr(name, caps.Attr, false)
	}
	b, ok := c.Marshal()
	if !ok {
		return syscall.EINVAL
	}
	return x.Setxattr(name, caps.Attr, b, false)
}

// uneven reports whether the effective set of c is neither empty nor the
// union of the other two, as the reference finds it: it looks at the
// capabilities in order, and only up to the first one that differs.
func uneven(c caps.Caps) bool {
	diff := c.Effective ^ (c.Permitted | c.Inheritable)
	if diff == 0 {
		return false
	}
	// upTo holds the lowest bit of diff and each one below it.
	upTo := diff ^ (diff - 1)
	return c.Effective&upTo != 0
}
