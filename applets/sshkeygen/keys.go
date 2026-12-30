package sshkeygen

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/xo/hail/applets/internal/sshkey"
	"github.com/xo/hail/vfs"
)

// defaultRSABits is the length of a new RSA key.
const defaultRSABits = 3072

// keyBits checks the length of a new key of the kind kind, and returns the
// default when -b does not give one. named is the length in the name of the
// type, such as 384 for ecdsa-sha2-nistp384.
func (k *keygen) keyBits(kind sshkey.Kind, named, bits int) (int, error) {
	switch kind {
	case sshkey.KindUnknown:
		return 0, k.fatalf("unknown key type %s", k.typeName)
	case sshkey.KindRSA:
		if bits == 0 {
			bits = defaultRSABits
		}
		if bits < sshkey.MinRSABits {
			return 0, k.fatalf("Invalid RSA key length: minimum is %d bits", sshkey.MinRSABits)
		}
		if bits > sshkey.MaxRSABits {
			return 0, k.fatalf("Invalid RSA key length: maximum is %d bits", sshkey.MaxRSABits)
		}
	case sshkey.KindECDSA:
		if bits == 0 {
			bits = named
		}
		if bits == 0 {
			bits = 256
		}
		if sshkey.CurveOf(bits) == nil {
			return 0, k.fatalf("Invalid ECDSA key length: valid lengths are 256, 384 or 521 bits")
		}
	}
	return bits, nil
}

// marshalOptions returns how the flags ask to write a private key.
func (k *keygen) marshalOptions(pass []byte) sshkey.MarshalOptions {
	return sshkey.MarshalOptions{Format: k.format, Passphrase: pass, Cipher: k.cipher, Rounds: k.rounds}
}

// makeKey makes a new key pair.
func (k *keygen) makeKey() error {
	if k.typeName == "" {
		k.typeName = "ed25519"
	}
	kind, named, cert := sshkey.ParseKind(k.typeName)
	bits, err := k.keyBits(kind, named, k.bits)
	if err != nil {
		return err
	}
	if kind == sshkey.KindECDSASK || kind == sshkey.KindED25519SK {
		k.inv.Errorf("keys of a FIDO device are not supported by this ssh-keygen")
		return status(1)
	}
	if !k.quiet {
		if err := k.printf("Generating public/private %s key pair.\n", k.typeName); err != nil {
			return err
		}
	}
	if cert {
		return k.fatalf("sshkey_generate failed")
	}
	key, err := sshkey.Generate(kind, bits)
	if err != nil {
		return k.fatalf("sshkey_generate failed")
	}
	if err := k.askFile("Enter file in which to save the key"); err != nil {
		return err
	}
	k.makeFolder()
	if ok, err := k.overwrite(k.file); err != nil || !ok {
		return first(err, status(1))
	}
	pass, err := k.newPassphrase()
	defer clear(pass)
	if err != nil {
		return err
	}
	if k.comment != nil {
		key.Comment = limit(*k.comment)
	} else {
		key.Comment = limit(sshkey.UserHost(k.inv))
	}
	if err := sshkey.SavePrivate(k.inv, k.file, key, k.marshalOptions(pass)); err != nil {
		k.log.Errorf("Saving key \"%s\" failed: %s", k.file, sshkey.ErrorText(err))
		return status(1)
	}
	if !k.quiet {
		if err := k.printf("Your identification has been saved in %s\n", k.file); err != nil {
			return err
		}
	}
	if err := k.savePublic(k.file+".pub", key.Public(), key.Comment); err != nil {
		return err
	}
	if k.quiet {
		return nil
	}
	pub := key.Public()
	return k.printf("Your public key has been saved in %s.pub\nThe key fingerprint is:\n%s %s\nThe key's randomart image is:\n%s\n",
		k.file, sshkey.Fingerprint(pub, k.hash), key.Comment, sshkey.RandomArt(pub, k.hash))
}

// first returns err, or other when err is nil.
func first(err, other error) error {
	if err != nil {
		return err
	}
	return other
}

// limit cuts a comment that is too long, as ssh-keygen does.
func limit(s string) string { return s[:min(len(s), maxComment)] }

// savePublic writes the public key pub to the file p.
func (k *keygen) savePublic(p string, pub ssh.PublicKey, comment string) error {
	if err := sshkey.SavePublic(k.inv, p, pub, comment); err != nil {
		return k.fatalf("Unable to save public key to %s: %s", p, sshkey.ErrorText(err))
	}
	return nil
}

// makeFolder makes the folder .ssh of the user when the file of the key
// goes there and it is absent.
func (k *keygen) makeFolder() {
	dir := path.Join(sshkey.Home(k.inv), ".ssh")
	if !strings.HasPrefix(k.file, dir+"/") {
		return
	}
	_, err := k.inv.Stat(dir)
	if err == nil {
		return
	}
	if !notExist(err) {
		k.log.Errorf("Could not stat %s: %s", dir, sshkey.ErrorText(err))
		return
	}
	fsys, name, err := k.inv.Resolve(dir)
	if err == nil {
		err = vfs.Mkdir(fsys, name, 0o700)
	}
	if err != nil {
		k.log.Errorf("Could not create directory '%.200s' (%s).", dir, sshkey.ErrorText(err))
		return
	}
	if !k.quiet {
		k.log.Errorf("Created directory '%s'.", dir)
	}
}

// newPassphrase returns the passphrase of a new key: that of -P or -N, or
// the answer to two prompts.
func (k *keygen) newPassphrase() ([]byte, error) {
	switch {
	case k.pass != nil:
		return []byte(*k.pass), nil
	case k.newPass != nil:
		return []byte(*k.newPass), nil
	}
	for {
		a := k.ask(fmt.Sprintf("Enter passphrase for \"%s\" (empty for no passphrase): ", k.file))
		b := k.ask("Enter same passphrase again: ")
		same := bytes.Equal(a, b)
		clear(b)
		if err := k.ctx.Err(); err != nil {
			clear(a)
			return nil, err
		}
		if same {
			return a, nil
		}
		clear(a)
		if err := k.printf("Passphrases do not match.  Try again.\n"); err != nil {
			return nil, err
		}
	}
}

// changePassphrase changes the passphrase of a private key.
func (k *keygen) changePassphrase() error {
	if err := k.input(false); err != nil {
		return err
	}
	key, old, err := k.unlock(k.file, "Enter old passphrase: ", nil)
	clear(old)
	if err != nil {
		return k.fatalf("Failed to load key %s: %s", k.file, sshkey.ErrorText(err))
	}
	if key.HasComment {
		if err := k.printf("Key has comment '%s'\n", sshkey.Printable(k.inv, key.Comment)); err != nil {
			return err
		}
	}
	if len(k.options) > 0 {
		return k.fatalf("FIDO-specific option requested for non-FIDO key %s", k.file)
	}
	var pass []byte
	if k.newPass != nil {
		pass = []byte(*k.newPass)
	} else {
		pass = k.ask("Enter new passphrase (empty for no passphrase): ")
		again := k.ask("Enter same passphrase again: ")
		same := bytes.Equal(pass, again)
		clear(again)
		if err := k.ctx.Err(); err != nil {
			clear(pass)
			return err
		}
		if !same {
			clear(pass)
			return first(k.printf("Pass phrases do not match.  Try again.\n"), status(1))
		}
	}
	defer clear(pass)
	if err := sshkey.SavePrivate(k.inv, k.file, key, k.marshalOptions(pass)); err != nil {
		k.log.Errorf("Saving key \"%s\" failed: %s", k.file, sshkey.ErrorText(err))
		return status(1)
	}
	return k.printf("Your identification has been saved with the new passphrase.\n")
}

// changeComment changes the comment of a private key and of its public
// key.
func (k *keygen) changeComment() error {
	if err := k.input(false); err != nil {
		return err
	}
	key, pass, err := k.unlock(k.file, "Enter passphrase: ", k.newPass)
	defer clear(pass)
	if err != nil {
		return k.fatalf("Cannot load private key \"%s\": %s", k.file, sshkey.ErrorText(err))
	}
	pub := key.Public()
	if sshkey.KindOf(pub) != sshkey.KindED25519 && k.format != sshkey.FormatOpenSSH {
		k.log.Errorf("Comments are only supported for keys stored in the new format (-o).")
		return status(1)
	}
	if key.HasComment {
		err = k.printf("Old comment: %s\n", key.Comment)
	} else {
		err = k.printf("No existing comment\n")
	}
	if err != nil {
		return err
	}
	comment := ""
	if k.comment != nil {
		comment = limit(*k.comment)
	} else {
		if err := k.printf("New comment: "); err != nil {
			return err
		}
		var ok bool
		if comment, ok = k.readLine(maxComment); !ok {
			return status(1)
		}
	}
	if key.HasComment && key.Comment == comment {
		return k.printf("No change to comment\n")
	}
	key.Comment = comment
	if err := sshkey.SavePrivate(k.inv, k.file, key, k.marshalOptions(pass)); err != nil {
		k.log.Errorf("Saving key \"%s\" failed: %s", k.file, sshkey.ErrorText(err))
		return status(1)
	}
	if err := k.savePublic(k.file+".pub", pub, comment); err != nil {
		return err
	}
	if comment == "" {
		return k.printf("Comment removed\n")
	}
	return k.printf("Comment '%s' applied\n", comment)
}

// showPublic prints the public key of a private key.
func (k *keygen) showPublic() error {
	if err := k.input(false); err != nil {
		return err
	}
	key, err := k.loadKey(k.file)
	if err != nil {
		return err
	}
	text := sshkey.Text(key.Public())
	if key.Comment != "" {
		text += " " + key.Comment
	}
	return k.printf("%s\n", text)
}

// showKey prints the fingerprint of one key.
func (k *keygen) showKey(pub ssh.PublicKey, comment string) error {
	fp := sshkey.Fingerprint(pub, k.hash)
	if k.babble {
		fp = sshkey.BubbleBabble(pub)
	}
	text := fmt.Sprintf("%d %s %s (%s)\n", sshkey.Bits(pub), fp, comment, sshkey.TypeName(pub))
	return k.printf("%s%s", sshkey.Printable(k.inv, text), k.art(pub))
}

// art returns the picture of the key pub with -v, or "".
func (k *keygen) art(pub ssh.PublicKey) string {
	if k.log.Verbose == 0 {
		return ""
	}
	return sshkey.RandomArt(pub, k.hash) + "\n"
}

// showFingerprints prints the fingerprints of the keys in a file of a
// private key, of public keys, authorized_keys or known_hosts.
func (k *keygen) showFingerprints() error {
	if err := k.askFile("Enter file in which the key is"); err != nil {
		return err
	}
	var r io.Reader = k.inv.Stdin
	name := "(stdin)"
	if k.file != "-" {
		name = k.file
		f, err := k.inv.Open(k.file)
		if err != nil {
			return k.fatalf("%s: %s: %s", k.inv.ShortName(), name, sshkey.ErrorText(err))
		}
		defer func() { _ = f.Close() }()
		r = f
	}
	found, private := false, false
	err := sshkey.EachLine(r, func(n int, line string) error {
		if i := strings.IndexByte(line, '\r'); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimLeft(line, " \t")
		if line == "" || line[0] == '#' {
			return nil
		}
		if n == 1 && k.file != "-" && strings.Contains(line, "PRIVATE KEY") {
			private = true
			return io.EOF
		}
		pub, comment, ok := lineKey(line)
		if !ok {
			return nil
		}
		found = true
		return k.showKey(pub, comment)
	})
	switch {
	case private:
		return k.showPrivate()
	case err != nil:
		return err
	case !found:
		return k.fatalf("%s is not a public key file.", name)
	}
	return nil
}

// lineKey finds the key of a line, which can start with options or with
// the name of a host, and its comment.
func lineKey(line string) (pub ssh.PublicKey, comment string, ok bool) {
	comment = "no comment"
	pub, rest, err := sshkey.ParsePublic(line)
	if err != nil {
		// A number at the start is that of a key of the version 1.
		word, _, _ := strings.Cut(strings.ReplaceAll(line, "\t", " "), " ")
		if n, err := strconv.Atoi(word); err != nil || n == 0 {
			var lead string
			lead, line, _ = sshkey.CutOptions(line)
			comment = lead
		}
		if pub, rest, err = sshkey.ParsePublic(line); err != nil {
			return nil, "", false
		}
	}
	if rest != "" && rest[0] != '#' {
		comment = rest
	}
	return pub, comment, true
}

// showPrivate prints the fingerprint of the file of a private key. It
// needs no passphrase when the public key is there too.
func (k *keygen) showPrivate() error {
	pub, comment, err := k.loadPublic(k.file)
	has := err == nil && comment != ""
	if !has {
		if key, kerr := sshkey.LoadPrivate(k.inv, k.file, nil, k.log); kerr == nil {
			if pub == nil {
				pub = key.Public()
			}
			comment, has = key.Comment, key.HasComment
		}
	}
	if pub == nil {
		return k.fatalf("%s is not a key file.", k.file)
	}
	if !has {
		comment = "no comment"
	}
	return k.showKey(pub, comment)
}

// The files of the keys of a host.
var hostKeys = []struct {
	kind sshkey.Kind
	name string
	path string
}{
	{sshkey.KindRSA, "RSA", "/etc/ssh/ssh_host_rsa_key"},
	{sshkey.KindECDSA, "ECDSA", "/etc/ssh/ssh_host_ecdsa_key"},
	{sshkey.KindED25519, "ED25519", "/etc/ssh/ssh_host_ed25519_key"},
	{sshkey.KindMLDSA44ED25519, "MLDSA44-ED25519", "/etc/ssh/ssh_host_mldsa44_ed25519_key"},
}

// makeHostKeys makes each key of the host that is absent, below the folder
// that -f names. As in ssh-keygen, a key that fails does not change the
// status.
func (k *keygen) makeHostKeys() error {
	started := false
	for _, h := range hostKeys {
		p := k.file + h.path
		if fi, err := k.inv.Stat(p); err == nil && fi.Size() != 0 {
			continue
		} else if err != nil && !notExist(err) {
			k.log.Errorf("Could not stat %s: %s", h.path, sshkey.ErrorText(err))
			started = false
			continue
		}
		if !started {
			started = true
			if err := k.printf("%s: generating new host keys: ", k.inv.ShortName()); err != nil {
				return err
			}
		}
		if err := k.printf("%s ", h.name); err != nil {
			return err
		}
		if !k.makeHostKey(h.kind, h.path) {
			started = false
		}
		if err := k.ctx.Err(); err != nil {
			return err
		}
	}
	if started {
		return k.printf("\n")
	}
	return nil
}

// makeHostKey makes one key of the host. It writes the key to a temporary
// file and renames it, so that no server reads a part of a key.
func (k *keygen) makeHostKey(kind sshkey.Kind, name string) bool {
	p := k.file + name
	tmp, f, done, err := k.tempFile(p)
	if err != nil {
		k.log.Errorf("Could not save your private key in %s.XXXXXXXXXX: %s", p, sshkey.ErrorText(err))
		return false
	}
	_ = f.Close()
	defer done()
	defer k.remove(tmp)
	bits := 0
	switch kind {
	case sshkey.KindRSA:
		bits = defaultRSABits
	case sshkey.KindECDSA:
		bits = 256
	}
	key, err := sshkey.Generate(kind, bits)
	if err != nil {
		k.log.Errorf("sshkey_generate failed: %s", sshkey.ErrorText(err))
		return false
	}
	key.Comment = limit(sshkey.UserHost(k.inv))
	if err := sshkey.SavePrivate(k.inv, tmp, key, k.marshalOptions(nil)); err != nil {
		k.log.Errorf("Saving key \"%s\" failed: %s", tmp, sshkey.ErrorText(err))
		return false
	}
	tmpPub, f, donePub, err := k.tempFile(p + ".pub")
	if err != nil {
		k.log.Errorf("Could not save your public key in %s.pub.XXXXXXXXXX: %s", p, sshkey.ErrorText(err))
		return false
	}
	_ = f.Close()
	defer donePub()
	defer k.remove(tmpPub)
	_ = k.chmod(tmpPub, 0o644)
	if err := sshkey.SavePublic(k.inv, tmpPub, key.Public(), key.Comment); err != nil {
		k.log.Errorf("Unable to save public key to %s: %s", k.file, sshkey.ErrorText(err))
		return false
	}
	if err := k.rename(tmpPub, p+".pub"); err != nil {
		k.log.Errorf("Unable to move %s.pub into position: %s", p, sshkey.ErrorText(err))
		return false
	}
	if err := k.rename(tmp, p); err != nil {
		k.log.Errorf("Unable to move %s into position: %s", name, sshkey.ErrorText(err))
		return false
	}
	return true
}

// resourceRecords prints the records SSHFP of the keys of the host host.
func (k *keygen) resourceRecords(host string) error {
	hash := sshkey.Hash("")
	for _, o := range k.options {
		v, ok := cutFold(o, "hashalg=")
		if !ok {
			k.log.Errorf("Invalid option \"%s\"", o)
			return status(0)
		}
		if hash, ok = sshkey.ParseHash(v); !ok {
			return k.fatalf("Unsupported hash algorithm")
		}
	}
	files := []string{k.file}
	if !k.haveFile {
		files = files[:0]
		for _, h := range hostKeys[:3] {
			files = append(files, h.path)
		}
	}
	count := 0
	for _, p := range files {
		if _, err := k.inv.Stat(p); err != nil {
			if notExist(err) && !k.haveFile {
				continue
			}
			return k.fatalf("%s: %s", p, sshkey.ErrorText(err))
		}
		pub, _, err := k.loadPublic(p)
		if err != nil {
			return k.fatalf("Failed to read v2 public key from \"%s\": %s", p, sshkey.ErrorText(err))
		}
		count++
		if err := k.record(host, pub, hash); err != nil {
			return err
		}
	}
	if count == 0 {
		return k.fatalf("no keys found.")
	}
	return nil
}

// record prints the records of one key with the hash hash, or with both
// hashes when it is "".
func (k *keygen) record(host string, pub ssh.PublicKey, hash sshkey.Hash) error {
	number := 0
	if _, cert := pub.(*ssh.Certificate); !cert {
		number = map[sshkey.Kind]int{sshkey.KindRSA: 1, sshkey.KindECDSA: 3, sshkey.KindED25519: 4}[sshkey.KindOf(pub)]
	}
	done := false
	for i, h := range []sshkey.Hash{sshkey.SHA1, sshkey.SHA256} {
		if number == 0 || hash != "" && h != hash {
			continue
		}
		d := sshkey.Digest(pub, h)
		head := fmt.Sprintf("%s IN SSHFP %d %d ", host, number, i+1)
		if k.generic {
			head = fmt.Sprintf("%s IN TYPE44 \\# %d %02x %02x ", host, 2+len(d), number, i+1)
		}
		if err := k.printf("%s%s\n", head, hex.EncodeToString(d)); err != nil {
			return err
		}
		done = true
	}
	if !done {
		k.log.Errorf("export_dns_rr: unsupported algorithm and/or digest_type")
	}
	return nil
}

// cutFold cuts prefix from the start of s, in any case.
func cutFold(s, prefix string) (string, bool) {
	if len(s) < len(prefix) || !strings.EqualFold(s[:len(prefix)], prefix) {
		return s, false
	}
	return s[len(prefix):], true
}

// chmod sets the mode of the file p.
func (k *keygen) chmod(p string, mode fs.FileMode) error {
	fsys, name, err := k.inv.Resolve(p)
	if err != nil {
		return err
	}
	return vfs.Chmod(fsys, name, mode)
}
