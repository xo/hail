package sshkey

import (
	"bufio"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"

	"golang.org/x/crypto/ssh"
)

// Marker is the marker at the start of a line of known_hosts.
type Marker int

// The markers.
const (
	MarkNone Marker = iota
	// MarkCA is @cert-authority: the key signs the certificates of hosts.
	MarkCA
	// MarkRevoked is @revoked: the key must not be used.
	MarkRevoked
)

// LineStatus says what a line of known_hosts is.
type LineStatus int

// The kinds of lines.
const (
	// LineOther is a good line of another host, or of any host when the
	// query names none.
	LineOther LineStatus = iota
	// LineMatched is a good line of the host of the query.
	LineMatched
	// LineComment is an empty line or a comment.
	LineComment
	// LineInvalid is a line that is no line of known_hosts.
	LineInvalid
)

// HostLine is a line of known_hosts.
type HostLine struct {
	// Number is the number of the line, from 1.
	Number int
	// Text is the whole line without its newline.
	Text   string
	Status LineStatus
	Marker Marker
	// Hosts is the list of names, or a hashed name.
	Hosts string
	// KeyText is the text after the names: the key and its comment.
	KeyText string
	// Key and Comment are set when the query asks for the key.
	Key     ssh.PublicKey
	Comment string
	// MatchedHost and MatchedIP say which part of the query matched.
	MatchedHost, MatchedIP bool
}

// HostQuery says which lines ReadKnownHosts gives.
type HostQuery struct {
	// Host is the name to find, as HostPort gives it, or "" for none.
	Host string
	// IP is the address to find beside Host, or "" for none.
	IP string
	// OnlyMatched leaves out the lines that do not match. A line that
	// does not match is then not read further, as in OpenSSH.
	OnlyMatched bool
	// ParseKey reads the key of each line.
	ParseKey bool
	// Name is the name of the file in the messages for Log.
	Name string
	// Log gets the messages of -v, or is nil.
	Log *Log
}

// ReadKnownHosts reads the file known_hosts r and calls f with each line
// that the query q asks for, in the order of the file. An error of f ends
// it.
func ReadKnownHosts(r io.Reader, q HostQuery, f func(*HostLine) error) error {
	return EachLine(r, func(n int, line string) error {
		l, ok := parseHostLine(n, line, &q)
		if !ok {
			return nil
		}
		return f(l)
	})
}

// EachLine calls f with each line of r without its newline, and with its
// number from 1. It fails with ErrFormat at a line that is longer than
// MaxLine. An error of f ends it.
func EachLine(r io.Reader, f func(n int, line string) error) error {
	br := bufio.NewReader(r)
	for n := 1; ; n++ {
		var line []byte
		for {
			part, err := br.ReadSlice('\n')
			if len(line)+len(part) > MaxLine {
				return ErrFormat
			}
			line = append(line, part...)
			if errors.Is(err, bufio.ErrBufferFull) {
				continue
			}
			if err != nil && !errors.Is(err, io.EOF) {
				return fmt.Errorf("reading a line: %w", err)
			}
			if err != nil && len(line) == 0 {
				return nil
			}
			break
		}
		if err := f(n, strings.TrimSuffix(string(line), "\n")); err != nil {
			return err
		}
	}
}

// parseHostLine reads the line text with the number n. ok is false when the
// query q does not ask for the line.
func parseHostLine(n int, text string, q *HostQuery) (l *HostLine, ok bool) {
	l = &HostLine{Number: n, Text: text}
	rest := strings.TrimLeft(text, " \t")
	if rest == "" || rest[0] == '#' {
		l.Status = LineComment
		return l, !q.OnlyMatched
	}
	invalid := func() (*HostLine, bool) {
		l.Status, l.Key = LineInvalid, nil
		return l, true
	}
	l.Marker, rest, ok = parseMarker(rest)
	if !ok {
		q.Log.Verbosef("hostkeys_foreach_file: invalid marker at %s:%d", q.Name, n)
		l.Status = LineInvalid
		return l, !q.OnlyMatched
	}
	i := strings.IndexAny(rest, " \t")
	if i < 0 {
		q.Log.Verbosef("hostkeys_foreach_file: truncated line at %s:%d", q.Name, n)
		l.Status = LineInvalid
		return l, !q.OnlyMatched
	}
	l.Hosts, rest = rest[:i], strings.TrimLeft(rest[i:], " \t")
	if q.Host != "" {
		var err error
		if l.MatchedHost, err = MatchKnownHost(q.Host, l.Hosts); err != nil {
			return invalid()
		}
		if q.IP != "" {
			if l.MatchedIP, err = MatchKnownHost(q.IP, l.Hosts); err != nil {
				return invalid()
			}
		}
		if l.MatchedHost || l.MatchedIP {
			l.Status = LineMatched
		} else if q.OnlyMatched {
			return l, false
		}
	}
	if rest == "" || rest[0] == '#' {
		return invalid()
	}
	l.KeyText = rest
	if q.ParseKey {
		k, comment, err := ParsePublic(rest)
		if err != nil {
			return invalid()
		}
		l.Key, l.Comment = k, comment
		return l, true
	}
	typ, data := cutSpace(rest)
	if _, known := lookup(typ); !known || data == "" || data[0] == '#' {
		return invalid()
	}
	return l, true
}

// parseMarker reads the marker at the start of s. ok is false for a marker
// that OpenSSH does not have, or for two markers.
func parseMarker(s string) (m Marker, rest string, ok bool) {
	if s[0] != '@' {
		return MarkNone, s, true
	}
	i := strings.IndexByte(s, ' ')
	if i < 0 {
		i = strings.IndexByte(s, '\t')
	}
	if i < 0 {
		return MarkNone, s, false
	}
	switch s[:i] {
	case "@cert-authority":
		m = MarkCA
	case "@revoked":
		m = MarkRevoked
	default:
		return MarkNone, s, false
	}
	rest = strings.TrimLeft(s[i:], " \t")
	return m, rest, rest == "" || rest[0] != '@'
}

// hashMagic starts a hashed name, and hashDelim ends its salt.
const (
	hashMagic = "|1|"
	hashDelim = "|"
)

// MatchKnownHost reports whether the name host matches the names hosts of a
// line of known_hosts: a list of patterns, or a hashed name. It fails with
// ErrFormat for a hashed name that is damaged.
func MatchKnownHost(host, hosts string) (bool, error) {
	if !strings.HasPrefix(hosts, hashDelim) {
		return MatchHostName(host, hosts), nil
	}
	s, ok := strings.CutPrefix(hosts, hashMagic)
	salt64, _, found := strings.Cut(s, hashDelim)
	if !ok || !found || len(salt64) > 1024 {
		return false, ErrFormat
	}
	salt, err := base64.StdEncoding.DecodeString(salt64)
	if err != nil || len(salt) != sha1.Size {
		return false, ErrFormat
	}
	return hmac.Equal([]byte(hashHost(host, salt)), []byte(hosts)), nil
}

// HashHost returns the hashed form of the name host, with a new random
// salt, as HashKnownHosts of ssh and ssh-keygen -H write it: "|1|SALT|HASH".
// The caller gives the name in lower case.
func HashHost(host string) (string, error) {
	salt := make([]byte, sha1.Size)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("reading random bytes: %w", err)
	}
	return hashHost(host, salt), nil
}

// hashHost returns the hashed form of the name host with the salt salt.
func hashHost(host string, salt []byte) string {
	h := hmac.New(sha1.New, salt)
	_, _ = io.WriteString(h, host)
	return hashMagic + base64.StdEncoding.EncodeToString(salt) + hashDelim + base64.StdEncoding.EncodeToString(h.Sum(nil))
}

// HostPort returns the name that known_hosts holds for a host and a port:
// the host alone for the port 22 and 0, and "[host]:port" for another.
func HostPort(host string, port int) string {
	if port == 0 || port == 22 {
		return host
	}
	return fmt.Sprintf("[%s]:%d", host, port)
}

// FormatHostLine returns the lines of known_hosts for the key k of the host
// host, with a newline at the end of each. ip is the address of the host,
// or "". With hashed, each name is hashed and has a line of its own.
func FormatHostLine(host, ip string, k ssh.PublicKey, hashed bool) (string, error) {
	host = toLower(host)
	if !hashed {
		if ip != "" {
			host += "," + ip
		}
		return host + " " + Text(k) + "\n", nil
	}
	out := ""
	for _, name := range []string{host, ip} {
		if name == "" {
			continue
		}
		h, err := HashHost(name)
		if err != nil {
			return "", err
		}
		out += h + " " + Text(k) + "\n"
	}
	return out, nil
}

// HostStatus is the answer of CheckHostKey.
type HostStatus int

// The answers about the key of a host.
const (
	// HostNew says that the file has no key of the host.
	HostNew HostStatus = iota
	// HostOK says that the file has the key, or the authority that signed
	// the certificate.
	HostOK
	// HostChanged says that the file has another key of the host. An
	// attacker may stand in for the host.
	HostChanged
	// HostRevoked says that the key is revoked.
	HostRevoked
)

// CheckHostKey looks for the key k of a host in lines, which are the
// matched lines of the host with their keys. It returns the answer and the
// line that gave it. The caller checks the certificate itself with
// CheckAuthority. HostChanged also comes for a key of another type, as in
// OpenSSH, where the caller asks for the types that the file has first.
func CheckHostKey(lines []*HostLine, k ssh.PublicKey) (HostStatus, *HostLine) {
	cert, isCert := k.(*ssh.Certificate)
	for _, l := range lines {
		if l.Marker != MarkRevoked || l.Key == nil {
			continue
		}
		if EqualPublic(k, l.Key) || isCert && EqualPublic(cert.SignatureKey, l.Key) {
			return HostRevoked, l
		}
	}
	st, found := HostNew, (*HostLine)(nil)
	for _, l := range lines {
		switch {
		case l.Key == nil:
		case isCert:
			if l.Marker == MarkCA && EqualPublic(cert.SignatureKey, l.Key) {
				return HostOK, l
			}
		case l.Marker != MarkNone:
		case Equal(k, l.Key):
			return HostOK, l
		default:
			st, found = HostChanged, l
		}
	}
	return st, found
}
