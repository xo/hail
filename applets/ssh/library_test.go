//go:build !tinygo

package ssh

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// The tests of this file call functions of x/crypto that link the signature
// of ML-DSA, which TinyGo cannot compile in a useful time. The build by
// TinyGo reads no key with a passphrase. It does use an agent, so TestAgent
// leaves that part of it without a test.

// TestOpenSSHPassphrase logs in with a key that a passphrase protects.
func TestOpenSSHPassphrase(t *testing.T) {
	e := newEnv(t)
	e.openSSH()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "test", []byte("open sesame"))
	if err != nil {
		t.Fatal(err)
	}
	locked := e.keyFile("locked", priv, pem.EncodeToMemory(block))
	e.write("authorized", string(ssh.MarshalAuthorizedKey(locked.PublicKey())), 0o600)
	e.ssh("", "-i", e.path("locked"), target, "true").want(t, 255, "", "Permission denied")
	e.askpass("open sesame")
	r := e.ssh("", "-v", "-i", e.path("locked"), target, "echo in")
	r.want(t, 0, "in\n", "")
	if strings.Contains(r.stderr, "sesame") {
		t.Error("the log holds the passphrase")
	}
}

// TestAgent logs in with a key of an agent, and forwards the agent only
// when a flag asks for it.
func TestAgent(t *testing.T) {
	e := newEnv(t)
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ring := agent.NewKeyring()
	if err := ring.Add(agent.AddedKey{PrivateKey: priv, Comment: "in the agent"}); err != nil {
		t.Fatal(err)
	}
	l, err := applet.SystemHost().Sockets.Listen(t.Context(), "unix", e.path("agent"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_ = agent.ServeAgent(ring, c)
			}()
		}
	}()
	want, _ := ssh.NewSignerFromKey(priv)
	e.goServer(&ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if equalKeys(key, want.PublicKey()) {
			return nil, nil
		}
		return nil, errWrong
	}})
	e.ssh("", target, "hello").want(t, 255, "", "Permission denied (publickey).")
	e.vars = append(e.vars, "SSH_AUTH_SOCK="+e.path("agent"))
	e.ssh("", target, "hello").want(t, 0, "hello", "")
	e.ssh("", "-o", "IdentityAgent=none", target, "hello").want(t, 255, "", "Permission denied")
	e.ssh("", "-o", "IdentitiesOnly=yes", target, "hello").want(t, 255, "", "Permission denied")
	e.ssh("", target, "agent").want(t, 0, "no agent", "")
	e.ssh("", "-A", target, "agent").want(t, 0, "in the agent", "")
	e.ssh("", "-A", "-a", target, "agent").want(t, 0, "no agent", "")
	e.ssh("", "-a", "-A", target, "agent").want(t, 0, "in the agent", "")
}
