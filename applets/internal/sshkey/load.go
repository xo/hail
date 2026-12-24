package sshkey

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"runtime"
	"strings"
	"syscall"

	"golang.org/x/crypto/ssh"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// readFile returns the content of the file at the path p. It fails with
// ErrFormat when the file is larger than MaxFile.
func readFile(inv *applet.Invocation, p string) ([]byte, error) {
	f, err := inv.Open(p)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return ReadAll(f)
}

// ReadAll reads r to its end. It fails with ErrFormat after MaxFile bytes.
func ReadAll(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, MaxFile+1))
	if err != nil {
		return nil, fmt.Errorf("reading the file: %w", err)
	}
	if len(b) > MaxFile {
		return nil, ErrFormat
	}
	return b, nil
}

// CheckMode fails with ErrPermissions, after the warning of OpenSSH, when
// the open file f with the name p belongs to the user and others can use
// it. A system without owners and modes has no such check.
func CheckMode(inv *applet.Invocation, f fs.File, p string, log *Log) error {
	fi, err := f.Stat()
	if err != nil {
		return fmt.Errorf("reading the mode: %w", err)
	}
	st, ok := vfs.StatOf(fi)
	if !ok || inv.Host.Users == nil {
		return nil
	}
	ids, err := inv.Host.Users.IDs()
	if err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			return nil
		}
		return fmt.Errorf("finding the user: %w", err)
	}
	if st.UID != ids.UID || fi.Mode()&0o077 == 0 {
		return nil
	}
	const line = "@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@"
	log.Errorf(line)
	log.Errorf("@         WARNING: UNPROTECTED PRIVATE KEY FILE!          @")
	log.Errorf(line)
	log.Errorf("Permissions 0%03o for '%s' are too open.", fi.Mode().Perm(), p)
	log.Errorf("It is required that your private key files are NOT accessible by others.")
	log.Errorf("This private key will be ignored.")
	return ErrPermissions
}

// ReadPrivateFile returns the content of the file p of a private key. It
// refuses a file that others can use, as CheckMode does. The caller reads
// the file one time and can try ParsePrivate with more than one passphrase.
func ReadPrivateFile(inv *applet.Invocation, p string, log *Log) ([]byte, error) {
	f, err := inv.Open(p)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if err := CheckMode(inv, f, p, log); err != nil {
		return nil, err
	}
	return ReadAll(f)
}

// LoadPrivate reads the private key in the file p with the passphrase
// pass. It refuses a file that others can use.
func LoadPrivate(inv *applet.Invocation, p string, pass []byte, log *Log) (*Private, error) {
	b, err := ReadPrivateFile(inv, p, log)
	if err != nil {
		return nil, err
	}
	defer clear(b)
	return ParsePrivate(b, pass)
}

// LoadPublic reads the public key for the name p: from the file p, from
// the file p.pub, or from the public part of the private key in p. It
// returns the comment too, which is the name of the file when a file of a
// public key has none. When there is no key, the error is ENOENT, as in
// OpenSSH.
func LoadPublic(inv *applet.Invocation, p string) (ssh.PublicKey, string, error) {
	for _, name := range []string{p, p + ".pub"} {
		if k, comment, err := loadPublicFile(inv, name); err == nil {
			return k, comment, nil
		}
	}
	if b, err := readFile(inv, p); err == nil {
		if k, err := ParsePublicOf(b); err == nil {
			return k, "", nil
		}
	}
	return nil, "", &fs.PathError{Op: "open", Path: p, Err: syscall.ENOENT}
}

// LoadCert reads the certificate beside the private key p, in the file
// p-cert.pub.
func LoadCert(inv *applet.Invocation, p string) (*ssh.Certificate, error) {
	k, _, err := loadPublicFile(inv, p+"-cert.pub")
	if err != nil {
		return nil, err
	}
	c, ok := k.(*ssh.Certificate)
	if !ok {
		return nil, errNotCertificate
	}
	return c, nil
}

// loadPublicFile reads the first public key of the file p.
func loadPublicFile(inv *applet.Invocation, p string) (ssh.PublicKey, string, error) {
	f, err := inv.Open(p)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = f.Close() }()
	return ReadPublic(f, p)
}

// ReadPublic reads the first public key of r, a file with the name name.
// The comment is name when the key has none.
func ReadPublic(r io.Reader, name string) (ssh.PublicKey, string, error) {
	var key ssh.PublicKey
	comment := ""
	err := EachLine(r, func(_ int, line string) error {
		if line == "" || line[0] == '#' {
			return nil
		}
		if strings.HasPrefix(line, "-----BEGIN") || line == "SSH PRIVATE KEY FILE" {
			return errStop
		}
		k, rest, err := ParsePublic(strings.TrimLeft(line, " \t"))
		if err != nil {
			return nil // OpenSSH goes on to the next line.
		}
		if i := strings.IndexByte(rest, '\r'); i >= 0 {
			rest = rest[:i]
		}
		if key, comment = k, rest; comment == "" {
			comment = name
		}
		return errStop
	})
	if err != nil && !errors.Is(err, errStop) {
		return nil, "", err
	}
	if key == nil {
		return nil, "", ErrFormat
	}
	return key, comment, nil
}

// SavePrivate writes the private key k to the file p. A new file has the
// mode 0600 from its first byte. A file that is there and that others can
// use gets the mode 0600 before the first byte.
func SavePrivate(inv *applet.Invocation, p string, k *Private, o MarshalOptions) error {
	b, err := MarshalPrivate(k, o)
	if err != nil {
		return err
	}
	defer clear(b)
	fsys, name, err := inv.Resolve(p)
	if err != nil {
		return err
	}
	f, err := inv.OpenFile(p, vfs.O_WRONLY|vfs.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	fail := func(err error) error {
		_ = f.Close()
		return err
	}
	fi, err := f.Stat()
	if err != nil {
		return fail(fmt.Errorf("reading the mode: %w", err))
	}
	if fi.Mode().IsRegular() {
		if fi.Mode()&0o077 != 0 {
			err := vfs.Chmod(fsys, name, 0o600)
			if err != nil && !errors.Is(err, errors.ErrUnsupported) {
				return fail(err)
			}
		}
		if err := vfs.Truncate(fsys, name, 0); err != nil {
			return fail(err)
		}
	}
	if _, err := f.Write(b); err != nil {
		return fail(fmt.Errorf("writing the key: %w", err))
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("writing the key: %w", err)
	}
	return nil
}

// SavePublic writes the public key k and its comment to the file p with the
// mode 0644.
func SavePublic(inv *applet.Invocation, p string, k ssh.PublicKey, comment string) error {
	f, err := inv.OpenFile(p, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, Text(k)+" "+comment+"\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("writing the key: %w", err)
	}
	return nil
}

// Login returns the name of the user in the environment, which Windows gives
// in USERNAME.
func Login(inv *applet.Invocation) string {
	return cmp.Or(inv.Env.Get("USER"), inv.Env.Get("USERNAME"))
}

// Home returns the home directory of the user: that of the database of
// users, as OpenSSH takes it, or $HOME when the database has none.
func Home(inv *applet.Invocation) string {
	if u := inv.Host.Users; u != nil {
		if ids, err := u.IDs(); err == nil {
			if user, err := u.LookupUser("", ids.UID, true); err == nil && user.Home != "" {
				return user.Home
			}
		}
	}
	if home := inv.Env.Get("HOME"); home != "" || runtime.GOOS != "windows" {
		return home
	}
	if profile := inv.Env.Get("USERPROFILE"); profile != "" {
		return vfs.HostMSYS().Shell(profile)
	}
	return ""
}

// HomePath returns the path p with a "~" or "~user" at its start replaced
// by the home directory of the user.
func HomePath(inv *applet.Invocation, p string) (string, error) {
	rest, ok := strings.CutPrefix(p, "~")
	if !ok {
		return p, nil
	}
	name, rest, _ := strings.Cut(rest, "/")
	home := ""
	if name == "" {
		home = Home(inv)
	} else if inv.Host.Users != nil {
		u, err := inv.Host.Users.LookupUser(name, 0, false)
		if err != nil {
			return "", fmt.Errorf("finding the user %s: %w", name, err)
		}
		home = u.Home
	}
	return strings.TrimSuffix(home, "/") + "/" + strings.TrimLeft(rest, "/"), nil
}

// UserHost returns "USER@HOST", the default comment of a new key.
func UserHost(inv *applet.Invocation) string {
	user, host := Login(inv), "localhost"
	if u := inv.Host.Users; u != nil {
		if ids, err := u.IDs(); err == nil {
			if e, err := u.LookupUser("", ids.UID, true); err == nil {
				user = e.Name
			}
		}
	}
	if s := inv.Host.System; s != nil {
		if n, err := s.Uname(); err == nil && n.Nodename != "" {
			host = n.Nodename
		}
	}
	return user + "@" + host
}
