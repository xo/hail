package sshkeygen

import (
	"errors"
	"io"
	"slices"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/xo/hail/applets/internal/sshkey"
	"github.com/xo/hail/vfs"
)

// statusNotFound is the status of -Y match-principals without a match,
// which is the low byte of the number of the error in ssh-keygen.
const statusNotFound = 210

// signOptions holds the options -O of an operation of -Y.
type signOptions struct {
	hash     string
	time     uint64
	printKey bool
}

// signature does the operation op of the flag -Y.
func (k *keygen) signature(op string, args []string) error {
	few := func(text string) error {
		k.log.Errorf("Too few arguments for %s", text)
		return status(1)
	}
	noNamespace := k.principals == nil || *k.principals == ""
	switch {
	case strings.HasPrefix(op, "find-principals"):
		switch {
		case k.caKey == nil:
			return few("find-principals:missing signature file")
		case !k.haveFile:
			return few("find-principals:missing allowed keys file")
		}
		return k.findPrincipals()
	case strings.HasPrefix(op, "match-principals"):
		switch {
		case !k.haveFile:
			return few("match-principals:missing allowed keys file")
		case k.keyID == nil:
			return few("match-principals: missing principal ID")
		}
		return k.matchPrincipals()
	case strings.HasPrefix(op, "sign"):
		switch {
		case noNamespace:
			return few("sign: missing namespace")
		case !k.haveFile:
			return few("sign: missing key")
		}
		return k.signFiles(args)
	case strings.HasPrefix(op, "check-novalidate"):
		switch {
		case noNamespace:
			return few("check-novalidate: missing namespace")
		case k.caKey == nil:
			return few("check-novalidate: missing signature file")
		}
		return k.verify(false)
	case strings.HasPrefix(op, "verify"):
		switch {
		case noNamespace:
			return few("verify: missing namespace")
		case k.caKey == nil:
			return few("verify: missing signature file")
		case !k.haveFile:
			return few("sign: missing allowed keys file")
		case k.keyID == nil:
			return few("verify: missing principal identity")
		}
		return k.verify(true)
	}
	k.log.Errorf("Unsupported operation for -Y: \"%s\"", op)
	return k.usage()
}

// signOptions reads the options -O. allowed holds the names of those that
// the operation takes.
func (k *keygen) signOptions(allowed ...string) (signOptions, error) {
	o := signOptions{hash: sshkey.DefaultSigHash, time: uint64(max(k.inv.Now().Unix(), 0))}
	for _, s := range k.options {
		name, v, _ := strings.Cut(s, "=")
		name = strings.ToLower(name)
		if !slices.Contains(allowed, name) || name == "print-pubkey" && len(s) != len(name) || name != "print-pubkey" && len(s) == len(name) {
			k.log.Errorf("Invalid option \"%s\"", s)
			return o, status(255)
		}
		switch name {
		case "hashalg":
			o.hash = v
		case "verify-time":
			t, ok := sshkey.ParseTime(v, k.zone())
			if !ok || t == 0 {
				k.log.Errorf("Invalid \"verify-time\" option")
				return o, status(255)
			}
			o.time = t
		case "print-pubkey":
			o.printKey = true
		}
	}
	return o, nil
}

// signFiles signs each file of files, or the standard input.
func (k *keygen) signFiles(files []string) error {
	if len(files) > 1 && slices.Contains(files, "-") {
		return k.fatalf("Cannot sign mix of paths and standard input")
	}
	o, err := k.signOptions("hashalg")
	if err != nil {
		return err
	}
	pub, _, err := k.loadPublic(k.file)
	if err != nil {
		return k.fatalf("Couldn't load public key %s: %s", k.file, sshkey.ErrorText(err))
	}
	sign, done, err := k.agentSigner(pub)
	defer done()
	if err != nil {
		return err
	}
	if sign == nil {
		if sign, err = k.fileSigner(pub); err != nil {
			return err
		}
	}
	if len(files) == 0 {
		return k.signOne(pub, sign, "(stdin)", k.inv.Stdin, o.hash)
	}
	for _, name := range files {
		if name == "-" {
			return k.signOne(pub, sign, name, k.inv.Stdin, o.hash)
		}
		f, err := k.inv.Open(name)
		if err != nil {
			return k.fatalf("Cannot open %s for signing: %s", name, sshkey.ErrorText(err))
		}
		err = k.signOne(pub, sign, name, f, o.hash)
		_ = f.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// agentSigner returns the signer of the key pub in the agent, or nil when
// there is no agent or it does not have the key. With -U, the agent must
// have it.
func (k *keygen) agentSigner(pub ssh.PublicKey) (sshkey.SignFunc, func(), error) {
	done := func() {}
	a, err := sshkey.DialAgent(k.ctx, k.inv)
	if err != nil {
		if k.useAgent {
			return nil, done, k.fatalf("Couldn't get agent socket")
		}
		return nil, done, nil
	}
	done = func() { _ = a.Close() }
	keys, err := a.List()
	if err == nil && slices.ContainsFunc(keys, func(e sshkey.AgentKey) bool { return sshkey.Equal(e.Key, pub) }) {
		return a.SignFunc(pub), done, nil
	}
	if k.useAgent {
		return nil, done, k.fatalf("Couldn't find key in agent")
	}
	return nil, done, nil
}

// fileSigner returns the signer of the key pub from the file of its private
// key, which can be beside the file of the public key or the certificate.
func (k *keygen) fileSigner(pub ssh.PublicKey) (sshkey.SignFunc, error) {
	p, public := k.file, false
	for _, suffix := range []string{"-cert.pub", ".pub"} {
		if s, ok := strings.CutSuffix(p, suffix); ok && s != "" {
			p, public = s, true
			break
		}
	}
	if public && !k.exists(p) {
		return nil, k.fatalf("No private key found for public key \"%s\"", k.file)
	}
	key, pass, err := k.unlock(p, "Enter passphrase for \""+p+"\": ", nil)
	clear(pass)
	if err != nil {
		if errors.Is(err, sshkey.ErrPassphrase) {
			return nil, k.fatalf("Load key \"%s\": %s", p, sshkey.ErrorText(err))
		}
		return nil, k.fatalf("No private key found for \"%s\"", p)
	}
	if !sshkey.EqualPublic(pub, key.Public()) {
		return nil, k.fatalf("Public key %s doesn't match private %s", k.file, p)
	}
	s, err := key.Signer()
	if err != nil {
		return nil, k.fatalf("Load key \"%s\": %s", p, sshkey.ErrorText(err))
	}
	return sshkey.SignWith(s), nil
}

// signOne signs the content of r, the file name, and writes the signature
// to the file name.sig, or to the standard output for the standard input.
func (k *keygen) signOne(pub ssh.PublicKey, sign sshkey.SignFunc, name string, r io.Reader, hash string) error {
	stdin := name == "(stdin)" || name == "-"
	note := func(s string) {
		if !k.quiet {
			_, _ = io.WriteString(k.inv.Stderr, s+"\n")
		}
	}
	if stdin {
		note("Signing data on standard input")
	} else {
		note("Signing file " + name)
	}
	sig, err := sshkey.SignMessage(pub, sign, r, *k.principals, hash, k.log)
	if err != nil {
		return k.fatalf("Signing %s failed: %s", name, sshkey.ErrorText(err))
	}
	if stdin {
		return k.printf("%s", sig)
	}
	out := name + ".sig"
	if ok, err := k.overwrite(out); err != nil || !ok {
		return err
	}
	f, err := k.inv.OpenFile(out, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
	if err != nil {
		return k.fatalf("Cannot open %s: %s", out, sshkey.ErrorText(err))
	}
	_, err = f.Write(sig)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return k.fatalf("Cannot write to %s: %s", out, sshkey.ErrorText(err))
	}
	note("Write signature to " + out)
	return nil
}

// readSignature reads the signature file of -s. op is the name of the
// function of ssh-keygen in the messages.
func (k *keygen) readSignature(op string) (*sshkey.MessageSignature, error) {
	f, err := k.inv.Open(*k.caKey)
	var data []byte
	if err == nil {
		data, err = sshkey.ReadAll(f)
		_ = f.Close()
	}
	if err != nil {
		k.log.Errorf("Couldn't read signature file: %s", sshkey.ErrorText(err))
		return nil, err
	}
	s, armor, err := sshkey.ParseMessageSignature(data, k.log)
	if armor {
		k.log.Errorf("%s: sshsig_armor: %s", op, sshkey.ErrorText(err))
	}
	return s, err
}

// signers returns the file of allowed signers.
func (k *keygen) signers() *sshkey.AllowedSigners {
	return &sshkey.AllowedSigners{
		Name: k.file, Zone: k.zone(), Log: k.log,
		Open: func() (io.ReadCloser, error) { return k.inv.Open(k.file) },
	}
}

// verify checks the signature of the standard input. With signers, a file
// of allowed signers must allow the key.
func (k *keygen) verify(signers bool) error {
	o, err := k.signOptions("verify-time", "print-pubkey")
	var s *sshkey.MessageSignature
	if err == nil {
		s, err = k.verifyKey(signers, o)
	}
	if err != nil {
		if k.quiet {
			return status(255)
		}
		return first(k.printf("Could not verify signature.\n"), status(255))
	}
	if !k.quiet {
		who := ""
		if signers {
			who = " for " + *k.keyID
		}
		if err := k.printf("Good \"%s\" signature%s with %s key %s\n", *k.principals, who, sshkey.TypeName(s.Key), sshkey.Fingerprint(s.Key, k.hash)); err != nil {
			return err
		}
	}
	if o.printKey {
		return k.printf("%s\n", sshkey.Text(s.Key))
	}
	return nil
}

// verifyKey returns the signature when it is right.
func (k *keygen) verifyKey(signers bool, o signOptions) (*sshkey.MessageSignature, error) {
	s, err := k.readSignature("sig_verify")
	if err != nil {
		return nil, err
	}
	if err := s.Verify(k.inv.Stdin, *k.principals, k.log); err != nil {
		return nil, err
	}
	if !signers {
		return s, nil
	}
	if k.hostName != nil {
		if err := k.checkRevoked(s.Key, *k.hostName); err != nil {
			return nil, err
		}
	}
	return s, k.signers().Check(s.Key, *k.keyID, *k.principals, o.time)
}

// checkRevoked fails when the file p lists the key pub, and when it cannot
// tell.
func (k *keygen) checkRevoked(pub ssh.PublicKey, p string) error {
	f, err := k.inv.Open(p)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	revoked, err := sshkey.CheckRevoked(f, pub)
	if errors.Is(err, sshkey.ErrFeature) {
		k.inv.Errorf("%s is a key revocation list, which this ssh-keygen does not read", p)
	}
	if err != nil {
		return err
	}
	if revoked {
		return status(255)
	}
	return nil
}

// findPrincipals prints the names that the file of allowed signers gives
// the key of a signature.
func (k *keygen) findPrincipals() error {
	o, err := k.signOptions("verify-time")
	names := ""
	if err == nil {
		names, err = k.principalsOf(o)
	}
	if err != nil {
		_, _ = io.WriteString(k.inv.Stderr, "No principal matched.\n")
		return status(255)
	}
	for n := range strings.SplitSeq(names, ",") {
		if n == "" {
			break
		}
		if err := k.printf("%s\n", n); err != nil {
			return err
		}
	}
	return nil
}

// principalsOf returns the names for the signature of -s.
func (k *keygen) principalsOf(o signOptions) (string, error) {
	s, err := k.readSignature("sig_find_principals")
	if err != nil {
		return "", err
	}
	names, err := k.signers().FindPrincipals(s.Key, o.time)
	if err != nil && !errors.Is(err, sshkey.ErrNotFound) {
		k.log.Errorf("sig_find_principals: sshsig_find_principal: %s", sshkey.ErrorText(err))
	}
	return names, err
}

// matchPrincipals prints the names of the lines that match the name of -I.
func (k *keygen) matchPrincipals() error {
	if _, err := k.signOptions(); err != nil {
		return err
	}
	names, err := k.signers().MatchPrincipals(*k.keyID)
	if err != nil {
		_, _ = io.WriteString(k.inv.Stderr, "No principal matched.\n")
		if errors.Is(err, sshkey.ErrNotFound) {
			return status(statusNotFound)
		}
		return status(255)
	}
	return k.printf("%s\n", strings.Join(names, "\n"))
}
