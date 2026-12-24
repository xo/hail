package sshconf

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"runtime"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"golang.org/x/crypto/ssh"
)

// This file reads the files of keys. It is small on purpose, so that a
// package that ssh-keygen, ssh-agent and ssh-add share can take its place.

// maxKeyFile is the largest file of a key, in bytes.
const maxKeyFile = 1 << 20

// ModeError is the error of the file of a private key that other users can
// read or write.
type ModeError struct {
	Path string
	Mode fs.FileMode
}

func (e *ModeError) Error() string {
	return "bad permissions"
}

// Warning returns the lines that OpenSSH prints for the error.
func (e *ModeError) Warning() string {
	line := strings.Repeat("@", 59)
	return fmt.Sprintf("%s\n@         WARNING: UNPROTECTED PRIVATE KEY FILE!          @\n%s\n"+
		"Permissions %#04o for '%s' are too open.\n"+
		"It is required that your private key files are NOT accessible by others.\n"+
		"This private key will be ignored.\n", line, line, e.Mode.Perm(), e.Path)
}

// ReadPrivate returns the content of the file of a private key at the path
// p. It fails with a *ModeError when the group or others have any right on
// the file. It checks the open file, so that no other file can take its
// place between the check and the read. uid is the user of the process. A
// file of another user can have any mode, as in OpenSSH, unless uid is
// negative. Windows has no such modes.
func ReadPrivate(inv *applet.Invocation, p string, uid int) ([]byte, error) {
	f, err := inv.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if fi.IsDir() {
		return nil, &fs.PathError{Op: "read", Path: p, Err: errors.New("is a directory")}
	}
	if runtime.GOOS != "windows" && fi.Mode().IsRegular() && fi.Mode().Perm()&0o077 != 0 {
		st, ok := vfs.StatOf(fi)
		if !ok || uid < 0 || st.UID == uid {
			return nil, &ModeError{Path: p, Mode: fi.Mode()}
		}
	}
	return ReadAll(f, p, maxKeyFile)
}

// ReadPublic returns the public key in the file at the path p.
func ReadPublic(inv *applet.Invocation, p string) (ssh.PublicKey, error) {
	data, err := ReadFile(inv, p, maxKeyFile)
	if err != nil {
		return nil, err
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey(data)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", p, err)
	}
	return key, nil
}

// ErrKeyForm is the error of a key that a build by TinyGo cannot read. The
// build by Go never returns it.
var ErrKeyForm = errors.New("a build by TinyGo does not support this form of a key, or a passphrase")

// maxRevoked is the largest file of revoked keys, in bytes.
const maxRevoked = 16 << 20

// Revoked reports whether the file at the path p, a list of public keys,
// revokes one of keys. why says why for the log. A file that cannot be read
// revokes every key, as in OpenSSH, and so does a KRL, which is not
// supported.
func Revoked(inv *applet.Invocation, p string, keys ...ssh.PublicKey) (revoked bool, why string) {
	data, err := ReadFile(inv, p, maxRevoked)
	if err != nil {
		return true, "the file of revoked keys cannot be read"
	}
	if bytes.HasPrefix(data, []byte("SSHKRL")) {
		return true, "a KRL is not supported"
	}
	for text := range bytes.SplitSeq(data, []byte("\n")) {
		k, _, _, _, err := ssh.ParseAuthorizedKey(text)
		if err != nil {
			continue
		}
		for _, key := range keys {
			if bytes.Equal(k.Marshal(), key.Marshal()) {
				return true, "the key is revoked"
			}
		}
	}
	return false, ""
}
