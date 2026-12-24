package ssh

import (
	"bytes"
	"context"
	"crypto/rsa"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sshconf"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// defaultIdentities holds the files of keys that ssh tries without -i.
var defaultIdentities = []string{"~/.ssh/id_rsa", "~/.ssh/id_ecdsa", "~/.ssh/id_ed25519"}

// defaultMethods is the order of the methods without
// PreferredAuthentications. The applet has no GSSAPI and no hostbased.
const defaultMethods = "publickey,keyboard-interactive,password"

// errDenied is the error of a server that refused every method.
var errDenied = errors.New("no method is left")

// authenticator chooses the methods that prove the user to the server.
type authenticator struct {
	c   *client
	ctx context.Context
	// left holds how often each method can still run.
	left map[string]int
	// tried is true after a password was wrong.
	tried bool
	// methods holds what the server last accepted, for the message.
	methods []string
	// done closes the connection to the agent.
	done func()
}

// newAuthenticator returns the authenticator of the client c.
func newAuthenticator(ctx context.Context, c *client) *authenticator {
	n := c.conf.number("numberofpasswordprompts", 3)
	a := &authenticator{c: c, ctx: ctx, left: map[string]int{}, done: func() {}}
	if v := strings.ToLower(c.conf.get("pubkeyauthentication", "yes")); v != "no" && v != "false" {
		a.left["publickey"] = 1
	}
	if c.conf.yes("kbdinteractiveauthentication", true) {
		a.left["keyboard-interactive"] = n
	}
	if c.conf.yes("passwordauthentication", true) {
		a.left["password"] = n
	}
	return a
}

// next returns the next method, as ssh.ClientAuthCallback asks.
func (a *authenticator) next(ac *ssh.ClientAuthContext) (ssh.AuthMethod, error) {
	a.methods = ac.AllowedMethods
	a.c.debugf("Authentications that can continue: %s", strings.Join(ac.AllowedMethods, ","))
	for m := range strings.SplitSeq(a.c.conf.get("preferredauthentications", defaultMethods), ",") {
		if a.left[m] <= 0 || !slices.Contains(ac.AllowedMethods, m) {
			continue
		}
		a.left[m]--
		a.c.debugf("Next authentication method: %s", m)
		switch m {
		case "publickey":
			signers := a.signers()
			if len(signers) == 0 {
				continue
			}
			return ssh.PublicKeys(signers...), nil
		case "keyboard-interactive":
			return ssh.KeyboardInteractive(a.challenge), nil
		case "password":
			// Ask here, so that a prompt that no one answers ends the
			// method and sends nothing.
			if a.tried {
				a.c.warnf("Permission denied, please try again.")
			}
			a.tried = true
			pass, err := a.c.prompt(a.ctx, fmt.Sprintf("%s@%s's password: ", a.c.user, a.c.host), false)
			if err != nil {
				a.left[m] = 0
				continue
			}
			return ssh.Password(string(pass)), nil
		}
	}
	return nil, errDenied
}

// challenge asks the user the questions of the server. The text of a server
// goes to the terminal without its control characters.
func (a *authenticator) challenge(name, instruction string, questions []string, echos []bool) ([]string, error) {
	for _, s := range []string{name, instruction} {
		if s = printable(s); s != "" {
			a.c.warnf("%s", s)
		}
	}
	answers := make([]string, 0, len(questions))
	for i, q := range questions {
		ans, err := a.c.prompt(a.ctx, fmt.Sprintf("(%s@%s) %s", a.c.user, a.c.host, printable(q)), i < len(echos) && echos[i])
		if err != nil {
			a.left["keyboard-interactive"] = 0
			return nil, err
		}
		answers = append(answers, string(ans))
	}
	return answers, nil
}

// printable returns s without the control characters that change a
// terminal. A newline and a tab stay.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' && r != '\n' && r != '\t' || r >= 0x7f && r < 0xa0 {
			return -1
		}
		return r
	}, s)
}

// agentSocket returns the path of the socket of the agent that v names, as
// IdentityAgent and ForwardAgent give it, or "" for none.
func (c *client) agentSocket(v string) string {
	switch {
	case strings.EqualFold(v, "none"):
		return ""
	case v == "" || v == "SSH_AUTH_SOCK":
		return c.inv.Env.Get("SSH_AUTH_SOCK")
	case strings.HasPrefix(v, "$") && !strings.HasPrefix(v, "${"):
		return c.inv.Env.Get(v[1:])
	}
	p, err := c.conf.file(v, c.host)
	if err != nil {
		c.errorf("%s", err)
		return ""
	}
	return p
}

// identity is a key that ssh can offer.
type identity struct {
	signer ssh.Signer
	// name says where the key is from, for the log.
	name string
}

// signers returns the keys to offer, in the order of OpenSSH: the keys of
// the agent that a file also names, then the other keys of the agent, then
// the keys of the files.
func (a *authenticator) signers() []ssh.Signer {
	c := a.c
	fromAgent := a.agentKeys()
	files := c.conf.all["identityfile"]
	explicit := files != nil
	if !explicit {
		files = defaultIdentities
	}
	var named, others, loaded []identity
	used := map[string]bool{}
	for _, f := range files {
		if strings.EqualFold(f, "none") {
			continue
		}
		p, err := c.conf.file(f, c.host)
		if err != nil {
			c.errorf("%s", err)
			continue
		}
		id, pub := a.load(p)
		if pub == nil {
			continue
		}
		blob := string(pub.Marshal())
		if used[blob] {
			continue
		}
		used[blob] = true
		if i := slices.IndexFunc(fromAgent, func(k ssh.Signer) bool { return equalKeys(k.PublicKey(), pub) }); i >= 0 {
			named = append(named, identity{fromAgent[i], p + " agent"})
		} else if id != nil {
			loaded = append(loaded, identity{id, p})
		}
	}
	if !c.conf.yes("identitiesonly", false) {
		for _, k := range fromAgent {
			if !used[string(k.PublicKey().Marshal())] {
				others = append(others, identity{k, "agent"})
			}
		}
	}
	ids := slices.Concat(named, others, loaded)
	ids = append(a.certificates(files, ids), ids...)
	var out []ssh.Signer
	for _, id := range ids {
		s, ok := a.limit(id.signer)
		if !ok {
			c.debugf("Skipping %s key %s: its algorithms are not accepted", id.signer.PublicKey().Type(), id.name)
			continue
		}
		c.debugf("Will attempt key: %s %s %s", id.name, sshconf.KeyName(id.signer.PublicKey()), ssh.FingerprintSHA256(id.signer.PublicKey()))
		out = append(out, s)
	}
	return out
}

// limit gives s only the algorithms of PubkeyAcceptedAlgorithms. ok is
// false when none is left, and for an RSA key that is too short.
func (a *authenticator) limit(s ssh.Signer) (ssh.Signer, bool) {
	key := s.PublicKey()
	if n := rsaBits(key); n > 0 && n < a.c.conf.number("requiredrsasize", minRSA) {
		return nil, false
	}
	spec := a.c.conf.get("pubkeyacceptedalgorithms", "")
	if spec == "" {
		return s, true
	}
	as, ok := s.(ssh.AlgorithmSigner)
	if !ok {
		return nil, false
	}
	keyType := key.Type()
	if cert, ok := key.(*ssh.Certificate); ok {
		keyType = cert.Key.Type()
	}
	var algs []string
	for _, alg := range sshconf.Algorithms(sshconf.PublicKeys, spec) {
		if alg == keyType || keyType == ssh.KeyAlgoRSA && strings.HasPrefix(alg, "rsa-sha2-") {
			algs = append(algs, alg)
		}
	}
	if len(algs) == 0 {
		return nil, false
	}
	ms, err := ssh.NewSignerWithAlgorithms(as, algs)
	return ms, err == nil
}

// rsaBits returns the size of an RSA key, or 0 for another key.
func rsaBits(key ssh.PublicKey) int {
	if cert, ok := key.(*ssh.Certificate); ok {
		key = cert.Key
	}
	ck, ok := key.(ssh.CryptoPublicKey)
	if !ok {
		return 0
	}
	if k, ok := ck.CryptoPublicKey().(*rsa.PublicKey); ok {
		return k.N.BitLen()
	}
	return 0
}

// agentKeys returns the keys of the agent.
func (a *authenticator) agentKeys() []ssh.Signer {
	c := a.c
	p := c.agentSocket(c.conf.get("identityagent", ""))
	if p == "" {
		return nil
	}
	conn, err := c.inv.SocketsOf().Dial(a.ctx, "unix", "", c.inv.Abs(p), 0)
	if err != nil {
		c.debugf("no connection to the agent: %s", applet.ErrorText(err))
		return nil
	}
	a.done = func() { _ = conn.Close() }
	keys, err := agent.NewClient(conn).Signers()
	if err != nil {
		c.debugf("no keys from the agent: %s", err)
		return nil
	}
	return keys
}

// load returns the key in the file at the path p. The signer is nil when
// only the public key is there, which the agent can still hold. When a
// passphrase protects the key, the signer asks for it at its first use.
func (a *authenticator) load(p string) (ssh.Signer, ssh.PublicKey) {
	c := a.c
	pub, _ := sshconf.ReadPublic(c.inv, p+".pub")
	data, err := sshconf.ReadPrivate(c.inv, p, c.conf.uid)
	if err != nil {
		var me *sshconf.ModeError
		if errors.As(err, &me) {
			c.errorf("%sLoad key \"%s\": bad permissions", me.Warning(), p)
		} else if !errors.Is(err, fs.ErrNotExist) {
			c.errorf("Load key \"%s\": %s", p, applet.ErrorText(err))
		}
		return nil, pub
	}
	s, err := sshconf.ParsePrivate(data, nil)
	if err == nil {
		return s, s.PublicKey()
	}
	var missing *ssh.PassphraseMissingError
	if errors.As(err, &missing) {
		if missing.PublicKey != nil {
			pub = missing.PublicKey
		}
		if pub == nil {
			// An old form of a key hides its public key too.
			s, err := a.unlock(p, data)
			if err != nil {
				return nil, nil
			}
			return s, s.PublicKey()
		}
		return &lockedKey{a: a, path: p, data: data, pub: pub}, pub
	}
	// -i can name the file of a public key whose private key the agent
	// holds.
	if key, perr := sshconf.ReadPublic(c.inv, p); perr == nil {
		return nil, key
	}
	if len(data) > 0 {
		c.errorf("Load key \"%s\": invalid format", p)
	}
	return nil, pub
}

// unlock asks for the passphrase of the key data of the file p.
func (a *authenticator) unlock(p string, data []byte) (ssh.Signer, error) {
	prompt := fmt.Sprintf("Enter passphrase for key '%s': ", p)
	for range max(a.c.conf.number("numberofpasswordprompts", 3), 1) {
		s, err := sshconf.ParsePrivate(data, func() ([]byte, error) {
			return a.c.prompt(a.ctx, prompt, false)
		})
		if err == nil {
			return s, nil
		}
		if errors.Is(err, sshconf.ErrKeyForm) {
			a.c.errorf("Load key \"%s\": %v", p, err)
			return nil, err
		}
		if errors.Is(err, errNoPrompt) || a.ctx.Err() != nil || errors.Is(err, io.EOF) {
			return nil, err
		}
		prompt = fmt.Sprintf("Bad passphrase, try again for %s: ", p)
	}
	return nil, fmt.Errorf("reading %s: %w", p, errDenied)
}

// lockedKey is a key that a passphrase protects. It asks for the passphrase
// when the server accepted the key and wants a signature.
type lockedKey struct {
	a      *authenticator
	path   string
	data   []byte
	pub    ssh.PublicKey
	signer ssh.Signer
}

// PublicKey returns the public key.
func (k *lockedKey) PublicKey() ssh.PublicKey {
	return k.pub
}

// Sign signs data with the default algorithm of the key.
func (k *lockedKey) Sign(rand io.Reader, data []byte) (*ssh.Signature, error) {
	return k.SignWithAlgorithm(rand, data, "")
}

// SignWithAlgorithm signs data with algorithm.
func (k *lockedKey) SignWithAlgorithm(rand io.Reader, data []byte, algorithm string) (*ssh.Signature, error) {
	if k.signer == nil {
		s, err := k.a.unlock(k.path, k.data)
		if err != nil {
			return nil, err
		}
		if !equalKeys(s.PublicKey(), k.pub) {
			return nil, fmt.Errorf("the private key %s does not match its public key", k.path)
		}
		k.signer = s
	}
	as, ok := k.signer.(ssh.AlgorithmSigner)
	if !ok || algorithm == "" {
		return k.signer.Sign(rand, data)
	}
	return as.SignWithAlgorithm(rand, data, algorithm)
}

// certificates returns the certificates of the files, each with the key of
// ids that it certifies.
func (a *authenticator) certificates(files []string, ids []identity) []identity {
	c := a.c
	paths := slices.Clone(c.conf.all["certificatefile"])
	for _, f := range files {
		paths = append(paths, f+"-cert.pub")
	}
	var out []identity
	for _, f := range paths {
		p, err := c.conf.file(f, c.host)
		if err != nil {
			continue
		}
		key, err := sshconf.ReadPublic(c.inv, p)
		if err != nil {
			continue
		}
		cert, ok := key.(*ssh.Certificate)
		if !ok {
			continue
		}
		for _, id := range ids {
			if !bytes.Equal(id.signer.PublicKey().Marshal(), cert.Key.Marshal()) {
				continue
			}
			if s, err := ssh.NewCertSigner(cert, id.signer); err == nil {
				out = append(out, identity{s, p})
			}
			break
		}
	}
	return out
}
