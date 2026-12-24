package sshadd

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/sshkey"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

// TestMain lets the binary of the tests be the starter of the runs of the
// reference.
func TestMain(m *testing.M) {
	proc.RunStarter(os.Args)
	os.Exit(m.Run())
}

// TestGolden runs the cases of ssh-add and compares the answers with
// OpenSSH. The tests of the package sshagent run ssh-add against agents.
func TestGolden(t *testing.T) {
	applettest.Golden(t, SshAdd)
}

// answers is a connection to an agent that sends the bytes of r, whatever
// ssh-add asks, and keeps what ssh-add sends.
type answers struct {
	net.Conn
	r    io.Reader
	sent bytes.Buffer
}

func (a *answers) Read(p []byte) (int, error)  { return a.r.Read(p) }
func (a *answers) Write(p []byte) (int, error) { return a.sent.Write(p) }
func (a *answers) Close() error                { return nil }

// sockets gives every program the connection c.
type sockets struct {
	applet.Sockets
	c *answers
}

func (s sockets) Dial(context.Context, string, string, string, time.Duration) (net.Conn, error) {
	return s.c, nil
}

// users is a database of users with one user and an empty home directory.
type users struct{ applet.Users }

func (users) IDs() (applet.IDs, error) { return applet.IDs{}, nil }
func (users) LookupUser(string, int, bool) (applet.User, error) {
	return applet.User{Name: "tester", Home: "/w"}, nil
}

// runAgainst runs args against an agent that sends answer, with the file k in the
// working directory.
func runAgainst(t testing.TB, args []string, file, stdin, answer string) (string, *answers, int) {
	t.Helper()
	mem := vfs.NewMem()
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := applettest.MakeTree(mem, "w", []applettest.File{{Path: "k", Data: file, Mode: "600"}}, 0o22); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	c := &answers{r: strings.NewReader(answer)}
	inv := &applet.Invocation{
		Args: append([]string{"ssh-add"}, args...), Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &out,
		FS: applettest.System(mem), Dir: "/w", Env: applet.Environ{"SSH_AUTH_SOCK=/agent"}, Umask: 0o22,
		Host: applet.SystemHost(), Applet: "ssh-add", Direct: true,
	}
	inv.Host.Users, inv.Host.Sockets, inv.Host.Terms = users{}, sockets{c: c}, nil
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res := SshAdd.Run(ctx, inv)
	if ctx.Err() != nil {
		t.Errorf("ssh-add %q does not end", args)
	}
	return out.String(), c, res.Status
}

// message returns the message b as the agent sends it.
func message(b ...byte) string {
	return string(sshkey.AppendString(nil, b))
}

// TestBadAgent checks what ssh-add says about an agent that talks nonsense.
func TestBadAgent(t *testing.T) {
	for _, tt := range []struct {
		args, answer, want string
		status             int
	}{
		{"-l", "", "error fetching identities: communication with agent failed\n", 1},
		{"-l", message(sshkey.AgentFailure), "error fetching identities: agent refused operation\n", 1},
		{"-l", message(sshkey.AgentListAnswer, 0xff, 0xff, 0xff, 0xff), "error fetching identities: invalid format\n", 1},
		{"-l", "\xff\xff\xff\xff", "error fetching identities: invalid format\n", 1},
		{"-l", message(sshkey.AgentListAnswer, 0, 0, 0, 1, 0, 0, 0, 9), "error fetching identities: invalid format\n", 1},
		{"-D", message(sshkey.AgentFailure), "Failed to remove all identities.\n", 1},
		{"-Q", message(sshkey.AgentFailure), "unable to query supported extensions: agent refused operation\r\n", 255},
		{"", "", "", 1},
		{"-K", "", "ssh-add: the flag -K is not supported by this ssh-add\n", 1},
	} {
		if out, _, st := runAgainst(t, strings.Fields(tt.args), "", "", tt.answer); st != tt.status || out != tt.want {
			t.Errorf("ssh-add %s = %d, %q, want %d, %q", tt.args, st, out, tt.status, tt.want)
		}
	}
}

// TestSecrets checks that no message holds a passphrase or a password.
func TestSecrets(t *testing.T) {
	k, err := sshkey.Generate(sshkey.KindED25519, 0)
	if err != nil {
		t.Fatal(err)
	}
	b, err := sshkey.MarshalPrivate(k, sshkey.MarshalOptions{Passphrase: []byte("hunter22"), Rounds: 1})
	if err != nil {
		t.Fatal(err)
	}
	out, c, st := runAgainst(t, []string{"-v", "k"}, string(b), "hunter23\nhunter22\n", message(sshkey.AgentSuccess))
	if st != 0 || !strings.Contains(out, "Bad passphrase, try again for k: ") || strings.Contains(out, "hunter") {
		t.Errorf("ssh-add = %d, %q", st, out)
	}
	if strings.Contains(c.sent.String(), "hunter") {
		t.Error("the agent gets the passphrase")
	}
	out, c, st = runAgainst(t, []string{"-x"}, "", "hunter22\nhunter22\n", message(sshkey.AgentSuccess))
	if st != 0 || strings.Contains(out, "hunter") || !strings.Contains(c.sent.String(), "hunter22") {
		t.Errorf("ssh-add -x = %d, %q", st, out)
	}
}

// TestHelp checks --help and --version.
func TestHelp(t *testing.T) {
	if out, _, st := runAgainst(t, []string{"--help"}, "", "", ""); st != 0 || !strings.HasPrefix(out, "Usage: ssh-add") {
		t.Errorf("--help = %d, %q", st, out)
	}
	if out, _, st := runAgainst(t, []string{"--version"}, "", "", ""); st != 0 || !strings.HasPrefix(out, "OpenSSH_10.6p2\n") {
		t.Errorf("--version = %d, %q", st, out)
	}
}

// FuzzRun runs ssh-add on a random file against an agent that sends random
// bytes.
func FuzzRun(f *testing.F) {
	pub := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAc2ntbQuRh1ZA5sgXopvM89cxtDT4WDnXHXtUyKhRMz c\n"
	for _, a := range []string{"-l", "-L", "-D", "-Q", "k", "-d k", "-T k", "-d -", "-", "-x", "-X", "-t 1h -c k", "-lE md5"} {
		f.Add(a, pub, "pw\n", message(sshkey.AgentSuccess)+message(sshkey.AgentListAnswer, 0, 0, 0, 0))
	}
	f.Fuzz(func(t *testing.T, args, file, stdin, answer string) {
		if out, _, _ := runAgainst(t, strings.Fields(args), file, stdin, answer); strings.Contains(out, "panic") && !strings.Contains(args+file+stdin+answer, "panic") {
			t.Error(out)
		}
	})
}
