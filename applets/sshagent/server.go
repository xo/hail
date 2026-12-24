package sshagent

import (
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sshkey"
)

// The bounds of the agent. ssh-agent has no bound on the keys, but ssh-add
// reads a list of at most maxKeys.
const (
	maxKeys     = 2048
	maxClients  = 256
	maxSessions = 16
	maxSession  = 128
	maxFails    = 100
)

// The names of the extensions that the agent knows.
const (
	extBind  = "session-bind@openssh.com"
	extQuery = "query"
)

// errProtocol is the error of a message to lock the agent that has no
// password. As in ssh-agent, the agent then ends, because the user wanted
// it locked.
var errProtocol = errors.New("the message to lock the agent has no password")

// identity is a key of the agent.
type identity struct {
	public  ssh.PublicKey
	key     crypto.Signer
	blob    string
	comment string
	// death is the time when the agent drops the key, or zero.
	death   time.Time
	confirm bool
}

// server holds the keys of an agent and answers its clients.
type server struct {
	inv  *applet.Invocation
	log  *sshkey.Log
	hash sshkey.Hash
	// lifetime is the lifetime of a key that comes without one, or 0.
	lifetime time.Duration

	mu   sync.Mutex
	keys []*identity
	// salt and lock hold the salted hash of the password while the agent
	// is locked. lock is nil when it is not.
	salt, lock []byte
	fails      int
}

// session is what the agent knows of the server that a connection serves.
type session struct {
	id        string
	key       string
	forwarded bool
}

// client is one connection to the agent.
type client struct {
	sessions []session
}

// serve answers the connections of l until ctx ends or l fails.
func (s *server) serve(ctx context.Context, l net.Listener) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	slots := make(chan struct{}, maxClients)
	var tasks sync.WaitGroup
	defer tasks.Wait()
	tasks.Add(1)
	applet.Go(func() {
		defer tasks.Done()
		s.reaper(ctx)
	})
	// A listener does not see the end of the context that serve made.
	stop := context.AfterFunc(ctx, func() { _ = l.Close() })
	defer stop()
	for {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return context.Cause(ctx)
		}
		c, err := l.Accept()
		if err != nil {
			err = fmt.Errorf("accepting a connection: %w", err)
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				cancel(err)
				return context.Cause(ctx)
			}
			// The process has too many files open, for example.
			s.log.Errorf("%v", err)
			<-slots
			_ = s.inv.Sleep(ctx, time.Second)
			continue
		}
		tasks.Add(1)
		applet.Go(func() {
			defer tasks.Done()
			defer func() { <-slots }()
			if err := s.talk(ctx, c); err != nil {
				cancel(err)
			}
		})
	}
}

// reaper drops the keys whose lifetime ended, at least once in ten
// seconds, so that no such key stays in the memory. Every message drops
// them too, so that no client sees one.
func (s *server) reaper(ctx context.Context) {
	for {
		wait := 10 * time.Second
		s.mu.Lock()
		now := s.inv.Now()
		s.reap(now)
		for _, k := range s.keys {
			if !k.death.IsZero() {
				wait = min(wait, max(k.death.Sub(now), 10*time.Millisecond))
			}
		}
		s.mu.Unlock()
		if s.inv.Sleep(ctx, wait) != nil {
			return
		}
	}
}

// talk answers the messages of the connection c until it ends. An error
// ends the agent.
func (s *server) talk(ctx context.Context, c net.Conn) error {
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer func() {
		stop()
		_ = c.Close()
	}()
	cl := &client{}
	for {
		m, err := sshkey.ReadAgentMessage(c)
		if err != nil {
			if !errors.Is(err, io.EOF) && ctx.Err() == nil {
				s.log.Verbosef("%s", sshkey.ErrorText(err))
			}
			return nil
		}
		a, err := s.answer(ctx, cl, m)
		clear(m)
		if err != nil {
			return err
		}
		if err := sshkey.WriteAgentMessage(c, a); err != nil {
			return nil
		}
	}
}

// status returns the answer for a success or a failure.
func status(ok bool) []byte {
	if ok {
		return []byte{sshkey.AgentSuccess}
	}
	return []byte{sshkey.AgentFailure}
}

// answer returns the answer to the message m of the client c.
func (s *server) answer(ctx context.Context, c *client, m []byte) ([]byte, error) {
	r := sshkey.NewReader(m[1:])
	if m[0] == sshkey.AgentSign {
		return s.sign(ctx, r), nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reap(s.inv.Now())
	s.log.Verbosef("message of the type %d", m[0])
	switch m[0] {
	case sshkey.AgentUnlock, sshkey.AgentLock:
		return s.setLock(ctx, r, m[0] == sshkey.AgentLock)
	case sshkey.AgentList:
		return s.list(), nil
	case sshkey.AgentExtension:
		return s.extension(c, r), nil
	}
	if s.lock != nil {
		return status(false), nil
	}
	switch m[0] {
	case sshkey.AgentRemoveAll, sshkey.AgentRemoveAllV1:
		s.dropAll()
		return status(true), nil
	case sshkey.AgentAdd, sshkey.AgentAddConstrained:
		return status(s.add(r)), nil
	case sshkey.AgentRemove:
		return status(s.remove(r)), nil
	}
	s.log.Errorf("Unknown message %d", m[0])
	return status(false), nil
}

// find returns the key with the blob blob and its index, or nil.
func (s *server) find(blob string) (*identity, int) {
	for i, k := range s.keys {
		if k.blob == blob {
			return k, i
		}
	}
	return nil, -1
}

// reap drops the keys whose lifetime ended before now.
func (s *server) reap(now time.Time) {
	kept := s.keys[:0]
	for _, k := range s.keys {
		if k.death.IsZero() || now.Before(k.death) {
			kept = append(kept, k)
		}
	}
	clear(s.keys[len(kept):])
	s.keys = kept
}

// dropAll drops all keys.
func (s *server) dropAll() {
	clear(s.keys)
	s.keys = nil
}

// list returns the public keys. A locked agent shows none.
func (s *server) list() []byte {
	keys := s.keys
	if s.lock != nil {
		keys = nil
	}
	b := binary.BigEndian.AppendUint32([]byte{sshkey.AgentListAnswer}, uint32(len(keys)))
	for _, k := range keys {
		b = sshkey.AppendString(b, k.blob)
		b = sshkey.AppendString(b, k.comment)
	}
	return b
}

// sign signs data with a key. It holds no lock while the user answers, so
// that other clients go on.
func (s *server) sign(ctx context.Context, r *sshkey.Reader) []byte {
	blob, data, flags := r.Bytes(), r.Bytes(), r.Uint32()
	if r.Err() != nil {
		s.log.Errorf("process_sign_request2: parse: %s", sshkey.ErrFormat)
		return status(false)
	}
	pub, err := sshkey.ParseBlob(blob)
	if err != nil {
		s.log.Errorf("process_sign_request2: parse: %s", sshkey.ErrorText(err))
		return status(false)
	}
	k := s.usable(string(pub.Marshal()))
	if k == nil {
		s.log.Verbosef("process_sign_request2: %s key not found", sshkey.TypeName(pub))
		return status(false)
	}
	if k.confirm {
		text := fmt.Sprintf("Allow use of key %s?\nKey fingerprint %s.", k.comment, sshkey.Fingerprint(k.public, s.hash))
		if !sshkey.AskPermission(ctx, s.inv, text) {
			s.log.Verbosef("process_sign_request2: user refused key")
			return status(false)
		}
		// The key can be gone, or the agent locked, since the question.
		if s.usable(k.blob) != k {
			return status(false)
		}
	}
	sig, err := signature(k.key, data, flags)
	if err != nil {
		s.log.Errorf("process_sign_request2: sshkey_sign: %s", sshkey.ErrorText(err))
		return status(false)
	}
	return sshkey.AppendString([]byte{sshkey.AgentSignAnswer}, ssh.Marshal(sig))
}

// usable returns the key with the blob blob when a client can use it now,
// or nil.
func (s *server) usable(blob string) *identity {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reap(s.inv.Now())
	if s.lock != nil {
		return nil
	}
	k, _ := s.find(blob)
	return k
}

// signature signs data with key. The flags choose the hash of an RSA key:
// 2 is SHA-256, 4 is SHA-512, and none of them is SHA-1.
func signature(key crypto.Signer, data []byte, flags uint32) (*ssh.Signature, error) {
	signer, err := (&sshkey.Private{Key: key}).Signer()
	if err != nil {
		return nil, err
	}
	algorithm := ""
	if sshkey.KindOf(signer.PublicKey()) == sshkey.KindRSA {
		switch {
		case flags&2 != 0:
			algorithm = ssh.KeyAlgoRSASHA256
		case flags&4 != 0:
			algorithm = ssh.KeyAlgoRSASHA512
		}
	}
	return sshkey.SignWith(signer)(data, algorithm)
}

// add adds the private key of a message, or gives the key that the agent
// has a new comment and new constraints.
func (s *server) add(r *sshkey.Reader) bool {
	key, cert, err := r.ReadPrivate()
	comment := r.String()
	if err == nil {
		err = r.Err()
	}
	if err != nil {
		s.log.Errorf("process_add_identity: parse: %s", sshkey.ErrorText(err))
		return false
	}
	k := &identity{key: key, comment: comment}
	if !s.constrain(r, k) {
		return false
	}
	if cert != nil {
		k.public = cert
	} else if k.public = (&sshkey.Private{Key: key}).Public(); k.public == nil {
		s.log.Errorf("process_add_identity: %s", sshkey.ErrUnknownType)
		return false
	}
	k.blob = string(k.public.Marshal())
	if k.death.IsZero() && s.lifetime > 0 {
		k.death = s.inv.Now().Add(s.lifetime)
	}
	if _, i := s.find(k.blob); i >= 0 {
		s.keys[i] = k
		return true
	}
	if len(s.keys) >= maxKeys {
		s.log.Errorf("process_add_identity: the agent holds %d keys, which is the most", maxKeys)
		return false
	}
	s.keys = append(s.keys, k)
	return true
}

// constrain reads the constraints of the key k. A constraint that the
// agent does not know refuses the key.
func (s *server) constrain(r *sshkey.Reader, k *identity) bool {
	fail := func(format string, args ...any) bool {
		s.log.Errorf("parse_key_constraints: "+format, args...)
		s.log.Errorf("process_add_identity: failed to parse constraints")
		return false
	}
	for len(r.Rest()) > 0 {
		switch t := r.Byte(); t {
		case sshkey.ConstrainLifetime:
			if !k.death.IsZero() {
				return fail("lifetime already set")
			}
			n := r.Uint32()
			if r.Err() != nil {
				return fail("parse lifetime constraint: %s", sshkey.ErrFormat)
			}
			k.death = s.inv.Now().Add(time.Duration(n) * time.Second)
		case sshkey.ConstrainConfirm:
			if k.confirm {
				return fail("confirm already set")
			}
			k.confirm = true
		case sshkey.ConstrainExtension:
			return fail("unsupported constraint \"%s\"", r.String())
		default:
			return fail("Unknown constraint %d", t)
		}
	}
	return true
}

// remove drops the key of a message.
func (s *server) remove(r *sshkey.Reader) bool {
	pub, err := sshkey.ParseBlob(r.Bytes())
	if err == nil {
		err = r.Err()
	}
	if err != nil {
		s.log.Errorf("process_remove_identity: parse key: %s", sshkey.ErrorText(err))
		return false
	}
	_, i := s.find(string(pub.Marshal()))
	if i < 0 {
		return false
	}
	copy(s.keys[i:], s.keys[i+1:])
	s.keys[len(s.keys)-1] = nil
	s.keys = s.keys[:len(s.keys)-1]
	return true
}

// setLock locks or unlocks the agent. Each wrong password makes the next
// answer 0.1 seconds slower, up to 10 seconds, and all other clients wait
// too, so that many connections guess no faster than one.
func (s *server) setLock(ctx context.Context, r *sshkey.Reader, lock bool) ([]byte, error) {
	pass := r.Bytes()
	if r.Err() != nil {
		return nil, errProtocol
	}
	switch {
	case len(pass) == 0:
	case lock && s.lock == nil:
		salt := make([]byte, sha256.Size)
		if _, err := rand.Read(salt); err != nil {
			return nil, fmt.Errorf("reading random bytes: %w", err)
		}
		s.salt, s.lock = salt, hashPassword(salt, pass)
		return status(true), nil
	case !lock && s.lock != nil:
		if hmac.Equal(hashPassword(s.salt, pass), s.lock) {
			s.salt, s.lock, s.fails = nil, nil, 0
			return status(true), nil
		}
		s.fails = min(s.fails+1, maxFails)
		_ = s.inv.Sleep(ctx, time.Duration(s.fails)*100*time.Millisecond)
	}
	return status(false), nil
}

// hashPassword returns the hash of the password pass with salt. It lives
// only in the memory of the agent, beside the keys.
func hashPassword(salt, pass []byte) []byte {
	h := hmac.New(sha256.New, salt)
	h.Write(pass)
	return h.Sum(nil)
}

// extension answers a message of an extension.
func (s *server) extension(c *client, r *sshkey.Reader) []byte {
	name := r.String()
	switch {
	case r.Err() != nil:
	case name == extBind:
		if s.bind(c, r) {
			return status(true)
		}
		return []byte{sshkey.AgentExtensionFailure}
	case name == extQuery && s.lock == nil:
		b := sshkey.AppendString([]byte{sshkey.AgentExtensionAnswer}, extQuery)
		return sshkey.AppendString(b, extBind)
	}
	return status(false)
}

// bind records the session of the server that the client c connected to,
// after a check that the key of the server signed it.
func (s *server) bind(c *client, r *sshkey.Reader) bool {
	blob, id, sigBlob, forwarded := r.Bytes(), r.Bytes(), r.Bytes(), r.Byte() != 0
	fail := func(text string) bool {
		s.log.Errorf("process_ext_session_bind: %s", text)
		return false
	}
	if r.Err() != nil {
		return fail("parse: " + sshkey.ErrFormat.Error())
	}
	key, err := sshkey.ParseBlob(blob)
	if err != nil {
		return fail("parse: " + sshkey.ErrorText(err))
	}
	if len(id) > maxSession {
		return fail("session ID too long")
	}
	var sig ssh.Signature
	if ssh.Unmarshal(sigBlob, &sig) != nil || sshkey.Plain(key).Verify(id, &sig) != nil {
		return fail("sshkey_verify: " + sshkey.ErrSignature.Error())
	}
	next := session{id: string(id), key: string(key.Marshal()), forwarded: forwarded}
	for _, o := range c.sessions {
		switch {
		case !o.forwarded:
			return fail("attempt to bind session ID to socket previously bound for authentication attempt")
		case o.id == next.id && o.key == next.key:
			return true
		case o.id == next.id:
			return fail("session ID recorded against different key")
		}
	}
	if len(c.sessions) >= maxSessions {
		return fail("too many session IDs recorded")
	}
	c.sessions = append(c.sessions, next)
	return true
}
