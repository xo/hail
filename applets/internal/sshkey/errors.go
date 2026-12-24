package sshkey

import (
	"errors"

	"github.com/xo/hail/applet"
)

// The errors of the package, with the texts of ssherr.c of OpenSSH, which
// its programs print after the name of what failed.
var (
	ErrFormat         = errors.New("invalid format")
	ErrIncomplete     = errors.New("incomplete message")
	ErrArgument       = errors.New("invalid argument")
	ErrUnknownType    = errors.New("unknown or unsupported key type")
	ErrTypeMismatch   = errors.New("key type does not match")
	ErrKeyLength      = errors.New("Invalid key length")
	ErrSignature      = errors.New("incorrect signature")
	ErrSignAlgorithm  = errors.New("signature algorithm not supported")
	ErrShort          = errors.New("passphrase is too short (minimum five characters)")
	ErrCipher         = errors.New("key encrypted using unsupported cipher")
	ErrPassphrase     = errors.New("incorrect passphrase supplied to decrypt private key")
	ErrPermissions    = errors.New("bad permissions")
	ErrCertificate    = errors.New("invalid certificate")
	ErrCertMismatch   = errors.New("certificate does not match key")
	ErrSignKey        = errors.New("invalid certificate signing key")
	ErrNotFound       = errors.New("key not found")
	ErrAgentAbsent    = errors.New("agent not present")
	ErrAgentRefused   = errors.New("agent refused operation")
	ErrAgentTalk      = errors.New("communication with agent failed")
	ErrAgentEmpty     = errors.New("agent contains no identities")
	ErrLibcrypto      = errors.New("error in libcrypto")
	ErrFeature        = errors.New("requested feature not supported")
	errNotCertificate = errors.New("Key is not a certificate")
)

// texts holds the errors whose text a message shows.
var texts = []error{
	ErrFormat, ErrIncomplete, ErrArgument, ErrUnknownType, ErrTypeMismatch, ErrKeyLength,
	ErrSignature, ErrSignAlgorithm, ErrShort, ErrCipher, ErrPassphrase,
	ErrPermissions, ErrCertificate, ErrCertMismatch, ErrSignKey, ErrNotFound,
	ErrAgentAbsent, ErrAgentRefused, ErrAgentTalk, ErrAgentEmpty,
	ErrLibcrypto, ErrFeature,
}

// ErrorText returns the text of err as ssh_err of OpenSSH gives it: the
// text of the error of this package that err wraps, or the text of the
// error of the system.
func ErrorText(err error) string {
	for _, e := range texts {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	return applet.ErrorText(applet.Unwrap(err))
}
