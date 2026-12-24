package sshkey

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// AuthOptions holds the options of a line of authorized_keys. The zero
// value permits nothing. DefaultAuthOptions gives the options of a line
// that has none.
type AuthOptions struct {
	// PortForwarding, AgentForwarding, X11Forwarding, PTY and UserRC say
	// what the key permits.
	PortForwarding, AgentForwarding, X11Forwarding, PTY, UserRC bool
	// Restricted is true after the option restrict.
	Restricted bool
	// CertAuthority is true when the key is an authority that signs
	// certificates of users, and no key of a user itself.
	CertAuthority bool
	// Principals is the list of names that a certificate must have one
	// of, or "".
	Principals string
	// Command is the command that runs in place of the command of the
	// client. HasCommand is true when the line has one.
	Command    string
	HasCommand bool
	// Env holds variables, each in the form NAME=value.
	Env []string
	// PermitOpen and PermitListen hold the addresses HOST:PORT that a
	// forwarding can use, or are empty when the line does not limit them.
	PermitOpen, PermitListen []string
	// From is the list of patterns of the hosts that can use the key, or
	// "".
	From string
	// ValidBefore is the time at which the key ends, or 0.
	ValidBefore uint64
	// Tunnel is the device of the option tunnel, or "".
	Tunnel string
	// NoTouch and Verify are the options no-touch-required and
	// verify-required of a FIDO key.
	NoTouch, Verify bool
}

// DefaultAuthOptions returns the options of a line without options, which
// permit everything.
func DefaultAuthOptions() AuthOptions {
	return AuthOptions{PortForwarding: true, AgentForwarding: true, X11Forwarding: true, PTY: true, UserRC: true}
}

// The bounds of the options of one line.
const (
	maxAuthEnv    = 1024
	maxAuthPermit = 4096
)

// AuthorizedKey is a line of authorized_keys.
type AuthorizedKey struct {
	Key     ssh.PublicKey
	Options AuthOptions
	// OptionText is the text of the options.
	OptionText string
	Comment    string
}

// ParseAuthorizedKey reads the line line of authorized_keys. It returns nil
// for an empty line and a comment. loc is the zone of the option
// expiry-time.
func ParseAuthorizedKey(line string, loc *time.Location) (*AuthorizedKey, error) {
	line = strings.Trim(line, " \t\r\n")
	if line == "" || line[0] == '#' {
		return nil, nil
	}
	if k, comment, err := ParsePublic(line); err == nil {
		return &AuthorizedKey{Key: k, Options: DefaultAuthOptions(), Comment: comment}, nil
	}
	text, rest, ok := CutOptions(line)
	if !ok {
		return nil, errors.New("unterminated quote in the options")
	}
	k, comment, err := ParsePublic(rest)
	if err != nil {
		return nil, err
	}
	o, err := ParseAuthOptions(text, loc)
	if err != nil {
		return nil, err
	}
	return &AuthorizedKey{Key: k, Options: *o, OptionText: text, Comment: comment}, nil
}

// CutOptions cuts s after its options, at the first space that is not in
// quotes. ok is false when a quote does not end.
func CutOptions(s string) (options, rest string, ok bool) {
	quoted := false
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && i+1 < len(s) && s[i+1] == '"':
			i++
		case s[i] == '"':
			quoted = !quoted
		case !quoted && (s[i] == ' ' || s[i] == '\t'):
			return s[:i], strings.TrimLeft(s[i:], " \t"), true
		}
	}
	return s, "", !quoted
}

// optionReader reads a list of options.
type optionReader struct {
	s string
}

// flag takes the option name at the start of the list, in any case. With
// negate, it also takes no-name. It returns 1 for name, 0 for no-name and
// -1 for another option.
func (r *optionReader) flag(name string, negate bool) int {
	s, on := r.s, 1
	if negate && hasPrefixFold(s, "no-") {
		s, on = s[3:], 0
	}
	if !hasPrefixFold(s, name) {
		return -1
	}
	r.s = s[len(name):]
	return on
}

// match takes the start name= of an option with a value.
func (r *optionReader) match(name string) bool {
	if !hasPrefixFold(r.s, name+"=") {
		return false
	}
	r.s = r.s[len(name)+1:]
	return true
}

// quoted takes a value in quotes, where \" is a quote.
func (r *optionReader) quoted() (string, error) {
	s, ok := strings.CutPrefix(r.s, `"`)
	if !ok {
		return "", errors.New("missing start quote")
	}
	var out []byte
	for i := 0; i < len(s); i++ {
		if s[i] == '"' {
			r.s = s[i+1:]
			return string(out), nil
		}
		if s[i] == '\\' && i+1 < len(s) && s[i+1] == '"' {
			i++
		}
		out = append(out, s[i])
	}
	return "", errors.New("missing end quote")
}

// next takes the comma after an option. more is false at the end of the
// list.
func (r *optionReader) next() (more bool, err error) {
	if r.s == "" || r.s[0] == ' ' || r.s[0] == '\t' {
		return false, nil
	}
	if r.s[0] != ',' {
		return false, errors.New("unknown key option")
	}
	if r.s = r.s[1:]; r.s == "" {
		return false, errors.New("unexpected end-of-options")
	}
	return true, nil
}

// hasPrefixFold reports whether s starts with prefix, in any case.
func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// ParseAuthOptions reads the options s of a line of authorized_keys, as
// sshauthopt_parse of OpenSSH does. The text of its error is that of
// OpenSSH. An option that it does not know is an error, so that a line
// never permits more than it says.
func ParseAuthOptions(s string, loc *time.Location) (*AuthOptions, error) {
	o := DefaultAuthOptions()
	r := &optionReader{s: s}
	for more := s != ""; more; {
		if err := r.authOption(&o, loc); err != nil {
			return nil, err
		}
		var err error
		if more, err = r.next(); err != nil {
			return nil, err
		}
	}
	return &o, nil
}

// authOption reads one option into o. It leaves an option that it does not
// know in the list, where next refuses it.
func (r *optionReader) authOption(o *AuthOptions, loc *time.Location) error {
	if r.flag("restrict", false) == 1 {
		o.Restricted = true
		o.PortForwarding, o.AgentForwarding, o.X11Forwarding, o.PTY, o.UserRC = false, false, false, false, false
		return nil
	}
	if r.flag("cert-authority", false) == 1 {
		o.CertAuthority = true
		return nil
	}
	for _, f := range []struct {
		name string
		p    *bool
		flip bool
	}{
		{"port-forwarding", &o.PortForwarding, false},
		{"agent-forwarding", &o.AgentForwarding, false},
		{"x11-forwarding", &o.X11Forwarding, false},
		{"touch-required", &o.NoTouch, true},
		{"verify-required", &o.Verify, false},
		{"pty", &o.PTY, false},
		{"user-rc", &o.UserRC, false},
	} {
		if v := r.flag(f.name, true); v >= 0 {
			*f.p = (v == 1) != f.flip
			return nil
		}
	}
	for _, f := range []struct {
		name string
		p    *string
	}{{"command", &o.Command}, {"principals", &o.Principals}, {"from", &o.From}} {
		if !r.match(f.name) {
			continue
		}
		if *f.p != "" || f.name == "command" && o.HasCommand {
			return errors.New(`multiple "` + f.name + `" clauses`)
		}
		v, err := r.quoted()
		if err != nil {
			return err
		}
		*f.p = v
		o.HasCommand = o.HasCommand || f.name == "command"
		return nil
	}
	switch {
	case r.match("expiry-time"):
		v, err := r.quoted()
		if err != nil {
			return err
		}
		t, ok := ParseTime(v, loc)
		if !ok || t == 0 {
			return errors.New("invalid expires time")
		}
		if o.ValidBefore == 0 || t < o.ValidBefore {
			o.ValidBefore = t
		}
	case r.match("environment"):
		if len(o.Env) > maxAuthEnv {
			return errors.New("too many environment strings")
		}
		v, err := r.quoted()
		if err != nil {
			return err
		}
		name, _, ok := strings.Cut(v, "=")
		if !ok || !envName(name) {
			return errors.New("invalid environment string")
		}
		// The first one of a name counts.
		if !slices.ContainsFunc(o.Env, func(kv string) bool { return strings.HasPrefix(kv, name+"=") }) {
			o.Env = append(o.Env, v)
		}
	case r.match("permitopen"):
		return r.permit(&o.PermitOpen, false)
	case r.match("permitlisten"):
		return r.permit(&o.PermitListen, true)
	case r.match("tunnel"):
		v, err := r.quoted()
		if err != nil {
			return err
		}
		if !tunnelDevice(v) {
			return errors.New("invalid tun device")
		}
		o.Tunnel = v
	}
	return nil
}

// permit reads the address of permitopen or permitlisten into list. With
// bare, a port alone means that port of every address.
func (r *optionReader) permit(list *[]string, bare bool) error {
	if len(*list) > maxAuthPermit {
		return errors.New("too many permission directives")
	}
	v, err := r.quoted()
	if err != nil {
		return err
	}
	if bare && !strings.Contains(v, ":") {
		v = "*:" + v
	}
	end := strings.IndexAny(v, ":/")
	if strings.HasPrefix(v, "[") {
		if end = strings.IndexByte(v, ']') + 1; end == 0 || end < len(v) && v[end] != ':' && v[end] != '/' {
			return errors.New("invalid permission hostname")
		}
	}
	if end > 1024 {
		return errors.New("invalid permission hostname")
	}
	if end < 0 || end >= len(v) {
		return errors.New("invalid permission port")
	}
	if port := v[end+1:]; port != "*" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return errors.New("invalid permission port")
		}
	}
	*list = append(*list, v)
	return nil
}

// envName reports whether s can be the name of a variable for sshd.
func envName(s string) bool {
	for i := range len(s) {
		c := s[i]
		if c != '_' && (c < '0' || c > '9') && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') {
			return false
		}
	}
	return s != ""
}

// tunnelDevice reports whether s names a device of the option tunnel: a
// number, any, or two of them with a colon between.
func tunnelDevice(s string) bool {
	one := func(s string) bool {
		n, err := strconv.ParseUint(s, 10, 31)
		return strings.EqualFold(s, "any") || err == nil && n <= 0x7ffffffd
	}
	a, b, two := strings.Cut(s, ":")
	return one(a) && (!two || one(b))
}
