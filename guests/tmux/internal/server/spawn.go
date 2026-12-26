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
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/environ"
	"github.com/xo/hail/guests/tmux/internal/format"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/layout"
	"github.com/xo/hail/guests/tmux/internal/pty"
	"github.com/xo/hail/guests/tmux/internal/screen"
	"github.com/xo/hail/guests/tmux/internal/systemd"
)

type spawnFlags uint16

const (
	spawnKill spawnFlags = 1 << iota
	spawnDetached
	spawnRespawn
	spawnBefore
	spawnNoNotify
	spawnFullSize
	spawnEmpty
	spawnZoom
	spawnFloating
	spawnModal
	spawnAlwaysOnTop
)

// spawn says what window or pane to make.
type spawn struct {
	item    *item
	session *session
	// link is the window of a new pane, and the result for a new window.
	link *link
	// client is the one that asks, when there is no item.
	client *client
	// pane is the one to start again, or the one beside the new pane.
	pane *pane
	// cell is the place of a new pane. Without it, the pane fills the window.
	cell *layout.Cell[*pane]

	name string
	// hasName is set for an empty name too.
	hasName bool
	args    []string
	environ *environ.Env
	// index is the number of a new window, or -1.
	index int
	cwd   string
	// hasCwd is set for an empty directory too.
	hasCwd bool
	flags  spawnFlags
}

func (sp *spawn) has(f spawnFlags) bool { return sp.flags&f != 0 }

// window makes a window with one pane, or starts the first pane of a window
// again.
func (sp *spawn) window() (*link, error) {
	s, ses := sp.session.srv, sp.session
	if sp.has(spawnRespawn) {
		if err := sp.emptyWindow(); err != nil {
			return nil, err
		}
	} else if err := sp.linkWindow(); err != nil {
		return nil, err
	}
	sp.flags |= spawnNoNotify
	p, err := sp.newPane()
	if err != nil {
		if !sp.has(spawnRespawn) {
			ses.links.remove(sp.link)
		}
		return nil, err
	}
	w := sp.link.window
	if !sp.has(spawnRespawn) {
		if sp.hasName {
			w.name = sp.name
			w.options.SetNumber("automatic-rename", 0)
		} else {
			w.name = p.defaultWindowName()
		}
		w.setFillCells()
	}
	if !sp.has(spawnDetached) {
		ses.selectLink(sp.link)
	}
	if !sp.has(spawnRespawn) {
		s.fireWindow("window-created", w)
		s.fireLink("window-linked", sp.link)
	}
	ses.synchronizeGroup()
	return sp.link, nil
}

// emptyWindow ends each pane but the first.
func (sp *spawn) emptyWindow() error {
	w := sp.link.window
	if !sp.has(spawnKill) && slices.ContainsFunc(w.panes, func(p *pane) bool { return p.terminal != nil }) {
		return fmt.Errorf("window %s:%d still active", sp.session.name, sp.link.index)
	}
	w.unzoom(true)
	p := w.panes[0]
	// The pane gets the size of the window, and the layout can then take columns
	// for a scrollbar. The window keeps the number of its last preset layout.
	p.resize(w.width, w.height)
	w.layout.Init(p)
	w.panes = w.panes[1:]
	w.destroyPanes()
	w.panes = slices.Insert(w.panes, 0, p)
	if !slices.Contains(w.front, p) {
		w.front = append(w.front, p)
	}
	sp.pane, w.active = p, nil
	w.setActive(p, false)
	return nil
}

// linkWindow makes the window, and drops the one that has its number.
func (sp *spawn) linkWindow() error {
	s, ses, index := sp.session.srv, sp.session, sp.index
	if index != -1 {
		if l := ses.links.find(index); l != nil {
			if !sp.has(spawnKill) {
				return fmt.Errorf("index %d in use", index)
			}
			// The session can lose its only window here.
			l.flags &^= alertFlags
			s.fireLink("window-unlinked", l)
			ses.dropLast(l)
			ses.links.remove(l)
			if ses.current == l {
				ses.current = nil
				sp.flags &^= spawnDetached
			}
		}
	} else {
		index = -1 - int(ses.options.Number("base-index"))
	}
	l := ses.links.add(index)
	if l == nil {
		return fmt.Errorf("couldn't add window %d", index)
	}
	sp.link = l
	w := s.newWindow(s.defaultWindowSize(sp.client, ses, nil, -1))
	if ses.current == nil {
		ses.current = l
	}
	l.session = ses
	w.latest = sp.client
	l.setWindow(w)
	return nil
}

// newPane makes a pane with a program in it, or starts one again.
func (sp *spawn) newPane() (*pane, error) {
	s, ses, w := sp.session.srv, sp.session, sp.link.window
	c, target := sp.client, ses
	if sp.item != nil {
		c, target = sp.item.client, sp.item.target.session
	}
	if sp.has(spawnModal) {
		if !sp.has(spawnFloating) {
			return nil, errors.New("modal pane must be floating")
		}
		if w.modal != nil {
			return nil, errors.New("window already has a modal pane")
		}
	}
	cwd := sp.workingDir(c, target)
	var p *pane
	if sp.has(spawnRespawn) {
		if p = sp.pane; p.terminal != nil && !sp.has(spawnKill) {
			return nil, fmt.Errorf("pane %s:%d.%d still active", ses.name, sp.link.index, p.index())
		}
		p.empty()
	} else {
		p = sp.addPane()
	}

	args := sp.args
	if len(args) == 0 && !sp.has(spawnRespawn) {
		if command := cmp.Or(w.options.Text("window-default-command"), ses.options.Text("default-command")); command != "" {
			args = []string{command}
		}
	}
	if len(args) > 0 {
		p.args = slices.Clone(args)
	}
	if cwd != "" {
		p.cwd = cwd
	}
	env := sp.environment(p, c)
	if sp.has(spawnEmpty) {
		p.flags |= paneEmpty
		p.pid, p.ttyName = 0, ""
		p.base.Mode = p.base.Mode&^screen.ModeCursor | screen.ModeCRLF
	} else {
		p.flags &^= paneEmpty
		t, err := s.startTerminal(p.command(ses, env), len(p.args) > 1)
		if err != nil {
			if !sp.has(spawnRespawn) {
				w.closePane(p)
			}
			if runtime.GOOS == "windows" {
				return nil, err // Windows has no fork
			}
			return nil, fmt.Errorf("fork failed: %w", err)
		}
		if err := systemd.NewScope(t.PID(), s.getenv); err != nil {
			p.logf("moving to a scope: %v", err)
		}
		p.attachTerminal(t)
	}
	p.flags &^= paneExited
	p.startParser()
	p.addUtmp()
	sp.fireCreated(p)
	if !sp.has(spawnRespawn) {
		sp.activate(p)
	}
	return p, nil
}

func (sp *spawn) addPane() *pane {
	w := sp.link.window
	history := int(sp.session.options.Number("history-limit"))
	if sp.cell == nil {
		p := w.addPane(nil, history, sp.flags)
		w.layout.Init(p)
		return p
	}
	p := w.addPane(sp.pane, history, sp.flags)
	if sp.has(spawnZoom) {
		w.layout.AssignZoomed(sp.cell, p)
	} else {
		w.layout.Assign(sp.cell, p)
	}
	return p
}

func (sp *spawn) activate(p *pane) {
	w := sp.link.window
	if sp.has(spawnModal) {
		w.modalLast, w.modal = w.active, p
		w.redrawActiveSwitch(p, true)
		w.setActive(p, !sp.has(spawnNoNotify))
	} else if (!sp.has(spawnDetached) || w.active == nil) && w.modal == nil {
		w.setActive(p, !sp.has(spawnNoNotify))
	}
	if !sp.has(spawnNoNotify) {
		w.srv.fireWindow("window-layout-changed", w)
	}
}

// workingDir returns the directory of the program, or an empty one to keep that
// of a pane that starts again.
func (sp *spawn) workingDir(c *client, ses *session) string {
	s := sp.session.srv
	if sp.cwd == "" && !sp.hasCwd {
		if sp.has(spawnRespawn) {
			return ""
		}
		return s.cwdOf(c, ses)
	}
	cwd := sp.cwd
	if sp.item != nil {
		cwd = sp.item.expandFor(cwd, c, ses, nil, nil)
	}
	if !filepath.IsAbs(cwd) {
		base := s.cwdOf(c, ses)
		if cwd != "" {
			base += "/"
		}
		cwd = base + cwd
	}
	return cwd
}

// environment returns the environment of the program, and sets the shell of the
// pane.
func (sp *spawn) environment(p *pane, c *client) *environ.Env {
	s, ses := sp.session.srv, sp.session
	env := s.environFor(ses, false)
	if sp.environ != nil {
		sp.environ.CopyTo(env)
	}
	env.Setf("TMUX_PANE", 0, "%%%d", p.id)
	// The command of a new client can be in a PATH that only the client has.
	if c != nil && c.session == nil {
		if e, ok := c.environ.Find("PATH"); ok && !e.Cleared {
			env.Set("PATH", 0, e.Value)
		}
	}
	if _, ok := env.Find("PATH"); !ok && runtime.GOOS != "windows" {
		env.Set("PATH", 0, "/usr/bin:/bin")
	}
	if !sp.has(spawnRespawn) {
		p.shell = s.shell(ses.options)
	}
	env.Set("SHELL", 0, p.shell)
	p.logf("shell=%s cmd=%s cwd=%s", p.shell, cmdlang.JoinVector(p.args), p.cwd)
	env.Log(fmt.Sprintf("%%%d environment ", p.id), func(line string) { s.log.Printf("%s", line) })
	return env
}

func (sp *spawn) fireCreated(p *pane) {
	s := p.srv()
	e := &payload{}
	e.setTarget(targetOfLinkPane(sp.link, p, 0))
	e.setSession("session", sp.session)
	e.setWindow("window", p.window)
	e.setInt("window_index", sp.link.index)
	e.setPane("pane", p)
	if command := cmp.Or(cmdlang.JoinVector(p.args), p.shell); command != "" {
		e.setString("pane_command", command)
	}
	if p.cwd != "" {
		e.setString("pane_current_path", p.cwd)
	}
	e.setInt("created_empty", number(sp.has(spawnEmpty)))
	e.setInt("created_respawn", number(sp.has(spawnRespawn)))
	s.fire("pane-created", e)
}

func number(b bool) int {
	if b {
		return 1
	}
	return 0
}

// environFor returns a new environment for a program of a session, which can be
// nil.
func (s *server) environFor(ses *session, noTerm bool) *environ.Env {
	c := environ.Child{
		Global: s.environ, SessionID: -1, Systemd: runtime.GOOS == "linux", NoTerm: noTerm,
		Term: s.options.Text("default-terminal"), Version: Version, Socket: s.config.SocketPath, PID: os.Getpid(),
	}
	if ses != nil {
		c.Session, c.SessionID = ses.environ, int(ses.id)
	}
	return c.Env()
}

// shell returns the shell that the options ask for.
func (s *server) shell(o interface{ Text(name string) string }) string {
	if shell := o.Text("default-shell"); CheckShell(shell, s.config.Name) {
		return shell
	}
	return s.systemShell()
}

// CheckShell reports whether a path can be the shell of a pane. The program
// itself, with the name name, cannot.
func CheckShell(shell, name string) bool {
	if !filepath.IsAbs(shell) {
		return false
	}
	if programName(shell) == programName(name) {
		return false
	}
	return isExecutable(shell)
}

// command returns the program of the pane.
func (p *pane) command(ses *session, env *environ.Env) pty.Command {
	s := p.srv()
	c := pty.Command{Dir: s.usableDir(p.cwd), Size: p.terminalSize(p.base.SX(), p.base.SY())}
	if ses.modes != nil {
		c.Characters = ses.modes.Characters()
	}
	env.Set("PWD", 0, c.Dir)
	c.Env = env.Environ()
	c.Erase = byte(min(key.Code(s.options.Number("backspace")), 0x7f)) //nolint:gosec // it is small
	switch len(p.args) {
	case 0:
		c.Path, c.Args = p.shell, []string{shellName(p.shell, runtime.GOOS != "windows")}
	case 1:
		sh := s.commandShell(p.shell)
		c.Path, c.Args = sh, append([]string{shellName(sh, false)}, shellArgs(p.args[0])...)
	default:
		c.Path, c.Args = lookPath(p.args[0], c.Dir, env), slices.Clone(p.args)
	}
	return c
}

// usableDir returns the first directory that the server can enter: dir, the
// home directory, or the root.
func (s *server) usableDir(dir string) string {
	for _, d := range []string{dir, s.config.Home} {
		if d != "" && canEnter(d) {
			return d
		}
	}
	return rootDir
}

// shellArgs returns the arguments with which a shell runs a command line.
func shellArgs(command string) []string { return []string{"-c", command} }

// shellName returns the name that a shell gets as its first argument.
func shellName(shell string, login bool) string {
	name := shell
	if i := strings.LastIndexByte(filepath.ToSlash(shell), '/'); i >= 0 && i+1 < len(shell) {
		name = shell[i+1:]
	}
	if login {
		return "-" + name
	}
	return name
}

// startTerminal starts a program in a terminal. In C tmux the child looks for
// the program, and it ends with the status 1 when there is none. Here a shell
// does the same.
func (s *server) startTerminal(c pty.Command, search bool) (*pty.Terminal, error) {
	if c.Path == "" {
		return nil, errNoShell
	}
	t, err := pty.Start(c)
	switch {
	case err == nil:
		return t, nil
	case search && errors.Is(err, syscall.ENOEXEC):
		// execvp runs a script without a first line that names its shell.
		c.Args = append([]string{shellName(s.systemShell(), false), c.Path}, c.Args[1:]...)
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.ENOEXEC),
		errors.Is(err, syscall.ENOTDIR):
		s.log.Printf("starting %s: %v", c.Path, err)
		sh := s.systemShell()
		c.Args = append([]string{shellName(sh, false)}, shellArgs("exit 1")...)
	default:
		return nil, err //nolint:wrapcheck // the caller adds what C tmux says
	}
	c.Path = s.systemShell()
	return pty.Start(c) //nolint:wrapcheck // as above
}

// empty makes the pane ready for another program.
func (p *pane) empty() {
	s := p.srv()
	p.detachTerminal()
	for len(p.modes) > 0 {
		p.resetMode()
	}
	p.clearProgram(true)
	p.view.FlushBatch()
	p.base.Reinit()
	p.parser.Close()
	p.parser = nil
	p.input, p.inputStart, p.parsed, p.piped = nil, 0, 0, 0
	for _, c := range s.clients {
		if c.flags&clientControl != 0 {
			c.control.resetPane(p)
		}
	}
	p.flags &^= paneStatusReady | paneStatusDrawn
}

// index returns the number of the pane in its window.
func (p *pane) index() int {
	return int(p.window.options.Number("pane-base-index")) + slices.Index(p.window.panes, p)
}

// editor is a text editor that runs in a pane of its own for a command.
type editor struct {
	path string
	pid  int
	// done gets the text, or ok false when the editor failed. It is nil when
	// nobody waits any more.
	done func(text []byte, ok bool)
}

func (e *editor) cancel() {
	if e != nil {
		e.done = nil
	}
}

// finish reads the file of the editor of a pane that ends.
func (e *editor) finish(p *pane) {
	if e == nil || p.editor != e {
		return
	}
	p.editor = nil
	defer func() { _ = os.Remove(e.path) }()
	if e.done == nil {
		return
	}
	if p.exitStatus() != 0 {
		e.done(nil, false)
		return
	}
	b, err := os.ReadFile(e.path)
	if err != nil {
		p.logf("reading the text of the editor: %v", err)
	}
	e.done(b, err == nil)
}

// startEditor opens an editor with a text over the window of the client. It
// returns nil when that is not possible.
func (c *client) startEditor(text []byte, program string, done func([]byte, bool)) *editor {
	s, l := c.srv, c.session.current
	w := l.window
	if w.modal != nil || len(text) == 0 {
		return nil
	}
	if program == "" {
		program = s.options.Text("editor")
	}
	path, err := writeTemporary(text)
	if err != nil {
		c.logf("writing the text for an editor: %v", err)
		return nil
	}
	e := &editor{path: path, done: done}
	g := layout.Geometry{Width: w.width * 9 / 10, Height: w.height * 9 / 10}
	g.X, g.Y = w.width/2-g.Width/2, w.height/2-g.Height/2
	w.pushZoom(false, true)
	defer w.popZoom()
	sp := &spawn{
		session: c.session, link: l, client: c, pane: w.active, cell: w.layout.FloatingCell(nil, g),
		args: []string{program + " " + path}, index: -1, cwd: tempDir(), flags: spawnFloating | spawnModal | spawnAlwaysOnTop,
	}
	p, err := sp.newPane()
	if err != nil {
		c.logf("starting an editor: %v", err)
		_ = os.Remove(path)
		return nil
	}
	p.options.SetNumber("remain-on-exit", 0)
	e.pid = p.pid
	p.editor = e
	return e
}

func writeTemporary(text []byte) (path string, err error) {
	f, err := os.CreateTemp(tempDir(), "tmux.*")
	if err != nil {
		return "", fmt.Errorf("making a file: %w", err)
	}
	_, err = f.Write(text)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("writing %s: %w", f.Name(), err)
	}
	return f.Name(), nil
}

// tempDir returns the directory of a file for an editor. C tmux takes no notice
// of TMPDIR.
func tempDir() string {
	if runtime.GOOS == "windows" {
		return os.TempDir()
	}
	return "/tmp"
}

// nameInterval is the shortest time between two names that a program gives to
// its window.
const nameInterval = 500 * time.Millisecond

// checkName gives the window a name after its active pane, when that changed.
func (w *window) checkName() {
	p := w.active
	if p == nil || p.flags&paneChanged == 0 || !w.options.Flag("automatic-rename") {
		return
	}
	now := time.Now()
	if left := nameInterval - now.Sub(w.nameTime); left > 0 && left <= nameInterval {
		if !w.nameTimer.pending() {
			w.nameTimer = w.srv.after(left, func() {}) // the loop comes here again
		}
		return
	}
	w.nameTime = now
	w.nameTimer.stop()
	p.flags &^= paneChanged
	ft := w.srv.newFormats(nil, nil, 0)
	ft.Tag = format.TagWindow | w.id
	ft.source.setPane(ft, p)
	if name := ft.expand(w.options.Text("automatic-rename-format")); name != w.name {
		w.setName(name, true)
		w.redrawBorders()
		w.redrawStatus()
	}
}

// defaultWindowName returns the name of a window after the program of its pane.
func (p *pane) defaultWindowName() string {
	return commandName(cmp.Or(cmdlang.JoinVector(p.args), p.shell))
}

// commandName returns the name of the program in a command line.
func commandName(line string) string {
	name, _, _ := strings.Cut(strings.TrimPrefix(line, `"`), `"`)
	name = strings.TrimLeft(strings.TrimPrefix(name, "exec "), " -")
	name, _, _ = strings.Cut(name, " ")
	if name != "" {
		// The first byte stays.
		name = name[:1] + strings.TrimRightFunc(name[1:], func(r rune) bool { return r <= ' ' || r >= 0x7f })
	}
	if filepath.IsAbs(name) {
		name = filepath.Base(name)
	}
	clean, _ := cleanName(name, cleanFlags{noSlash: true})
	return clean
}
