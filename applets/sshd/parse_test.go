package sshd

import (
	"bytes"
	"crypto/ed25519"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"golang.org/x/crypto/ssh"
)

func fixedKey(t testing.TB) ssh.PublicKey {
	t.Helper()
	s, err := ssh.NewSignerFromSigner(ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, ed25519.SeedSize)))
	if err != nil {
		t.Fatal(err)
	}
	return s.PublicKey()
}

func TestParseOptions(t *testing.T) {
	for _, bad := range []string{
		"command", `command=x`, `command="x`, `command="x"y"`, `command="x\"`, "restrict=\"x\"", `from="10.0.0.0/99"`, `environment="A"`,
		`environment="A B=1"`, `permitopen="h"`, `permitopen="h:0"`, `expiry-time="2020"`, "cert-authority", `principals="x"`, "nope", "",
	} {
		if g, err := parseOptions([]string{bad}, time.UTC); err == nil {
			t.Errorf("parseOptions(%q) = %+v", bad, g)
		}
	}
	g, err := parseOptions([]string{"restrict", "PTY", `Command="a \"b\" \\c"`, `permitopen="h:*"`, `permitlisten="8080"`}, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if g.noPTY || !g.noForward || !g.noAgent || g.command != `a "b" \\c` || len(g.open) != 1 || g.listen[0].Port != 8080 {
		t.Errorf("the options are %+v", g)
	}
	if _, err := parseOptions([]string{`command="a"`, `command="b"`}, time.UTC); err == nil {
		t.Error("two commands are valid")
	}
}

// FuzzFindKey reads files authorized_keys. A key must only log in through a
// line that holds it, and a word before the key must never be lost.
func FuzzFindKey(f *testing.F) {
	key := fixedKey(f)
	line := string(ssh.MarshalAuthorizedKey(key))
	f.Add("", line)
	f.Add(`command="x y",no-pty `, line)
	f.Add("restrict ", "x\n"+line)
	f.Add(`from="10.0.0.1" `, line)
	f.Add("ssh-ed25519 ", line)
	f.Fuzz(func(t *testing.T, opts, rest string) {
		data := opts + rest
		g, num, _ := findKey([]byte(data), key, "10.0.0.1", time.Unix(0, 0), time.UTC)
		if g == nil {
			return
		}
		lines := strings.Split(data, "\n")
		if num < 1 || num > len(lines) || !strings.Contains(lines[num-1], strings.Fields(line)[1]) {
			t.Fatalf("line %d of %q holds no key", num, data)
		}
		first := strings.TrimLeft(lines[num-1], " \t\r")
		if !strings.HasPrefix(first, key.Type()) && !g.noPTY && !g.hasCommand && g.env == nil && g.from == nil && g.open == nil && g.listen == nil &&
			g.expiry.IsZero() && !strings.Contains(strings.ToLower(first), "pty") && !strings.Contains(strings.ToLower(first), "forwarding") &&
			!strings.Contains(strings.ToLower(first), "-rc") && !strings.Contains(first, "tunnel") && !strings.Contains(strings.ToLower(first), "touch") {
			t.Fatalf("the options of %q are lost: %+v", first, g)
		}
	})
}

// FuzzConfig reads files sshd_config.
func FuzzConfig(f *testing.F) {
	f.Add("Port 22\nMatch user a,!b address 10.0.0.0/8\n X11Forwarding no\nMatch all\n PermitOpen a:1 *:*\n")
	f.Add("Include /* /conf\nInclude conf\n")
	f.Add("Subsystem sftp \"a b\" c\nSetEnv A=b\nMaxStartups 1:2:3\nListenAddress [::1]:2\n")
	f.Fuzz(func(t *testing.T, data string) {
		mem := vfs.NewMem()
		w, err := vfs.OpenFile(mem, "conf", vfs.O_WRONLY|vfs.O_CREATE, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, data); err != nil {
			t.Fatal(err)
		}
		_ = w.Close()
		c := &file{inv: &applet.Invocation{FS: mem, Dir: "/", Stderr: io.Discard}}
		if c.read("/conf", nil, 0) != nil {
			return
		}
		c.settings(nil)
		s := c.settings(&peer{user: "a", known: true, groups: []string{"g"}, addr: "10.0.0.1", laddr: "::1", lport: 22})
		s.number("maxauthtries", 6)
		s.time("logingracetime", 0)
	})
}

func TestStartups(t *testing.T) {
	s := &server{base: &settings{one: map[string]string{"maxstartups": "2:50:4"}}}
	if s.drop(0) || s.drop(1) || !s.drop(4) || !s.drop(9) {
		t.Error("the bounds of MaxStartups are wrong")
	}
	n := 0
	for range 1000 {
		if s.drop(2) {
			n++
		}
	}
	if n < 350 || n > 650 {
		t.Errorf("%d of 1000 connections dropped, want about 500", n)
	}
	for _, v := range []string{"", "0", "x", "1:2", "5:30:4", "1:0:2", "1:101:2", "-1"} {
		if _, _, _, ok := parseStartups(v); ok {
			t.Errorf("parseStartups(%q) is valid", v)
		}
	}
}

// TestKeysFile checks which paths of AuthorizedKeysFile start at the home
// directory.
func TestKeysFile(t *testing.T) {
	s := &server{me: &account{Name: "u", UID: 7, Home: "/home/u"}}
	tests := map[string]string{
		".ssh/keys":      "/home/u/.ssh/keys",
		"/etc/keys/%u":   "/etc/keys/u",
		"%h/x/../k%U%%y": "/home/u/k7%y",
	}
	if runtime.GOOS == "windows" {
		tests["C:/keys/%u"] = "C:/keys/u"
	}
	for in, want := range tests {
		if got := s.keysFile(in); got != want {
			t.Errorf("%s: got %q, want %q", in, got, want)
		}
	}
}
