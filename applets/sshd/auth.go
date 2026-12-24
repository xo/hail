package sshd

import (
	"bytes"
	"crypto/rsa"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sshconf"
	"github.com/xo/hail/vfs"
	"golang.org/x/crypto/ssh"
)

// errDenied is the one error of an authentication that fails. A client
// cannot tell from it whether the user, the key, the address or a file was
// the cause. Only the log says more.
var errDenied = errors.New("permission denied")

// The bounds of a file authorized_keys.
const (
	maxAuthorized = 16 << 20
	maxKeyLine    = 64 << 10
)

// minRSA is the shortest RSA key that sshd takes, in bits, as in OpenSSH.
const minRSA = 1024

// grant is what a key allows: the options of its line in authorized_keys.
type grant struct {
	command    string
	hasCommand bool
	noPTY      bool
	noForward  bool
	noAgent    bool
	env        []string
	open       []sshconf.Endpoint
	listen     []sshconf.Endpoint
	from       []string
	expiry     time.Time
}

// errOptions is the error of a line whose options sshd cannot keep. The
// line then gives no access.
var errOptions = errors.New("the options are not valid")

// parseOptions reads the options of a line of authorized_keys. An option
// that sshd does not know, or cannot enforce, is an error, so that no line
// ever allows more than it says. zone is the time zone of expiry-time.
func parseOptions(opts []string, zone *time.Location) (*grant, error) {
	g := &grant{}
	bad := func(name string) (*grant, error) {
		return nil, fmt.Errorf("%s: %w", name, errOptions)
	}
	for _, o := range opts {
		name, quoted, hasValue := strings.Cut(o, "=")
		name = strings.ToLower(name)
		var v string
		if hasValue {
			var ok bool
			if v, ok = unquote(quoted); !ok {
				return bad(name)
			}
		}
		switch name {
		case "command", "environment", "from", "permitopen", "permitlisten", "expiry-time", "tunnel":
			if !hasValue {
				return bad(name)
			}
		default:
			if hasValue {
				return bad(name)
			}
		}
		switch name {
		case "restrict":
			g.noPTY, g.noForward, g.noAgent = true, true, true
		case "pty", "no-pty":
			g.noPTY = name != "pty"
		case "port-forwarding", "no-port-forwarding":
			g.noForward = name != "port-forwarding"
		case "agent-forwarding", "no-agent-forwarding":
			g.noAgent = name != "agent-forwarding"
		case "x11-forwarding", "no-x11-forwarding", "user-rc", "no-user-rc", "tunnel", "no-touch-required":
			// sshd has no X11, no tunnel and no ~/.ssh/rc, and always
			// asks for a touch.
		case "command":
			if g.hasCommand {
				return bad(name)
			}
			g.command, g.hasCommand = v, true
		case "environment":
			key, _, ok := strings.Cut(v, "=")
			if !ok || !validName(key) {
				return bad(name)
			}
			g.env = append(g.env, v)
		case "from":
			if g.from != nil {
				return bad(name)
			}
			if _, ok := sshconf.MatchAddr("127.0.0.1", v); !ok {
				return bad(name)
			}
			g.from = []string{v}
		case "permitopen", "permitlisten":
			e, ok := parsePermit(v, name == "permitlisten")
			if !ok {
				return bad(name)
			}
			if name == "permitopen" {
				g.open = append(g.open, e)
			} else {
				g.listen = append(g.listen, e)
			}
		case "expiry-time":
			t, ok := parseExpiry(v, zone)
			if !ok {
				return bad(name)
			}
			if g.expiry.IsZero() || t.Before(g.expiry) {
				g.expiry = t
			}
		default:
			// verify-required needs a check that the library does not
			// make, and cert-authority and principals need certificates.
			return bad(name)
		}
	}
	return g, nil
}

// validName reports whether s can be the name of a variable.
func validName(s string) bool {
	if s == "" {
		return false
	}
	for i, c := range []byte(s) {
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// unquote takes the double quotes from the value of an option. A backslash
// keeps a quote inside them.
func unquote(s string) (string, bool) {
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return "", false
	}
	s = s[1 : len(s)-1]
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && i+1 < len(s) && s[i+1] == '"':
			i++
			b.WriteByte('"')
		case s[i] == '"', s[i] == '\\' && i+1 == len(s):
			// A quote that ends the value early, or that the last
			// backslash keeps.
			return "", false
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String(), true
}

// parseExpiry reads YYYYMMDD, YYYYMMDDHHMM or YYYYMMDDHHMMSS, with a Z at
// the end for UTC.
func parseExpiry(v string, zone *time.Location) (time.Time, bool) {
	if t, ok := strings.CutSuffix(v, "Z"); ok {
		v, zone = t, time.UTC
	}
	form := ""
	switch len(v) {
	case 8:
		form = "20060102"
	case 12:
		form = "200601021504"
	case 14:
		form = "20060102150405"
	default:
		return time.Time{}, false
	}
	t, err := time.ParseInLocation(form, v, zone)
	return t, err == nil
}

// findKey looks for key in the lines of data, the content of a file
// authorized_keys. It returns what the first line that holds the key and
// applies to the connection from addr allows, or nil. why says for the log
// why a line that holds the key does not apply.
func findKey(data []byte, key ssh.PublicKey, addr string, now time.Time, zone *time.Location) (g *grant, line int, why string) {
	blob := key.Marshal()
	num := 0
	for len(data) > 0 {
		var text []byte
		text, data, _ = bytes.Cut(data, []byte("\n"))
		num++
		if len(text) > maxKeyLine {
			continue
		}
		k, _, opts, _, err := ssh.ParseAuthorizedKey(text)
		if err != nil || !bytes.Equal(k.Marshal(), blob) {
			continue
		}
		g, err := parseOptions(opts, zone)
		if err != nil {
			why = fmt.Sprintf("line %d: %s", num, err)
			continue
		}
		if !g.expiry.IsZero() && now.After(g.expiry) {
			why = fmt.Sprintf("line %d: the key has expired", num)
			continue
		}
		if len(g.from) > 0 {
			if v, ok := sshconf.MatchAddr(addr, g.from[0]); !ok || v != sshconf.Matched {
				why = fmt.Sprintf("line %d: the key is not permitted from this address", num)
				continue
			}
		}
		return g, num, ""
	}
	return nil, 0, why
}

// account is the user that runs sshd, and the only one that can log in.
type account struct {
	applet.User
	groups []string
}

// newAccount returns the user that runs the applet.
func newAccount(inv *applet.Invocation) (*account, error) {
	users := inv.Host.Users
	if users == nil {
		return nil, fmt.Errorf("users: %w", errors.ErrUnsupported)
	}
	ids, err := users.IDs()
	if err != nil {
		return nil, err
	}
	u, err := users.LookupUser("", ids.EUID, true)
	if err != nil {
		return nil, fmt.Errorf("no user exists for uid %d", ids.EUID)
	}
	a := &account{User: u}
	for _, id := range append([]int{ids.EGID}, ids.Groups...) {
		if g, err := users.LookupGroup("", id, true); err == nil && !slices.Contains(a.groups, g.Name) {
			a.groups = append(a.groups, g.Name)
		}
	}
	return a, nil
}

// allowed reports whether the configuration s lets the user of p log in.
// why says for the log why not.
func (a *account) allowed(s *settings, p *peer) (ok bool, why string) {
	switch {
	case p.user != a.Name:
		return false, "the server runs sessions only for the user that started it"
	case s.yes("refuseconnection", false):
		return false, "RefuseConnection"
	case !s.yes("pubkeyauthentication", true):
		return false, "PubkeyAuthentication is off"
	case matchUser(p, s.all["denyusers"]):
		return false, "listed in DenyUsers"
	case s.all["allowusers"] != nil && !matchUser(p, s.all["allowusers"]):
		return false, "not listed in AllowUsers"
	case matchGroups(p.groups, s.all["denygroups"]):
		return false, "a group is listed in DenyGroups"
	case s.all["allowgroups"] != nil && !matchGroups(p.groups, s.all["allowgroups"]):
		return false, "none of the groups are listed in AllowGroups"
	}
	return true, ""
}

// matchUser reports whether the connection p matches a pattern of a list
// of users, "USER" or "USER@HOST". A pattern after '!' that matches wins.
func matchUser(p *peer, patterns []string) bool {
	found := false
	for _, pat := range patterns {
		pat, neg := strings.CutPrefix(pat, "!")
		user, host, hasHost := pat, "", false
		if i := strings.LastIndexByte(pat, '@'); i >= 0 {
			user, host, hasHost = pat[:i], pat[i+1:], true
		}
		if !sshconf.Match(p.user, user) {
			continue
		}
		if hasHost {
			if v, ok := sshconf.MatchAddr(p.addr, host); !ok || v != sshconf.Matched {
				continue
			}
		}
		if neg {
			return false
		}
		found = true
	}
	return found
}

// rootAllowed reports whether PermitRootLogin lets the user root in with a
// key whose line has the options g. The default is no, where OpenSSH takes
// a key.
func rootAllowed(s *settings, g *grant) bool {
	switch strings.ToLower(s.get("permitrootlogin", "no")) {
	case "yes", "true", "prohibit-password", "without-password":
		return true
	case "forced-commands-only":
		return g.hasCommand
	}
	return false
}

// authorize decides whether key proves the user of p. It does the same work
// for a user that cannot log in as for one that can, so that the time of the
// answer tells nothing.
func (s *server) authorize(p *peer, set *settings, key ssh.PublicKey) (*grant, string) {
	allowed, why := s.me.allowed(set, p)
	name := sshconf.KeyName(key) + " " + ssh.FingerprintSHA256(key)
	if _, ok := key.(*ssh.Certificate); ok {
		return nil, name + ": certificates are not supported"
	}
	if n := rsaBits(key); n > 0 && n < max(set.number("requiredrsasize", minRSA), minRSA) {
		return nil, fmt.Sprintf("%s: an RSA key of %d bits is too short", name, n)
	}
	// A line Match can give a shorter list than the one that the library
	// checks the signature against.
	if !slices.ContainsFunc(sshconf.Algorithms(sshconf.PublicKeys, set.get("pubkeyacceptedalgorithms", "")), func(a string) bool {
		return a == key.Type() || key.Type() == ssh.KeyAlgoRSA && (a == ssh.KeyAlgoRSASHA256 || a == ssh.KeyAlgoRSASHA512)
	}) {
		return nil, name + ": the type is not in PubkeyAcceptedAlgorithms"
	}
	if revoked, reason := s.revoked(set, key); revoked {
		return nil, name + ": " + reason
	}
	files := set.all["authorizedkeysfile"]
	if files == nil {
		files = []string{".ssh/authorized_keys", ".ssh/authorized_keys2"}
	}
	var found *grant
	for _, f := range files {
		if strings.EqualFold(f, "none") || found != nil {
			continue
		}
		file := s.keysFile(f)
		data, err := s.readSafe(file, set.yes("strictmodes", true))
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				s.logf(levelInfo, "Authentication refused: %s", err)
			}
			continue
		}
		g, line, reason := findKey(data, key, p.addr, s.inv.Now(), s.inv.Zone())
		if g == nil {
			if reason != "" {
				s.logf(levelInfo, "%s %s", file, reason)
			}
			continue
		}
		s.logf(levelDebug, "%s:%d: matching key found: %s", file, line, name)
		found = g
	}
	switch {
	case !allowed:
		return nil, why
	case found == nil:
		return nil, name
	case s.me.UID == 0 && !rootAllowed(set, found):
		return nil, "ROOT LOGIN REFUSED"
	}
	return found, name
}

// rsaBits returns the size of an RSA key, or 0 for another key.
func rsaBits(key ssh.PublicKey) int {
	ck, ok := key.(ssh.CryptoPublicKey)
	if !ok {
		return 0
	}
	if k, ok := ck.CryptoPublicKey().(*rsa.PublicKey); ok {
		return k.N.BitLen()
	}
	return 0
}

// keysFile returns the path that a value of AuthorizedKeysFile names.
func (s *server) keysFile(v string) string {
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		if v[i] != '%' || i+1 == len(v) {
			b.WriteByte(v[i])
			continue
		}
		i++
		switch v[i] {
		case 'h':
			b.WriteString(s.me.Home)
		case 'u':
			b.WriteString(s.me.Name)
		case 'U':
			b.WriteString(strconv.Itoa(s.me.UID))
		case '%':
			b.WriteByte('%')
		default:
			b.WriteString(v[i-1 : i+1])
		}
	}
	p := b.String()
	if !strings.HasPrefix(p, "/") {
		p = s.me.Home + "/" + p
	}
	return path.Clean(p)
}

// revoked reports whether RevokedKeys refuses key.
func (s *server) revoked(set *settings, key ssh.PublicKey) (bool, string) {
	p := set.get("revokedkeys", "none")
	if strings.EqualFold(p, "none") {
		return false, ""
	}
	return sshconf.Revoked(s.inv, p, key)
}

// readSafe returns the content of the file at the path p. With strict, the
// file and each folder above it, up to the home directory, must belong to
// the user or to root, and no other user can write to them. The check of the
// file is on the open file.
func (s *server) readSafe(p string, strict bool) ([]byte, error) {
	real, err := s.inv.PhysicalPath(p, true)
	if err != nil {
		return nil, err
	}
	// A pipe would hold the open, so the kind comes first.
	if fi, err := s.inv.Stat(real); err != nil {
		return nil, err
	} else if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", p)
	}
	f, err := s.inv.OpenFile(real, vfs.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", p)
	}
	if strict && runtime.GOOS != "windows" {
		if !s.safe(fi) {
			return nil, fmt.Errorf("bad ownership or modes for file %s", real)
		}
		home, err := s.inv.PhysicalPath(s.me.Home, true)
		if err != nil {
			home = ""
		}
		for dir := path.Dir(real); ; dir = path.Dir(dir) {
			di, err := s.inv.Stat(dir)
			if err != nil || !s.safe(di) {
				return nil, fmt.Errorf("bad ownership or modes for directory %s", dir)
			}
			if dir == home || dir == "/" {
				break
			}
		}
	}
	return sshconf.ReadAll(f, p, maxAuthorized)
}

// safe reports whether only the user and root can change the file fi.
func (s *server) safe(fi fs.FileInfo) bool {
	st, ok := vfs.StatOf(fi)
	return ok && (st.UID == 0 || st.UID == s.me.UID) && fi.Mode().Perm()&0o022 == 0
}
