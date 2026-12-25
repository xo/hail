package sshrun

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
)

// Getopt reads the flags of args as getopt(3) of BSD does, which OpenSSH
// uses everywhere: the first operand ends the flags. optstring holds the
// letters, with a ":" after each one that takes a value. Getopt calls do for
// each flag until do returns false. It returns the operands, or a message
// for the first wrong flag.
func Getopt(args []string, optstring string, do func(c byte, value string) bool) (operands []string, err error) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return args[i+1:], nil
		}
		if len(a) < 2 || a[0] != '-' {
			return args[i:], nil
		}
		for j := 1; j < len(a); j++ {
			c := a[j]
			k := strings.IndexByte(optstring, c)
			if k < 0 || c == ':' {
				return nil, &FlagError{Flag: c, Word: a}
			}
			value := ""
			if strings.HasPrefix(optstring[k+1:], ":") {
				switch {
				case j+1 < len(a):
					value = a[j+1:]
				case i+1 < len(args):
					i++
					value = args[i]
				default:
					return nil, &FlagError{Flag: c, Word: a, NoValue: true}
				}
				j = len(a)
			}
			if !do(c, value) {
				return nil, nil
			}
		}
	}
	return nil, nil
}

// FlagError is the error of a wrong flag.
type FlagError struct {
	Flag byte
	// Word is the argument that holds the flag.
	Word string
	// NoValue is true when the flag lacks its value.
	NoValue bool
}

func (e *FlagError) Error() string {
	if e.NoValue {
		return "option requires an argument -- " + string(rune(e.Flag))
	}
	return "unknown option -- " + string(rune(e.Flag))
}

// AsFlagError returns the [FlagError] in err, or nil.
func AsFlagError(err error) *FlagError {
	var fe *FlagError
	_ = errors.As(err, &fe)
	return fe
}

// Standard writes the help text help or the version of the applet of inv
// when err is the error of --help or --version, which OpenSSH does not have
// (D53). It returns false for another error.
func Standard(inv *applet.Invocation, err error, help string) bool {
	fe := AsFlagError(err)
	if fe == nil {
		return false
	}
	switch fe.Word {
	case "--help":
		_, _ = io.WriteString(inv.Stdout, help)
	case "--version":
		inv.WriteVersion()
	default:
		return false
	}
	return true
}

// Strtonum reads the decimal number s, from lo to hi, as strtonum(3) of
// OpenBSD does.
func Strtonum(s string, lo, hi int64) (int64, error) {
	n, err := strconv.ParseInt(strings.TrimLeft(s, " \t\n\v\f\r"), 10, 64)
	switch {
	case err != nil && !errors.Is(err, strconv.ErrRange):
		return 0, errors.New("invalid")
	case n < lo:
		return 0, errors.New("too small")
	case n > hi:
		return 0, errors.New("too large")
	}
	return n, nil
}

// Port reads a port, which is a number or a name of /etc/services. It
// returns -1 for anything else.
func Port(inv *applet.Invocation, s string) int {
	if n, err := Strtonum(s, 0, 65535); err == nil {
		return int(n)
	}
	f, err := inv.Open("/etc/services")
	if err != nil {
		return -1
	}
	defer func() { _ = f.Close() }()
	for sc := bufio.NewScanner(f); sc.Scan(); {
		line, _, _ := strings.Cut(sc.Text(), "#")
		w := strings.Fields(line)
		if len(w) < 2 {
			continue
		}
		num, ok := strings.CutSuffix(w[1], "/tcp")
		if !ok {
			continue
		}
		for i, name := range w {
			if i != 1 && name == s {
				if n, err := Strtonum(num, 0, 65535); err == nil {
					return int(n)
				}
			}
		}
	}
	return -1
}

// scanScaled reads a number with a unit, such as 32K or 1.5m, as
// scan_scaled of OpenBSD does.
func scanScaled(s string) (int64, error) {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.') {
		i++
	}
	num, unit := s[:i], s[i:]
	if num == "" || num == "." {
		num = "0"
	}
	whole, frac, point := strings.Cut(num, ".")
	if strings.Contains(frac, ".") {
		return 0, syscall.EINVAL
	}
	if whole == "" || whole == "+" || whole == "-" {
		whole += "0"
	}
	n, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, syscall.ERANGE
	}
	if unit == "" {
		return n, nil
	}
	k := strings.IndexByte("BKMGTPE", unit[0]&^0x20)
	if k < 0 || len(unit) > 1 && isAlnum(unit[1]) {
		return 0, syscall.EINVAL
	}
	scale := int64(1) << (10 * k)
	if n > math.MaxInt64/scale || n < math.MinInt64/scale {
		return 0, syscall.ERANGE
	}
	n *= scale
	if point {
		f, _ := strconv.ParseFloat("0."+frac+"0", 64)
		add := int64(f * float64(scale))
		if strings.HasPrefix(whole, "-") {
			add = -add
		}
		n += add
	}
	return n, nil
}

func isAlnum(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c|0x20 && c|0x20 <= 'z'
}

// XferOption reads the value s of the flag -X, and sets the size of a read
// or a write or the number of requests.
func XferOption(s string, buffer, requests *uint32) error {
	if v, ok := strings.CutPrefix(s, "buffer="); ok {
		n, err := scanScaled(v)
		if err == nil && (n <= 0 || n > 256*1024) {
			err = syscall.EINVAL
		}
		if err != nil {
			return fmt.Errorf("Invalid buffer size \"%s\": %s", v, applet.ErrorText(err)) //nolint:staticcheck // the text of OpenSSH
		}
		*buffer = uint32(n)
		return nil
	}
	if v, ok := strings.CutPrefix(s, "nrequests="); ok {
		n, err := Strtonum(v, 1, 256*1024)
		if err != nil {
			return fmt.Errorf("Invalid number of requests \"%s\": %s", v, err) //nolint:staticcheck // the text of OpenSSH
		}
		*requests = uint32(n)
		return nil
	}
	return errors.New("Invalid -X option") //nolint:staticcheck // the text of OpenSSH
}

// Colon returns the index of the ":" that ends the host of the argument s,
// or -1 when s names a local file.
func Colon(s string) int {
	if strings.HasPrefix(s, ":") {
		return -1
	}
	bracket := strings.HasPrefix(s, "[")
	for i := range len(s) {
		switch {
		case s[i] == '@' && strings.HasPrefix(s[i+1:], "["):
			bracket = true
		case s[i] == ']' && strings.HasPrefix(s[i+1:], ":") && bracket:
			return i + 1
		case s[i] == ':' && !bracket:
			return i
		case s[i] == '/':
			return -1
		}
	}
	return -1
}

// CleanHost returns the host s without the brackets of an IPv6 address.
func CleanHost(s string) string {
	if len(s) > 1 && s[0] == '[' && s[len(s)-1] == ']' {
		return s[1 : len(s)-1]
	}
	return s
}

// Target is a file on a host.
type Target struct {
	User string
	// HasUser is true when the argument names a user.
	HasUser bool
	Host    string
	// Port is the port, or -1.
	Port int
	Path string
	// HasPath is true when the argument names a path.
	HasPath bool
}

// ParseHostPath reads an argument such as user@host:path. The path is "."
// when nothing follows the ":". It returns false for another argument.
func ParseHostPath(s string) (Target, bool) {
	i := Colon(s)
	if i < 0 {
		return Target{Port: -1}, false
	}
	t := Target{Port: -1, Path: s[i+1:], HasPath: true}
	if t.Path == "" {
		t.Path = "."
	}
	host := s[:i]
	if j := strings.LastIndexByte(host, '@'); j >= 0 {
		t.User, t.HasUser = host[:j], j > 0
		host = host[j+1:]
	}
	t.Host = CleanHost(host)
	return t, true
}

// ParseUserHost reads an argument such as user@host.
func ParseUserHost(s string) (Target, bool) {
	t := Target{Port: -1}
	if j := strings.LastIndexByte(s, '@'); j >= 0 {
		if j == 0 {
			return t, false
		}
		t.User, t.HasUser = s[:j], true
		s = s[j+1:]
	}
	host, rest, _, ok := cutHost(s)
	if !ok || host == "" || rest != "" {
		return t, false
	}
	t.Host = CleanHost(host)
	return t, true
}

// cutHost splits s after its host, which can be an address in brackets, at
// a ":" or a "/".
func cutHost(s string) (host, rest string, delim byte, ok bool) {
	i := 0
	if strings.HasPrefix(s, "[") {
		if i = strings.IndexByte(s, ']') + 1; i == 0 {
			return "", "", 0, false
		}
	} else if i = strings.IndexAny(s, ":/"); i < 0 {
		i = len(s)
	}
	switch {
	case i == len(s):
		return s, "", 0, true
	case s[i] == ':' || s[i] == '/':
		return s[:i], s[i+1:], s[i], true
	}
	return "", "", 0, false
}

// errURI is the error of an address that cannot be read.
var errURI = errors.New("invalid uri")

// ParseURI reads an address such as scp://user@host:port/path. It returns
// false, with no error, for an argument that is no address of the scheme
// scheme.
func ParseURI(inv *applet.Invocation, scheme, s string) (Target, bool, error) {
	t := Target{Port: -1}
	s, ok := strings.CutPrefix(s, scheme+"://")
	if !ok {
		return t, false, nil
	}
	if user, rest, ok := strings.Cut(s, "@"); ok {
		user, _, _ = strings.Cut(user, ";")
		if user == "" {
			return t, false, errURI
		}
		if t.User, ok = URLDecode(user); !ok {
			return t, false, errURI
		}
		t.HasUser = true
		s = rest
	}
	host, rest, delim, ok := cutHost(s)
	if !ok || host == "" {
		return t, false, errURI
	}
	if t.Host = CleanHost(host); !ValidHost(t.Host) {
		return t, false, errURI
	}
	if delim == ':' && rest != "" {
		port, p, _ := strings.Cut(rest, "/")
		if t.Port = Port(inv, port); t.Port <= 0 {
			return t, false, errURI
		}
		rest = p
	}
	if rest != "" {
		if t.Path, ok = URLDecode(rest); !ok {
			return t, false, errURI
		}
		t.HasPath = true
	}
	return t, true, nil
}

// ValidHost reports whether s is a name of a host or an address, as
// valid_domain of OpenSSH says.
func ValidHost(s string) bool {
	if s == "" || !isAlnum(s[0]) && s[0] != '_' {
		return false
	}
	last := byte(0)
	for i := range len(s) {
		c := s[i] | 0x20
		if s[i] == '.' && last == '.' || !isAlnum(s[i]) && !strings.ContainsRune(".-_", rune(s[i])) {
			return false
		}
		last = c
		if s[i] == '.' {
			last = '.'
		}
	}
	return true
}

// URLDecode replaces %XX and "+" in s. It fails for a %00 and a wrong code.
func URLDecode(s string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '+':
			b.WriteByte(' ')
		case '%':
			if i+2 >= len(s) {
				return "", false
			}
			n, err := strconv.ParseUint(s[i+1:i+3], 16, 8)
			if err != nil || n == 0 {
				return "", false
			}
			b.WriteByte(byte(n))
			i += 2
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String(), true
}

// Split splits a command into words, as argv_split of OpenSSH does: quotes
// and backslashes keep blanks, and "#" at the start of a word starts a
// comment.
func Split(s string) ([]string, error) {
	var words []string
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' || s[i] == '\t' {
			continue
		}
		if s[i] == '#' {
			break
		}
		var w []byte
		quote := byte(0)
	word:
		for ; i < len(s); i++ {
			switch c := s[i]; {
			case c == '\\' && i+1 < len(s) && (strings.IndexByte(`'"\`, s[i+1]) >= 0 || quote == 0 && s[i+1] == ' '):
				i++
				w = append(w, s[i])
			case quote == 0 && (c == ' ' || c == '\t'):
				break word
			case quote == 0 && (c == '"' || c == '\''):
				quote = c
			case quote != 0 && c == quote:
				quote = 0
			default:
				w = append(w, c)
			}
		}
		if quote != 0 {
			return nil, errors.New("invalid format")
		}
		words = append(words, string(w))
	}
	return words, nil
}
