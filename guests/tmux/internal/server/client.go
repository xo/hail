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

package server

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/environ"
	"github.com/xo/hail/guests/tmux/internal/feature"
	"github.com/xo/hail/guests/tmux/internal/flags"
	"github.com/xo/hail/guests/tmux/internal/format"
	"github.com/xo/hail/guests/tmux/internal/imsg"
	"github.com/xo/hail/guests/tmux/internal/input"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/proto"
)

// clientFlags are the state of a client. A client gets them in a message, and
// so the numbers are those of C tmux.
type clientFlags uint64

const (
	clientTerminal          = clientFlags(flags.Terminal)
	clientExit              = clientFlags(0x4)
	clientRedrawWindow      = clientFlags(0x8)
	clientRedrawStatus      = clientFlags(0x10)
	clientRepeat            = clientFlags(0x20)
	clientSuspended         = clientFlags(0x40)
	clientAttached          = clientFlags(0x80)
	clientExited            = clientFlags(0x100)
	clientDead              = clientFlags(0x200)
	clientRedrawBorders     = clientFlags(0x400)
	clientReadOnly          = clientFlags(0x800)
	clientControl           = clientFlags(flags.Control)
	clientControlControl    = clientFlags(flags.ControlControl)
	clientFocused           = clientFlags(0x8000)
	clientUTF8              = clientFlags(flags.UTF8)
	clientIgnoreSize        = clientFlags(0x20000)
	clientIdentified        = clientFlags(0x40000)
	clientStatusForce       = clientFlags(0x80000)
	clientDoubleClick       = clientFlags(0x100000)
	clientTripleClick       = clientFlags(0x200000)
	clientSizeChanged       = clientFlags(0x400000)
	clientStatusOff         = clientFlags(0x800000)
	clientRedrawAlways      = clientFlags(0x1000000)
	clientNoOutput          = clientFlags(0x4000000)
	clientRedrawMenu        = clientFlags(0x20000000)
	clientRedrawScrollbars  = clientFlags(0x80000000)
	clientPauseAfter        = clientFlags(0x100000000)
	clientWaitExit          = clientFlags(flags.ControlWaitExit)
	clientWindowSizeChanged = clientFlags(0x400000000)
	clientNewLayouts        = clientFlags(0x800000000)
	clientWriteAck          = clientFlags(flags.WriteAcknowledge)
	clientNoDetachOnDestroy = clientFlags(0x8000000000)
	clientControlDiscard    = clientFlags(0x10000000000)
	clientSideStatusOff     = clientFlags(0x20000000000)

	clientRedrawAll = clientRedrawWindow | clientRedrawStatus | clientRedrawAlways |
		clientRedrawBorders | clientRedrawMenu
	// clientUnattached are the flags of a client that looks at nothing.
	clientUnattached = clientDead | clientSuspended | clientExit

	// clientOwn are the flags that a client can give itself.
	clientOwn = clientFlags(flags.Terminal | flags.Login | flags.NoStartServer | flags.Control |
		flags.ControlControl | flags.UTF8 | flags.DefaultSocket | flags.StartServer | flags.NoFork |
		flags.ControlWaitExit | flags.WriteAcknowledge)
)

// exitKind is how a client ends.
type exitKind uint8

const (
	exitReturn exitKind = iota
	exitShutdown
	exitDetach
)

// client is a program at the other end of the socket.
type client struct {
	srv   *server
	name  string
	peer  *peer
	queue *queue
	flags clientFlags

	pid int
	// uid is the user of the program, or -1 when the system does not say.
	uid  int
	user string
	// gid is the group of the program, or -1.
	gid int
	// stdin and stdout are the files that the client gave. The terminal and
	// the control mode take them.
	stdin, stdout *os.File
	// console is the size of a terminal that the client keeps, or nil (D103).
	console  *proto.ConsoleSize
	environ  *environ.Env
	cwd      string
	ttyName  string
	term     string
	termCaps []string
	features feature.Set

	created, activity, lastActivity time.Time

	tty     *clientTTY
	control *control
	files   []*file

	status     statusLine
	sideStatus sideStatus
	title      string
	path       string
	progress   progressBar
	// redrawn is how many bytes the last redraw wrote.
	redrawn int

	theme, activeTheme colour.Theme
	themeColours       [colour.ThemeCount]colour.Colour

	message *shownMessage
	prompt  *statusPrompt

	// formatJobs are the commands of #() that the client runs.
	formatJobs     *format.Jobs
	animationTimer *timer

	table       *keyTable
	repeatTimer *timer
	lastKey     key.Code

	mouse      mouseState
	click      click
	clickTimer *timer

	exitTimer   *timer
	exitKind    exitKind
	exitType    proto.Type
	exitSession string
	exitMessage string
	exitStatus  int

	session, lastSession *session

	pan        pan
	pauseAfter time.Duration
	// sourceDepth is how many files read each other with source-file.
	sourceDepth int
	requests    input.Requests
}

// pan is a part of a window that the user moved to.
type pan struct {
	window *window
	x, y   int
}

func (c *client) logf(format string, args ...any) {
	name := c.name
	if name == "" {
		name = fmt.Sprintf("%p", c)
	}
	c.srv.log.Printf("client %s: "+format, append([]any{name}, args...)...)
}

// attachedClients returns how many clients look at a session.
func (s *server) attachedClients() int {
	n := 0
	for _, c := range s.clients {
		if c.session != nil && c.flags&clientUnattached == 0 {
			n++
		}
	}
	return n
}

// isNested reports whether the client runs in a pane of this server.
func (c *client) isNested() bool {
	if e, ok := c.environ.Find("TMUX"); !ok || e.Value == "" {
		return false
	}
	for _, p := range c.srv.panes {
		if p.ttyName == c.ttyName {
			return true
		}
	}
	return false
}

// newPayload returns the payload of an event of the client.
func (c *client) newPayload() (*payload, target) {
	p := &payload{}
	t := c.srv.targetOfClient(c, 0)
	p.setTarget(t)
	p.setClient("client", c)
	if t.session != nil {
		p.setSession("session", t.session)
	}
	if t.window != nil {
		p.setWindow("window", t.window)
	}
	if t.link != nil {
		p.setInt("window_index", t.link.index)
	} else if t.index != -1 {
		p.setInt("window_index", t.index)
	}
	if t.pane != nil {
		p.setPane("pane", t.pane)
	}
	return p, t
}

// setTable makes the client look up its next key in a table. An empty name is
// the default table.
func (c *client) setTable(name string) {
	if name == "" {
		name = c.defaultTable()
	}
	old := c.table.name
	c.table = c.srv.keyTable(name, true)
	c.table.activity = time.Now()
	if old != c.table.name {
		p, _ := c.newPayload()
		p.setString("key_table", c.table.name)
		p.setString("old_key_table", old)
		c.srv.fire("key-table-changed", p)
	}
}

func (c *client) defaultTable() string {
	if c.session != nil {
		if name := c.session.options.Text("key-table"); name != "" {
			return name
		}
	}
	return "root"
}

func (c *client) inDefaultTable(t *keyTable) bool { return t.name == c.defaultTable() }

// newClient takes a connection.
func (s *server) newClient(conn *imsg.Conn) *client {
	now := time.Now()
	c := &client{
		srv: s, environ: &environ.Env{}, created: now, activity: now, uid: -1,
		theme: colour.ThemeUnknown, activeTheme: colour.ThemeUnknown, flags: clientFocused,
		table: s.keyTable("root", true), themeColours: noThemeColours(),
	}
	c.uid, c.user = peerUser(conn)
	c.gid = peerGroup(conn)
	c.queue = &queue{srv: s, client: c}
	c.tty = newClientTTY(c)
	c.initStatus()
	c.mouse.reset()
	c.click.pane = -1
	s.clients = append(s.clients, c)
	c.peer = s.newPeer(c, conn)
	c.send(proto.TypeHello, nil)
	c.logf("new")
	return c
}

// send sends a message. It does not wait for the client.
func (c *client) send(t proto.Type, data []byte) {
	if c.peer != nil {
		c.peer.send(t, data)
	}
}

// open opens the terminal of the client.
func (c *client) open() error {
	switch {
	case c.flags&clientControl != 0:
		return nil
	case c.srv.isOwnTerminal(c.ttyName):
		return fmt.Errorf("can't use %s", c.ttyName)
	case c.flags&clientTerminal == 0:
		return errors.New("not a terminal")
	}
	if err := c.tty.open(); err != nil {
		return err
	}
	c.updateThemeColours()
	return nil
}

// attachedLost gives the windows that the client used last to another client.
func (c *client) attachedLost() {
	s := c.srv
	for _, w := range s.windows {
		if w.latest != c {
			continue
		}
		var found *client
		for _, o := range s.clients {
			if o == c || o.session == nil || o.session.current.window != w {
				continue
			}
			if found == nil || o.activity.After(found.activity) {
				found = o
			}
		}
		if found != nil {
			found.updateLatest()
		}
	}
}

func (c *client) fireResized(oldWidth, oldHeight int) {
	p, _ := c.newPayload()
	width, height := c.tty.size()
	p.setInt("width", width)
	p.setInt("height", height)
	p.setInt("old_width", oldWidth)
	p.setInt("old_height", oldHeight)
	c.srv.fire("client-resized", p)
}

func (c *client) applyResize(oldWidth, oldHeight int) {
	if c.session != nil {
		c.srv.recalculateSizes()
		c.redraw()
		c.fireResized(oldWidth, oldHeight)
	}
}

// sizeReported takes the size that the terminal itself told.
func (c *client) sizeReported(width, height int) {
	oldWidth, oldHeight := c.tty.size()
	if c.flags&clientControl != 0 || width == 0 || height == 0 || width == oldWidth && height == oldHeight {
		return
	}
	c.logf("reported size %dx%d (was %dx%d)", width, height, oldWidth, oldHeight)
	c.updateLatest()
	c.tty.setSize(width, height)
	c.tty.invalidate()
	c.applyResize(oldWidth, oldHeight)
}

// setSession makes the client look at a session, or at none.
func (c *client) setSession(ses *session) {
	s, old := c.srv, c.session
	if ses != nil && old != nil && old != ses {
		c.lastSession = old
	} else if ses == nil {
		c.lastSession = nil
	}
	c.session = ses
	c.flags |= clientFocused
	if old == nil && ses != nil && c.tty.isOpen() {
		c.activeTheme = colour.ThemeUnknown
		c.updateThemeColours()
	}
	if old != nil && old.current != nil {
		old.current.window.updateFocus()
	}
	if ses != nil {
		w := ses.current.window
		w.latest = c
		s.recalculateSizes()
		w.updateFocus()
		ses.updateActivity(time.Now())
		ses.themeChanged()
		ses.lastAttached = time.Now()
		ses.current.flags &^= alertFlags
		s.checkSessionAlerts(ses)
		c.updateOffset()
		c.startStatusTimer()

		p, t := c.newPayload()
		if t.session != nil {
			p.setSession("new_session", t.session)
		}
		if old != nil {
			p.setSession("old_session", old)
		}
		s.fire("client-session-changed", p)

		if w := ses.current.window; old != ses || !c.drew(w) {
			w.flags |= windowUpdatePointer
			c.redraw()
		}
	}
	s.checkUnattached()
	s.updateSocket()
}

// lost ends what the server knows of a client that is gone. The rest of its
// queue still runs.
func (c *client) lost() {
	s := c.srv
	if c.flags&clientDead != 0 {
		return
	}
	s.configClientLost(c)
	c.flags |= clientDead
	c.clearPrompt()
	c.clearMessage()
	for _, f := range c.files {
		f.finish(errInterrupted)
	}
	s.clients = slices.DeleteFunc(slices.Clone(s.clients), func(o *client) bool { return o == c })
	s.deadClients = append(s.deadClients, c)
	c.logf("lost")
	if c.session != nil && c.session.current != nil {
		c.session.current.window.updateFocus()
	}
	c.dropScene()
	s.waitClientLost(c)
	c.queue.run()
	if c.flags&clientAttached != 0 {
		c.attachedLost()
		s.fireClient("client-detached", c)
	}
	if c.name != "" && c.flags&(clientControl|clientTerminal) != 0 {
		s.fireClient("client-closed", c)
	}
	c.session, c.lastSession = nil, nil
	c.control.stop()
	c.tty.free()
	c.stopStatusTimers()
	c.requests.Cancel()
	for _, t := range []*timer{c.repeatTimer, c.clickTimer, c.exitTimer} {
		t.stop()
	}
	s.formatClientLost(c)
	c.peer.close()
	c.peer = nil
	for _, f := range []*os.File{c.stdin, c.stdout} {
		if f != nil {
			_ = f.Close() // nothing was written through it
		}
	}
	c.stdin, c.stdout = nil, nil
	s.recalculateSizes()
	s.checkUnattached()
	s.updateSocket()
}

func (c *client) suspend() {
	if c.session == nil || c.flags&(clientUnattached|clientControl) != 0 || c.tty.hasDevice() && !c.tty.device.canSuspend() {
		return
	}
	c.tty.stop()
	c.flags |= clientSuspended
	c.send(proto.TypeSuspend, nil)
}

// detach ends the client. The type says what it does then.
func (c *client) detach(t proto.Type) {
	if c.session == nil || c.flags&(clientDead|clientExit) != 0 {
		return
	}
	c.flags |= clientExit
	c.exitKind = exitDetach
	c.exitType = t
	c.exitSession = c.session.name
}

// exec makes the client run a command in its place.
func (c *client) exec(command string) {
	if command == "" {
		return
	}
	o := c.srv.sessionOptions
	if c.session != nil {
		o = c.session.options
	}
	c.send(proto.TypeExec, append(proto.String(command), proto.String(c.srv.shell(o))...))
}

// lock runs the lock command on the terminal of the client.
func (c *client) lock() {
	if c.flags&(clientControl|clientSuspended) != 0 {
		return
	}
	command := c.session.options.Text("lock-command")
	if command == "" || len(command)+1 > imsg.MaxData {
		return
	}
	c.tty.stop()
	c.tty.clearForLock()
	c.flags |= clientSuspended
	c.send(proto.TypeLock, proto.String(command))
}

// updateThemeColours sets the colors of the theme from the options.
func (c *client) updateThemeColours() {
	s := c.srv
	defer func() { c.tty.setTheme(c.theme, c.themeColours) }()
	option := s.options.Number("theme")
	if option == 1 {
		c.activeTheme = colour.ThemeUnknown
		c.themeColours = terminalThemeColours()
		return
	}
	theme := c.theme
	if theme == colour.ThemeUnknown {
		theme = c.tty.background().Theme()
	}
	switch option {
	case 2:
		theme = colour.ThemeLight
	case 3:
		theme = colour.ThemeDark
	}
	if theme == colour.ThemeUnknown {
		theme = colour.ThemeDark
	}
	// The options can ask for the theme, and so it is set before.
	old := c.activeTheme
	c.activeTheme = theme
	ft := s.newFormats(c, nil, formatNoJobs)
	ft.defaults(c, nil, nil, nil)
	c.themeColours = noThemeColours()
	for i := range c.themeColours {
		name := colour.ThemeOption(i, theme)
		if name == "" {
			continue
		}
		if v, ok := colour.Parse(ft.expand(s.options.Text(name))); ok && v&colour.FlagTheme == 0 {
			c.themeColours[i] = v
		}
	}
	if theme != old && c.session != nil && c.tty.isOpen() {
		if theme == colour.ThemeLight {
			s.fireClient("client-light-theme", c)
		} else {
			s.fireClient("client-dark-theme", c)
		}
	}
}

func (c *client) reportTheme(theme colour.Theme) {
	old := c.theme
	c.theme = theme
	if theme != old {
		c.updateThemeColours()
		if c.tty.isOpen() {
			c.tty.invalidate()
		}
		c.redraw()
	}
	// The panes hear of it when the terminal told its new colors.
	c.tty.repeatRequests(true)
}

// updateLatest says that somebody used the client.
func (c *client) updateLatest() {
	if c.session == nil {
		return
	}
	w := c.session.current.window
	if w.latest == c {
		return
	}
	w.latest = c
	if w.options.Number("window-size") == windowSizeLatest {
		w.recalculateSize(false)
	}
	c.srv.fireClient("client-active", c)
}

// receive handles a message of the client.
func (c *client) receive(m proto.Message) {
	if m.File != nil && m.Type != proto.TypeIdentifyStdin && m.Type != proto.TypeIdentifyStdout {
		_ = m.File.Close() // nobody asked for it
	}
	if c.flags&clientDead != 0 {
		if m.File != nil {
			_ = m.File.Close() // it can be closed twice
		}
		return
	}
	if err := c.handle(m); err != nil {
		c.logf("message %v: %v", m.Type, err)
		c.lost()
	}
}

func (c *client) handle(m proto.Message) error {
	switch t := m.Type; t {
	case proto.TypeHello, proto.TypeResize, proto.TypeExiting, proto.TypeWakeup, proto.TypeUnlock, proto.TypeShell:
		if len(m.Data) != 0 {
			return proto.ErrData
		}
	case proto.TypeCommand:
		return c.receiveCommand(m.Data)
	case proto.TypeWriteReady, proto.TypeWriteDone, proto.TypeRead, proto.TypeReadDone:
		return c.receiveFile(m)
	default:
		if t >= proto.TypeIdentifyFlags && t <= proto.TypeIdentifyTerminfo {
			return c.identify(m)
		}
		if t.IsConsole() {
			return c.receiveConsole(m)
		}
	}
	switch m.Type {
	case proto.TypeResize:
		if c.flags&clientControl != 0 || !c.tty.isOpen() {
			break
		}
		c.updateLatest()
		width, height := c.tty.size()
		c.tty.readSize()
		c.tty.repeatRequests(false)
		c.applyResize(width, height)
	case proto.TypeExiting:
		c.setSession(nil)
		c.srv.recalculateSizes()
		c.tty.close()
		if c.control != nil && c.stdout != nil {
			// The next client can use the same named pipe as soon as this one
			// ends, so give it back before.
			c.control.endInput()
			_ = c.stdin.Close() // nothing was written through it
			c.stdin = nil
		}
		c.send(proto.TypeExited, nil)
	case proto.TypeWakeup, proto.TypeUnlock:
		if c.flags&clientSuspended == 0 {
			break
		}
		c.flags &^= clientSuspended
		if c.session == nil {
			break // it is about to end
		}
		c.activity = time.Now()
		c.tty.start()
		c.redraw()
		c.srv.recalculateSizes()
		if c.session != nil {
			c.session.updateActivity(c.activity)
		}
	case proto.TypeShell:
		c.send(proto.TypeShell, proto.String(c.srv.shell(c.srv.sessionOptions)))
		c.lost()
	}
	return nil
}

func (s *server) readOnlyItems() []*item {
	return s.callback("read-only", func(it *item) result {
		it.errorf("client is read-only")
		return resultError
	})
}

// defaultCommand runs the command of a client that named none.
func (it *item) defaultCommand() result {
	c, s := it.client, it.srv
	list := s.options.Commands("default-client-command")
	if c.flags&clientReadOnly != 0 && !list.AllHave(cmdlang.ReadOnly) {
		it.insertAfter(s.readOnlyItems())
	} else {
		it.insertAfter(s.commandItems(list, nil))
	}
	return resultNormal
}

// commandDone comes after the command that a client started with.
func (it *item) commandDone() result {
	c := it.client
	switch {
	case c.flags&clientAttached == 0:
		c.flags |= clientExit
	case c.flags&clientExit == 0:
		if c.flags&clientControl != 0 {
			c.control.ready()
		}
		c.tty.sendRequests()
	}
	return resultNormal
}

func (c *client) receiveCommand(data []byte) error {
	if c.flags&clientExit != 0 {
		return nil
	}
	if len(data) < 4 || len(data) > 4 && data[len(data)-1] != 0 {
		return proto.ErrData
	}
	s := c.srv
	args, err := proto.ParseCommand(data)
	if err != nil {
		err = errors.New("command too long")
	}
	var items []*item
	if err == nil && len(args) == 0 {
		items = s.callback("default-command", (*item).defaultCommand)
	} else if err == nil {
		var list *cmdlang.List
		if list, err = s.parser(c).Arguments(nil, cmdlang.StringValues(args)); err == nil {
			items = s.commandItems(list, nil)
			if c.flags&clientReadOnly != 0 && !list.AllHave(cmdlang.ReadOnly) {
				items = s.readOnlyItems()
			}
		}
	}
	if err != nil {
		c.queue.append(s.errorItems(err.Error()))
		c.flags |= clientExit
		return nil
	}
	c.queue.append(items).insertAfter(s.callback("command-done", (*item).commandDone))
	return nil
}

// identify takes a part of what a client says about itself.
func (c *client) identify(m proto.Message) error {
	if c.flags&clientIdentified != 0 {
		return errors.New("the client said already who it is")
	}
	switch t := m.Type; t {
	case proto.TypeIdentifyFeatures, proto.TypeIdentifyFlags, proto.TypeIdentifyClientPID:
		n, err := proto.ParseInt(m.Data)
		if err != nil {
			return fmt.Errorf("reading a number: %w", err)
		}
		switch t {
		case proto.TypeIdentifyFeatures:
			c.features |= feature.Set(n)
		case proto.TypeIdentifyFlags:
			c.flags |= clientFlags(uint32(n)) & clientOwn
		default:
			c.pid = int(n)
		}
	case proto.TypeIdentifyLongFlags:
		n, err := proto.ParseFlags(m.Data)
		if err != nil {
			return fmt.Errorf("reading the flags: %w", err)
		}
		c.flags |= clientFlags(n) & clientOwn
	case proto.TypeIdentifyTerm, proto.TypeIdentifyTerminfo, proto.TypeIdentifyTTYName, proto.TypeIdentifyCwd,
		proto.TypeIdentifyEnviron:
		text, err := proto.ParseString(m.Data)
		if err != nil {
			return fmt.Errorf("reading a text: %w", err)
		}
		c.identifyText(t, text)
	case proto.TypeIdentifyStdin, proto.TypeIdentifyStdout:
		if len(m.Data) != 0 {
			return proto.ErrData
		}
		to := &c.stdin
		if t == proto.TypeIdentifyStdout {
			to = &c.stdout
		}
		if *to != nil {
			_ = (*to).Close() // the client gave another one
		}
		*to = m.File
	case proto.TypeIdentifyDone:
		c.identified()
	}
	return nil
}

// receiveConsole handles a message of a client that keeps its terminal.
func (c *client) receiveConsole(m proto.Message) error {
	identified := c.flags&clientIdentified != 0
	switch {
	case !c.srv.config.RemoteTerminals && runtime.GOOS != "windows":
		return errors.New("a client on this system cannot keep its terminal")
	case m.Type == proto.TypeIdentifyConsole && !identified:
		size, err := proto.ParseConsoleSize(m.Data)
		if err != nil {
			return fmt.Errorf("reading the size: %w", err)
		}
		c.console = &size
		return nil
	case m.Type == proto.TypeIdentifyConsole || !identified:
		return proto.ErrData
	}
	if t, ok := c.tty.device.(*remoteTerminal); ok {
		return t.receive(m)
	}
	return nil // the client is about to end
}

func (c *client) identifyText(t proto.Type, text string) {
	switch t {
	case proto.TypeIdentifyTerm:
		c.term = text
	case proto.TypeIdentifyTerminfo:
		c.termCaps = append(c.termCaps, text)
	case proto.TypeIdentifyTTYName:
		c.ttyName = text
	case proto.TypeIdentifyCwd:
		if c.cwd = text; !canEnter(text) {
			if c.cwd = c.srv.config.Home; c.cwd == "" {
				c.cwd = rootDir
			}
		}
	case proto.TypeIdentifyEnviron:
		c.environ.Put(text, 0)
	}
}

func (c *client) identified() {
	s := c.srv
	c.flags |= clientIdentified
	if c.term == "" {
		c.term = "unknown"
	}
	// Every console of Windows has the same name.
	if c.name = c.ttyName; c.name == "" || c.console != nil {
		c.name = "client-" + strconv.Itoa(c.pid)
	}
	c.logf("identified, pid %d, term %s, features %s", c.pid, c.term, c.features)
	switch {
	case c.flags&clientControl != 0:
		c.startControl()
	case c.console != nil:
		c.tty.adoptRemote(*c.console)
		c.flags |= clientTerminal
	case c.stdin != nil:
		if c.tty.adopt(c.stdin) {
			c.flags |= clientTerminal
		} else {
			_ = c.stdin.Close() // it is no terminal
		}
		c.stdin = nil
		if c.stdout != nil {
			_ = c.stdout.Close() // only a client in control mode writes to it
			c.stdout = nil
		}
	}
	if c.flags&(clientControl|clientTerminal) != 0 {
		s.fireClient("client-created", c)
	}
	// The first client brings the configuration. One that comes while the
	// server reads it goes on, because a file can have started it.
	if c.flags&clientExit == 0 && !s.configured.done && s.clients[0] == c {
		s.startConfig()
	}
}

// cwdOf returns the directory in which a command of a client works. Both can be
// nil.
func (s *server) cwdOf(c *client, ses *session) string {
	switch {
	case !s.configured.done && s.configured.client != nil:
		return s.configured.client.cwd
	case c != nil && c.session == nil && c.cwd != "":
		return c.cwd
	case ses != nil && ses.cwd != "":
		return ses.cwd
	case c != nil && c.session != nil && c.session.cwd != "":
		return c.session.cwd
	case s.config.Home != "":
		return s.config.Home
	}
	return rootDir
}

// controlFlag returns the flag of a client in control mode with a name.
func (c *client) controlFlag(name string) clientFlags {
	switch name {
	case "pause-after":
		c.pauseAfter = 0
		return clientPauseAfter
	case "no-output":
		return clientNoOutput
	case "wait-exit":
		return clientWaitExit
	case "new-layouts":
		return clientNewLayouts
	}
	if text, ok := strings.CutPrefix(name, "pause-after="); ok {
		if n, ok := parseNumber(text); ok && n <= 1<<32/1000 {
			c.pauseAfter = time.Duration(n) * time.Second
			return clientPauseAfter
		}
	}
	return 0
}

// setFlags changes the flags that a user can name. An exclamation mark takes a
// flag away.
func (c *client) setFlags(names string) {
	for name := range strings.SplitSeq(names, ",") {
		name, not := strings.CutPrefix(name, "!")
		var f clientFlags
		if c.flags&clientControl != 0 {
			f = c.controlFlag(name)
		}
		switch name {
		case "read-only":
			f = clientReadOnly
		case "ignore-size":
			f = clientIgnoreSize
		case "no-detach-on-destroy":
			f = clientNoDetachOnDestroy
		}
		if f == 0 {
			continue
		}
		if not {
			// A client cannot give itself the right to write.
			c.flags &^= f &^ clientReadOnly
		} else {
			c.flags |= f
		}
		if f == clientNoOutput {
			c.control.resetOffsets()
		}
	}
	c.send(proto.TypeFlags, proto.Flags(uint64(c.flags)))
}

// flagText returns the flags that a user can see.
func (c *client) flagText() string {
	var list []string
	for _, f := range []struct {
		flag clientFlags
		name string
	}{
		{clientAttached, "attached"}, {clientFocused, "focused"}, {clientControl, "control-mode"},
		{clientIgnoreSize, "ignore-size"}, {clientNoDetachOnDestroy, "no-detach-on-destroy"},
		{clientNoOutput, "no-output"}, {clientWaitExit, "wait-exit"}, {clientNewLayouts, "new-layouts"},
		{clientPauseAfter, fmt.Sprintf("pause-after=%d", c.pauseAfter/time.Second)},
		{clientReadOnly, "read-only"}, {clientSuspended, "suspended"}, {clientUTF8, "UTF-8"},
	} {
		if c.flags&f.flag != 0 {
			list = append(list, f.name)
		}
	}
	return strings.Join(list, ",")
}

// printTo shows output to a client: in a view when it is attached, and as text
// when it is not. With styles, a view shows the escape sequences of b.
func (s *server) printTo(c *client, styles bool, b []byte) {
	text := string(b)
	if !styles {
		text = char.Escape(text, char.VisOctal|char.VisCStyle|char.VisNoSlash)
	}
	s.log.Printf("print: %s", text)
	if c == nil {
		return
	}
	if c.session == nil || c.flags&clientControl != 0 {
		// C ends the text at a zero byte.
		text, _, _ = strings.Cut(text, "\x00")
		if c.flags&clientUTF8 == 0 {
			text = s.chars.Sanitize(text)
		}
		if c.flags&clientControl != 0 {
			c.control.writeLine(text)
		} else {
			c.writeOutput([]byte(text + "\n"))
		}
		return
	}
	view := c.session.current.window.active.openView()
	if view == nil {
		return
	}
	if styles {
		if text == "" {
			return
		}
		// A newline at the end gives one more line, as in C tmux.
		for line := range strings.SplitSeq(text, "\n") {
			line, _, _ = strings.Cut(line, "\x00")
			view.add(line, true)
		}
		return
	}
	view.add(text, false)
}

func noThemeColours() (c [colour.ThemeCount]colour.Colour) {
	for i := range c {
		c[i] = colour.None
	}
	return c
}

// terminalThemeColours returns the colors of the terminal itself for a theme.
func terminalThemeColours() (c [colour.ThemeCount]colour.Colour) {
	for i := range c {
		c[i] = colour.ThemeTerminal(i)
	}
	return c
}
