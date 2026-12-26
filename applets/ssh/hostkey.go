package ssh

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sshconf"
	"github.com/xo/hail/vfs"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// This file checks the key of a server against the files known_hosts. It
// uses the parser of golang.org/x/crypto/ssh. The function New of
// ssh/knownhosts opens its files with the package os, which an applet must
// not do (D23), so the search is here.

// errHostKey is the error of a server whose key was not accepted. The
// messages are written before it.
var errHostKey = errors.New("Host key verification failed.") //nolint:staticcheck // the text of OpenSSH

// maxKnownHosts is the largest file known_hosts, in bytes.
const maxKnownHosts = 64 << 20

// knownKey is one line of a file known_hosts that names a host.
type knownKey struct {
	file string
	line int
	key  ssh.PublicKey
	// marker is "", "cert-authority" or "revoked".
	marker string
}

// hostKeys checks the key of one server.
type hostKeys struct {
	c   *client
	ctx context.Context
	// name is the name of the server in the files, such as "h" or
	// "[h]:2222", and plain is the name without a port.
	name, plain string
	files       []string
	// keys holds the lines for name, and others those for plain when the
	// port is not 22.
	keys, others []knownKey
	// accepted is the key that the user or a file accepted, so that a new
	// exchange of keys with the same key asks nothing.
	accepted []byte
}

// lookup returns the lines of data that name the host name.
func lookup(file string, data []byte, name string) []knownKey {
	var keys []knownKey
	line := 0
	for len(data) > 0 {
		var text []byte
		text, data, _ = bytes.Cut(data, []byte("\n"))
		line++
		// One line at a time, so that a wrong line hides no other.
		marker, hosts, key, _, _, err := ssh.ParseKnownHosts(append(bytes.Clone(text), '\n'))
		if err != nil || marker != "" && marker != "revoked" && marker != "cert-authority" {
			continue
		}
		if hostListed(name, hosts) {
			keys = append(keys, knownKey{file: file, line: line, key: key, marker: marker})
		}
	}
	return keys
}

// hostListed reports whether the names hosts of a line name the host name.
func hostListed(name string, hosts []string) bool {
	name = strings.ToLower(name)
	if len(hosts) == 1 && strings.HasPrefix(hosts[0], "|") {
		return hashedHost(name, hosts[0])
	}
	list := make([]string, len(hosts))
	for i, h := range hosts {
		list[i] = strings.ToLower(h)
	}
	return sshconf.MatchWords(name, list) == sshconf.Matched
}

// hashedHost reports whether the entry "|1|SALT|HASH" is the host name.
func hashedHost(name, entry string) bool {
	parts := strings.Split(entry, "|")
	if len(parts) != 4 || parts[1] != "1" {
		return false
	}
	salt, err := base64.StdEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := base64.StdEncoding.DecodeString(parts[3])
	if err != nil {
		return false
	}
	m := hmac.New(sha1.New, salt)
	_, _ = io.WriteString(m, name)
	return hmac.Equal(m.Sum(nil), want)
}

// newHostKeys reads the files known_hosts for the server of c.
func newHostKeys(ctx context.Context, c *client) (*hostKeys, error) {
	h := &hostKeys{c: c, ctx: ctx, plain: strings.ToLower(c.host), name: strings.ToLower(c.host)}
	if a := c.conf.get("hostkeyalias", ""); a != "" {
		h.plain, h.name = strings.ToLower(a), strings.ToLower(a)
	} else if c.port != 22 {
		h.name = "[" + h.plain + "]:" + strconv.Itoa(c.port)
	}
	user := c.conf.all["userknownhostsfile"]
	if user == nil {
		user = []string{"~/.ssh/known_hosts", "~/.ssh/known_hosts2"}
	}
	system := c.conf.all["globalknownhostsfile"]
	if system == nil {
		system = []string{"/etc/ssh/ssh_known_hosts", "/etc/ssh/ssh_known_hosts2"}
	}
	for i, f := range slices.Concat(user, system) {
		if strings.EqualFold(f, "none") {
			continue
		}
		p, err := c.conf.file(f, c.host)
		if err != nil {
			return nil, err
		}
		if i < len(user) {
			h.files = append(h.files, p)
		}
		data, err := sshconf.ReadFile(c.inv, p, maxKnownHosts)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				// A file that cannot be read can hold a revoked key.
				c.warnf("%s: %s", p, applet.ErrorText(err))
			}
			continue
		}
		h.keys = append(h.keys, lookup(p, data, h.name)...)
		if h.name != h.plain {
			h.others = append(h.others, lookup(p, data, h.plain)...)
		}
	}
	return h, nil
}

// algorithms returns the algorithms of the key of the server to ask for.
// Those of the keys that the files hold come first, so that a server with
// more than one key gives the one that is known.
func (h *hostKeys) algorithms() []string {
	all := sshconf.Algorithms(sshconf.HostKeys, h.c.conf.get("hostkeyalgorithms", ""))
	var types []string
	authority := false
	for _, k := range append(slices.Clone(h.keys), h.others...) {
		switch k.marker {
		case "":
			types = append(types, k.key.Type())
		case "cert-authority":
			authority = true
		}
	}
	var certs, first, last []string
	for _, a := range all {
		switch {
		case strings.Contains(a, "-cert-v01@"):
			// A certificate helps only when a file names its authority.
			if authority {
				certs = append(certs, a)
			}
		case slices.Contains(types, a), strings.HasPrefix(a, "rsa-sha2-") && slices.Contains(types, ssh.KeyAlgoRSA):
			first = append(first, a)
		default:
			last = append(last, a)
		}
	}
	return slices.Concat(certs, first, last)
}

// banner writes the frame of a warning.
func (h *hostKeys) banner(text string) {
	line := strings.Repeat("@", 59)
	h.c.errorf("%s\n%s\n%s", line, text, line)
}

// check is the callback of the key of the server. It accepts a key only
// when a file holds it, or when it is new and the user or the
// configuration accepts it. A changed key is always refused.
func (h *hostKeys) check(_ string, _ net.Addr, key ssh.PublicKey) error {
	h.c.debugf("Server host key: %s %s", key.Type(), ssh.FingerprintSHA256(key))
	blob := key.Marshal()
	if h.accepted != nil && bytes.Equal(h.accepted, blob) {
		return nil
	}
	if err := h.decide(key); err != nil {
		return err
	}
	h.accepted = blob
	return nil
}

// decide decides on a key that the connection did not see before.
func (h *hostKeys) decide(key ssh.PublicKey) error {
	name := sshconf.KeyName(key)
	for _, k := range slices.Concat(h.keys, h.others) {
		if k.marker == "revoked" && revokes(k.key, key) {
			h.banner("@       WARNING: REVOKED HOST KEY DETECTED!               @")
			h.c.errorf("The %s host key for %s is marked as revoked.\n"+
				"This could mean that a stolen key is being used to\nimpersonate this host.", name, h.name)
			return errHostKey
		}
	}
	if v := h.c.conf.get("revokedhostkeys", "none"); !strings.EqualFold(v, "none") {
		keys := []ssh.PublicKey{key}
		if cert, ok := key.(*ssh.Certificate); ok {
			keys = append(keys, cert.Key, cert.SignatureKey)
		}
		p, err := h.c.conf.file(v, h.c.host)
		revoked, why := true, "RevokedHostKeys is not a valid path"
		if err == nil {
			revoked, why = sshconf.Revoked(h.c.inv, p, keys...)
		}
		if revoked {
			h.c.errorf("Host key %s %s revoked by file %s: %s", name, ssh.FingerprintSHA256(key), v, why)
			return errHostKey
		}
	}
	if min := h.c.conf.number("requiredrsasize", minRSA); rsaBits(key) > 0 && rsaBits(key) < min {
		h.c.errorf("Host key of %s is an RSA key of %d bits, which is too short", h.name, rsaBits(key))
		return errHostKey
	}
	if cert, ok := key.(*ssh.Certificate); ok {
		if h.trusted(cert) {
			return nil
		}
		// The key inside the certificate can be known by itself.
		key, name = cert.Key, sshconf.KeyName(cert.Key)
	}
	var offending *knownKey
	for i, k := range h.keys {
		if k.marker != "" {
			continue
		}
		if equalKeys(k.key, key) {
			h.c.debugf("Host '%s' is known and matches the %s host key.", h.name, name)
			h.c.debugf("Found key in %s:%d", k.file, k.line)
			return nil
		}
		if offending == nil || k.key.Type() == key.Type() && offending.key.Type() != key.Type() {
			offending = &h.keys[i]
		}
	}
	if offending != nil {
		h.changed(key, offending)
		return errHostKey
	}
	for _, k := range h.others {
		if k.marker == "" && equalKeys(k.key, key) {
			h.c.debugf("found matching key w/out port")
			return nil
		}
	}
	return h.unknown(key, name)
}

// revokes reports whether the revoked key k is the key key, or the key or
// the authority of the certificate key.
func revokes(k, key ssh.PublicKey) bool {
	if equalKeys(k, key) {
		return true
	}
	cert, ok := key.(*ssh.Certificate)
	return ok && (equalKeys(k, cert.Key) || equalKeys(k, cert.SignatureKey))
}

// equalKeys reports whether a and b are the same key.
func equalKeys(a, b ssh.PublicKey) bool {
	return bytes.Equal(a.Marshal(), b.Marshal())
}

// trusted reports whether an authority of the files signed cert for the
// server.
func (h *hostKeys) trusted(cert *ssh.Certificate) bool {
	now := h.c.inv.Now()
	checker := &ssh.CertChecker{
		Clock: h.c.inv.Now,
		IsHostAuthority: func(auth ssh.PublicKey, _ string) bool {
			return slices.ContainsFunc(h.keys, func(k knownKey) bool {
				return k.marker == "cert-authority" && equalKeys(k.key, auth)
			})
		},
	}
	// CheckHostKey takes the name of the server from an address.
	err := checker.CheckHostKey(net.JoinHostPort(h.plain, strconv.Itoa(h.c.port)), nil, cert)
	h.c.debugf("host certificate %q at %s: %v", cert.KeyId, now.In(h.c.inv.Zone()).Format("2006-01-02T15:04:05"), err)
	return err == nil
}

// changed writes the warning of a key that is not the one that the files
// hold.
func (h *hostKeys) changed(key ssh.PublicKey, old *knownKey) {
	h.banner("@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @")
	file := old.file
	if len(h.files) > 0 {
		file = h.files[0]
	}
	h.c.errorf("IT IS POSSIBLE THAT SOMEONE IS DOING SOMETHING NASTY!\n"+
		"Someone could be eavesdropping on you right now (man-in-the-middle attack)!\n"+
		"It is also possible that a host key has just been changed.\n"+
		"The fingerprint for the %s key sent by the remote host is\n%s.\n"+
		"Please contact your system administrator.\n"+
		"Add correct host key in %s to get rid of this message.\n"+
		"Offending %s key in %s:%d",
		sshconf.KeyName(key), ssh.FingerprintSHA256(key), file, sshconf.KeyName(old.key), old.file, old.line)
	h.c.errorf("Host key for %s has changed and you have requested strict checking.", h.name)
}

// unknown decides on a key of a server that no file names.
func (h *hostKeys) unknown(key ssh.PublicKey, name string) error {
	switch strings.ToLower(h.c.conf.get("stricthostkeychecking", "ask")) {
	case "yes", "true":
		h.c.errorf("No %s host key is known for %s and you have requested strict checking.", name, h.name)
		return errHostKey
	case "ask":
		if err := h.ask(key, name); err != nil {
			return err
		}
	}
	h.add(key, name)
	return nil
}

// ask asks the user about a new key.
func (h *hostKeys) ask(key ssh.PublicKey, name string) error {
	print := ssh.FingerprintSHA256(key)
	addr := h.c.addr
	if h.c.port != 22 {
		addr = "[" + addr + "]:" + strconv.Itoa(h.c.port)
	}
	who := fmt.Sprintf("%s (%s)", h.name, addr)
	if h.c.addr == "" {
		who = fmt.Sprintf("%s (<no hostip for proxy command>)", h.name)
	}
	prompt := fmt.Sprintf("The authenticity of host '%s' can't be established.\n%s key fingerprint is %s.\n"+
		"This key is not known by any other names.\n"+
		"Are you sure you want to continue connecting (yes/no/[fingerprint])? ", who, name, print)
	for range maxAsk {
		ans, err := h.c.prompt(h.ctx, prompt, true)
		if err != nil {
			return errHostKey
		}
		switch a := strings.TrimSpace(string(ans)); {
		case strings.EqualFold(a, "yes"), a == print:
			return nil
		case a == "", strings.EqualFold(a, "no"):
			return errHostKey
		}
		prompt = "Please type 'yes', 'no' or the fingerprint: "
	}
	return errHostKey
}

// maxAsk is how often ask asks again after a wrong answer.
const maxAsk = 16

// add writes a new key to the first file of the user.
func (h *hostKeys) add(key ssh.PublicKey, name string) {
	if len(h.files) == 0 {
		return
	}
	file := h.files[0]
	entry := h.name
	if h.c.conf.yes("hashknownhosts", false) {
		entry = knownhosts.HashHostname(entry)
	}
	line := entry + " " + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))) + "\n"
	if err := h.append(file, line); err != nil {
		h.c.errorf("Failed to add the host to the list of known hosts (%s).", file)
		return
	}
	h.c.warnf("Warning: Permanently added '%s' (%s) to the list of known hosts.", h.name, name)
}

// append adds line at the end of the file p, and makes the folder ~/.ssh
// when it is not there.
func (h *hostKeys) append(p, line string) error {
	inv := h.c.inv
	if dir := path.Dir(p); dir == h.c.conf.home+"/.ssh" {
		if _, err := inv.Stat(dir); errors.Is(err, fs.ErrNotExist) {
			fsys, name, err := inv.Resolve(dir)
			if err != nil {
				return err
			}
			if err := vfs.Mkdir(fsys, name, 0o700); err != nil {
				return err
			}
		}
	}
	// A last line without a newline would join the new one.
	if data, err := sshconf.ReadFile(inv, p, maxKnownHosts); err == nil && len(data) > 0 && data[len(data)-1] != '\n' {
		line = "\n" + line
	}
	f, err := inv.OpenFile(p, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, line)
	return errors.Join(err, f.Close())
}
