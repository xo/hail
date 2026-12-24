// Package sshadd is the applet ssh-add, which follows ssh-add of OpenSSH
// 10.6p2 (D47, D51). It gives private keys to the agent that SSH_AUTH_SOCK
// names, lists them, removes them, and locks the agent. The keys, their
// files and the messages for the agent are in the package
// applets/internal/sshkey.
//
// It has no keys of a FIDO device, no PKCS #11 and no constraints on the
// destination.
package sshadd

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"strings"
	"syscall"

	"golang.org/x/crypto/ssh"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sshkey"
)

// SshAdd is the applet ssh-add.
var SshAdd = &applet.Command{Name: "ssh-add", Run: run}

// optstring holds the flags of ssh-add. A letter before ':' takes a value.
const optstring = "vkKlLNPCcdDTxXE:e:h:H:M:m:Qqs:S:t:"

// unsupported holds the flags of ssh-add that the applet does not have.
const unsupported = "KehsS"

// certGrace is the time in seconds that the agent keeps a certificate
// after its end.
const certGrace = 5 * 60

// adder is one run of ssh-add.
type adder struct {
	ctx   context.Context
	inv   *applet.Invocation
	log   *sshkey.Log
	agent *sshkey.Agent

	hash     sshkey.Hash
	limits   sshkey.Constraints
	keyOnly  bool
	certOnly bool
	remove   bool
	quiet    bool
	expired  bool
	// list and lock hold the letter of the flags -l and -L, and of -x and
	// -X.
	list, lock byte
	removeAll  bool
	query      bool
	test       bool
	// pass is the last passphrase that worked, for the next file.
	pass []byte
}

// run runs ssh-add.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	a := &adder{ctx: ctx, inv: inv, log: &sshkey.Log{W: inv.Stderr}, hash: sshkey.SHA256}
	st := a.main()
	clear(a.pass)
	if a.agent != nil {
		_ = a.agent.Close()
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(st)
}

// usage writes the lines of usage of ssh-add 10.6p2 and returns the status
// 1.
func (a *adder) usage() int {
	_, _ = io.WriteString(a.inv.Stderr, `usage: ssh-add [-CcDdKkLlqvXx] [-E fingerprint_hash] [-H hostkey_file]
               [-h destination_constraint] [-S provider] [-t life]
               [file ...]
       ssh-add -s pkcs11 [-Cv] [certificate ...]
       ssh-add -e pkcs11
       ssh-add -T pubkey ...
`)
	return 1
}

// writeHelp writes the help of the applet to w.
func writeHelp(w io.Writer) {
	_, _ = io.WriteString(w, `Usage: ssh-add [FLAG]... [FILE]...
Give the private keys in FILE... to the agent that SSH_AUTH_SOCK names. With
no FILE, take the keys in ~/.ssh with the usual names. The file - is the
standard input.

  -l             list the fingerprints of the keys of the agent
  -L             list the public keys of the agent
  -d             remove the keys of FILE... from the agent
  -D             remove all keys
  -t TIME        let the agent drop the keys after TIME, such as 1h30m
  -c             let the agent ask before each use of the keys
  -x             lock the agent with a password
  -X             unlock the agent
  -k             take only keys, and no certificates
  -C             take only certificates
  -N             take the certificates that have expired too
  -T             test that the agent can use the public keys FILE...
  -Q             list the extensions of the agent
  -E HASH        the hash of fingerprints: sha256 (the default) or md5
  -q             say less
  -v             say more
      --help     show this help
      --version  show the version

The status is 0 when all is well, 1 when a command failed, and 2 when no
agent answers. This ssh-add is an applet of hail. It does not have the flags
-e, -h, -K, -s and -S.
`)
}

// fatalf writes a message and returns the status 255.
func (a *adder) fatalf(format string, args ...any) int {
	a.log.Errorf(format, args...)
	return 255
}

// note writes a line to the standard error.
func (a *adder) note(format string, args ...any) {
	_, _ = fmt.Fprintf(a.inv.Stderr, format+"\n", args...)
}

// main reads the flags, does what they ask for and returns the status.
func (a *adder) main() int {
	if args := a.inv.Args[1:]; len(args) == 1 {
		switch args[0] {
		case "--help":
			writeHelp(a.inv.Stdout)
			return 0
		case "--version":
			a.inv.WriteVersion()
			return 0
		}
	}
	g := &sshkey.Getopt{Spec: optstring, Args: a.inv.Args[1:], Log: a.log}
	for {
		c, v, ok := g.Next()
		if !ok {
			break
		}
		if st, ok := a.flag(c, v); !ok {
			return st
		}
	}
	actions := 0
	for _, on := range []bool{a.lock != 0, a.list != 0, a.removeAll, a.query} {
		if on {
			actions++
		}
	}
	if actions > 1 {
		return a.fatalf("Invalid combination of actions")
	}
	var err error
	if a.agent, err = sshkey.DialAgent(a.ctx, a.inv); err != nil {
		if errors.Is(err, sshkey.ErrAgentAbsent) {
			a.note("Could not open a connection to your authentication agent.")
		} else {
			a.note("Error connecting to agent: %s", sshkey.ErrorText(err))
		}
		return 2
	}
	switch {
	case a.lock != 0:
		return a.lockAgent()
	case a.list != 0:
		return a.listKeys()
	case a.removeAll:
		if a.agent.RemoveAll() != nil {
			a.note("Failed to remove all identities.")
			return 1
		}
		a.say("All identities removed.")
		return 0
	case a.query:
		names, err := a.agent.Extensions()
		if err != nil {
			return a.fatalf("unable to query supported extensions: %s", sshkey.ErrorText(err))
		}
		for _, n := range names {
			_, _ = io.WriteString(a.inv.Stdout, n+"\n")
		}
		return 0
	case a.test:
		if len(g.Args) == 0 {
			return a.fatalf("no keys to test")
		}
		return a.each(g.Args, a.testKey)
	}
	if len(g.Args) > 0 {
		return a.each(g.Args, a.file)
	}
	return a.defaults()
}

// flag acts on the flag c with the value v. ok is false when the run ends
// with the status st.
func (a *adder) flag(c byte, v string) (st int, ok bool) {
	if strings.IndexByte(unsupported, c) >= 0 {
		a.inv.Errorf("the flag -%c is not supported by this ssh-add", c)
		return 1, false
	}
	switch c {
	case 'v':
		a.log.Verbose++
	case 'N':
		a.expired = true
	case 'E':
		h, ok := sshkey.ParseHash(v)
		if !ok {
			return a.fatalf("Invalid hash algorithm \"%s\"", v), false
		}
		a.hash = h
	case 'k':
		a.keyOnly = true
	case 'C':
		a.certOnly = true
	case 'l', 'L':
		if a.list != 0 {
			return a.fatalf("-%c flag already specified", a.list), false
		}
		a.list = c
	case 'x', 'X':
		if a.lock != 0 {
			return a.fatalf("-%c flag already specified", a.lock), false
		}
		a.lock = c
	case 'c':
		a.limits.Confirm = true
	case 'H', 'M', 'm', 'P':
	case 'd':
		a.remove = true
	case 'D':
		a.removeAll = true
	case 't':
		n, ok := sshkey.ParseDuration(v)
		if !ok {
			a.note("Invalid lifetime")
			return 1, false
		}
		a.limits.Lifetime = uint32(n)
	case 'q':
		a.quiet = true
	case 'Q':
		a.query = true
	case 'T':
		a.test = true
	default:
		return a.usage(), false
	}
	return 0, true
}

// say writes a line to the standard error, unless -q is given.
func (a *adder) say(format string, args ...any) {
	if !a.quiet {
		a.note(format, args...)
	}
}

// each calls f with each name and returns the status 1 when one fails.
func (a *adder) each(names []string, f func(string) bool) int {
	st := 0
	for _, n := range names {
		if !f(n) {
			st = 1
		}
		if a.ctx.Err() != nil {
			break
		}
	}
	return st
}

// file adds or removes the key of the file p.
func (a *adder) file(p string) bool {
	if a.remove {
		return a.removeFile(p)
	}
	return a.add(p)
}

// defaults adds or removes the keys in ~/.ssh with the usual names.
func (a *adder) defaults() int {
	home := sshkey.Home(a.inv)
	var files []string
	for _, n := range []string{"id_rsa", "id_ecdsa", "id_ecdsa_sk", "id_ed25519", "id_ed25519_sk", "id_mldsa44_ed25519"} {
		p := home + "/.ssh/" + n
		if _, err := a.inv.Stat(p); err == nil {
			files = append(files, p)
		}
	}
	if len(files) == 0 {
		return 1
	}
	return a.each(files, a.file)
}

// ask asks for a secret.
func (a *adder) ask(prompt string) []byte {
	pass, _ := sshkey.ReadPassphrase(a.ctx, a.inv, sshkey.Prompt{Text: prompt, Stdin: true})
	return pass
}

// lockAgent locks or unlocks the agent.
func (a *adder) lockAgent() int {
	lock, un := a.lock == 'x', "un"
	pass := a.ask("Enter lock password: ")
	defer func() { clear(pass) }()
	var err error
	if lock {
		un = ""
		again := a.ask("Again: ")
		same := bytes.Equal(pass, again)
		clear(again)
		if !same {
			a.note("Passwords do not match.")
			return 1
		}
	}
	if a.ctx.Err() != nil {
		return 1
	}
	if lock {
		err = a.agent.Lock(pass)
	} else {
		err = a.agent.Unlock(pass)
	}
	if err != nil {
		a.note("Failed to %slock agent: %s", un, sshkey.ErrorText(err))
		return 1
	}
	a.note("Agent %slocked.", un)
	return 0
}

// listKeys prints the keys of the agent.
func (a *adder) listKeys() int {
	keys, err := a.agent.List()
	if err != nil {
		a.note("error fetching identities: %s", sshkey.ErrorText(err))
		return 1
	}
	if len(keys) == 0 {
		_, _ = io.WriteString(a.inv.Stdout, "The agent has no identities.\n")
		return 1
	}
	for _, k := range keys {
		line := sshkey.Text(k.Key) + " " + k.Comment
		if a.list == 'l' {
			line = fmt.Sprintf("%d %s %s (%s)", sshkey.Bits(k.Key), sshkey.Fingerprint(k.Key, a.hash), k.Comment, sshkey.TypeName(k.Key))
		}
		if _, err := io.WriteString(a.inv.Stdout, line+"\n"); err != nil {
			return a.fatalf("write: %s", applet.ErrorText(applet.Unwrap(err)))
		}
	}
	return 0
}

// removeOne removes one key from the agent.
func (a *adder) removeOne(k ssh.PublicKey, comment, name string) bool {
	if err := a.agent.Remove(k); err != nil {
		a.note("Could not remove identity \"%s\": %s", name, sshkey.ErrorText(err))
		return false
	}
	a.say("Identity removed: %s %s (%s)", name, sshkey.TypeName(k), comment)
	return true
}

// wanted reports whether the flags -k and -C take the key k.
func (a *adder) wanted(k ssh.PublicKey) bool {
	_, cert := k.(*ssh.Certificate)
	return !a.keyOnly && !a.certOnly || a.keyOnly && !cert || a.certOnly && cert
}

// removeFile removes the key of the file p, and the certificate beside it.
func (a *adder) removeFile(p string) bool {
	if p == "-" {
		return a.removeStdin()
	}
	k, comment, err := sshkey.LoadPublic(a.inv, p)
	if err != nil {
		_, _ = fmt.Fprintf(a.inv.Stdout, "Bad key file %s: %s\n", p, sshkey.ErrorText(err))
		return false
	}
	done := false
	if a.wanted(k) {
		done = a.removeOne(k, comment, p)
	}
	if a.keyOnly {
		return done
	}
	name := p + "-cert.pub"
	cert, comment, err := sshkey.LoadPublic(a.inv, name)
	if err != nil {
		return done // the only error is an absent file
	}
	if !sshkey.EqualPublic(cert, k) {
		a.log.Errorf("Certificate %s does not match private key %s", name, p)
		return false
	}
	return a.removeOne(cert, comment, name) || done
}

// removeStdin removes the public keys that the standard input lists.
func (a *adder) removeStdin() bool {
	done := false
	err := sshkey.EachLine(a.inv.Stdin, func(n int, line string) error {
		line = strings.TrimLeft(line, " \t")
		if line == "" || line[0] == '#' {
			return nil
		}
		k, comment, err := sshkey.ParsePublic(line)
		if err != nil {
			a.log.Errorf("(stdin):%d: invalid key: %s", n, sshkey.ErrorText(err))
			return nil
		}
		if a.wanted(k) && a.removeOne(k, comment, "(stdin)") {
			done = true
		}
		return a.ctx.Err()
	})
	return done && err == nil
}

// read returns the content of the file p, or of the standard input for
// "-", and the name for the messages.
func (a *adder) read(p string) ([]byte, string, bool) {
	name := p
	var data []byte
	var err error
	if p == "-" {
		name = "(stdin)"
		data, err = sshkey.ReadAll(a.inv.Stdin)
	} else {
		data, err = sshkey.ReadPrivateFile(a.inv, p, a.log)
	}
	var pe *fs.PathError
	switch {
	case err == nil:
		return data, name, true
	case errors.Is(err, sshkey.ErrPermissions):
	case errors.As(err, &pe) && pe.Op == "open" && !errors.Is(err, syscall.EISDIR):
		a.note("%s: %s", p, sshkey.ErrorText(err))
	default:
		a.note("Error loading key \"%s\": %s", name, sshkey.ErrorText(err))
	}
	return nil, name, false
}

// unlock reads the private key in data, with the last passphrase, and then
// with those that the user gives until one is right. An empty passphrase
// gives up.
func (a *adder) unlock(data []byte, name string) (*sshkey.Private, bool) {
	fail := func(err error) (*sshkey.Private, bool) {
		a.note("Error loading key \"%s\": %s", name, sshkey.ErrorText(err))
		clear(a.pass)
		a.pass = nil
		return nil, false
	}
	k, err := sshkey.ParsePrivate(data, nil)
	if errors.Is(err, sshkey.ErrPassphrase) && a.pass != nil {
		k, err = sshkey.ParsePrivate(data, a.pass)
	}
	prompt, tail := "Enter passphrase for ", ": "
	if a.limits.Confirm {
		tail = " (will confirm each use): "
	}
	for errors.Is(err, sshkey.ErrPassphrase) {
		clear(a.pass)
		a.pass = a.ask(prompt + name + tail)
		if len(a.pass) == 0 || a.ctx.Err() != nil {
			return nil, false
		}
		k, err = sshkey.ParsePrivate(data, a.pass)
		prompt = "Bad passphrase, try again for "
	}
	if err != nil {
		return fail(err)
	}
	return k, true
}

// add adds the private key of the file p to the agent, and the certificate
// beside it.
func (a *adder) add(p string) bool {
	data, name, ok := a.read(p)
	if !ok {
		return false
	}
	defer clear(data)
	k, ok := a.unlock(data, name)
	if !ok {
		return false
	}
	if k.Comment == "" {
		k.Comment = name
	}
	done := false
	if !a.certOnly {
		if err := a.agent.Add(k, nil, a.limits); err != nil {
			a.note("Could not add identity \"%s\": %s", name, sshkey.ErrorText(err))
		} else {
			done = true
			a.added("Identity", name, k.Comment, a.limits)
		}
	}
	if !a.keyOnly {
		a.addCert(k, name)
	}
	return done
}

// added says what the agent got.
func (a *adder) added(what, name, comment string, c sshkey.Constraints) {
	a.say("%s added: %s (%s)", what, name, comment)
	if c.Lifetime != 0 {
		a.say("Lifetime set to %s", sshkey.FormatDuration(uint64(c.Lifetime)))
	}
	if c.Confirm {
		a.say("The user must confirm each use of the key")
	}
}

// addCert adds the key k with the certificate in the file name-cert.pub,
// when there is one. As in ssh-add, a certificate changes no status.
func (a *adder) addCert(k *sshkey.Private, name string) {
	p := name + "-cert.pub"
	pub, _, err := sshkey.LoadPublic(a.inv, p)
	if err != nil {
		return // the only error is an absent file
	}
	cert, ok := pub.(*ssh.Certificate)
	if !sshkey.EqualPublic(pub, k.Public()) {
		a.log.Errorf("Certificate %s does not match private key %s", p, name)
		return
	}
	if !ok {
		a.log.Errorf("add_file: sshkey_cert_copy: %s", sshkey.ErrArgument)
		return
	}
	c := a.limits
	if !a.expired {
		if c.Lifetime, ok = a.certLife(cert); !ok {
			a.log.Errorf("Certificate %s has already expired; ignored", p)
			return
		}
	}
	if err := a.agent.Add(k, cert, c); err != nil {
		a.log.Errorf("Certificate %s (%s) add failed: %s", p, cert.KeyId, sshkey.ErrorText(err))
		return
	}
	a.added("Certificate", p, cert.KeyId, c)
}

// certLife returns the lifetime of the certificate c in the agent, which
// is at most the time until it expires. ok is false when it has expired.
func (a *adder) certLife(c *ssh.Certificate) (life uint32, ok bool) {
	life = a.limits.Lifetime
	if c.ValidBefore >= math.MaxUint64-certGrace {
		return life, true
	}
	now := uint64(max(a.inv.Now().Unix(), 0))
	end := c.ValidBefore + certGrace
	if now > end {
		return 0, false
	}
	// A lifetime of 0 means no limit, so the last second counts as one.
	left := uint32(min(max(end-now, 1), math.MaxInt32))
	if life == 0 {
		return left, true
	}
	return min(life, left), true
}

// testKey checks that the agent signs with the private key of the public
// key in the file p.
func (a *adder) testKey(p string) bool {
	k, _, err := sshkey.LoadPublic(a.inv, p)
	if err != nil {
		a.log.Errorf("Couldn't read public key %s: %s", p, sshkey.ErrorText(err))
		return false
	}
	algorithm := ""
	if sshkey.KindOf(k) == sshkey.KindRSA {
		algorithm = ssh.KeyAlgoRSASHA256
	}
	data := make([]byte, 1024)
	if _, err := rand.Read(data); err != nil {
		a.log.Errorf("reading random bytes: %s", sshkey.ErrorText(err))
		return false
	}
	sig, err := a.agent.Sign(k, data, algorithm)
	if err != nil {
		a.log.Errorf("Agent signature failed for %s: %s", p, sshkey.ErrorText(err))
		return false
	}
	if err := sshkey.Plain(k).Verify(data, sig); err != nil {
		a.log.Errorf("Signature verification failed for %s: %s", p, sshkey.ErrSignature)
		return false
	}
	return true
}
