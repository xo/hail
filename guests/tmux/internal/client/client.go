// Package client is the client of tmux: the process that the user starts. It
// sends its command and its terminal to the server, and then waits (D102, D103).
package client

import (
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"syscall"

	"github.com/xo/hail/guests/tmux/internal/cerr"
	"github.com/xo/hail/guests/tmux/internal/flags"
	"github.com/xo/hail/guests/tmux/internal/imsg"
	"github.com/xo/hail/guests/tmux/internal/logfile"
	"github.com/xo/hail/guests/tmux/internal/proto"
	"github.com/xo/hail/guests/tmux/internal/term"
	"github.com/xo/hail/guests/tmux/internal/termcap"
)

// Config says what a client does. Run takes the three files over: it closes
// one that the server used to its end, as tmux does.
type Config struct {
	// Args is the command for the server. It can be empty.
	Args []string
	// ShellCommand is the command of the flag -c, or an empty string.
	ShellCommand string
	Flags        uint64
	Features     int32
	SocketPath   string

	Stdin, Stdout, Stderr *os.File
	Dir                   string
	Env                   []string
	Log                   *logfile.Log

	// StartServer starts a server and returns the connection to it. The
	// server unlocks and removes the lock file, which can be nil.
	StartServer func(lock *os.File) (*imsg.Conn, error)
	// Activated is set when systemd gave this process the socket.
	Activated bool
}

// The reasons to end that the user reads.
const (
	reasonNone          = ""
	reasonDetached      = "detached"
	reasonDetachedHUP   = "detached and SIGHUP"
	reasonLostTTY       = "lost tty"
	reasonTerminated    = "terminated"
	reasonLostServer    = "server exited unexpectedly"
	reasonExited        = "exited"
	reasonServerExited  = "server exited"
	reasonServerMessage = "message"
)

// ServedError is the error of a StartServer that ran the server in this process,
// which the flag -D asks for. The client then ends with Status.
type ServedError struct{ Status int }

func (e *ServedError) Error() string { return "the server ended" }

// client is the state of a client. Only the goroutine of loop uses it.
type client struct {
	Config
	peer   *proto.Peer
	events chan any
	files  map[int32]*file
	// writers holds the writer of the standard output and of the standard error,
	// by the number of the stream.
	writers [3]*writer
	// console is nil when the server has the terminal. A test gives its own one
	// in ownConsole.
	console    *consoleState
	ownConsole console

	attached, suspended bool
	// exiting is set when the server said to end, and done when the loop
	// ends.
	exiting, done bool

	status  int
	reason  string
	message string
	session string
	// last is the message that says how to end: a detach or an exec.
	last                   proto.Type
	execShell, execCommand string
	shell                  string

	stdinUsed bool
	saved     *term.Modes
}

// received is the event of a message, or of the end of the connection.
type received struct {
	msg proto.Message
	err error
}

// Run runs a client and returns its exit status.
func Run(cfg Config) int {
	c := &client{Config: cfg, events: make(chan any, 16), files: map[int32]*file{}}
	return c.run()
}

func (c *client) run() int {
	stop := c.watchSignals()
	defer stop()
	c.Flags |= flags.WriteAcknowledge
	conn, err := c.connect()
	var served *ServedError
	if errors.As(err, &served) {
		return served.Status
	}
	if err != nil {
		if errors.Is(err, syscall.ECONNREFUSED) {
			c.errorf("no server running on %s\n", c.SocketPath)
		} else {
			c.errorf("error connecting to %s (%s)\n", c.SocketPath, cerr.Text(err))
		}
		return 1
	}
	c.peer = proto.NewPeer(conn)
	defer func() { _ = c.peer.Close() }()

	name := terminalName(c.Env, runtime.GOOS)
	var caps []string
	if name != "" && (c.ownConsole != nil || term.IsTerminal(c.Stdin)) {
		caps, err = termcap.Read(name, func(key string) string { return env(c.Env, key) })
		if err != nil {
			c.errorf("%v\n", err)
			return 1
		}
	}
	if c.Flags&flags.ControlControl != 0 {
		if c.saved, err = term.Get(c.Stdin); err != nil {
			c.errorf("tcgetattr failed: %s\n", cerr.Text(err))
			return 1
		}
		if term.InForeground(c.Stdin) {
			_ = c.saved.ForControlMode().Set(c.Stdin)
		}
	}
	go c.receive()
	c.identify(name, caps)
	if c.ShellCommand != "" {
		c.send(proto.TypeShell, nil)
	} else {
		data, err := proto.Command(c.Args)
		if err != nil {
			c.errorf("command too long\n")
			return 1
		}
		c.send(proto.TypeCommand, data)
	}
	for !c.done {
		c.handle(<-c.events)
	}
	return c.end()
}

// terminalName returns the name of the terminal. Windows does not set TERM, and
// its consoles read the sequences of xterm (D115).
func terminalName(vars []string, system string) string {
	name := env(vars, "TERM")
	if name == "" && system == "windows" {
		return "xterm-256color"
	}
	return name
}

// env returns the value of the variable name. As in C, the first of two wins.
func env(vars []string, name string) string {
	for _, v := range vars {
		if value, ok := strings.CutPrefix(v, name+"="); ok {
			return value
		}
	}
	return ""
}

func (c *client) errorf(format string, args ...any) {
	_, _ = fmt.Fprintf(c.Stderr, format, args...)
}

// receive turns each message into an event.
func (c *client) receive() {
	for {
		m, err := c.peer.Receive()
		c.events <- received{m, err}
		if err != nil {
			return
		}
	}
}

// send sends a message. When it fails, the end of the connection arrives as an
// event too.
func (c *client) send(t proto.Type, data []byte) {
	if err := c.peer.Send(t, data, nil); err != nil {
		c.Log.Printf("%v", err)
	}
}

// identify tells the server who the client is.
func (c *client) identify(name string, caps []string) {
	// The server expects the flags twice (client.c).
	c.send(proto.TypeIdentifyLongFlags, proto.Flags(c.Flags))
	c.send(proto.TypeIdentifyLongFlags, proto.Flags(c.Flags))
	c.send(proto.TypeIdentifyTerm, proto.String(name))
	c.send(proto.TypeIdentifyFeatures, proto.Int(c.Features))
	c.send(proto.TypeIdentifyTTYName, proto.String(term.Name(c.Stdin)))
	c.send(proto.TypeIdentifyCwd, proto.String(c.Dir))
	for _, s := range caps {
		c.send(proto.TypeIdentifyTerminfo, proto.String(s))
	}
	if c.ownConsole != nil {
		c.useConsole(c.ownConsole)
	} else {
		c.sendTerminal()
	}
	c.send(proto.TypeIdentifyClientPID, proto.Int(int32(os.Getpid())))
	for _, v := range c.Env {
		if len(v) < imsg.MaxData {
			c.send(proto.TypeIdentifyEnviron, proto.String(v))
		}
	}
	c.send(proto.TypeIdentifyDone, nil)
}

func (c *client) handle(ev any) {
	switch ev := ev.(type) {
	case received:
		c.handleMessage(ev)
	case os.Signal:
		c.handleSignal(ev)
	case fileRead:
		c.fileRead(ev)
	case fileWritten:
		c.fileWritten(ev)
	case consoleRead:
		c.consoleRead(ev)
	}
}

func (c *client) handleMessage(ev received) {
	if ev.err != nil {
		switch {
		case errors.Is(ev.err, proto.ErrVersion):
			// The server answers with its own version, and the next event is
			// the end of the connection.
			c.status = 1
		case !c.exiting:
			c.reason, c.status = reasonLostServer, 1
		}
		if !errors.Is(ev.err, io.EOF) {
			c.Log.Printf("%v", ev.err)
		}
		c.done = true
		return
	}
	c.Log.Printf("message %v", ev.msg.Type)
	if ev.msg.File != nil {
		_ = ev.msg.File.Close()
	}
	var err error
	switch {
	case ev.msg.Type.IsConsole():
		err = c.handleConsole(ev.msg)
	case c.attached:
		err = c.dispatchAttached(ev.msg)
	default:
		err = c.dispatchWait(ev.msg)
	}
	if err != nil {
		// A server that sends nonsense is a fatal error in tmux too.
		c.Log.Printf("fatal: %v", err)
		c.status, c.reason, c.done = 1, reasonNone, true
	}
}

// exit reads the data of an exit.
func (c *client) exit(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	e, err := proto.ParseExit(data)
	if err != nil {
		return err
	}
	c.status = int(e.Status)
	if len(data) > 4 {
		c.reason, c.message = reasonServerMessage, e.Message
	}
	return nil
}

// finish ends the client when each file has its data.
func (c *client) finish() {
	for _, f := range c.files {
		if f.left > 0 {
			return
		}
	}
	c.done = true
}

// dispatchWait handles a message before the client is attached.
func (c *client) dispatchWait(m proto.Message) error {
	switch m.Type {
	case proto.TypeExit, proto.TypeShutdown:
		if err := c.exit(m.Data); err != nil {
			return err
		}
		c.exiting = true
		c.finish()
	case proto.TypeReady:
		c.attached = true
		c.send(proto.TypeResize, nil)
	case proto.TypeVersion:
		// The number of the other version is not part of the message.
		c.errorf("protocol version mismatch (client %d, server %d)\n", proto.Version, c.peer.Version())
		c.status, c.done = 1, true
	case proto.TypeFlags:
		return c.setFlags(m.Data)
	case proto.TypeShell:
		s, err := proto.ParseString(m.Data)
		if err != nil {
			return err
		}
		c.last, c.shell, c.done = proto.TypeShell, s, true
	case proto.TypeDetach, proto.TypeDetachKill:
		c.send(proto.TypeExiting, nil)
	case proto.TypeExited:
		c.done = true
	case proto.TypeReadOpen:
		return c.readOpen(m.Data)
	case proto.TypeReadCancel:
		return c.readCancel(m.Data)
	case proto.TypeWriteOpen:
		return c.writeOpen(m.Data)
	case proto.TypeWrite:
		return c.write(m.Data)
	case proto.TypeWriteClose:
		return c.writeClose(m.Data)
	}
	return nil
}

func (c *client) setFlags(data []byte) error {
	f, err := proto.ParseFlags(data)
	if err != nil {
		return err
	}
	c.Flags = f
	return nil
}

// dispatchAttached handles a message while the server draws the terminal.
func (c *client) dispatchAttached(m proto.Message) error {
	switch m.Type {
	case proto.TypeFlags:
		return c.setFlags(m.Data)
	case proto.TypeDetach, proto.TypeDetachKill:
		s, err := proto.ParseString(m.Data)
		if err != nil {
			return err
		}
		c.session, c.last, c.reason = s, m.Type, reasonDetached
		if m.Type == proto.TypeDetachKill {
			c.reason = reasonDetachedHUP
		}
		c.send(proto.TypeExiting, nil)
	case proto.TypeExec:
		command, shell, ok := strings.Cut(strings.TrimSuffix(string(m.Data), "\x00"), "\x00")
		if !ok {
			return fmt.Errorf("reading %v: %w", m.Type, proto.ErrData)
		}
		c.execCommand, c.execShell, c.last = command, shell, m.Type
		c.send(proto.TypeExiting, nil)
	case proto.TypeExit:
		if err := c.exit(m.Data); err != nil {
			return err
		}
		if c.reason == reasonNone {
			c.reason = reasonExited
		}
		c.send(proto.TypeExiting, nil)
	case proto.TypeExited:
		c.done = true
	case proto.TypeShutdown:
		c.send(proto.TypeExiting, nil)
		c.reason, c.status = reasonServerExited, 1
	case proto.TypeSuspend:
		c.suspended = true
		c.suspend()
	case proto.TypeLock:
		s, err := proto.ParseString(m.Data)
		if err != nil {
			return err
		}
		c.lock(s)
		c.send(proto.TypeUnlock, nil)
	}
	return nil
}

// exitMessage returns the reason to end as the user reads it.
func (c *client) exitMessage() string {
	switch {
	case c.reason == reasonServerMessage:
		return c.message
	case (c.reason == reasonDetached || c.reason == reasonDetachedHUP) && c.session != "":
		return fmt.Sprintf("%s (from session %s)", c.reason, c.session)
	}
	return c.reason
}

// end does what is left after the loop, and returns the exit status.
func (c *client) end() int {
	defer c.restoreStreams()
	c.closeConsole()
	switch c.last {
	case proto.TypeShell:
		return c.exec(c.shell, c.ShellCommand)
	case proto.TypeExec:
		if c.saved != nil {
			_ = c.saved.SetAfterFlush(c.Stdout)
		}
		return c.exec(c.execShell, c.execCommand)
	}
	switch {
	case c.attached:
		if c.reason != reasonNone {
			_, _ = fmt.Fprintf(c.Stdout, "[%s]\n", c.exitMessage())
		}
		if c.last == proto.TypeDetachKill {
			hangUpParent()
		}
	case c.Flags&flags.Control != 0:
		if c.reason != reasonNone {
			_, _ = fmt.Fprintf(c.Stdout, "%%exit %s\n", c.exitMessage())
		} else {
			_, _ = io.WriteString(c.Stdout, "%exit\n")
		}
		if c.Flags&flags.ControlWaitExit != 0 {
			waitForEmptyLine(c.Stdin)
		}
		if c.saved != nil {
			_, _ = fmt.Fprint(c.Stdout, "\x1b\\")
			_ = c.saved.SetAfterFlush(c.Stdout)
		}
	case c.reason != reasonNone:
		c.errorf("%s\n", c.exitMessage())
	}
	return c.status
}

// waitForEmptyLine reads f to an empty line or to its end.
func waitForEmptyLine(f *os.File) {
	b := make([]byte, 1)
	for length := 0; ; {
		n, err := f.Read(b)
		switch {
		case err != nil && waitForInput(f, err):
		case err != nil || n == 0:
			return
		case b[0] != '\n':
			length++
		case length == 0:
			return
		default:
			length = 0
		}
	}
}
