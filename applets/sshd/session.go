package sshd

import (
	"context"
	"io"
	"path"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sshconf"
	"github.com/xo/hail/applets/internal/sshpipe"
	"golang.org/x/crypto/ssh"
)

// The messages of RFC 4254 for a session.
type (
	envMsg    struct{ Name, Value string }
	execMsg   struct{ Command string }
	signalMsg struct{ Signal string }
	statusMsg struct{ Status uint32 }
	killedMsg struct {
		Signal     string
		CoreDumped bool
		Message    string
		Language   string
	}
)

// signals holds the signals that RFC 4254 names, by their number.
var signals = map[string]syscall.Signal{
	"HUP": 1, "INT": 2, "QUIT": 3, "ILL": 4, "ABRT": 6, "FPE": 8, "KILL": 9, "USR1": 10, "SEGV": 11, "USR2": 12,
	"PIPE": 13, "ALRM": 14, "TERM": 15,
}

// session is one channel that runs a program.
type session struct {
	c    *connection
	ch   ssh.Channel
	env  []string
	size int
	// sock is the path of the socket of the agent of the client, or "".
	sock   string
	remove func()
	// signals carries the signals of the client to the program.
	signals chan syscall.Signal
	// gone is true after the client said that it reads no more.
	gone atomic.Bool
}

// session takes the channel nc, unless the client has as many sessions as
// MaxSessions allows.
func (c *connection) session(ctx context.Context, nc ssh.NewChannel) {
	c.mu.Lock()
	full := c.closed || c.sessions >= c.set.number("maxsessions", 10)
	if !full {
		c.sessions++
	}
	c.mu.Unlock()
	if full {
		_ = nc.Reject(ssh.ConnectionFailed, "open failed")
		return
	}
	c.goTask(func() {
		defer func() {
			c.mu.Lock()
			c.sessions--
			c.mu.Unlock()
		}()
		ch, reqs, err := nc.Accept()
		if err != nil {
			return
		}
		s := &session{c: c, ch: ch, remove: func() {}, signals: make(chan syscall.Signal, 4)}
		s.serve(ctx, reqs)
	})
}

// serve answers the requests of the session, and runs its one program.
func (s *session) serve(ctx context.Context, reqs <-chan *ssh.Request) {
	defer s.ch.Close()
	var program *applet.Task
	for r := range reqs {
		ok := false
		var start func()
		switch r.Type {
		case "env":
			ok = program == nil && s.setEnv(r.Payload)
		case "shell", "exec", "subsystem":
			if program == nil {
				start = s.program(ctx, r)
				ok = start != nil
			}
		case "signal":
			ok = s.signal(r.Payload)
		case sshpipe.AgentRequest:
			ok = program == nil && s.agent(ctx)
		case sshpipe.EndOfWrite:
			s.gone.Store(true)
			ok = true
		}
		// A terminal (pty-req) and X11 (x11-req) are refused.
		if r.WantReply {
			_ = r.Reply(ok, nil)
		}
		if start != nil {
			// After the answer, so that no output comes before it.
			program = applet.Go(start)
		}
	}
	if program != nil {
		if err := program.Wait(); err != nil {
			s.c.s.logf(levelError, "a session ended: %s", err)
		}
	}
	s.remove()
}

// setEnv keeps a variable that AcceptEnv lets the client set.
func (s *session) setEnv(payload []byte) bool {
	var m envMsg
	if ssh.Unmarshal(payload, &m) != nil || !validName(m.Name) || strings.Contains(m.Value, "\x00") {
		return false
	}
	if sshconf.MatchWords(m.Name, s.c.set.all["acceptenv"]) != sshconf.Matched {
		return false
	}
	if s.size += len(m.Name) + len(m.Value); len(s.env) >= maxEnv || s.size > maxEnvBytes {
		return false
	}
	s.env = append(s.env, m.Name+"="+m.Value)
	return true
}

// signal sends a signal of the client to the program.
func (s *session) signal(payload []byte) bool {
	var m signalMsg
	if ssh.Unmarshal(payload, &m) != nil {
		return false
	}
	sig, ok := signals[m.Signal]
	if !ok {
		return false
	}
	select {
	case s.signals <- sig:
		return true
	default:
		return false
	}
}

// agent opens the socket of the agent of the client, when the
// configuration and the key allow it.
func (s *session) agent(ctx context.Context) bool {
	c := s.c
	if s.sock != "" || c.key.noAgent || !c.set.yes("allowagentforwarding", true) || c.set.yes("disableforwarding", false) {
		return false
	}
	sock, remove, err := c.agent(ctx)
	if err != nil {
		c.s.logf(levelError, "agent forwarding: %s", applet.ErrorText(err))
		return false
	}
	s.sock, s.remove = sock, remove
	return true
}

// internalSFTP is the command that stands for the server of SFTP inside
// sshd.
const internalSFTP = "internal-sftp"

// program returns the function that runs what the request r asks for, or
// nil when the session cannot run it. ForceCommand wins over the command of
// the key, which wins over the one of the client.
func (s *session) program(ctx context.Context, r *ssh.Request) func() {
	c := s.c
	var m execMsg
	if r.Type != "shell" && ssh.Unmarshal(r.Payload, &m) != nil {
		return nil
	}
	if strings.Contains(m.Command, "\x00") {
		return nil
	}
	command, original := m.Command, m.Command
	if r.Type == "subsystem" {
		var ok bool
		if command, ok = c.set.subsystems[m.Command]; !ok {
			c.s.logf(levelInfo, "subsystem request for %s by user %s failed, subsystem not found", m.Command, c.peer.user)
			return nil
		}
		original = command
	}
	forced := true
	if v := c.set.get("forcecommand", "none"); !strings.EqualFold(v, "none") {
		command = v
	} else if c.key.hasCommand {
		command = c.key.command
	} else {
		forced = false
	}
	env := s.environ()
	if forced && original != "" {
		env.set("SSH_ORIGINAL_COMMAND", original)
	}
	argv, arg0, ok := c.s.argv(command, r.Type == "subsystem" || forced)
	if !ok {
		c.s.logf(levelError, "%s needs sshd to run from hail", internalSFTP)
		return nil
	}
	kind := "command"
	switch {
	case forced:
		kind = "forced-command"
	case command == "":
		kind = "shell"
	case r.Type == "subsystem":
		kind = "subsystem"
	}
	c.s.logf(levelVerbose, "Starting session: %s for %s from %s port %d", kind, c.peer.user, c.peer.addr, c.peer.port)
	return func() { s.run(ctx, argv, arg0, env.list) }
}

// argv returns the arguments of the program that runs command, and the name
// that it sees as argv[0]. An empty command is a login shell. Under hail,
// the session runs in hail. A standalone binary of sshd runs the shell of
// the user. service allows internal-sftp.
func (s *server) argv(command string, service bool) (argv []string, arg0 string, ok bool) {
	hail := s.inv.Hail()
	if words := strings.Fields(command); service && len(words) > 0 && words[0] == internalSFTP {
		if hail == "" {
			return nil, "", false
		}
		return append([]string{hail, "--applet=sftp-server"}, words[1:]...), "hail", true
	}
	shell, name := hail, "hail"
	if hail == "" {
		shell = s.shell()
		name = path.Base(shell)
	}
	if command == "" {
		return []string{shell}, "-" + name, true
	}
	if runtime.GOOS == "windows" && hail != "" && strings.HasPrefix(command, "scp ") {
		// PATH can find scp.exe of Windows, which ends with an error as the
		// other side of scp -O.
		return []string{shell, "-O", "hailapplets", "-c", command}, name, true
	}
	return []string{shell, "-c", command}, name, true
}

// ownSession returns the attributes of a program that runs apart from the
// server. Windows has groups of processes, and no sessions.
func ownSession() applet.ProcAttr {
	if runtime.GOOS == "windows" {
		return applet.ProcAttr{NewGroup: true}
	}
	return applet.ProcAttr{Setsid: true}
}

// shell returns the shell of the user in the database of users. Windows has no
// shell there, so it is the sh of PATH.
func (s *server) shell() string {
	switch {
	case s.me.Shell == "" && runtime.GOOS == "windows":
		return "sh"
	case s.me.Shell == "":
		return "/bin/sh"
	}
	return s.me.Shell
}

// defaultPath is the PATH of a session. It names /bin and the folders of
// system programs, which the BSD systems and some Linux systems keep apart
// from /usr/bin. FreeBSD has cat and ls only in /bin.
const defaultPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// windowsNames holds the variables of the server that a session on Windows gets.
// Many programs of Windows do not start without the first ones, and no fixed
// PATH finds the programs there. None of them holds a secret.
var windowsNames = []string{
	"SYSTEMROOT", "WINDIR", "SYSTEMDRIVE", "COMSPEC", "PATHEXT", "PATH", "TEMP", "TMP", "USERPROFILE", "APPDATA",
	"LOCALAPPDATA", "PROGRAMDATA", "PROGRAMFILES", "NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE", "OS",
}

// environ returns the environment of the program. It starts empty, so that
// no variable of the server reaches a client.
func (s *session) environ() *vars {
	c := s.c
	p, me := c.peer, c.s.me
	shell := c.s.inv.Hail()
	if shell == "" {
		shell = c.s.shell()
	}
	env := newVars(s.env)
	env.set("USER", me.Name)
	env.set("LOGNAME", me.Name)
	env.set("HOME", me.Home)
	env.set("PATH", defaultPath)
	if runtime.GOOS == "windows" {
		for _, name := range windowsNames {
			if v, ok := c.s.inv.Env.Lookup(name); ok {
				env.set(name, v)
			}
		}
	}
	env.set("SHELL", shell)
	if tz, ok := c.s.inv.Env.Lookup("TZ"); ok {
		env.set("TZ", tz)
	}
	if v := strings.ToLower(c.set.get("permituserenvironment", "no")); v != "no" && v != "false" {
		for _, kv := range c.key.env {
			name, value, _ := strings.Cut(kv, "=")
			// Any other value is a list of patterns.
			if v == "yes" || v == "true" || sshconf.MatchList(name, c.set.get("permituserenvironment", "")) == sshconf.Matched {
				env.set(name, value)
			}
		}
	}
	for _, kv := range c.set.all["setenv"] {
		name, value, _ := strings.Cut(kv, "=")
		env.set(name, value)
	}
	client := p.addr + " " + strconv.Itoa(p.port)
	env.set("SSH_CLIENT", client+" "+strconv.Itoa(p.lport))
	env.set("SSH_CONNECTION", client+" "+p.laddr+" "+strconv.Itoa(p.lport))
	if s.sock != "" {
		env.set("SSH_AUTH_SOCK", s.sock)
	}
	return env
}

// vars is an environment in which each name is there once.
type vars struct {
	list []string
}

// newVars returns the environment that holds the variables list.
func newVars(list []string) *vars {
	v := &vars{}
	for _, kv := range list {
		name, value, _ := strings.Cut(kv, "=")
		v.set(name, value)
	}
	return v
}

// set gives the variable name the value value.
func (v *vars) set(name, value string) {
	for i, kv := range v.list {
		if strings.HasPrefix(kv, name+"=") {
			v.list[i] = name + "=" + value
			return
		}
	}
	v.list = append(v.list, name+"="+value)
}

// run runs the program argv in a session of its own, with the channel as
// its files, and sends its status to the client.
func (s *session) run(ctx context.Context, argv []string, arg0 string, env []string) {
	srv := s.c.s
	child := *srv.inv
	child.Stdin = struct{ io.Reader }{s.ch}
	child.Stdout = &output{w: s.ch, gone: &s.gone}
	child.Stderr = s.ch.Stderr()
	child.Env, child.Descriptors = env, nil
	child.Dir = srv.me.Home
	if fi, err := srv.inv.Stat(child.Dir); err != nil || !fi.IsDir() {
		_, _ = io.WriteString(child.Stderr, "Could not chdir to home directory "+child.Dir+"\n")
		child.Dir = "/"
	}
	res := applet.Exit(127)
	if r, ok := srv.inv.Runner.(applet.AttrRunner); ok {
		attr := ownSession()
		attr.Signals, attr.Arg0 = s.signals, arg0
		var err error
		res, err = r.RunAttr(ctx, &child, argv, attr)
		if err != nil {
			srv.logf(levelError, "starting %s: %s", argv[0], applet.ErrorText(err))
			_, _ = io.WriteString(child.Stderr, argv[0]+": "+applet.ErrorText(err)+"\n")
			res = applet.Exit(127)
		}
	} else {
		srv.logf(levelError, "this build of the applet cannot start a program")
	}
	if ctx.Err() != nil {
		// The server or the connection ends, and ended the program. Its status
		// is not the answer of the program, and OpenSSH sends none then.
		_ = s.ch.Close()
		return
	}
	_ = s.ch.CloseWrite()
	if res.Signal != 0 {
		name := "TERM"
		for n, sig := range signals {
			if sig == res.Signal {
				name = n
			}
		}
		_, _ = s.ch.SendRequest("exit-signal", false, ssh.Marshal(&killedMsg{Signal: name}))
	} else {
		_, _ = s.ch.SendRequest("exit-status", false, ssh.Marshal(&statusMsg{uint32(res.Status)}))
	}
	// The end of the channel ends its requests, and so the session.
	_ = s.ch.Close()
}
