// Package sshkeygen is the applet ssh-keygen, which follows ssh-keygen of
// OpenSSH 10.6p2 (D47, D51). It makes keys, changes their passphrases and
// comments, converts them, shows their fingerprints, edits known_hosts,
// signs certificates, and signs and checks files. The keys and their files
// are in the package applets/internal/sshkey.
//
// It has no keys of a FIDO device, no PKCS #11, no key revocation lists and
// no moduli. A flag for one of them ends the applet with a message.
package sshkeygen

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sshkey"
)

// SshKeygen is the applet ssh-keygen.
var SshKeygen = &applet.Command{Name: "ssh-keygen", Run: run}

// optstring holds the flags of ssh-keygen. A letter before ':' takes a
// value.
const optstring = "ABHKLQUXceghiklopquvy" + "C:D:E:F:I:M:N:O:P:R:V:Y:Z:" + "a:b:f:g:m:n:r:s:t:w:z:"

// unsupported holds the flags of ssh-keygen that the applet does not have.
const unsupported = "DKMQkuw"

// maxComment is the longest comment, as in OpenSSH.
const maxComment = 1025 + 1024 - 1

// status is the exit status of a run that ends early, as an error.
type status int

// Error returns the text of s.
func (s status) Error() string { return "exit status " + strconv.Itoa(int(s)) }

// keygen is one run of ssh-keygen. The fields hold what the flags ask for.
type keygen struct {
	ctx context.Context
	inv *applet.Invocation
	log *sshkey.Log

	quiet       bool
	fingerprint bool
	babble      bool
	hash        sshkey.Hash
	file        string
	haveFile    bool
	// pass and newPass are nil when the flags -P and -N are not given.
	pass, newPass *string
	comment       *string
	format        sshkey.Format
	convert       string
	cipher        string
	rounds        int
	typeName      string
	bits          int
	options       []string
	useAgent      bool

	hostCert    bool
	keyID       *string
	principals  *string
	after       uint64
	before      uint64
	serial      uint64
	serialNext  bool
	caKey       *string
	hostName    *string
	generic     bool
	signOp      *string
	findHost    bool
	deleteHost  bool
	hashHosts   bool
	allHostKeys bool
	changePass  bool
	changeNote  bool
	showCert    bool
	convertTo   bool
	convertFrom bool
	printPublic bool
}

// run runs ssh-keygen.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	k := &keygen{
		ctx: ctx, inv: inv, log: &sshkey.Log{W: inv.Stderr},
		hash: sshkey.SHA256, convert: "RFC4716", before: sshkey.Forever,
	}
	err := k.main()
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	var st status
	switch {
	case err == nil:
		return applet.Exit(0)
	case errors.As(err, &st):
		return applet.Exit(int(st))
	case errors.Is(err, syscall.EPIPE):
		return applet.Killed(applet.SIGPIPE)
	}
	k.log.Errorf("%s", applet.ErrorText(applet.Unwrap(err)))
	return applet.Exit(255)
}

// fatalf writes a message and returns the status 255.
func (k *keygen) fatalf(format string, args ...any) error {
	k.log.Errorf(format, args...)
	return status(255)
}

// printf writes to the standard output.
func (k *keygen) printf(format string, args ...any) error {
	if _, err := fmt.Fprintf(k.inv.Stdout, format, args...); err != nil {
		return fmt.Errorf("writing the output: %w", err)
	}
	return nil
}

// usage writes the lines of usage of ssh-keygen 10.6p2 and returns the
// status 1.
func (k *keygen) usage() error {
	writeUsage(k.inv.Stderr)
	return status(1)
}

// writeUsage writes the lines of usage of ssh-keygen 10.6p2 to w.
func writeUsage(w io.Writer) {
	_, _ = io.WriteString(w, `usage: ssh-keygen [-q] [-a rounds] [-b bits] [-C comment] [-f output_keyfile]
                  [-m format] [-N new_passphrase] [-O option]
                  [-t ecdsa|ecdsa-sk|ed25519|ed25519-sk|mldsa44-ed25519|rsa]
                  [-w provider] [-Z cipher]
       ssh-keygen -p [-a rounds] [-f keyfile] [-m format] [-N new_passphrase]
                   [-P old_passphrase] [-Z cipher]
       ssh-keygen -i [-f input_keyfile] [-m key_format]
       ssh-keygen -e [-f input_keyfile] [-m key_format]
       ssh-keygen -y [-f input_keyfile]
       ssh-keygen -c [-a rounds] [-C comment] [-f keyfile] [-P passphrase]
       ssh-keygen -l [-v] [-E fingerprint_hash] [-f input_keyfile]
       ssh-keygen -B [-f input_keyfile]
       ssh-keygen -D pkcs11
       ssh-keygen -F hostname [-lv] [-f known_hosts_file]
       ssh-keygen -H [-f known_hosts_file]
       ssh-keygen -K [-a rounds] [-w provider]
       ssh-keygen -R hostname [-f known_hosts_file]
       ssh-keygen -r hostname [-g] [-f input_keyfile]
       ssh-keygen -M generate [-O option] output_file
       ssh-keygen -M screen [-f input_file] [-O option] output_file
       ssh-keygen -I certificate_identity -s ca_key [-hU] [-D pkcs11_provider]
                  [-n principals] [-O option] [-V validity_interval]
                  [-z serial_number] file ...
       ssh-keygen -L [-f input_keyfile]
       ssh-keygen -A [-a rounds] [-f prefix_path]
       ssh-keygen -k -f krl_file [-u] [-s ca_public] [-z version_number]
                  file ...
       ssh-keygen -Q [-l] -f krl_file [file ...]
       ssh-keygen -Y find-principals -s signature_file -f allowed_signers_file
       ssh-keygen -Y match-principals -I signer_identity -f allowed_signers_file
       ssh-keygen -Y check-novalidate -n namespace -s signature_file
       ssh-keygen -Y sign -f key_file -n namespace file [-O option] ...
       ssh-keygen -Y verify -f allowed_signers_file -I signer_identity
                  -n namespace -s signature_file [-r krl_file] [-O option]
`)
}

// writeHelp writes the help of the applet to w.
func writeHelp(w io.Writer) {
	_, _ = io.WriteString(w, `Usage: ssh-keygen [FLAG]... [FILE]...
Make, change and show keys of SSH, sign certificates and files, and edit
known_hosts. Without a flag that names an action, make a new key pair.

New keys and their files:
  -t TYPE        the type: ed25519 (the default), ecdsa, rsa, mldsa44-ed25519
  -b BITS        the length of an RSA or ECDSA key
  -f FILE        the file of the key, or of the input of another action
  -N PASS        the new passphrase
  -P PASS        the present passphrase
  -C TEXT        the comment
  -m FORMAT      the format: RFC4716, PKCS8 or PEM
  -Z CIPHER      the cipher of a file with a passphrase
  -a ROUNDS      the rounds that make a passphrase slow to guess
  -A             make the keys of a host that are absent
  -p             change the passphrase
  -c             change the comment
  -y             print the public key of a private key
  -e             convert a key of OpenSSH to FORMAT, on the standard output
  -i             convert a public key in FORMAT to one of OpenSSH
  -l             show the fingerprint, and its picture with -v
  -B             show the fingerprint in words
  -E HASH        the hash of fingerprints: sha256 (the default) or md5
  -r HOST        print the SSHFP records of HOST for DNS, -g in general form

known_hosts:
  -F HOST        find HOST
  -R HOST        remove HOST
  -H             hash the names of all hosts

Certificates:
  -s KEY         sign the public keys FILE... with the key KEY
  -I NAME        the identity of the certificate, or of a signer
  -n NAMES       the names of the users or hosts, or the namespace of -Y
  -h             make a certificate of a host, not of a user
  -V TIME        the time of validity, such as +52w or 20260101:20270101
  -z NUMBER      the serial number
  -O OPTION      an option of the certificate or of -Y
  -U             the key KEY is in the agent
  -L             show a certificate

Signatures of files:
  -Y sign        sign FILE..., or the standard input
  -Y verify      check the standard input with the signature file of -s
  -Y check-novalidate, -Y find-principals, -Y match-principals

  -q             say less
  -v             say more
      --help     show this help
      --version  show the version

This ssh-keygen is an applet of hail. It does not have the flags -D, -K,
-k, -M, -Q, -u and -w, and no keys of a FIDO device.
`)
}

// number reads a number from low to high, as strtonum does, and returns
// the text of its error.
func number(s string, low, high int64) (int64, string) {
	n, err := strconv.ParseInt(strings.TrimLeft(s, " \t\n\v\f\r"), 10, 64)
	switch {
	case errors.Is(err, strconv.ErrRange) && strings.HasPrefix(strings.TrimSpace(s), "-"), err == nil && n < low:
		return 0, "too small"
	case errors.Is(err, strconv.ErrRange), err == nil && n > high:
		return 0, "too large"
	case err != nil:
		return 0, "invalid"
	}
	return n, ""
}

// main reads the flags and does what they ask for.
func (k *keygen) main() error {
	if args := k.inv.Args[1:]; len(args) == 1 {
		switch args[0] {
		case "--help":
			writeHelp(k.inv.Stdout)
			return nil
		case "--version":
			k.inv.WriteVersion()
			return nil
		}
	}
	g := &sshkey.Getopt{Spec: optstring, Args: k.inv.Args[1:], Log: k.log}
	for {
		c, v, ok := g.Next()
		if !ok {
			break
		}
		if err := k.flag(c, v); err != nil {
			return err
		}
	}
	return k.action(g.Args)
}

// flag acts on the flag c with the value v.
func (k *keygen) flag(c byte, v string) error {
	if strings.IndexByte(unsupported, c) >= 0 {
		k.inv.Errorf("the flag -%c is not supported by this ssh-keygen", c)
		return status(1)
	}
	on := map[byte]*bool{
		'A': &k.allHostKeys, 'H': &k.hashHosts, 'L': &k.showCert, 'l': &k.fingerprint, 'B': &k.babble,
		'p': &k.changePass, 'c': &k.changeNote, 'q': &k.quiet, 'e': &k.convertTo,
		'h': &k.hostCert, 'i': &k.convertFrom, 'X': &k.convertFrom, 'y': &k.printPublic, 'U': &k.useAgent,
	}
	if p := on[c]; p != nil {
		*p = true
		return nil
	}
	switch c {
	case 'o':
	case 'g':
		k.generic = true
	case 'b':
		n, text := number(v, 1, math.MaxUint32)
		if text != "" {
			return k.fatalf("Bits has bad value %s (%s)", v, text)
		}
		k.bits = int(min(n, math.MaxInt32))
	case 'E':
		h, ok := sshkey.ParseHash(v)
		if !ok {
			return k.fatalf("Invalid hash algorithm \"%s\"", v)
		}
		k.hash = h
	case 'F':
		k.findHost, k.hostName = true, &v
	case 'R':
		k.deleteHost, k.hostName = true, &v
	case 'r':
		k.hostName = &v
	case 'I':
		k.keyID = &v
	case 'm':
		return k.setFormat(v)
	case 'n':
		k.principals = &v
	case 'f':
		k.file, k.haveFile = v, true
	case 'P':
		k.pass = &v
	case 'N':
		k.newPass = &v
	case 'O':
		k.options = append(k.options, v)
	case 'Z':
		if !sshkey.HasCipher(v) {
			return k.fatalf("Invalid OpenSSH-format cipher '%s'", v)
		}
		k.cipher = v
	case 'C':
		k.comment = &v
	case 's':
		k.caKey = &v
	case 't':
		k.typeName = v
	case 'v':
		k.log.Verbose++
	case 'a':
		n, text := number(v, 1, math.MaxInt32)
		if text != "" {
			return k.fatalf("Invalid number: %s (%s)", v, text)
		}
		if n > sshkey.MaxRounds {
			k.inv.Errorf("the flag -a takes at most %d rounds in this ssh-keygen", sshkey.MaxRounds)
			return status(1)
		}
		k.rounds = int(n)
	case 'V':
		return k.setTimes(v)
	case 'Y':
		k.signOp = &v
	case 'z':
		s, next := strings.CutPrefix(v, "+")
		n, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return k.fatalf("Invalid serial number \"%s\"", s)
		}
		k.serial, k.serialNext = n, k.serialNext || next
	default:
		return k.usage()
	}
	return nil
}

// setFormat sets the format that the flag -m names.
func (k *keygen) setFormat(v string) error {
	switch strings.ToLower(v) {
	case "rfc4716", "ssh2":
		k.convert = "RFC4716"
	case "pkcs8":
		k.convert, k.format = "PKCS8", sshkey.FormatPKCS8
	case "pem":
		k.convert, k.format = "PEM", sshkey.FormatPEM
	case "hexdump":
		k.inv.Errorf("the format hexdump is not supported by this ssh-keygen")
		return status(1)
	default:
		return k.fatalf("Unsupported conversion format \"%s\"", v)
	}
	return nil
}

// action does the action of the flags with the operands args, in the order
// of ssh-keygen: of two actions, the first one here counts.
func (k *keygen) action(args []string) error {
	if k.signOp != nil {
		return k.signature(*k.signOp, args)
	}
	bad := ""
	switch {
	case k.caKey != nil && len(args) == 0:
		bad = "Too few arguments."
	case k.caKey == nil && len(args) > 0:
		bad = "Too many arguments."
	case k.changePass && k.changeNote:
		bad = "Can only have one of -p and -c."
	case k.fingerprint && (k.deleteHost || k.hashHosts):
		bad = "Cannot use -l with -H or -R."
	}
	switch {
	case bad != "":
		k.log.Errorf("%s", bad)
		return k.usage()
	case k.caKey != nil:
		return k.certify(args)
	case k.showCert:
		return k.showCerts()
	case k.deleteHost || k.hashHosts || k.findHost:
		return k.knownHosts()
	case k.fingerprint || k.babble:
		return k.showFingerprints()
	case k.changePass:
		return k.changePassphrase()
	case k.changeNote:
		return k.changeComment()
	case k.convertTo:
		return k.exportKey()
	case k.convertFrom:
		return k.importKey()
	case k.printPublic:
		return k.showPublic()
	case k.hostName != nil:
		return k.resourceRecords(*k.hostName)
	case k.allHostKeys:
		return k.makeHostKeys()
	}
	return k.makeKey()
}

// zone returns the zone of the times of the user.
func (k *keygen) zone() *time.Location {
	if z := k.inv.Zone(); z != nil {
		return z
	}
	return time.UTC
}

// readLine reads a line of the standard input, a byte at a time, so that a
// prompt after it finds the rest. ok is false at the end of the input. A
// line has at most limit bytes.
func (k *keygen) readLine(limit int) (line string, ok bool) {
	var buf []byte
	var c [1]byte
	for {
		n, err := k.inv.Stdin.Read(c[:])
		if n == 1 {
			if c[0] == '\n' {
				return string(buf), true
			}
			if len(buf) < limit {
				buf = append(buf, c[0])
			}
		}
		if err != nil {
			return string(buf), len(buf) > 0
		}
	}
}

// askFile asks for the file of the key when -f does not name one.
func (k *keygen) askFile(prompt string) error {
	if k.haveFile {
		return nil
	}
	name := "id_ed25519"
	if k.typeName != "" {
		kind, _, _ := sshkey.ParseKind(k.typeName)
		names := map[sshkey.Kind]string{
			sshkey.KindRSA: "id_rsa", sshkey.KindECDSA: "id_ecdsa", sshkey.KindECDSASK: "id_ecdsa_sk",
			sshkey.KindED25519: "id_ed25519", sshkey.KindED25519SK: "id_ed25519_sk", sshkey.KindMLDSA44ED25519: "id_mldsa44_ed25519",
		}
		if name = names[kind]; name == "" {
			return k.fatalf("bad key type")
		}
	}
	k.file = sshkey.Home(k.inv) + "/.ssh/" + name
	if err := k.printf("%s (%s): ", prompt, k.file); err != nil {
		return err
	}
	line, ok := k.readLine(1023)
	if !ok {
		return status(1)
	}
	if line != "" {
		k.file = line
	}
	k.haveFile = true
	return nil
}

// input asks for the file of the input and checks that it is there. With
// name, a failure names the program, as some actions of ssh-keygen do.
func (k *keygen) input(name bool) error {
	if err := k.askFile("Enter file in which the key is"); err != nil {
		return err
	}
	if _, err := k.inv.Stat(k.file); err != nil {
		if name {
			return k.fatalf("%s: %s: %s", k.inv.ShortName(), k.file, sshkey.ErrorText(err))
		}
		return k.fatalf("%s: %s", k.file, sshkey.ErrorText(err))
	}
	return nil
}

// ask asks for a passphrase. It returns an empty one when no answer comes,
// as ssh-keygen does.
func (k *keygen) ask(prompt string) []byte {
	pass, _ := sshkey.ReadPassphrase(k.ctx, k.inv, sshkey.Prompt{Text: prompt, Stdin: true})
	return pass
}

// loadKey reads the private key of the file p, and asks for its passphrase
// when it has one that -P does not give.
func (k *keygen) loadKey(p string) (*sshkey.Private, error) {
	key, pass, err := k.unlock(p, fmt.Sprintf("Enter passphrase for \"%s\": ", p), nil)
	clear(pass)
	if err != nil {
		return nil, k.fatalf("Load key \"%s\": %s", p, sshkey.ErrorText(err))
	}
	return key, nil
}

// unlock reads the private key of the file p, first without a passphrase,
// and then with that of -P, with other, or with the answer to prompt. It
// returns the passphrase too, which the caller clears.
func (k *keygen) unlock(p, prompt string, other *string) (*sshkey.Private, []byte, error) {
	data, err := sshkey.ReadPrivateFile(k.inv, p, k.log)
	if err != nil {
		return nil, nil, err
	}
	defer clear(data)
	key, err := sshkey.ParsePrivate(data, nil)
	if err == nil || !errors.Is(err, sshkey.ErrPassphrase) {
		return key, nil, err
	}
	var pass []byte
	switch {
	case k.pass != nil:
		pass = []byte(*k.pass)
	case other != nil:
		pass = []byte(*other)
	default:
		pass = k.ask(prompt)
	}
	if err := k.ctx.Err(); err != nil {
		return nil, nil, err
	}
	key, err = sshkey.ParsePrivate(data, pass)
	return key, pass, err
}

// exists reports whether the file p is there.
func (k *keygen) exists(p string) bool {
	_, err := k.inv.Stat(p)
	return err == nil
}

// overwrite asks whether to write over the file p when it is there.
func (k *keygen) overwrite(p string) (bool, error) {
	if !k.exists(p) {
		return true, nil
	}
	if err := k.printf("%s already exists.\nOverwrite (y/n)? ", p); err != nil {
		return false, err
	}
	line, _ := k.readLine(1023)
	return strings.HasPrefix(line, "y") || strings.HasPrefix(line, "Y"), nil
}

// loadPublic is sshkey.LoadPublic for the messages of ssh-keygen.
func (k *keygen) loadPublic(p string) (ssh.PublicKey, string, error) {
	return sshkey.LoadPublic(k.inv, p)
}

// notExist reports whether err says that a file is absent.
func notExist(err error) bool { return errors.Is(err, fs.ErrNotExist) }
