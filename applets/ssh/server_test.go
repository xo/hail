package ssh

import (
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/xo/hail/applet"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// goServer starts a server in the process of the test, with the
// configuration cfg. It answers each command with its text and the status
// 0. It returns the port, and writes the key to known_hosts.
func (e *env) goServer(cfg *ssh.ServerConfig) int {
	t := e.t
	t.Helper()
	cfg.AddHostKey(e.key("gohost"))
	l, err := applet.SystemHost().Sockets.Listen(t.Context(), "tcp4", "127.0.0.1:0")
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
			go serveGo(c, cfg)
		}
	}()
	_, p, _ := net.SplitHostPort(l.Addr().String())
	port, _ := strconv.Atoi(p)
	e.write("known_hosts", "[127.0.0.1]:"+p+" "+read(t, e.path("gohost.pub")), 0o600)
	e.options = []string{"-p", p, "-F", "none"}
	return port
}

func serveGo(c net.Conn, cfg *ssh.ServerConfig) {
	defer c.Close()
	conn, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	defer conn.Close()
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		ch, reqs, err := nc.Accept()
		if err != nil {
			return
		}
		go func() {
			for r := range reqs {
				if r.Type == "auth-agent-req@openssh.com" {
					_ = r.Reply(true, nil)
					continue
				}
				var m execMsg
				if r.Type != "exec" || ssh.Unmarshal(r.Payload, &m) != nil {
					_ = r.Reply(false, nil)
					continue
				}
				_ = r.Reply(true, nil)
				out := m.Command
				if out == "agent" {
					out = agentKeys(conn)
				}
				_, _ = io.WriteString(ch, out)
				if m.Command != "drop" {
					_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(&statusMsg{0}))
				}
				_ = ch.Close()
			}
		}()
	}
}

// agentKeys returns the comments of the keys of the agent that the client
// forwards.
func agentKeys(conn ssh.Conn) string {
	ch, reqs, err := conn.OpenChannel("auth-agent@openssh.com", nil)
	if err != nil {
		return "no agent"
	}
	defer ch.Close()
	go ssh.DiscardRequests(reqs)
	keys, err := agent.NewClient(ch).List()
	if err != nil {
		return err.Error()
	}
	var names []string
	for _, k := range keys {
		names = append(names, k.Comment)
	}
	return strings.Join(names, ",")
}

var errWrong = errors.New("wrong")

// TestPassword checks the password, its prompt and the number of prompts.
func TestPassword(t *testing.T) {
	e := newEnv(t)
	var mu sync.Mutex
	tries := 0
	e.goServer(&ssh.ServerConfig{
		MaxAuthTries: 20,
		PasswordCallback: func(m ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			mu.Lock()
			defer mu.Unlock()
			tries++
			if string(pass) == "secret word" {
				return nil, nil
			}
			return nil, errWrong
		},
	})
	e.askpass("secret word")
	r := e.ssh("", "-vvv", "u@127.0.0.1", "hello")
	r.want(t, 0, "hello", "")
	if strings.Contains(r.stderr, "secret") {
		t.Error("the log holds the password")
	}
	if got := read(t, e.path("asked")); got != "u@127.0.0.1's password: \n" {
		t.Errorf("asked %q", got)
	}
	tries = 0
	e.askpass("bad")
	e.ssh("", "u@127.0.0.1", "hello").want(t, 255, "", "Permission denied, please try again.\r\nu@127.0.0.1: Permission denied (password).")
	if tries != 3 {
		t.Errorf("%d tries, want 3", tries)
	}
	tries = 0
	e.ssh("", "-o", "BatchMode=yes", "u@127.0.0.1", "hello").want(t, 255, "", "u@127.0.0.1: Permission denied (password).")
	if tries != 0 {
		t.Errorf("BatchMode sent %d passwords", tries)
	}
}

// TestKeyboardInteractive answers the questions of a server.
func TestKeyboardInteractive(t *testing.T) {
	e := newEnv(t)
	e.goServer(&ssh.ServerConfig{
		KeyboardInteractiveCallback: func(_ ssh.ConnMetadata, ask ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			ans, err := ask("", "", []string{"Code\x1b[2J: ", "Again: "}, []bool{true, false})
			if err != nil || len(ans) != 2 || ans[0] != "42" || ans[1] != "42" {
				return nil, errWrong
			}
			return nil, nil
		},
	})
	e.askpass("42")
	e.ssh("", "u@127.0.0.1", "hello").want(t, 0, "hello", "")
	if got := read(t, e.path("asked")); got != "(u@127.0.0.1) Code[2J: \n(u@127.0.0.1) Again: \n" {
		t.Errorf("asked %q", got)
	}
}

// TestServerFaults checks the end of a connection that goes wrong.
func TestServerFaults(t *testing.T) {
	e := newEnv(t)
	port := e.goServer(&ssh.ServerConfig{NoClientAuth: true})
	e.ssh("", target, "drop").want(t, 255, "drop", "")
	e.ssh("", "-c", "aes128-ctr", target, "ok").want(t, 0, "ok", "")
	e.goServer(&ssh.ServerConfig{NoClientAuth: true, Config: ssh.Config{Ciphers: []string{"aes256-ctr"}}})
	e.ssh("", "-c", "aes128-ctr", target, "x").want(t, 255, "", "no matching cipher found. Their offer: aes256-ctr")
	// A server that is not one of SSH.
	echo := echoServer(t)
	e.options = []string{"-F", "none", "-p", strconv.Itoa(echo), "-o", "ConnectTimeout=2"}
	if r := e.ssh("", target, "x"); r.status != 255 || r.stderr == "" {
		t.Errorf("status %d, stderr %q", r.status, r.stderr)
	}
	l, err := applet.SystemHost().Sockets.Listen(t.Context(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, silent, _ := net.SplitHostPort(l.Addr().String())
	e.options = []string{"-F", "none", "-p", silent, "-o", "ConnectTimeout=1"}
	e.ssh("", target, "x").want(t, 255, "", "timed out")
	_ = port
}
