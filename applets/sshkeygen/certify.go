package sshkeygen

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/xo/hail/applets/internal/sshkey"
)

// The options of a certificate that are flags.
const (
	x11Forwarding   = "permit-X11-forwarding"
	agentForwarding = "permit-agent-forwarding"
	portForwarding  = "permit-port-forwarding"
	permitPTY       = "permit-pty"
	permitUserRC    = "permit-user-rc"
	noTouch         = "no-touch-required"
	verifyRequired  = "verify-required"
	forceCommand    = "force-command"
	sourceAddress   = "source-address"
)

// setTimes sets the time of validity of a certificate from the flag -V.
func (k *keygen) setTimes(s string) error {
	now := uint64(max(k.inv.Now().Unix(), 0))
	if strings.HasPrefix(s, "+") && !strings.Contains(s, ":") {
		d, ok := sshkey.ParseDuration(s[1:])
		if !ok {
			return k.fatalf("Invalid relative certificate life %s", s)
		}
		// The certificate starts one minute earlier, for a host whose
		// clock is late.
		k.after, k.before = (max(now, 59)-59)/60*60, now+uint64(d)
		return nil
	}
	from, to, ok := strings.Cut(s, ":")
	if !ok || from == "" || to == "" {
		return k.fatalf("Invalid certificate life specification %s", s)
	}
	var err error
	if k.after, err = k.certTime(from, "always", 0, "from", now); err != nil {
		return err
	}
	if k.before, err = k.certTime(to, "forever", sshkey.Forever, "to", now); err != nil {
		return err
	}
	if k.before <= k.after {
		return k.fatalf("Empty certificate validity interval")
	}
	return nil
}

// certTime reads one end of the time of validity: a time relative to now,
// the word word with the value value, a number in hexadecimal, or a time.
func (k *keygen) certTime(s, word string, value uint64, side string, now uint64) (uint64, error) {
	switch {
	case s[0] == '-' || s[0] == '+':
		d, ok := sshkey.ParseDuration(s[1:])
		if !ok {
			return 0, k.fatalf("Invalid relative certificate time %s", s)
		}
		if s[0] == '+' {
			return now + uint64(d), nil
		}
		if uint64(d) > now {
			return 0, k.fatalf("Certificate time %s cannot be represented", s)
		}
		return now - uint64(d), nil
	case s == word:
		return value, nil
	case strings.HasPrefix(s, "0x"):
		n, err := strconv.ParseUint(s[2:], 16, 64)
		if errors.Is(err, strconv.ErrRange) {
			return 0, k.fatalf("parse_hex_u64: Invalid certificate time: Numerical result out of range")
		}
		if err != nil {
			return 0, k.fatalf("Invalid certificate time: not a number")
		}
		return n, nil
	}
	t, ok := sshkey.ParseTime(s, k.zone())
	if !ok {
		return 0, k.fatalf("Invalid %s time \"%s\"", side, s)
	}
	return t, nil
}

// certOptions returns the options of a certificate that the flags -O and
// -h ask for.
func (k *keygen) certOptions() (critical, extensions map[string]string, err error) {
	flags := map[string]bool{}
	if !k.hostCert {
		for _, n := range []string{x11Forwarding, agentForwarding, portForwarding, permitPTY, permitUserRC} {
			flags[n] = true
		}
	}
	critical, extensions = map[string]string{}, map[string]string{}
	verify := false
	for _, o := range k.options {
		low := strings.ToLower(o)
		if v, ok := cutFold(o, "force-command="); ok {
			if v == "" {
				return nil, nil, k.fatalf("Empty force-command option")
			}
			if critical[forceCommand] != "" {
				return nil, nil, k.fatalf("force-command already specified")
			}
			critical[forceCommand] = v
			continue
		}
		if v, ok := cutFold(o, "source-address="); ok {
			if v == "" {
				return nil, nil, k.fatalf("Empty source-address option")
			}
			if critical[sourceAddress] != "" {
				return nil, nil, k.fatalf("source-address already specified")
			}
			if _, err := sshkey.MatchAddrs(netip.Addr{}, v); err != nil {
				k.log.Errorf("%s", err)
				return nil, nil, k.fatalf("Invalid source-address list")
			}
			critical[sourceAddress] = v
			continue
		}
		into := extensions
		v, ok := cutFold(o, "extension:")
		if !ok {
			into = critical
			v, ok = cutFold(o, "critical:")
		}
		if ok {
			name, value, _ := strings.Cut(v, "=")
			if _, twice := into[name]; twice {
				k.inv.Errorf("the option %s is given more than once", name)
				return nil, nil, status(1)
			}
			into[name] = value
			continue
		}
		switch low {
		case "clear":
			clear(flags)
			verify = false
		case "no-x11-forwarding":
			delete(flags, x11Forwarding)
		case "permit-x11-forwarding":
			flags[x11Forwarding] = true
		case "no-agent-forwarding", "no-port-forwarding", "no-pty", "no-user-rc":
			delete(flags, "permit-"+strings.TrimPrefix(low, "no-"))
		case agentForwarding, portForwarding, permitPTY, permitUserRC, noTouch:
			flags[low] = true
		case "touch-required":
			delete(flags, noTouch)
		case verifyRequired, "no-verify-required":
			verify = low == verifyRequired
		default:
			return nil, nil, k.fatalf("Unsupported certificate option \"%s\"", o)
		}
	}
	for n := range flags {
		extensions[n] = ""
	}
	if verify {
		critical[verifyRequired] = ""
	}
	return critical, extensions, nil
}

// authority is the key that signs certificates.
type authority struct {
	key  ssh.PublicKey
	sign sshkey.SignFunc
}

// PublicKey returns the public key.
func (a *authority) PublicKey() ssh.PublicKey { return a.key }

// Sign signs data with the default algorithm of the key.
func (a *authority) Sign(_ io.Reader, data []byte) (*ssh.Signature, error) {
	return a.sign(data, "")
}

// SignWithAlgorithm signs data with the algorithm algorithm.
func (a *authority) SignWithAlgorithm(_ io.Reader, data []byte, algorithm string) (*ssh.Signature, error) {
	return a.sign(data, algorithm)
}

// loadAuthority returns the key of the authority, from its file or from
// the agent with -U. The caller calls done at the end.
func (k *keygen) loadAuthority() (ca *authority, done func(), err error) {
	done = func() {}
	p, err := sshkey.HomePath(k.inv, *k.caKey)
	if err != nil {
		return nil, done, k.fatalf("%s", sshkey.ErrorText(err))
	}
	if !k.useAgent {
		key, err := k.loadKey(p)
		if err != nil {
			return nil, done, err
		}
		s, err := key.Signer()
		if err != nil {
			return nil, done, k.fatalf("Load key \"%s\": %s", p, sshkey.ErrorText(err))
		}
		return &authority{key: s.PublicKey(), sign: sshkey.SignWith(s)}, done, nil
	}
	pub, _, err := k.loadPublic(p)
	if err != nil {
		return nil, done, k.fatalf("Cannot load CA public key %s: %s", p, sshkey.ErrorText(err))
	}
	a, err := sshkey.DialAgent(k.ctx, k.inv)
	if err != nil {
		return nil, done, k.fatalf("Cannot use public key for CA signature: %s", sshkey.ErrorText(err))
	}
	done = func() { _ = a.Close() }
	keys, err := a.List()
	if err == nil && len(keys) == 0 {
		err = sshkey.ErrAgentEmpty
	}
	if err != nil {
		return nil, done, k.fatalf("Retrieve agent key list: %s", sshkey.ErrorText(err))
	}
	if !slices.ContainsFunc(keys, func(e sshkey.AgentKey) bool { return sshkey.Equal(e.Key, pub) }) {
		return nil, done, k.fatalf("CA key %s not found in agent", p)
	}
	return &authority{key: pub, sign: a.SignFunc(pub)}, done, nil
}

// certify signs the public keys in files.
func (k *keygen) certify(files []string) error {
	if k.keyID == nil {
		return k.fatalf("Must specify key id (-I) when certifying")
	}
	if k.principals == nil {
		k.log.Errorf("Warning: certificate will contain no principals (-n)")
	}
	critical, extensions, err := k.certOptions()
	if err != nil {
		return err
	}
	ca, done, err := k.loadAuthority()
	defer done()
	if err != nil {
		return err
	}
	algorithm := ""
	if k.typeName != "" {
		kind, bits, cert := sshkey.ParseKind(k.typeName)
		if cert || kind != sshkey.KindOf(ca.key) {
			return k.fatalf("CA key type %s doesn't match specified %s", ca.key.Type(), k.typeName)
		}
		if bits != 0 && k.typeName != ca.key.Type() {
			return k.fatalf("Couldn't certify key %s: %s", files[0], sshkey.ErrSignAlgorithm)
		}
		if strings.HasPrefix(k.typeName, "rsa-") || k.typeName == ssh.KeyAlgoRSA {
			algorithm = k.typeName
		}
	}
	var names []string
	if k.principals != nil {
		names = strings.Split(*k.principals, ",")
		if slices.Contains(names, "") {
			return k.fatalf("Empty principal name")
		}
		if len(names) > sshkey.MaxPrincipals {
			return k.fatalf("Too many certificate principals specified")
		}
	}
	for _, name := range files {
		c := &ssh.Certificate{
			Serial: k.serial, CertType: ssh.UserCert, KeyId: *k.keyID, ValidPrincipals: names,
			ValidAfter: k.after, ValidBefore: k.before,
			Permissions: ssh.Permissions{CriticalOptions: critical, Extensions: extensions},
		}
		if k.hostCert {
			c.CertType = ssh.HostCert
		}
		if err := k.certifyOne(c, ca, algorithm, name); err != nil {
			return err
		}
		if k.serialNext {
			k.serial++
		}
	}
	return nil
}

// certifyOne signs the public key in the file name as the certificate c.
func (k *keygen) certifyOne(c *ssh.Certificate, ca *authority, algorithm, name string) error {
	p, err := sshkey.HomePath(k.inv, name)
	if err != nil {
		return k.fatalf("%s", sshkey.ErrorText(err))
	}
	pub, comment, err := k.loadPublic(p)
	if err != nil {
		return k.fatalf("load pubkey \"%s\": %s", p, sshkey.ErrorText(err))
	}
	if _, ok := pub.(*ssh.Certificate); ok {
		return k.fatalf("do_ca_sign: key \"%s\" type %s cannot be certified", p, sshkey.TypeName(pub))
	}
	c.Key = pub
	if err := sshkey.SignCert(c, ca, algorithm); err != nil {
		if k.useAgent {
			return k.fatalf("Couldn't certify %s via agent: %s", p, sshkey.ErrorText(err))
		}
		return k.fatalf("Couldn't certify key %s: %s", p, sshkey.ErrorText(err))
	}
	out := strings.TrimSuffix(p, ".pub") + "-cert.pub"
	if err := sshkey.SavePublic(k.inv, out, c, comment); err != nil {
		return k.fatalf("Unable to save public key to %s: %s", k.file, sshkey.ErrorText(err))
	}
	if k.quiet {
		return nil
	}
	who := ""
	if k.principals != nil {
		who = " for " + *k.principals
	}
	k.log.Errorf("Signed %s key %s: id \"%s\" serial %d%s valid %s", sshkey.CertKind(c), out, c.KeyId, c.Serial, who,
		sshkey.FormatValidity(c.ValidAfter, c.ValidBefore, k.zone()))
	return nil
}

// showCerts prints the certificates of a file.
func (k *keygen) showCerts() error {
	if err := k.askFile("Enter file in which the key is"); err != nil {
		return err
	}
	var r io.Reader = k.inv.Stdin
	name := "(stdin)"
	if k.file != "-" {
		name = k.file
		if err := k.input(true); err != nil {
			return err
		}
		f, err := k.inv.Open(k.file)
		if err != nil {
			return k.fatalf("fopen %s: %s", k.file, sshkey.ErrorText(err))
		}
		defer func() { _ = f.Close() }()
		r = f
	}
	found := false
	err := sshkey.EachLine(r, func(n int, line string) error {
		line = strings.TrimLeft(line, " \t")
		if strings.HasPrefix(line, "#") {
			return nil
		}
		pub, _, err := sshkey.ParsePublic(line)
		if err != nil {
			k.log.Errorf("%s:%d: invalid key: %s", name, n, sshkey.ErrorText(err))
			return nil
		}
		c, ok := pub.(*ssh.Certificate)
		if !ok {
			k.log.Errorf("%s:%d is not a certificate", name, n)
			return nil
		}
		found = true
		head := name + ":\n"
		if k.file == "-" || n != 1 {
			head = fmt.Sprintf("%s:%d:\n", name, n)
		}
		return k.printf("%s%s", head, k.certText(c))
	})
	if err != nil {
		return err
	}
	if !found {
		return status(1)
	}
	return nil
}

// certText returns the text of ssh-keygen -L about the certificate c.
func (k *keygen) certText(c *ssh.Certificate) string {
	var b bytes.Buffer
	line := func(format string, args ...any) { fmt.Fprintf(&b, "        "+format+"\n", args...) }
	line("Type: %s %s certificate", c.Type(), sshkey.CertKind(c))
	line("Public key: %s %s", sshkey.TypeName(c), sshkey.Fingerprint(c, k.hash))
	line("Signing CA: %s %s (using %s)", sshkey.TypeName(c.SignatureKey), sshkey.Fingerprint(c.SignatureKey, k.hash), c.Signature.Format)
	line("Key ID: \"%s\"", c.KeyId)
	line("Serial: %d", c.Serial)
	line("Valid: %s", sshkey.FormatValidity(c.ValidAfter, c.ValidBefore, k.zone()))
	if len(c.ValidPrincipals) == 0 {
		line("Principals: (none)")
	} else {
		line("Principals: ")
	}
	for _, p := range c.ValidPrincipals {
		fmt.Fprintf(&b, "                %s\n", p)
	}
	k.optionText(&b, "Critical Options", c.CriticalOptions, true)
	k.optionText(&b, "Extensions", c.Extensions, false)
	return b.String()
}

// optionText writes the options options of a certificate to b.
func (k *keygen) optionText(b *bytes.Buffer, title string, options map[string]string, critical bool) {
	if len(options) == 0 {
		fmt.Fprintf(b, "        %s: (none)\n", title)
		return
	}
	fmt.Fprintf(b, "        %s: \n", title)
	for _, name := range slices.Sorted(maps.Keys(options)) {
		v := options[name]
		text := " UNKNOWN FLAG OPTION"
		flag := false
		switch name {
		case x11Forwarding, agentForwarding, portForwarding, permitPTY, permitUserRC, noTouch:
			flag = !critical
		case verifyRequired:
			flag = critical
		}
		switch {
		case flag && v == "":
			text = ""
		case critical && (name == forceCommand || name == sourceAddress):
			text = " " + v
		case v != "":
			raw := sshkey.AppendString(nil, v)
			text = fmt.Sprintf(" UNKNOWN OPTION: %s (len %d)", hex.EncodeToString(raw), len(raw))
		}
		fmt.Fprintf(b, "                %s%s\n", name, text)
	}
}
