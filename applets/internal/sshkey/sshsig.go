package sshkey

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// The parts of a signature of ssh-keygen -Y, as PROTOCOL.sshsig of OpenSSH
// describes it.
const (
	sigMagic   = "SSHSIG"
	sigVersion = 1
	sigBegin   = "-----BEGIN SSH SIGNATURE-----"
	sigEnd     = "-----END SSH SIGNATURE-----"
)

// DefaultSigHash is the hash of a signature of ssh-keygen -Y sign.
const DefaultSigHash = "sha512"

// SignFunc signs data with the algorithm algorithm, or the default of the
// key when algorithm is "".
type SignFunc func(data []byte, algorithm string) (*ssh.Signature, error)

// SignWith returns a SignFunc of the key s.
func SignWith(s ssh.AlgorithmSigner) SignFunc {
	return func(data []byte, algorithm string) (*ssh.Signature, error) {
		if algorithm == "" {
			algorithm = Plain(s.PublicKey()).Type()
		}
		return s.SignWithAlgorithm(rand.Reader, data, algorithm)
	}
}

// sigHash returns the hash of the content of r with the hash name.
func sigHash(name string, r io.Reader, log *Log) ([]byte, error) {
	h, ok := ParseHash(name)
	if !ok || name != "sha256" && name != "sha512" {
		log.Errorf("sshsig_check_hashalg: unsupported hash algorithm \"%.100s\"", name)
		return nil, ErrSignAlgorithm
	}
	d := h.New()
	if _, err := io.Copy(d, r); err != nil {
		return nil, fmt.Errorf("reading the message: %w", err)
	}
	return d.Sum(nil), nil
}

// sigMessage returns the text that a signature signs.
func sigMessage(namespace, hash string, sum []byte) []byte {
	b := AppendString([]byte(sigMagic), namespace)
	b = AppendString(b, "")
	b = AppendString(b, hash)
	return AppendString(b, sum)
}

// SignMessage signs the content of r for the namespace namespace with the
// key key, whose signatures sign makes, and returns the signature in its
// text form. hash is sha256 or sha512.
func SignMessage(key ssh.PublicKey, sign SignFunc, r io.Reader, namespace, hash string, log *Log) ([]byte, error) {
	sum, err := sigHash(hash, r, log)
	if err != nil {
		log.Errorf("sshsig_sign_fd: hash_file: %s", ErrorText(err))
		return nil, err
	}
	alg := ""
	if KindOf(key) == KindRSA {
		alg = "rsa-sha2-" + strings.TrimPrefix(hash, "sha")
	}
	sig, err := sign(sigMessage(namespace, hash, sum), alg)
	if err != nil {
		log.Errorf("Couldn't sign message: %s", ErrorText(err))
		return nil, err
	}
	b := []byte(sigMagic)
	b = append(b, 0, 0, 0, sigVersion)
	b = AppendString(b, key.Marshal())
	b = AppendString(b, namespace)
	b = AppendString(b, "")
	b = AppendString(b, hash)
	b = AppendString(b, ssh.Marshal(sig))
	return []byte(sigBegin + "\n" + Wrap64(b) + sigEnd + "\n"), nil
}

// MessageSignature is a signature of ssh-keygen -Y.
type MessageSignature struct {
	Key       ssh.PublicKey
	Namespace string
	Hash      string
	Signature *ssh.Signature
}

// ParseMessageSignature reads a signature in its text form. The messages
// for log are those of OpenSSH. armor is true when the text around the
// signature is wrong, and not the signature in it.
func ParseMessageSignature(text []byte, log *Log) (sig *MessageSignature, armor bool, err error) {
	blob, err := dearmor(text, log)
	if err != nil {
		return nil, true, err
	}
	sig, err = parseSignature(blob, log)
	return sig, false, err
}

// dearmor returns the signature in the text text.
func dearmor(text []byte, log *Log) ([]byte, error) {
	fail := func(s string) ([]byte, error) {
		log.Errorf("%s", s)
		return nil, ErrFormat
	}
	body, ok := bytes.CutPrefix(text, []byte(sigBegin))
	if !ok {
		_, err := fail("Couldn't parse signature: missing header")
		if len(text) < len(sigBegin) {
			err = ErrIncomplete
		}
		return nil, err
	}
	if !bytes.HasPrefix(body, []byte("\n")) && !bytes.HasPrefix(body, []byte("\r\n")) {
		return fail("sshsig_dearmor: no header eol")
	}
	_, body, _ = bytes.Cut(body, []byte("\n"))
	end := bytes.Index(body, []byte("\n"+sigEnd))
	if end < 0 {
		return fail("Couldn't parse signature: missing footer")
	}
	blob, err := base64.StdEncoding.DecodeString(string(body[:end]))
	if err != nil {
		return fail("sshsig_dearmor: decode base64: invalid format")
	}
	return blob, nil
}

// parseSignature reads the signature blob.
func parseSignature(blob []byte, log *Log) (*MessageSignature, error) {
	fail := func(format string, args ...any) (*MessageSignature, error) {
		log.Errorf(format, args...)
		return nil, ErrFormat
	}
	blob, ok := bytes.CutPrefix(blob, []byte(sigMagic))
	r := NewReader(blob)
	if v := r.Uint32(); !ok || r.Err() != nil {
		return fail("Couldn't verify signature: invalid format")
	} else if v > sigVersion {
		return fail("Signature version %d is larger than supported version %d", v, sigVersion)
	}
	s := &MessageSignature{}
	var err error
	keyBlob := r.Bytes()
	if r.Err() == nil {
		s.Key, err = ParseBlob(keyBlob)
	}
	s.Namespace = r.String()
	_ = r.Bytes()
	s.Hash = r.String()
	sig := r.Bytes()
	if err == nil {
		err = r.Err()
	}
	if err != nil {
		log.Errorf("sshsig_wrap_verify: parse signature object: %s", ErrorText(err))
		return nil, err
	}
	if len(r.Rest()) != 0 {
		return fail("Signature contains trailing data")
	}
	s.Signature = &ssh.Signature{}
	if err := ssh.Unmarshal(sig, s.Signature); err != nil {
		return fail("sshsig_wrap_verify: parse signature object: invalid format")
	}
	return s, nil
}

// Verify checks that s signs the content of r for the namespace namespace.
func (s *MessageSignature) Verify(r io.Reader, namespace string, log *Log) error {
	sum, err := sigHash(s.Hash, r, log)
	if err != nil {
		log.Errorf("sshsig_verify_fd: hash_file: %s", ErrorText(err))
		return err
	}
	if s.Namespace != namespace {
		log.Errorf("Couldn't verify signature: namespace does not match")
		return ErrSignature
	}
	if KindOf(s.Key) == KindRSA && s.Signature.Format != ssh.KeyAlgoRSASHA256 && s.Signature.Format != ssh.KeyAlgoRSASHA512 {
		log.Errorf("Couldn't verify signature: unsupported RSA signature algorithm %s", s.Signature.Format)
		return ErrSignAlgorithm
	}
	if err := Plain(s.Key).Verify(sigMessage(namespace, s.Hash, sum), s.Signature); err != nil {
		log.Errorf("Signature verification failed: %s", ErrSignature)
		return fmt.Errorf("%w: %w", ErrSignature, err)
	}
	return nil
}

// AllowedSigners is a file of allowed signers of ssh-keygen -Y verify. Its
// lines have the form PRINCIPALS [OPTIONS] KEY.
type AllowedSigners struct {
	// Name is the name of the file in the messages.
	Name string
	// Open opens the file.
	Open func() (io.ReadCloser, error)
	// Zone is the zone of the times in the file and in the messages.
	Zone *time.Location
	Log  *Log
}

// signerLine is a line of a file of allowed signers.
type signerLine struct {
	principals    string
	key           ssh.PublicKey
	ca            bool
	namespaces    string
	hasNamespaces bool
	after, before uint64
}

// errStop ends the lines of a file.
var errStop = errors.New("the lines end")

// each calls f with each line of the file that names the principal
// principal, or with each line when it is "".
func (a *AllowedSigners) each(principal string, f func(n int, l *signerLine) error) error {
	r, err := a.Open()
	if err != nil {
		a.Log.Errorf("Unable to open allowed keys file \"%s\": %s", a.Name, ErrorText(err))
		return err
	}
	defer func() { _ = r.Close() }()
	err = EachLine(r, func(n int, line string) error {
		l, err := a.parse(n, line, principal)
		if err != nil || l == nil {
			return err
		}
		return f(n, l)
	})
	if errors.Is(err, errStop) {
		return nil
	}
	return err
}

// parse reads the line line with the number n. It returns nil for a line
// without an entry, and for one that does not name principal.
func (a *AllowedSigners) parse(n int, line, principal string) (*signerLine, error) {
	fail := func(format string, args ...any) (*signerLine, error) {
		a.Log.Errorf("%s:%d: "+format, append([]any{a.Name, n}, args...)...)
		return nil, ErrFormat
	}
	line = strings.Trim(line, " \t\r\n")
	if line == "" || line[0] == '#' {
		return nil, nil
	}
	names, rest := cutSpace(line)
	if line[0] == '"' {
		var ok bool
		if names, rest, ok = strings.Cut(line[1:], `"`); !ok {
			return fail("invalid line")
		}
		rest = strings.TrimLeft(rest, " \t")
	}
	if rest == "" {
		return fail("invalid line")
	}
	if principal != "" && MatchList(principal, names, false) != 1 {
		return nil, nil
	}
	l := &signerLine{principals: names}
	var err error
	if l.key, _, err = ParsePublic(rest); err == nil {
		return l, nil
	}
	options, rest, ok := CutOptions(rest)
	if !ok {
		return fail("invalid options")
	}
	if rest == "" {
		return fail("missing key")
	}
	if l.key, _, err = ParsePublic(rest); err != nil {
		return fail("invalid key")
	}
	if err := l.parseOptions(options, a.Zone); err != nil {
		return fail("bad options: %s", err)
	}
	return l, nil
}

// parseOptions reads the options s of a line.
func (l *signerLine) parseOptions(s string, loc *time.Location) error {
	r := &optionReader{s: s}
	for more := s != ""; more; {
		switch {
		case r.flag("cert-authority", false) == 1:
			l.ca = true
		case r.match("namespaces"):
			if l.hasNamespaces {
				return errors.New(`multiple "namespaces" clauses`)
			}
			v, err := r.quoted()
			if err != nil {
				return err
			}
			l.namespaces, l.hasNamespaces = v, true
		default:
			for _, f := range []struct {
				name string
				p    *uint64
			}{{"valid-after", &l.after}, {"valid-before", &l.before}} {
				if !r.match(f.name) {
					continue
				}
				if *f.p != 0 {
					return fmt.Errorf("multiple %q clauses", f.name)
				}
				v, err := r.quoted()
				if err != nil {
					return err
				}
				t, ok := ParseTime(v, loc)
				if !ok || t == 0 {
					return fmt.Errorf("invalid %q time", f.name)
				}
				*f.p = t
				break
			}
		}
		var err error
		if more, err = r.next(); err != nil {
			return err
		}
	}
	if l.after != 0 && l.before != 0 && l.before <= l.after {
		return errors.New(`"valid-before" time is before "valid-after"`)
	}
	return nil
}

// check reports whether the line l with the number n allows the key key,
// for the name principal and the namespace namespace at the time now. With
// an empty principal it returns the names that the line allows, and an
// empty namespace is not checked.
func (a *AllowedSigners) check(n int, l *signerLine, key ssh.PublicKey, principal, namespace string, now uint64) (string, bool) {
	fail := func(format string, args ...any) (string, bool) {
		a.Log.Errorf("%s:%d: "+format, append([]any{a.Name, n}, args...)...)
		return "", false
	}
	names := l.principals
	cert, isCert := key.(*ssh.Certificate)
	switch {
	case !l.ca && Equal(l.key, key):
	case l.ca && isCert && EqualPublic(cert.SignatureKey, l.key):
		if principal != "" {
			if err := CheckAuthority(cert, false, false, now, principal); err != nil {
				return fail("certificate not authorized: %s", err)
			}
		} else {
			var found []string
			if CheckAuthority(cert, false, false, now, "") == nil {
				for p := range strings.SplitSeq(names, ",") {
					if p == "" {
						break
					}
					for _, cp := range cert.ValidPrincipals {
						if Match(cp, p) {
							found = append(found, cp)
						}
					}
				}
			}
			if names = strings.Join(found, ","); names == "" {
				return fail("no valid principals found")
			}
		}
	default:
		return "", false
	}
	switch {
	case l.hasNamespaces && namespace != "" && MatchList(namespace, l.namespaces, false) != 1:
		return fail("key is not permitted for use in signature namespace \"%s\"", namespace)
	case l.after != 0 && now < l.after:
		return fail("key is not yet valid: verify time %s < valid-after %s", FormatTime(now, a.Zone), FormatTime(l.after, a.Zone))
	case l.before != 0 && now > l.before:
		return fail("key has expired: verify time %s > valid-before %s", FormatTime(now, a.Zone), FormatTime(l.before, a.Zone))
	}
	return names, true
}

// find returns the names of the first line that allows key.
func (a *AllowedSigners) find(key ssh.PublicKey, principal, namespace string, now uint64) (string, error) {
	names, found := "", false
	err := a.each(principal, func(n int, l *signerLine) error {
		if names, found = a.check(n, l, key, principal, namespace, now); found {
			return errStop
		}
		return nil
	})
	if err == nil && !found {
		return "", ErrNotFound
	}
	return names, err
}

// Check reports whether the file allows the key key to sign for the name
// principal in the namespace namespace at the time now. It returns
// ErrNotFound when no line does.
func (a *AllowedSigners) Check(key ssh.PublicKey, principal, namespace string, now uint64) error {
	_, err := a.find(key, principal, namespace, now)
	return err
}

// FindPrincipals returns the names that the file gives the key key at the
// time now, apart by commas.
func (a *AllowedSigners) FindPrincipals(key ssh.PublicKey, now uint64) (string, error) {
	return a.find(key, "", "", now)
}

// MatchPrincipals returns the lists of names of the lines that match the
// name principal.
func (a *AllowedSigners) MatchPrincipals(principal string) ([]string, error) {
	var out []string
	err := a.each(principal, func(_ int, l *signerLine) error {
		out = append(out, l.principals)
		return nil
	})
	if err == nil && len(out) == 0 {
		err = ErrNotFound
	}
	return out, err
}
