/*
 * Copyright (c) 2007 Nicholas Marriott <nicholas.marriott@gmail.com>
 *
 * Permission to use, copy, modify, and distribute this software for any
 * purpose with or without fee is hereby granted, provided that the above
 * copyright notice and this permission notice appear in all copies.
 *
 * THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
 * WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
 * MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
 * ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
 * WHATSOEVER RESULTING FROM LOSS OF MIND, USE, DATA OR PROFITS, WHETHER
 * IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING
 * OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
 */

// Package server is the server of tmux. It holds the sessions, the windows and
// the panes, and it runs the commands of the clients.
//
// One goroutine owns all of it (D102). The other goroutines wait for something,
// such as the output of a program, and post a function that runs on that one.
package server

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/xo/hail/guests/tmux/internal/cerr"
	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/environ"
	"github.com/xo/hail/guests/tmux/internal/flags"
	"github.com/xo/hail/guests/tmux/internal/format"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/image"
	"github.com/xo/hail/guests/tmux/internal/imsg"
	"github.com/xo/hail/guests/tmux/internal/logfile"
	"github.com/xo/hail/guests/tmux/internal/options"
	"github.com/xo/hail/guests/tmux/internal/screen"
	"github.com/xo/hail/guests/tmux/internal/tty"
)

// Version is the version of tmux that the port behaves as.
const Version = "next-3.9"

// Config is what a server starts with. A client writes it as JSON for the
// process of the server.
type Config struct {
	SocketPath string
	Flags      uint64
	LogLevel   int
	LogDir     string
	// ConfigFiles are the files of the configuration. ConfigQuiet says that one
	// can be missing.
	ConfigFiles []string
	ConfigQuiet bool
	// Dir is the working directory, and Home the one of the user.
	Dir, Home string
	// Shell is the first value of default-shell.
	Shell string
	// Name is the name of the program, and Self starts it again.
	Name string
	Self []string
	Env  []string
	// Locked says that Lock comes with the process.
	Locked bool
	// ClientSocket is where the client waits that started the server, on
	// Windows.
	ClientSocket string

	// RemoteTerminals lets a client keep its terminal (D103) on a system where it
	// can pass it. Only a test sets it. On Windows each client keeps its own.
	RemoteTerminals bool `json:"-"`

	Stderr io.Writer `json:"-"`
	// Client is the connection to the client that started the server. It is nil
	// for a server in the foreground.
	Client *imsg.Conn `json:"-"`
	// Lock is the file that keeps a second server from starting. The server
	// closes it when it listens on its socket.
	Lock *os.File `json:"-"`
	// Listener is the socket when systemd made it.
	Listener *net.UnixListener `json:"-"`
}

// server is the state of the server.
type server struct {
	config Config
	log    *logfile.Log

	events eventQueue
	// now is the time at which the loop started its turn.
	now     time.Time
	started time.Time
	// countLimit is how long copy mode can count matches.
	countLimit time.Duration
	// exiting is set after a signal that ends the server.
	exiting bool

	listener *net.UnixListener
	// attachedSeen is the last answer to whether a client is attached: 0, 1, or
	// -1 at the start.
	attachedSeen int

	sessions []*session // in the order of the name
	groups   []*sessionGroup
	windows  []*window // in the order of the number
	panes    []*pane

	clients, deadClients []*client
	queue                *queue
	jobs                 []*job

	nextSession, nextWindow, nextPane uint32
	nextActivePoint                   uint64
	nextItem                          uint32
	nextStream                        int32

	environ                                *environ.Env
	options, sessionOptions, windowOptions *options.Set
	marked                                 target
	configured                             configuration

	sinks         []*sink
	hooks         map[string]bool
	hookMonitors  map[monitorKey]*hookMonitor
	alerts        []*window
	alertsPending bool
	redrawTimer   *timer

	chars   *char.Table
	pool    *grid.Pool
	images  *image.Store
	screens *screen.Shared
	// sceneCells is the memory for the cells of a scene, and damageRedraws counts
	// the redraws of the damage.
	sceneCells    []cellData
	damageRedraws uint64
	hostName      string

	messages    []logMessage
	nextMessage uint

	idleTimer *timer
	// busy is set when a program or a terminal gave work in this turn of the
	// loop. The cleaning then waits longer.
	busy     bool
	lastHour time.Time

	uid     int
	globals *options.Globals
	// terminalOptions are the options that the terminals read.
	terminalOptions *tty.Options
	// terminals are the open terminals, the newest first.
	terminals []*clientTTY
	formats   *format.Engine
	// variables is the table of the variables of formats, and ownJobs are the
	// commands of #() that no client runs.
	variables []formatVariable
	ownJobs   *format.Jobs
	userName  string

	tables  []*keyTable
	buffers pasteBuffers

	// written has the streams that got data in this turn.
	written []*stream
	waits   waits
	history promptHistory
	access  accessList
	// shellRuns are the commands run-shell with a name that wait for their time.
	shellRuns []*shellRun
	// sourceDepth is how many files read each other without a client.
	sourceDepth int
}

// logMessage is one line of show-messages.
type logMessage struct {
	number uint
	at     time.Time
	text   string
}

// Run runs a server until it has nothing to do any more, and returns the exit
// status of the process.
func Run(cfg Config) int {
	s, err := newServer(cfg)
	if err != nil {
		if cfg.Stderr != nil {
			_, _ = fmt.Fprintln(cfg.Stderr, err)
		}
		return 1
	}
	defer s.log.Close()
	stop := s.catchSignals()
	defer stop()
	if err := s.start(); err != nil {
		_, _ = fmt.Fprintln(cfg.Stderr, err)
		return 1
	}
	s.loop()
	for _, j := range slices.Clone(s.jobs) {
		j.kill()
	}
	s.saveHistory()
	return 0
}

func newServer(cfg Config) (*server, error) {
	s := &server{
		config: cfg, log: logfile.New(cfg.LogLevel, cfg.LogDir), started: time.Now(), attachedSeen: -1,
		marked: noTarget(0), nextStream: firstStream, environ: &environ.Env{}, chars: char.NewTable(), uid: ownUser(),
		countLimit: searchAllTimeout, hooks: map[string]bool{}, hookMonitors: map[monitorKey]*hookMonitor{},
	}
	s.events.wake = make(chan struct{}, 1)
	s.now, s.lastHour = s.started, s.started
	s.log.Open("server")
	s.log.CatchCrash()
	s.queue = &queue{srv: s}
	s.pool = grid.NewPool(s.chars, s.started)
	s.screens = &screen.Shared{Pool: s.pool, Links: grid.NewLinkPool(), DrawText: s.drawText}
	for _, v := range cfg.Env {
		s.environ.Put(v, 0)
	}
	if cfg.Dir != "" {
		s.environ.Set("PWD", 0, cfg.Dir)
	}
	if name, err := os.Hostname(); err == nil {
		s.hostName = name
	}
	s.newOptions()
	s.startAccess()
	s.startImages()
	s.updateScreens()
	s.updateWidths()
	s.updateTerminalOptions()
	s.formats = &format.Engine{Chars: s.chars}
	s.variables = formatVariables()
	s.ownJobs = s.newFormatJobs(nil)
	if s.log.Level() > 0 {
		s.formats.Debug = func(line string) { s.log.Printf("%s", line) }
	}
	return s, s.startKeys()
}

func (s *server) getenv(name string) string {
	e, _ := s.environ.Find(name)
	return e.Value
}

// newOptions makes the options of the server, and takes the values that come
// from the environment.
func (s *server) newOptions() {
	g := options.NewGlobals(&options.Host{
		Parser: s.parser(nil), Chars: keyChars{s.chars},
		CheckShell: func(path string) bool { return CheckShell(path, s.config.Name) },
	})
	s.options, s.sessionOptions, s.windowOptions = g.Server, g.Session, g.Window
	s.globals = g
	s.sessionOptions.SetText("default-shell", s.config.Shell, false)
	editor, ok := s.environ.Find("VISUAL")
	if !ok {
		editor, ok = s.environ.Find("EDITOR")
	}
	if !ok {
		return
	}
	s.options.SetText("editor", editor.Value, false)
	const keysEmacs, keysVi = 0, 1
	keys := int64(keysEmacs)
	name := editor.Value[strings.LastIndexByte(editor.Value, '/')+1:]
	if strings.Contains(name, "vi") {
		keys = keysVi
	}
	s.sessionOptions.SetNumber("status-keys", keys)
	s.windowOptions.SetNumber("mode-keys", keys)
}

// start opens the socket and takes the first client.
func (s *server) start() error {
	s.startNotifications()
	s.startHooks()
	var err error
	if s.listener = s.config.Listener; s.listener == nil {
		s.listener, err = s.listen()
	}
	if err == nil {
		s.updateSocket()
		go s.accept(s.listener)
	}
	var c *client
	if s.config.Client != nil {
		c = s.newClient(s.config.Client)
	} else {
		s.options.SetNumber("exit-empty", 0)
	}
	if s.config.Lock != nil {
		// Other clients can start a server from now on, or find this one.
		_ = os.Remove(s.config.SocketPath + ".lock")
		_ = s.config.Lock.Close()
	}
	if err == nil {
		return nil
	}
	if c == nil {
		return err
	}
	c.exitMessage, c.exitStatus = err.Error(), 1
	c.flags |= clientExit
	return nil
}

func (s *server) listen() (*net.UnixListener, error) {
	l, err := listenUnix(s.config.SocketPath, s.config.Flags&flags.DefaultSocket != 0)
	if err != nil {
		return nil, fmt.Errorf("error creating %s (%s)", s.config.SocketPath, cerr.Text(err)) //nolint:errorlint // the text of tmux
	}
	return l, nil
}

// accept takes connections until the socket closes.
func (s *server) accept(l *net.UnixListener) {
	for {
		conn, err := l.AcceptUnix()
		switch {
		case err == nil:
			s.post(func() {
				if s.exiting {
					_ = conn.Close()
					return
				}
				s.newClient(imsg.NewConn(conn)).checkAccess()
			})
		case errors.Is(err, net.ErrClosed):
			return
		case errors.Is(err, syscall.ENFILE), errors.Is(err, syscall.EMFILE):
			time.Sleep(time.Second)
		case errors.Is(err, syscall.ECONNABORTED), errors.Is(err, syscall.EINTR):
		default:
			s.log.Printf("accepting a client: %v", err)
			time.Sleep(time.Second)
		}
	}
}

// updateSocket sets the permission to run the socket, which has no meaning but
// shows that a client is attached.
func (s *server) updateSocket() {
	n := 0
	if slices.ContainsFunc(s.sessions, func(ses *session) bool { return ses.attached != 0 }) {
		n = 1
	}
	if n != s.attachedSeen {
		s.attachedSeen = n
		markSocket(s.config.SocketPath, n != 0)
	}
}

// recreateSocket makes the socket again, for a user who deleted it.
func (s *server) recreateSocket() {
	if s.config.Listener != nil {
		return // systemd has it
	}
	l, err := s.listen()
	if err != nil {
		s.log.Printf("%v", err)
		return
	}
	if s.listener != nil {
		s.listener.SetUnlinkOnClose(false)
		_ = s.listener.Close()
	}
	s.listener = l
	// As in C, the new socket gets its permission only when the first client
	// attaches or the last one detaches.
	s.updateSocket()
	go s.accept(l)
}

// eventQueue holds the functions that the loop runs next.
type eventQueue struct {
	mu   sync.Mutex
	fns  []func()
	wake chan struct{}
}

// post makes the goroutine of the server run fn. It never waits, and any
// goroutine can call it.
func (s *server) post(fn func()) {
	s.events.mu.Lock()
	s.events.fns = append(s.events.fns, fn)
	s.events.mu.Unlock()
	select {
	case s.events.wake <- struct{}{}:
	default:
	}
}

func (s *server) takeEvents() []func() {
	s.events.mu.Lock()
	defer s.events.mu.Unlock()
	fns := s.events.fns
	s.events.fns = nil
	return fns
}

// timer calls a function once on the goroutine of the server. A nil timer does
// not run.
type timer struct {
	t    *time.Timer
	done bool
}

// after calls fn after a time. With 0 it calls it in the next turn of the loop.
func (s *server) after(d time.Duration, fn func()) *timer {
	t := &timer{}
	run := func() {
		if !t.done {
			t.done = true
			fn()
		}
	}
	if d <= 0 {
		s.post(run)
	} else {
		t.t = time.AfterFunc(d, func() { s.post(run) })
	}
	return t
}

func (t *timer) stop() {
	if t == nil {
		return
	}
	t.done = true
	if t.t != nil {
		t.t.Stop()
	}
}

func (t *timer) pending() bool { return t != nil && !t.done }

func (s *server) setNow() {
	s.now = time.Now()
	s.pool.Now = s.now
}

func (s *server) loop() {
	for {
		s.setNow()
		for _, fn := range s.takeEvents() {
			fn()
		}
		done := s.turn()
		s.releaseStreams()
		if done {
			return
		}
		<-s.events.wake
	}
}

// turn runs the commands and does what follows from them. It returns true when
// the server ends.
func (s *server) turn() bool {
	for {
		n := s.queue.run()
		for _, c := range slices.Clone(s.clients) {
			if c.flags&clientIdentified != 0 {
				n += c.queue.run()
			}
		}
		for _, c := range s.deadClients {
			n += c.queue.run()
		}
		if n == 0 {
			break
		}
	}
	s.deadClients = slices.DeleteFunc(s.deadClients, func(c *client) bool {
		return len(c.queue.items) == 0 && c.queue.current == nil
	})
	if s.updateClients() {
		s.after(0, func() {})
	}
	if (s.pool.NeedsCompact() || s.now.Sub(s.lastHour) >= time.Hour) && (s.busy || !s.idleTimer.pending()) {
		s.idleTimer.stop()
		s.idleTimer = s.after(idleDelay, s.idle)
	}
	s.busy = false
	return s.finished()
}

// idleDelay is how long the server waits before it cleans up, and idleNext how
// long before it goes on with that.
const (
	idleDelay = time.Second
	idleNext  = 100 * time.Millisecond
)

// idle does the work that can wait for a quiet moment.
func (s *server) idle() {
	if s.busy {
		return
	}
	if s.pool.NeedsCompact() {
		s.pool.Compact()
	}
	if s.now.Sub(s.lastHour) >= time.Hour {
		s.lastHour = s.now
		s.tidyFormats()
	}
	if s.pool.NeedsCompact() {
		s.idleTimer = s.after(idleNext, s.idle)
	}
}

// finished reports whether the server has nothing to do any more.
func (s *server) finished() bool {
	if !s.options.Flag("exit-empty") && !s.exiting {
		return false
	}
	if !s.options.Flag("exit-unattached") && len(s.sessions) > 0 {
		return false
	}
	if slices.ContainsFunc(s.clients, func(c *client) bool { return c.session != nil }) {
		return false
	}
	// The clients that wait can go, and the server ends after them.
	s.flushWaits()
	return len(s.clients) == 0 && !s.jobsRun()
}

// shutDown ends each client and each session, and then the server.
func (s *server) shutDown() {
	s.exiting = true
	s.flushWaits()
	for _, c := range slices.Clone(s.clients) {
		if c.flags&clientSuspended != 0 {
			c.lost()
		} else {
			c.flags |= clientExit
			c.exitKind = exitShutdown
		}
		c.session = nil
	}
	for _, ses := range slices.Clone(s.sessions) {
		ses.destroy(true)
	}
}

// addMessage adds a line to the messages that show-messages shows.
func (s *server) addMessage(format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	s.log.Printf("message: %s", text)
	s.messages = append(s.messages, logMessage{s.nextMessage, time.Now(), text})
	s.nextMessage++
	limit := uint(max(s.options.Number("message-limit"), 0))
	s.messages = slices.DeleteFunc(s.messages, func(m logMessage) bool { return m.number+limit < s.nextMessage })
}
