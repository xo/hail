package gpgv

import (
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/date"
	"github.com/xo/hail/applets/internal/pgp"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// options holds what the command line says.
type options struct {
	verbose    bool
	output     string
	hasOutput  bool
	statusFD   int
	hasStatus  bool
	loggerFD   int
	hasLogger  bool
	logFile    string
	homedir    string
	ignoreTime bool
	special    bool
	asserts    []string
	hasAsserts bool
}

// option is an option of gpgv.
type option struct {
	long  string
	short byte
	// arg names the argument, and is "" for an option that takes none.
	arg  string
	desc string
}

// optionList holds the options of gpgv.
var optionList = []option{
	{"verbose", 'v', "", "say more about each signature"},
	{"quiet", 'q', "", "do nothing, for scripts that give it"},
	{"keyring", 0, "FILE", "take the keys of FILE as trusted, in place of the default keyring"},
	{"output", 'o', "FILE", "write the signed data to FILE, where - is the standard output"},
	{"ignore-time-conflict", 0, "", "only warn about a signature that is older than its key"},
	{"status-fd", 0, "N", "write status lines for a program to the descriptor N"},
	{"logger-fd", 0, "N", "write the messages to the descriptor N"},
	{"log-file", 0, "FILE", "add the messages to FILE"},
	{"homedir", 0, "DIR", "take the default keyring from DIR"},
	{"weak-digest", 0, "NAME", "refuse a signature that uses the hash NAME"},
	{"enable-special-filenames", 0, "", "read -&N as the descriptor N"},
	{"debug", 0, "FLAGS", "do nothing, for scripts that give it"},
	{"assert-pubkey-algo", 0, "LIST", "fail when an algorithm of a key is not in LIST"},
	{"help", 'h', "", ""},
	{"version", 0, "", ""},
	{"warranty", 0, "", ""},
	{"dump-option-table", 0, "", ""},
	{"dump-options", 0, "", ""},
}

// spec returns the help of hail for gpgv (D53).
func spec() applet.Spec {
	fs := ox.Flags()
	for _, o := range optionList {
		if o.desc == "" {
			continue
		}
		var opts []ox.Option
		if o.short != 0 {
			opts = append(opts, ox.Short(string(o.short)))
		}
		if o.arg == "" {
			fs = fs.Bool(o.long, o.desc, opts...)
		} else {
			fs = fs.String(o.long, o.desc, append(opts, ox.Spec(o.arg))...)
		}
	}
	return applet.Spec{
		Usage:    "check the signatures of a file against trusted keys",
		Operands: "[SIGNATURE [FILE...]]",
		Flags:    fs,
	}
}

// parse reads the arguments as gpgv reads them: options up to the first
// operand, long options with their abbreviations, and an argument after "="
// or as the next word. ok is false when the run must return res at once.
func (g *gpgv) parse() (operands []string, res applet.Result, ok bool) {
	args := g.inv.Args[1:]
	fail := func(format string, a ...any) ([]string, applet.Result, bool) {
		g.logf(format, a...)
		return nil, applet.Exit(statusFault), false
	}
	for len(args) > 0 {
		a := args[0]
		if a == "-" || a == "" || a[0] != '-' {
			break
		}
		args = args[1:]
		if a == "--" {
			break
		}
		if strings.HasPrefix(a, "--") {
			name, value, given := strings.Cut(a[2:], "=")
			o, many := findOption(name)
			if many {
				return fail(`option "%s" is ambiguous`, g.text(a))
			}
			if o == nil {
				return fail(`invalid option "%s"`, g.text(a))
			}
			if o.arg != "" && !given {
				if len(args) == 0 {
					return fail(`missing argument for option "%s"`, g.text(a))
				}
				value, args = args[0], args[1:]
			}
			if res, ok := g.set(o, value); !ok {
				return nil, res, false
			}
			continue
		}
		for rest := a[1:]; rest != ""; {
			c := rest[0]
			rest = rest[1:]
			if c == '?' {
				c = 'h'
			}
			var o *option
			for i := range optionList {
				if optionList[i].short == c {
					o = &optionList[i]
				}
			}
			if o == nil {
				return fail(`invalid option "%s"`, g.text(a))
			}
			var value string
			if o.arg != "" {
				if value, rest = rest, ""; value == "" {
					if len(args) == 0 {
						return fail(`missing argument for option "-%c"`, c)
					}
					value, args = args[0], args[1:]
				}
			}
			if res, ok := g.set(o, value); !ok {
				return nil, res, false
			}
		}
	}
	return args, applet.Result{}, true
}

// findOption returns the option of the name name, or the only one that
// starts with it. many is true when more than one does.
func findOption(name string) (o *option, many bool) {
	for i := range optionList {
		if optionList[i].long == name {
			return &optionList[i], false
		}
		if name != "" && strings.HasPrefix(optionList[i].long, name) {
			many = many || o != nil
			o = &optionList[i]
		}
	}
	return o, many
}

// set takes the option o with the argument value. ok is false when the run
// must return res at once.
func (g *gpgv) set(o *option, value string) (res applet.Result, ok bool) {
	switch o.long {
	case "help":
		h := *g.inv
		h.Args = []string{g.inv.Args[0], "--help"}
		_, res, _ := h.Parse(spec())
		return res, false
	case "version", "warranty":
		g.inv.WriteVersion()
		return applet.Exit(0), false
	case "dump-options", "dump-option-table":
		for _, o := range optionList {
			if _, err := fmt.Fprintf(g.inv.Stdout, "--%s\n", o.long); err != nil {
				return g.inv.WriteError(err), false
			}
		}
		return applet.Exit(0), false
	case "verbose":
		g.opts.verbose = true
	case "keyring":
		g.rings = append(g.rings, value)
	case "output":
		g.opts.output, g.opts.hasOutput = value, true
	case "ignore-time-conflict":
		g.opts.ignoreTime = true
	case "status-fd":
		g.opts.statusFD, g.opts.hasStatus = number(value), true
	case "logger-fd":
		g.opts.loggerFD, g.opts.hasLogger = number(value), true
	case "log-file":
		g.opts.logFile = value
	case "homedir":
		g.opts.homedir = value
	case "weak-digest":
		id := digest(value)
		if id == 0 {
			g.logf("unknown weak digest '%s'", g.text(value))
			return applet.Exit(statusFault), false
		}
		g.weak[id] = true
	case "enable-special-filenames":
		g.opts.special = true
	case "assert-pubkey-algo":
		g.opts.asserts, g.opts.hasAsserts = append(g.opts.asserts, splitList(value)...), true
	}
	return applet.Result{}, true
}

// digest returns the number of the hash that value names, in any case, or as
// H and its number. It returns 0 for an unknown name.
func digest(value string) byte {
	name := strings.ToUpper(value)
	if id := pgp.HashByName(name); id != 0 {
		return id
	}
	if n, ok := strings.CutPrefix(name, "H"); ok {
		if v, err := strconv.ParseUint(n, 10, 8); err == nil && pgp.HashName(byte(v)) != "?" {
			return byte(v)
		}
	}
	return 0
}

// number returns the descriptor that value names, or -1.
func number(value string) int {
	n, err := strconv.ParseUint(value, 10, 31)
	if err != nil {
		return -1
	}
	return int(n)
}

// setup opens what the options name: the status lines, the messages and the
// home folder. done closes the files. ok is false when the run must return
// res at once.
func (g *gpgv) setup() (done func(), res applet.Result, ok bool) {
	done = func() {}
	if g.opts.hasLogger {
		w, ok := g.writer(g.opts.loggerFD)
		if !ok {
			g.logf("Fatal: logger-fd is invalid: Bad file descriptor")
			return done, applet.Exit(statusFault), false
		}
		g.log = w
	}
	if g.opts.logFile != "" {
		f, err := g.inv.OpenFile(g.opts.logFile, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_APPEND, 0o666)
		if err != nil {
			// gpgv goes on, and writes the messages to the standard error.
			g.logf("failed to open log file '%s': %s", g.text(g.opts.logFile), applet.ErrorText(err))
		} else {
			g.log, done = f, func() { _ = f.Close() }
		}
	}
	if g.opts.hasStatus {
		w, ok := g.writer(g.opts.statusFD)
		if !ok {
			g.logf("Fatal: status-fd is invalid: Bad file descriptor")
			return done, applet.Exit(statusFault), false
		}
		g.status = w
	}
	switch home := g.inv.Env.Get("GNUPGHOME"); {
	case g.opts.homedir != "":
		g.home = g.tilde(g.opts.homedir)
	case home != "":
		g.home = g.tilde(home)
	default:
		g.home = path.Join(g.inv.Env.Get("HOME"), ".gnupg")
	}
	// gpgv shows the whole path of a file in the home folder.
	switch {
	case g.home == ".":
		g.home = g.inv.Dir
	case !vfs.IsAbs(g.home):
		g.home = g.inv.Dir + "/" + g.home
	}
	return done, applet.Result{}, true
}

// writer returns the descriptor fd to write to it.
func (g *gpgv) writer(fd int) (io.Writer, bool) {
	f, ok := g.inv.Descriptor(fd)
	if !ok {
		return nil, false
	}
	w, ok := f.(io.Writer)
	return w, ok
}

// tilde replaces "~" or "~/" at the start of p with the folder HOME.
func (g *gpgv) tilde(p string) string {
	home := g.inv.Env.Get("HOME")
	if home == "" || p != "~" && !strings.HasPrefix(p, "~/") {
		return p
	}
	return home + p[1:]
}

// prefix returns what comes before each message. A log file also gets the
// time and the number of the process.
func (g *gpgv) prefix() string {
	if g.opts.logFile == "" || g.log == g.inv.Stderr {
		return "gpgv: "
	}
	now, err := date.String(g.inv.Now().In(g.inv.Zone()), "%Y-%m-%d %H:%M:%S")
	if err != nil {
		now = "-"
	}
	return fmt.Sprintf("%s gpgv[%d] ", now, g.inv.PID())
}

// splitList splits the argument of --assert-pubkey-algo at its commas and
// its white space.
func splitList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' })
}

// assert compares the algorithm of a key that made a good signature with
// the list of --assert-pubkey-algo.
func (g *gpgv) assert(k *pgp.Key) {
	if !g.opts.hasAsserts {
		return
	}
	name, ok := k.Name(), false
	for _, a := range g.opts.asserts {
		ok = ok || matches(strings.ToLower(a), name)
	}
	if ok {
		g.statusf("ASSERT_PUBKEY_ALGO %X 1 %s", k.Fingerprint, name)
		g.logf("asserted signer '%X' with algo %s", k.Fingerprint, name)
		return
	}
	g.denied = true
	g.statusf("ASSERT_PUBKEY_ALGO %X 0 %s", k.Fingerprint, name)
	g.logf("denied signer '%X' with algo %s", k.Fingerprint, name)
}

// matches reports whether the entry e of --assert-pubkey-algo, such as
// "ed25519" or ">=rsa3072", takes the algorithm name.
func matches(e, name string) bool {
	op := e[:len(e)-len(strings.TrimLeft(e, "<>="))]
	e = e[len(op):]
	if op == "" || op == "=" {
		return e == name
	}
	kind, size, ok := splitName(e)
	kind2, size2, ok2 := splitName(name)
	if !ok || !ok2 || kind != kind2 {
		return false
	}
	switch op {
	case ">":
		return size2 > size
	case ">=":
		return size2 >= size
	case "<":
		return size2 < size
	case "<=":
		return size2 <= size
	}
	return false
}

// splitName splits the name of an algorithm into its letters and its number.
// What comes after the number counts for nothing.
func splitName(s string) (kind string, size int, ok bool) {
	i := strings.IndexAny(s, "0123456789")
	if i <= 0 {
		return "", 0, false
	}
	j := i
	for j < len(s) && s[j] >= '0' && s[j] <= '9' {
		j++
	}
	size, err := strconv.Atoi(s[i:j])
	return s[:i], size, err == nil
}
