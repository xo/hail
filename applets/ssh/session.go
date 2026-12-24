package ssh

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sshconf"
	"github.com/xo/hail/applets/internal/sshpipe"
	"golang.org/x/crypto/ssh"
)

// The messages of RFC 4254 for a session.
type (
	envMsg    struct{ Name, Value string }
	execMsg   struct{ Command string }
	statusMsg struct{ Status uint32 }
	ptyMsg    struct {
		Term                    string
		Cols, Rows, Width, High uint32
		Modes                   string
	}
	windowMsg struct{ Cols, Rows, Width, High uint32 }
)

// run connects, starts the forwardings, and runs the session. It returns
// the status of the applet.
func (c *client) run(ctx context.Context, o *options) int {
	if cmd := c.conf.get("remotecommand", ""); cmd != "" && !strings.EqualFold(cmd, "none") {
		if len(o.command) > 0 {
			c.errorf("Cannot execute command-line and remote command.")
			return statusError
		}
		if !o.noSession {
			o.command = []string{c.conf.expand(cmd, c.conf.tokens(c.host))}
		}
	}
	switch strings.ToLower(c.conf.get("sessiontype", "default")) {
	case "none":
		o.noSession, o.noTTY = true, true
	case "subsystem":
		o.subsystem = true
	}
	if c.conf.yes("forkafterauthentication", false) {
		c.errorf("ForkAfterAuthentication is not supported by the applet ssh of hail")
		return statusError
	}
	if v := c.conf.get("refuseconnection", ""); v != "" {
		c.errorf("RefuseConnection: %s", v)
		return statusError
	}
	tty := c.wantsTTY(o)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer c.close()
	if err := c.connect(ctx, 0); err != nil {
		return statusError
	}
	if c.conf.yes("permitlocalcommand", false) && c.conf.get("localcommand", "") != "" {
		c.warnf("LocalCommand is not supported by the applet ssh of hail")
	}
	f := newForwarder(ctx, c)
	defer func() {
		_ = c.conn.Close()
		f.wait()
	}()
	if !f.start() {
		return statusError
	}
	alive := c.keepAlive(ctx)
	defer func() {
		cancel()
		_ = alive.Wait()
	}()
	switch {
	case o.stdio != nil:
		return c.stdio(*o.stdio)
	case o.noSession:
		err := c.conn.Wait()
		c.lost(err)
		return statusError
	}
	st := c.session(ctx, o, tty)
	if st >= 0 {
		// The forwarded connections that are open go on to their end.
		f.finish()
		return st
	}
	return statusError
}

// lost writes the message of a connection that the server closed.
func (c *client) lost(err error) {
	if err != nil {
		c.debugf("the connection ended: %s", printable(err.Error()))
	}
	c.warnf("Connection to %s closed by remote host.", c.host)
}

// wantsTTY reports whether the session gets a terminal.
func (c *client) wantsTTY(o *options) bool {
	request := strings.ToLower(c.conf.get("requesttty", "auto"))
	switch {
	case o.noTTY:
		request = "no"
	case o.tty == 1:
		request = "yes"
	case o.tty > 1:
		request = "force"
	}
	if request == "no" || request == "false" {
		return false
	}
	if request == "force" {
		return true
	}
	want := request == "yes" || request == "true" || len(o.command) == 0
	if want && (!c.inv.IsTerminal(0) || c.conf.yes("stdinnull", false)) {
		c.warnf("Pseudo-terminal will not be allocated because stdin is not a terminal.")
		return false
	}
	return want
}

// keepAlive asks the server for an answer when ServerAliveInterval says so,
// and closes the connection when ServerAliveCountMax answers are missing.
func (c *client) keepAlive(ctx context.Context) *applet.Task {
	return applet.Go(func() {
		every := c.conf.time("serveraliveinterval")
		if every <= 0 {
			return
		}
		limit := int32(min(c.conf.number("serveralivecountmax", 3), 1<<20))
		var missing atomic.Int32
		var asks []*applet.Task
		defer func() {
			_ = c.conn.Close()
			for _, t := range asks {
				_ = t.Wait()
			}
		}()
		for c.inv.Sleep(ctx, every) == nil {
			if missing.Load() > 0 {
				if missing.Add(1) > limit {
					c.warnf("Timeout, server %s not responding.", c.host)
					return
				}
				continue
			}
			missing.Store(1)
			asks = append(asks[:0], applet.Go(func() {
				if _, _, err := c.conn.SendRequest(sshpipe.KeepAlive, true, nil); err == nil {
					missing.Store(0)
				}
			}))
		}
	})
}

// input copies the standard input to dst until its end, or until stop
// closes. end runs at the end of the input.
func (c *client) input(dst io.Writer, stop <-chan struct{}, end func()) *applet.Task {
	return applet.Go(func() {
		defer end()
		if c.conf.yes("stdinnull", false) {
			return
		}
		buf := make([]byte, 32*1024)
		for {
			n, stopped, err := c.inv.ReadInput(buf, stop)
			if stopped {
				return
			}
			if n > 0 {
				if _, werr := dst.Write(buf[:n]); werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	})
}

// stdio joins the standard input and output to the endpoint e, for -W.
func (c *client) stdio(e sshconf.Endpoint) int {
	ch, err := c.open(e, nil)
	if err != nil {
		c.errorf("%s\nstdio forwarding failed", openText(err))
		return statusError
	}
	stop := make(chan struct{})
	in := c.input(ch, stop, func() { _ = ch.CloseWrite() })
	_, _ = io.Copy(c.inv.Stdout, ch)
	close(stop)
	_ = ch.Close()
	_ = in.Wait()
	return 0
}

// session opens the session, asks for the command, and copies its files. It
// returns the status of the command, or -1 when the server gave none.
func (c *client) session(ctx context.Context, o *options, tty bool) int {
	ch, reqs, err := c.conn.OpenChannel("session", nil)
	if err != nil {
		c.errorf("%s", openText(err))
		return -1
	}
	defer ch.Close()
	status := make(chan int, 1)
	watch := applet.Go(func() {
		st := -1
		for r := range reqs {
			var m statusMsg
			switch {
			case r.Type == "exit-status" && ssh.Unmarshal(r.Payload, &m) == nil:
				st = int(m.Status & 0xff)
			case r.Type == "exit-signal":
				c.debugf("a signal ended the command")
				st = statusError
			}
			if r.WantReply {
				_ = r.Reply(r.Type == sshpipe.KeepAlive, nil)
			}
		}
		status <- st
	})
	if v := c.conf.get("forwardagent", "no"); !strings.EqualFold(v, "no") && !strings.EqualFold(v, "false") {
		if ok, err := ch.SendRequest(sshpipe.AgentRequest, true, nil); err != nil || !ok {
			c.warnf("the server refused to forward the agent")
		}
	}
	if tty {
		if ok, err := ch.SendRequest("pty-req", true, ssh.Marshal(c.pty())); err != nil || !ok {
			// OpenSSH ends too, although the command could go on without
			// a terminal.
			c.warnf("PTY allocation request failed on channel 0")
			return statusError
		}
	}
	c.sendEnv(ch)
	if !c.start(ch, o) {
		return -1
	}
	st := c.pump(ctx, ch, tty, watch)
	_ = ch.Close()
	if s := <-status; st >= 0 {
		st = s
	}
	if st < 0 {
		c.lost(nil)
	} else if tty {
		c.warnf("Connection to %s closed.", c.host)
	}
	return st
}

// start asks for the shell, the command or the subsystem of o.
func (c *client) start(ch ssh.Channel, o *options) bool {
	kind, payload := "shell", []byte(nil)
	text := strings.Join(o.command, " ")
	switch {
	case o.subsystem:
		kind, payload = "subsystem", ssh.Marshal(&execMsg{text})
		c.debugf("Sending subsystem: %s", text)
	case text != "":
		kind, payload = "exec", ssh.Marshal(&execMsg{text})
		c.debugf("Sending command: %s", text)
	}
	ok, err := ch.SendRequest(kind, true, payload)
	if err != nil {
		c.lost(err)
		return false
	}
	if !ok {
		c.errorf("%s request failed on channel 0", kind)
	}
	return ok
}

// sendEnv sends the variables of SendEnv and SetEnv.
func (c *client) sendEnv(ch ssh.Channel) {
	send := func(name, value string) {
		c.debugf("channel 0: setting env %s", name)
		_, _ = ch.SendRequest("env", false, ssh.Marshal(&envMsg{name, value}))
	}
	var patterns []string
	for _, p := range c.conf.all["sendenv"] {
		if after, ok := strings.CutPrefix(p, "-"); ok {
			for i := len(patterns) - 1; i >= 0; i-- {
				if sshconf.Match(patterns[i], after) {
					patterns = append(patterns[:i], patterns[i+1:]...)
				}
			}
			continue
		}
		patterns = append(patterns, p)
	}
	for _, kv := range c.inv.Env {
		name, value, ok := strings.Cut(kv, "=")
		if ok && sshconf.MatchWords(name, patterns) == sshconf.Matched {
			send(name, value)
		}
	}
	for _, kv := range c.conf.all["setenv"] {
		if name, value, ok := strings.Cut(kv, "="); ok {
			send(name, value)
		}
	}
}

// pty returns the request of a terminal of the size of the one of the user.
func (c *client) pty() *ptyMsg {
	m := &ptyMsg{Term: c.inv.Env.Get("TERM"), Modes: "\x00"}
	if ws, err := c.inv.TerminalSize(0); err == nil {
		m.Cols, m.Rows, m.Width, m.High = uint32(ws.Cols), uint32(ws.Rows), uint32(ws.XPixel), uint32(ws.YPixel)
	}
	return m
}

// eowWait is how long the command can go on after no one reads its output.
const eowWait = 5 * time.Second

// pump copies the files of the session until the server closes the channel,
// which ends watch. The command can close its output and still read its
// input, and its status comes last, so the end of the output is not the end.
// pump returns 0, or -1 when ctx ended.
func (c *client) pump(ctx context.Context, ch ssh.Channel, tty bool, watch *applet.Task) int {
	stop := make(chan struct{})
	var in *applet.Task
	ended := func() { _ = ch.CloseWrite() }
	if tty && c.inv.IsTerminal(0) {
		in = c.keys(ctx, ch, stop)
	} else {
		in = c.input(ch, stop, ended)
	}
	gone, cancel := context.WithCancel(ctx)
	var late *applet.Task
	copyOut := func(dst io.Writer, src io.Reader) {
		if _, err := io.Copy(dst, src); err == nil || late != nil {
			return
		}
		// No one reads the output. The server ends the output of the
		// command, as OpenSSH does for this request.
		_, _ = ch.SendRequest(sshpipe.EndOfWrite, false, nil)
		late = applet.Go(func() {
			if c.inv.Sleep(gone, eowWait) == nil {
				_ = ch.Close()
			}
		})
		_, _ = io.Copy(io.Discard, src)
	}
	errs := applet.Go(func() { _, _ = io.Copy(c.inv.Stderr, ch.Stderr()) })
	copyOut(c.inv.Stdout, ch)
	_ = errs.Wait()
	_ = watch.Wait()
	cancel()
	if late != nil {
		_ = late.Wait()
	}
	close(stop)
	_ = in.Wait()
	if ctx.Err() != nil {
		return -1
	}
	return 0
}

// keys copies the keys of the terminal to the session, and tells the server
// each new size of the window. The terminal is in raw mode until the end.
// The escape character and a stop with Ctrl-Z are not here.
func (c *client) keys(ctx context.Context, ch ssh.Channel, stop <-chan struct{}) *applet.Task {
	return applet.Go(func() {
		s, err := c.inv.OpenSession(c.inv.Stdin, c.inv.Stdout)
		if err != nil {
			c.debugf("the terminal: %s", err)
			_ = ch.CloseWrite()
			return
		}
		defer s.Close()
		if err := s.SetMode(applet.Mode{}); err != nil {
			c.debugf("the mode of the terminal: %s", err)
		}
		kctx, cancel := context.WithCancel(ctx)
		defer cancel()
		end := applet.Go(func() {
			select {
			case <-stop:
				cancel()
			case <-kctx.Done():
			}
		})
		defer func() {
			cancel()
			_ = end.Wait()
		}()
		for {
			ev, err := s.Next(kctx, -1)
			if err != nil {
				return
			}
			switch ev.Kind {
			case applet.EventInput:
				if _, err := ch.Write(ev.Input); err != nil {
					return
				}
			case applet.EventResize:
				_, _ = ch.SendRequest("window-change", false, ssh.Marshal(&windowMsg{
					uint32(ev.Size.Cols), uint32(ev.Size.Rows), uint32(ev.Size.XPixel), uint32(ev.Size.YPixel),
				}))
			case applet.EventHangup:
				_ = ch.Close()
				return
			}
		}
	})
}

// isInUse reports whether err says that an address is in use.
func isInUse(err error) bool {
	return errors.Is(err, syscall.EADDRINUSE)
}
