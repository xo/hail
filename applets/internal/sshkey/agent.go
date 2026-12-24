package sshkey

import (
	"context"
	"crypto"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"

	"golang.org/x/crypto/ssh"

	"github.com/xo/hail/applet"
)

// The messages of an agent, as draft-miller-ssh-agent names them.
const (
	AgentFailure            = 5
	AgentSuccess            = 6
	AgentRemoveAllV1        = 9
	AgentList               = 11
	AgentListAnswer         = 12
	AgentSign               = 13
	AgentSignAnswer         = 14
	AgentAdd                = 17
	AgentRemove             = 18
	AgentRemoveAll          = 19
	AgentAddCard            = 20
	AgentRemoveCard         = 21
	AgentLock               = 22
	AgentUnlock             = 23
	AgentAddConstrained     = 25
	AgentAddCardConstrained = 26
	AgentExtension          = 27
	AgentExtensionFailure   = 28
	AgentExtensionAnswer    = 29
)

// The constraints of a key of an agent.
const (
	ConstrainLifetime  = 1
	ConstrainConfirm   = 2
	ConstrainExtension = 255
)

// MaxAgentMessage is the longest message of an agent.
const MaxAgentMessage = 256 * 1024

// ReadAgentMessage reads one message of an agent from r. It checks the
// length before it takes memory for the message. The end of r before a
// message is io.EOF.
func ReadAgentMessage(r io.Reader) ([]byte, error) {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(head[:])
	if n < 1 || n > MaxAgentMessage {
		return nil, ErrFormat
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, fmt.Errorf("reading a message: %w", err)
	}
	return b, nil
}

// WriteAgentMessage writes the message b of an agent to w.
func WriteAgentMessage(w io.Writer, b []byte) error {
	if _, err := w.Write(AppendString(nil, b)); err != nil {
		return fmt.Errorf("writing a message: %w", err)
	}
	return nil
}

// Agent is a connection to an agent. It is the client that ssh-add and
// ssh-keygen use. A program that wants an agent.ExtendedAgent of
// golang.org/x/crypto/ssh/agent makes one from Conn.
type Agent struct {
	// Conn is the connection.
	Conn net.Conn
}

// AgentKey is a key that an agent holds.
type AgentKey struct {
	Key     ssh.PublicKey
	Comment string
}

// DialAgent connects to the agent that SSH_AUTH_SOCK names. It fails with
// ErrAgentAbsent when the variable is not set. The connection ends with
// ctx.
func DialAgent(ctx context.Context, inv *applet.Invocation) (*Agent, error) {
	p := inv.Env.Get("SSH_AUTH_SOCK")
	if p == "" {
		return nil, ErrAgentAbsent
	}
	c, err := inv.SocketsOf().Dial(ctx, "unix", "", inv.Abs(p), 0)
	if err != nil {
		return nil, fmt.Errorf("connecting to the agent: %w", err)
	}
	return &Agent{Conn: c}, nil
}

// Close ends the connection.
func (a *Agent) Close() error {
	if err := a.Conn.Close(); err != nil {
		return fmt.Errorf("closing the agent: %w", err)
	}
	return nil
}

// call sends the message b and returns the answer.
func (a *Agent) call(b []byte) ([]byte, error) {
	if err := WriteAgentMessage(a.Conn, b); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrAgentTalk, err)
	}
	r, err := ReadAgentMessage(a.Conn)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrAgentTalk, err)
	}
	return r, nil
}

// do sends the message b, whose answer is a success or a failure.
func (a *Agent) do(b []byte) error {
	r, err := a.call(b)
	if err != nil {
		return err
	}
	return agentStatus(r[0])
}

// agentStatus returns the error of the answer with the type t.
func agentStatus(t byte) error {
	switch t {
	case AgentSuccess:
		return nil
	case AgentFailure, AgentExtensionFailure, 30, 102:
		return ErrAgentRefused
	}
	return ErrFormat
}

// List returns the keys of the agent. It leaves out a key of a type that
// the package does not know.
func (a *Agent) List() ([]AgentKey, error) {
	b, err := a.call([]byte{AgentList})
	if err != nil {
		return nil, err
	}
	if b[0] != AgentListAnswer {
		if err := agentStatus(b[0]); err != nil {
			return nil, err
		}
		return nil, ErrFormat
	}
	r := NewReader(b[1:])
	n := r.Uint32()
	if n > 2048 {
		return nil, ErrFormat
	}
	var out []AgentKey
	for range n {
		blob, comment := r.Bytes(), r.String()
		if r.Err() != nil {
			return nil, ErrFormat
		}
		if k, err := ParseBlob(blob); err == nil {
			out = append(out, AgentKey{Key: k, Comment: comment})
		}
	}
	return out, nil
}

// Sign signs data with the key key of the agent and the algorithm
// algorithm, or the default of the key when it is "".
func (a *Agent) Sign(key ssh.PublicKey, data []byte, algorithm string) (*ssh.Signature, error) {
	flags := uint32(0)
	if KindOf(key) == KindRSA {
		switch algorithm {
		case ssh.KeyAlgoRSASHA256, ssh.CertAlgoRSASHA256v01:
			flags = 2
		case ssh.KeyAlgoRSASHA512, ssh.CertAlgoRSASHA512v01:
			flags = 4
		}
	}
	m := AppendString([]byte{AgentSign}, key.Marshal())
	m = AppendString(m, data)
	b, err := a.call(binary.BigEndian.AppendUint32(m, flags))
	if err != nil {
		return nil, err
	}
	if b[0] != AgentSignAnswer {
		if err := agentStatus(b[0]); err != nil {
			return nil, err
		}
		return nil, ErrFormat
	}
	r := NewReader(b[1:])
	sig := &ssh.Signature{}
	if err := ssh.Unmarshal(r.Bytes(), sig); err != nil || r.Err() != nil {
		return nil, ErrFormat
	}
	if flags != 0 && sig.Format != "rsa-sha2-256" && sig.Format != "rsa-sha2-512" {
		return nil, ErrSignAlgorithm
	}
	return sig, nil
}

// SignFunc returns a SignFunc of the key key of the agent.
func (a *Agent) SignFunc(key ssh.PublicKey) SignFunc {
	return func(data []byte, algorithm string) (*ssh.Signature, error) {
		return a.Sign(key, data, algorithm)
	}
}

// Constraints limits the use of a key of an agent.
type Constraints struct {
	// Lifetime is the time in seconds after which the agent drops the
	// key, or 0.
	Lifetime uint32
	// Confirm makes the agent ask the user before each use.
	Confirm bool
}

// Add adds the private key k to the agent, with the certificate cert when
// it is not nil.
func (a *Agent) Add(k *Private, cert *ssh.Certificate, c Constraints) error {
	t := byte(AgentAdd)
	if c != (Constraints{}) {
		t = AgentAddConstrained
	}
	b, err := appendPrivateCert([]byte{t}, k.Key, cert)
	if err != nil {
		return err
	}
	b = AppendString(b, k.Comment)
	if c.Lifetime != 0 {
		b = binary.BigEndian.AppendUint32(append(b, ConstrainLifetime), c.Lifetime)
	}
	if c.Confirm {
		b = append(b, ConstrainConfirm)
	}
	defer clear(b)
	return a.do(b)
}

// appendPrivateCert adds the private key key with the certificate cert to
// the message b, in the form that ReadPrivate reads.
func appendPrivateCert(b []byte, key crypto.Signer, cert *ssh.Certificate) ([]byte, error) {
	if cert == nil {
		return appendPrivate(b, key)
	}
	whole, err := appendPrivate(nil, key)
	if err != nil {
		return nil, err
	}
	defer clear(whole)
	b = AppendString(b, cert.Type())
	b = AppendString(b, cert.Marshal())
	r := NewReader(whole)
	_ = r.Bytes()
	switch KindOf(cert) {
	case KindRSA:
		_, _ = r.Bytes(), r.Bytes() // the modulus and the exponent
	case KindECDSA:
		_, _ = r.Bytes(), r.Bytes() // the curve and the public key
	}
	return append(b, r.Rest()...), nil
}

// Remove removes the key key from the agent.
func (a *Agent) Remove(key ssh.PublicKey) error {
	return a.do(AppendString([]byte{AgentRemove}, key.Marshal()))
}

// RemoveAll removes all keys from the agent.
func (a *Agent) RemoveAll() error {
	err := a.do([]byte{AgentRemoveAll})
	// OpenSSH also sends the message of the version 1, and does not look
	// at its answer.
	_, _ = a.call([]byte{AgentRemoveAllV1})
	return err
}

// Lock locks the agent with the password pass.
func (a *Agent) Lock(pass []byte) error {
	return a.do(AppendString([]byte{AgentLock}, pass))
}

// Unlock unlocks the agent with the password pass.
func (a *Agent) Unlock(pass []byte) error {
	return a.do(AppendString([]byte{AgentUnlock}, pass))
}

// Extensions returns the names of the extensions of the agent.
func (a *Agent) Extensions() ([]string, error) {
	b, err := a.call(AppendString([]byte{AgentExtension}, "query"))
	if err != nil {
		return nil, err
	}
	if b[0] != AgentExtensionAnswer {
		if err := agentStatus(b[0]); err != nil && !errors.Is(err, ErrFormat) {
			return nil, err
		}
		return nil, ErrFormat
	}
	r := NewReader(b[1:])
	if r.String() != "query" {
		return nil, ErrFormat
	}
	var out []string
	for len(r.Rest()) > 0 {
		s := r.String()
		if r.Err() != nil {
			return nil, ErrFormat
		}
		out = append(out, s)
	}
	return out, nil
}
