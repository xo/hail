// Package rsync is the applet rsync. It copies trees of files between
// directories and hosts, and sends only what changed. It speaks the versions
// 27 to 32 of the protocol of rsync, in both directions, so that rsync can be
// the other side.
//
// The code is written from the manual of rsync, from the public descriptions
// of the protocol, and from what two programs rsync send to each other. No
// source file of rsync, which is under the GPLv3, was read for it.
package rsync

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mempipe"
	"github.com/xo/hail/applets/internal/sshrun"
	"github.com/xo/hail/vfs"
)

// Rsync is the applet rsync.
var Rsync = &applet.Command{Name: "rsync", Run: run}

// app is one run of rsync.
type app struct {
	ctx    context.Context
	cancel context.CancelCauseFunc
	inv    *applet.Invocation
	o      *options
	args   []string
	rep    *reporter
	role   string
	// begun is the time of the start.
	begun time.Time
	// logFile is the file of --log-file, or nil.
	logFile vfs.File
	// side is the session of this side, or nil before the connection.
	side *session
}

func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	a := &app{ctx: ctx, cancel: cancel, inv: inv, o: newOptions(inv.Numbers), role: "client", begun: inv.Now()}
	a.rep = &reporter{out: inv.Stdout, err: inv.Stderr, o: a.o, utf: inv.UTF8(), now: inv.Now, zone: inv.Zone(), pid: inv.PID()}
	err := a.start()
	defer func() {
		if a.logFile != nil {
			_ = a.logFile.Close()
		}
	}()
	if ctx.Err() != nil && !a.signaled() {
		return applet.Canceled(ctx)
	}
	return applet.Exit(a.end(err))
}

// errSignal is the cause of the end after a signal to the process.
var errSignal = errors.New("signal")

func (a *app) signaled() bool { return errors.Is(context.Cause(a.ctx), errSignal) }

// end prints the last message and returns the exit status.
func (a *app) end(err error) int {
	if a.signaled() {
		err = &exitError{code: exitSignal}
	}
	code := exitOK
	s := a.side
	if s != nil {
		code = int(s.status.Load())
		if n := s.ioError.Load(); code == 0 || code == exitVanished {
			switch {
			case n&ioGeneral != 0:
				code = exitPartial
			case n&ioVanished != 0:
				code = exitVanished
			case n&ioDelLimit != 0:
				code = exitDelLimit
			}
		}
	}
	if err != nil {
		e := asExit(err)
		if e.text != "" && !e.told {
			a.rep.problem("rsync: " + pick(e.closed || s == nil, "", "["+a.role+"] ") + noControls(e.text) + pick(e.closed, " ["+a.role+"]", ""))
		}
		code = e.code
	}
	if a.rep.failed != nil && code == exitOK {
		a.rep.problem("rsync: write to stdout failed: " + reason(a.rep.failed))
		code = exitMessage
	}
	if code != exitOK && (err == nil || !asExit(err).silent) {
		a.tellCode(code)
	}
	return code
}

// tellCode prints what the exit status code means.
func (a *app) tellCode(code int) {
	text := exitTexts[code]
	if text == "" {
		switch code {
		case 126:
			text = "remote command could not be run"
		case 127:
			text = "remote command not found"
		default:
			text = "unexplained error"
		}
	}
	a.rep.problem(fmt.Sprintf("rsync error: %s (code %d) [%s]", text, code, a.role))
}

// start reads the command line and runs the transfer.
func (a *app) start() error {
	inv, o := a.inv, a.o
	p := &parser{o: o, now: a.begun}
	if len(inv.Args) == 2 && inv.Args[1] == "-h" {
		o.help = true
	} else if err := p.parse(inv.Args[1:]); err != nil {
		return err
	}
	switch {
	case o.help:
		_, a.rep.failed = io.WriteString(inv.Stdout, helpText())
		return nil
	case o.version:
		inv.WriteVersion()
		return nil
	case o.info.help:
		_, a.rep.failed = io.WriteString(inv.Stdout, infoHelp())
		return nil
	}
	a.environment()
	if o.server && o.protect == 1 {
		if err := a.secluded(p); err != nil {
			return err
		}
	}
	if err := o.settle(); err != nil {
		return err
	}
	a.args = p.args
	stop := a.watch()
	defer stop()
	if o.logFile != "" {
		f, err := inv.OpenFile(o.logFile, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_APPEND, 0o644)
		if err != nil {
			return &exitError{code: exitFile, text: "failed to open log-file " + a.rep.name(o.logFile) + ": " + reason(err)}
		}
		// The file stays open for the last error.
		a.logFile, a.rep.log = f, f
	}
	if o.server {
		return a.server()
	}
	if len(a.args) == 0 {
		_, _ = io.WriteString(inv.Stderr, usageLines)
		return &exitError{code: exitUsage}
	}
	return a.client()
}

// name returns name for a message.
func (r *reporter) name(name string) string { return printable(name, r.utf, r.o.raw8) }

// environment reads the options that variables give.
func (a *app) environment() {
	o, env := a.o, a.inv.Env
	if o.oldArgs < 0 {
		switch v := env.Get("RSYNC_OLD_ARGS"); v {
		case "", "0":
			o.oldArgs = 0
		case "1":
			o.oldArgs = 1
		default:
			o.oldArgs = 2
		}
		if o.oldArgs > 0 && o.protect < 0 {
			o.protect = 0
		}
	}
	if o.protect < 0 {
		v := env.Get("RSYNC_PROTECT_ARGS")
		if o.protect = 0; v != "" && v != "0" && !o.server {
			o.protect = 1
		}
	}
	if o.partial && o.partialDir == "" && !o.server && !o.inplace && !o.delay {
		if dir := env.Get("RSYNC_PARTIAL_DIR"); dir != "" {
			o.partialDir = path.Clean(dir)
		}
	}
}

// watch ends the run after a signal to the process.
func (a *app) watch() (stop func()) {
	ch, stopSignals := a.inv.WatchSignals(a.inv.Unignored(applet.SIGHUP, applet.SIGINT, syscall.SIGTERM)...)
	done := make(chan struct{})
	task := applet.Go(func() {
		select {
		case <-ch:
			a.cancel(errSignal)
		case <-done:
		}
	})
	return func() {
		close(done)
		_ = task.Wait()
		stopSignals()
	}
}

// secluded reads the rest of the options and the paths from the standard
// input, after a client with -s.
func (a *app) secluded(p *parser) error {
	var args []string
	total := 0
	var one [1]byte
	var word []byte
	for {
		// The rest of the input belongs to the protocol, so no byte more
		// than the arguments leaves it.
		n, err := a.inv.Stdin.Read(one[:])
		if n == 0 {
			if err == nil {
				continue
			}
			return &exitError{code: exitProtocol, text: "reading the arguments: " + reason(err)}
		}
		if one[0] != 0 {
			if word, total = append(word, one[0]), total+1; total > maxArgs {
				return &exitError{code: exitProtocol, text: "the arguments are too long"}
			}
			continue
		}
		if len(word) == 0 {
			break
		}
		args = append(args, string(word))
		word = word[:0]
	}
	if len(args) > 0 {
		args = args[1:]
	}
	before := p.args
	if err := p.parse(args); err != nil {
		return err
	}
	p.args = append(before, p.args...)
	return nil
}

// maxArgs is the most bytes of the arguments that come over the connection.
const maxArgs = 16 << 20

// session returns a new session over the reader r and the writer w.
func (a *app) session(o *options, r io.Reader, w io.Writer, sender bool) *session {
	s := &session{ctx: a.ctx, inv: a.inv, o: o, rep: a.rep, server: o.server, sender: sender, args: a.args}
	s.conn = newConn(r, w)
	s.conn.message = s.messages
	ids := applet.IDs{EUID: -1, EGID: -1}
	if u := a.inv.Host.Users; u != nil && runtime.GOOS != "windows" {
		if v, err := u.IDs(); err == nil {
			ids = v
		}
	}
	s.root = ids.EUID == 0 && o.super != 0 || o.super == 1
	s.gids = map[int32]bool{int32(ids.EGID): true}
	for _, g := range ids.Groups {
		s.gids[int32(g)] = true
	}
	s.users = newIDMap(a.inv, false, o.numeric)
	s.groups = newIDMap(a.inv, true, o.numeric)
	s.rules = &filters{side: pickSide(sender), delExcluded: o.delExcluded, read: s.readRules, cvsText: s.cvsText}
	if o.server {
		s.rep = &reporter{out: a.rep.out, err: a.rep.err, o: o, utf: a.rep.utf, now: a.rep.now, zone: a.rep.zone, pid: a.rep.pid, log: a.rep.log}
		s.rep.remote = s.tell
	}
	s.prog = newProgress(s)
	s.limitRate()
	return s
}

// tell sends a message about a problem to the client. It returns false when
// the connection cannot take it.
func (s *session) tell(tag int, text string) bool {
	if !s.conn.muxOut || !s.conn.post(tag, []byte(text+"\n")) {
		return false
	}
	s.poke()
	return true
}

// limitRate makes the connection keep to --bwlimit.
func (s *session) limitRate() {
	rate := s.o.bwlimit
	if rate <= 0 {
		return
	}
	var start time.Time
	var sent int64
	s.conn.limit = func(n int) {
		now := s.inv.Now()
		due := start.Add(time.Duration(float64(sent) / float64(rate) * float64(time.Second)))
		if start.IsZero() || now.Sub(due) > time.Second {
			// A pause before gives no credit.
			start, sent, due = now, 0, now
		}
		sent += int64(n)
		if d := due.Sub(now); d > 10*time.Millisecond {
			_ = s.inv.Sleep(s.ctx, d)
		}
	}
}

// readRules reads a file of rules.
func (s *session) readRules(name string) (string, error) {
	if name == "-" {
		return readLimited(s.inv.Stdin)
	}
	f, err := s.inv.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return readLimited(f)
}

// cvsText returns the names that the user adds to those of -C.
func (s *session) cvsText() string {
	text := ""
	if home := s.inv.Env.Get("HOME"); home != "" {
		text, _ = s.readRules(path.Join(home, ".cvsignore"))
	}
	return text + " " + s.inv.Env.Get("CVSIGNORE")
}

// clientRules makes the rules of the command line.
func (s *session) clientRules() error {
	f, o := s.rules, s.o
	if err := f.addArgs(o); err != nil {
		var pe *exitError
		if errors.As(err, &pe) {
			return err
		}
		return &exitError{code: exitFile, text: "reading the rules: " + reason(err), err: err}
	}
	if o.del && !o.delExcluded && o.backup && o.backupDir == "" {
		if err := f.add("P *"+escapeGlob(o.suffix), mergeMode{}); err != nil {
			return err
		}
	}
	if o.partialDir != "" && !path.IsAbs(o.partialDir) {
		if err := f.add("-p "+o.partialDir+"/", mergeMode{}); err != nil {
			return err
		}
		f.rules[len(f.rules)-1].own = true
	}
	return nil
}

// addCVS adds the rules of -C after all others.
func (s *session) addCVS() error {
	if s.o.cvs {
		if err := s.rules.add(":C", mergeMode{}); err != nil {
			return err
		}
		s.rules.rules[len(s.rules.rules)-1].own = true
	}
	return s.rules.addCVS(s.o.cvs)
}

// escapeGlob returns s as a pattern that matches s only.
func escapeGlob(s string) string {
	if !hasWild(s) {
		return s
	}
	var b strings.Builder
	for i := range len(s) {
		if strings.IndexByte(`*?[\`, s[i]) >= 0 {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// sendRules sends the rules that the other side needs.
func (s *session) sendRules() error {
	if s.sender {
		// The other side gets the list of -C in full.
		if err := s.addCVS(); err != nil {
			return err
		}
	}
	texts, err := s.ruleTexts()
	if err != nil {
		return err
	}
	if !s.sender || s.receiverReadsRules() {
		for _, text := range texts {
			s.conn.writeInt(int32(len(text)))
			s.conn.writeString(text)
		}
		s.conn.writeInt(0)
	}
	if !s.sender {
		return s.addCVS()
	}
	return nil
}

// ruleTexts returns the rules for the other side.
func (s *session) ruleTexts() ([]string, error) {
	side := pickSide(!s.sender)
	oldest := s.version < versionItems
	if oldest && !s.sender {
		// The rule "-C" of the user needs a modifier. Its list does not.
		if err := s.rules.addCVS(false); err != nil {
			return nil, err
		}
	}
	var out []string
	for _, r := range s.rules.rules {
		text := ""
		if oldest {
			var err error
			if text, err = r.oldWire(side, s.o.delExcluded); err != nil {
				return nil, err
			}
		} else {
			text = r.wire(side, s.o.delExcluded)
		}
		if text != "" {
			out = append(out, text)
		}
	}
	return out, nil
}

// receiverReadsRules reports whether a receiver gets rules. Before version 29,
// it gets none with --delete-excluded.
func (s *session) receiverReadsRules() bool {
	return s.o.prune || s.o.del && (!s.o.delExcluded || s.version >= versionItems)
}

// maxRule is the longest rule on the wire.
const maxRule = 8 << 10

// readRulesOf reads the rules that a client sends.
func (s *session) readRulesOf() error {
	if s.sender || s.receiverReadsRules() {
		m := mergeMode{}
		if s.version < versionItems {
			// A rule can have no sign, and has no modifier.
			m.old = '-'
		}
		for {
			n := s.conn.readInt()
			if n == 0 {
				break
			}
			if n < 0 || n > maxRule {
				failf(exitStream, "overflow of a filter rule: %d", n)
			}
			if err := s.rules.add(s.conn.readString(int(n)), m); err != nil {
				return err
			}
			if len(s.rules.rules) > 1<<20 {
				failf(exitStream, "too many filter rules")
			}
		}
	}
	if s.sender {
		return s.addCVS()
	}
	return s.rules.addCVS(false)
}

// serve runs the side of a server over its connection.
func (s *session) serve(args []string) error {
	stop := s.guardTime()
	defer stop()
	return guardAll(func() error {
		s.handshake(!s.known)
		if err := s.readRulesOf(); err != nil {
			return err
		}
		s.rep.logged(pick(s.sender, "building", "receiving") + " file list")
		if s.sender {
			var paths []string
			for _, a := range args {
				if s.o.protect == 1 {
					paths = append(paths, s.expand(a)...)
				} else {
					paths = append(paths, a)
				}
			}
			s.args = paths
			if s.o.filesFrom != "" {
				if err := s.serverNames(); err != nil {
					return err
				}
				paths = nil
			}
			s.send(paths)
			return nil
		}
		if err := s.mapIDs(); err != nil {
			return err
		}
		dest := "."
		if len(args) > 0 {
			dest = args[0]
		}
		s.recv = newReceiver(s)
		return s.recv.run(dest)
	})
}

// guardAll runs f as guard does, and returns its error too.
func guardAll(f func() error) error {
	var err error
	if perr := guard(func() { err = f() }); perr != nil {
		return perr
	}
	return err
}

// mapIDs reads --usermap and --groupmap on the receiver.
func (s *session) mapIDs() error {
	if err := s.users.addRules(s.o.usermap, s.info); err != nil {
		return err
	}
	return s.groups.addRules(s.o.groupmap, s.info)
}

// server runs the applet as the other side of a client.
func (a *app) server() error {
	o := a.o
	args := a.args
	if len(args) == 0 || args[0] != "." {
		return usageError("--server needs the argument .")
	}
	args = args[1:]
	in := newInput(a.inv)
	s := a.session(o, in, a.inv.Stdout, o.sender)
	a.side, a.rep = s, s.rep
	a.role = strings.ToLower(pick(o.sender, "sender", "receiver"))
	s.close = in.stop
	stop := a.onCancel(s)
	defer stop()
	err := s.serve(args)
	if err != nil {
		e := asExit(err)
		if e.closed {
			// The client knows more about it.
			s.conn.muxOut = false
			a.rep = &reporter{out: io.Discard, err: io.Discard, o: o, now: a.inv.Now, zone: a.inv.Zone()}
			return err
		}
		if s.conn.muxOut {
			if e.text != "" && !e.told {
				a.rep.problem("rsync: [" + a.role + "] " + e.text)
				e = &exitError{code: e.code, told: true, err: e.err}
			}
			a.tellCode(e.code)
			e.silent = true
			if s.version >= 31 {
				s.conn.post(msgErrorExit, []byte{byte(e.code), 0, 0, 0})
			}
			_ = guard(s.conn.flush)
			if s.version >= 31 && a.inv.Whole {
				// The client can still write. It loses the messages when that
				// fails, so its data is read until it ends.
				stop := s.linger()
				_, _ = io.Copy(io.Discard, s.conn.r)
				stop()
			}
			return e
		}
		return err
	}
	s.finishStats(a.begun)
	return guard(s.conn.flush)
}

// onCancel closes the connection of s when the run is canceled.
func (a *app) onCancel(s *session) (stop func()) {
	done := make(chan struct{})
	task := applet.Go(func() {
		select {
		case <-a.ctx.Done():
			if s.lists != nil {
				s.lists.fail(context.Cause(a.ctx))
			}
			s.hangUp()
		case <-done:
		}
	})
	return func() {
		close(done)
		_ = task.Wait()
	}
}

// guardTime watches the connection for --timeout and --stop-after. It also
// sends something from time to time, so that the other side does not take a
// long pause for the end.
func (s *session) guardTime() (stop func()) {
	if s.o.timeout == 0 && s.o.stopAt.IsZero() {
		return func() {}
	}
	ctx, cancel := context.WithCancel(s.ctx)
	task := applet.Go(func() {
		start := s.inv.Now()
		var in, out int64
		lastIn, lastOut := start, start
		for s.inv.Sleep(ctx, time.Second) == nil {
			now := s.inv.Now()
			if n := s.conn.nread.Load(); n != in {
				in, lastIn = n, now
			}
			if n := s.conn.nwritten.Load(); n != out {
				out, lastOut = n, now
			}
			t := s.o.timeout
			switch {
			case !s.o.stopAt.IsZero() && !now.Before(s.o.stopAt):
				s.over(&exitError{code: exitTimeout, text: "stopping at requested limit"})
				return
			case t > 0 && now.Sub(lastIn) >= t && now.Sub(lastOut) >= t:
				s.over(&exitError{code: exitTimeout, text: fmt.Sprintf("io timeout after %d seconds -- exiting", int(now.Sub(lastIn).Seconds()))})
				return
			case t > 0 && now.Sub(lastOut) >= t/2 && s.ready.Load():
				_ = guard(s.conn.alive)
			}
		}
	})
	return func() {
		cancel()
		_ = task.Wait()
	}
}

// over ends the run with err from another goroutine.
func (s *session) over(err error) {
	s.ended.CompareAndSwap(nil, &err)
	s.hangUp()
}

// why returns the error that ended the run, which is err unless over gave one
// before.
func (s *session) why(err error) error {
	if p := s.ended.Load(); p != nil && err != nil {
		return *p
	}
	return err
}

// input reads the standard input of a server in a task, so that the end of the
// run does not wait for it.
type input struct {
	inv    *applet.Invocation
	parts  chan []byte
	free   chan []byte
	closed chan struct{}
	err    error
	cur    []byte
	whole  []byte
}

func newInput(inv *applet.Invocation) *input {
	in := &input{inv: inv, closed: make(chan struct{})}
	if !inv.Whole {
		return in
	}
	in.parts, in.free = make(chan []byte), make(chan []byte, 3)
	for range cap(in.free) {
		in.free <- make([]byte, 64<<10)
	}
	src := inv.Stdin
	applet.Go(func() {
		defer close(in.parts)
		for {
			var b []byte
			select {
			case b = <-in.free:
			case <-in.closed:
				return
			}
			n, err := src.Read(b[:cap(b)])
			if n > 0 {
				select {
				case in.parts <- b[:n]:
				case <-in.closed:
					return
				}
			}
			if err != nil {
				in.err = err
				return
			}
		}
	})
	return in
}

func (in *input) stop() {
	select {
	case <-in.closed:
	default:
		close(in.closed)
	}
}

func (in *input) Read(p []byte) (int, error) {
	if in.parts == nil {
		n, stopped, err := in.inv.ReadInput(p, in.closed)
		if stopped {
			return 0, io.ErrClosedPipe
		}
		return n, err
	}
	if len(in.cur) == 0 {
		if in.whole != nil {
			in.free <- in.whole
			in.whole = nil
		}
		select {
		case b, ok := <-in.parts:
			if !ok {
				if in.err != nil {
					return 0, in.err
				}
				return 0, io.EOF
			}
			in.cur, in.whole = b, b
		case <-in.closed:
			return 0, io.ErrClosedPipe
		}
	}
	n := copy(p, in.cur)
	in.cur = in.cur[n:]
	return n, nil
}

// client runs the applet as the program of the user.
func (a *app) client() error {
	args := a.args
	o := a.o
	src, dest := args, ""
	remote := remoteOf(args[0])
	if len(args) > 1 {
		src, dest = args[:len(args)-1], args[len(args)-1]
	} else {
		o.listOnly = true
		if o.dirs == 0 {
			o.dirs = 1
		}
	}
	if o.filesFrom != "" && len(args) > 2 {
		return usageError("Only one source directory may be used with --files-from.")
	}
	to := remotePlace{}
	if len(args) > 1 {
		to = remoteOf(dest)
	}
	switch {
	case remote.host != "" && to.host != "":
		return usageError("The source and destination cannot both be remote.")
	case remote.host != "":
		paths := []string{remote.path}
		for _, arg := range src[1:] {
			r := remoteOf(arg)
			if r.host == "" && !r.same {
				return usageError("Unexpected local arg: %s\nIf arg is a remote file/dir, prefix it with a colon (:).", a.rep.name(arg))
			}
			if !r.same && (r.host != remote.host || r.user != remote.user || r.daemon != remote.daemon) {
				return usageError("All source args must come from the same machine.")
			}
			paths = append(paths, r.path)
		}
		return a.connect(remote, false, paths, dest)
	case to.host != "":
		for _, arg := range src {
			if remoteOf(arg).host != "" {
				return usageError("Unexpected remote arg: %s", a.rep.name(arg))
			}
		}
		return a.connect(to, true, src, to.path)
	}
	return a.local(src, dest)
}

// remotePlace is a path on another host.
type remotePlace struct {
	user, host, path string
	port             string
	daemon           bool
	// same is true for ":path", which means the host of the first source.
	same bool
}

// remoteOf takes the argument a apart. The host is empty for a local path.
func remoteOf(a string) remotePlace {
	if rest, ok := cutScheme(a, "rsync://"); ok {
		r := remotePlace{daemon: true}
		host, p, _ := strings.Cut(rest, "/")
		if i := strings.LastIndexByte(host, '@'); i >= 0 {
			r.user, host = host[:i], host[i+1:]
		}
		r.path = p
		if strings.HasPrefix(host, "[") {
			if i := strings.IndexByte(host, ']'); i > 0 {
				r.host = host[1:i]
				r.port = strings.TrimPrefix(host[i+1:], ":")
				return r
			}
		}
		r.host, r.port, _ = strings.Cut(host, ":")
		return r
	}
	i := 0
	if strings.HasPrefix(a, "[") || strings.Contains(a, "@[") {
		if j := strings.IndexByte(a, ']'); j > 0 {
			i = j
		}
	}
	k := strings.IndexByte(a[i:], ':')
	if k < 0 || strings.IndexByte(a[:i+k], '/') >= 0 {
		return remotePlace{}
	}
	if runtime.GOOS == "windows" && i+k == 1 {
		// A drive.
		return remotePlace{}
	}
	host, p := a[:i+k], a[i+k+1:]
	r := remotePlace{path: p}
	if strings.HasPrefix(p, ":") {
		r.daemon, r.path = true, p[1:]
	}
	if j := strings.LastIndexByte(host, '@'); j >= 0 {
		r.user, host = host[:j], host[j+1:]
	}
	r.host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	r.same = r.host == "" && r.user == ""
	return r
}

func cutScheme(a, scheme string) (string, bool) {
	if len(a) >= len(scheme) && strings.EqualFold(a[:len(scheme)], scheme) {
		return a[len(scheme):], true
	}
	return "", false
}

// transfer runs the side of the client over the connection of s.
func (a *app) transfer(s *session, src []string, dest string) error {
	o := s.o
	a.side = s
	a.role = strings.ToLower(pick(s.sender, "sender", "receiver"))
	a.rep.broken = func(err error) {
		s.over(&exitError{code: exitMessage, text: "write to stdout failed: " + reason(err), err: err})
	}
	stop := a.onCancel(s)
	defer stop()
	stopTime := s.guardTime()
	defer stopTime()
	if err := s.clientRules(); err != nil {
		return err
	}
	err := guardAll(func() error {
		s.handshake(!s.known)
		s.ready.Store(true)
		if err := s.sendRules(); err != nil {
			return err
		}
		s.announce(s.sender || s.local)
		if s.sender {
			s.args = src
			paths := src
			if o.filesFrom != "" {
				if err := s.clientNames(); err != nil {
					return err
				}
				paths = nil
			}
			s.send(paths)
			return nil
		}
		if err := s.mapIDs(); err != nil {
			return err
		}
		s.recv = newReceiver(s)
		s.recv.request = newRequest(o, src, s.rules)
		if o.filesFrom != "" && !strings.HasPrefix(o.filesFrom, ":") {
			task, err := s.forwardNames()
			if err != nil {
				return err
			}
			s.recv.before = task
		}
		return s.recv.run(dest)
	})
	if err != nil && s.sender && asExit(err).closed && s.conn.muxIn && s.ended.Load() == nil {
		// The other side says why it ended.
		stop := s.linger()
		_ = guard(s.conn.drain)
		stop()
	}
	if err != nil && !s.local && s.conn.muxOut && s.version >= 31 && a.ctx.Err() == nil {
		if e := asExit(err); !e.closed && !e.silent {
			// The other side ends without a message of its own.
			stop := s.linger()
			_ = guard(func() {
				s.conn.post(msgErrorExit, []byte{byte(e.code), 0, 0, 0})
				s.conn.flush()
				s.told = true
			})
			stop()
		}
	}
	return s.why(err)
}

// announce prints what the run starts with.
func (s *session) announce(sender bool) {
	s.rep.logged(pick(sender, "building", "receiving") + " file list")
	switch {
	case s.o.quiet, s.o.level(infoFlist) == 0, s.o.recursive == 0 && s.o.dirs == 0:
	case s.steps:
		s.rep.show(pick(sender, "sending", "receiving") + " incremental file list")
	default:
		s.rep.show(pick(sender, "building", "receiving") + " file list ... done")
	}
}

// local copies between two directories of this host. The two sides talk over
// pipes in memory.
func (a *app) local(src []string, dest string) error {
	o := a.o
	sender := !o.listOnly
	if o.whole < 0 {
		o.whole = 1
		if o.appendMode > 0 {
			o.whole = 0
		}
	}
	if o.filesFrom != "" && strings.HasPrefix(o.filesFrom, ":") {
		return usageError("The --files-from hostname is not the same as the transfer hostname.")
	}
	p := &parser{o: newOptions(a.inv.Numbers), now: a.begun}
	p.o.signs = o.signs
	args := []string{"--server"}
	if !sender {
		args = append(args, "--sender")
	}
	if err := p.parse(append(args, o.serverArgs(sender)...)); err != nil {
		return err
	}
	p.o.protect, p.o.oldArgs = 0, 0
	p.o.bwlimit = 0
	if err := p.o.settle(); err != nil {
		return err
	}
	up, down := mempipe.New(), mempipe.New()
	cut := func() {
		for _, q := range []*mempipe.Pipe{up, down} {
			q.Finish()
			q.Close()
		}
	}
	c := a.session(o, down, up, sender)
	s := a.session(p.o, up, down, !sender)
	c.close, s.close = cut, cut
	c.local, s.local = true, true
	s.rep.log = nil
	other := src
	if sender {
		other = []string{dest}
	}
	var serr error
	task := applet.Go(func() {
		if serr = s.serve(other); serr == nil {
			serr = guard(s.conn.flush)
		} else if e := asExit(serr); !e.closed {
			if e.text != "" && !e.told {
				s.rep.problem("rsync: [" + strings.ToLower(s.role()) + "] " + e.text)
			}
			_ = guard(s.conn.flush)
		}
		down.Finish()
		up.Close()
	})
	err := a.transfer(c, src, dest)
	if err == nil {
		err = guard(c.conn.flush)
	}
	if err == nil {
		// The last messages of the other side.
		if derr := asExit(guard(c.conn.drain)); !derr.closed {
			err = derr
		}
	}
	cut()
	if terr := task.Wait(); terr != nil {
		return terr
	}
	if serr != nil && (err == nil || asExit(err).closed) {
		e := asExit(serr)
		err = &exitError{code: e.code, told: true, err: e.err}
	}
	if err == nil {
		c.setStatus(int(s.status.Load()))
		c.addIOError(s.ioError.Load())
		c.finishStats(a.begun)
	}
	return err
}

// finishStats prints the numbers of a run that ended well.
func (s *session) finishStats(start time.Time) {
	if s.sender || s.stats.sent == 0 && s.stats.received == 0 {
		s.stats.sent, s.stats.received = s.conn.nwritten.Load(), s.conn.nread.Load()
	}
	s.summary(start)
}

// connect runs a transfer with another host. src holds the paths of the
// sources, and dest that of the destination.
func (a *app) connect(to remotePlace, sender bool, src []string, dest string) error {
	if to.daemon {
		return a.daemon(to, sender, src, dest)
	}
	o := a.o
	inv := sshrun.Share(a.inv)
	a.rep.out, a.rep.err = inv.Stdout, inv.Stderr
	shell := o.shell
	if shell == "" {
		shell = a.inv.Env.Get("RSYNC_RSH")
	}
	if shell == "" {
		shell = "ssh"
	}
	argv, err := sshrun.Split(shell)
	if err != nil || len(argv) == 0 {
		return usageError("wrong remote shell: %s", a.rep.name(shell))
	}
	if to.user != "" {
		argv = append(argv, "-l", to.user)
	}
	if o.family != 0 && path.Base(argv[0]) == "ssh" {
		argv = append(argv, fmt.Sprintf("-%d", o.family))
	}
	argv = append(argv, to.host, o.rsyncPath, "--server")
	if !sender {
		argv = append(argv, "--sender")
	}
	paths := src
	if sender {
		paths = []string{dest}
	}
	options := o.serverArgs(sender)
	var hidden []string
	if o.protect == 1 {
		argv = append(argv, options[0])
		hidden = append(append([]string{"rsync"}, options[1:]...), ".")
	} else {
		for _, arg := range options {
			argv = append(argv, a.escape(arg, false))
		}
		argv = append(argv, ".")
	}
	for _, p := range paths {
		if p == "" {
			p = "."
		}
		if o.protect == 1 {
			if strings.HasPrefix(p, "-") {
				p = "./" + p
			}
			hidden = append(hidden, p)
			continue
		}
		argv = append(argv, a.escape(p, true))
	}
	if o.verbose > 1 && !o.quiet {
		a.rep.show("opening connection using: " + a.rep.name(strings.Join(argv, " ")) + fmt.Sprintf("  (%d args)", len(argv)))
	}
	proc := sshrun.Start(a.ctx, inv, argv, nil)
	s := a.session(o, proc.R, proc.W, sender)
	s.close = proc.Close
	if hidden != nil {
		var b []byte
		for _, h := range hidden {
			b = append(append(b, h...), 0)
		}
		if _, werr := proc.W.Write(append(b, 0)); werr != nil {
			err = &exitError{code: exitStream, text: "writing to the other side: " + reason(werr), closed: isPipe(werr)}
		}
	}
	if err == nil {
		err = a.transfer(s, src, dest)
	}
	if err == nil {
		err = guard(s.conn.flush)
	}
	if err == nil {
		a.readRest(s, proc)
		proc.Wait()
	} else if !a.stop(proc, !asExit(err).closed && !s.told) {
		return err
	}
	if perr := proc.Err(); perr != nil && a.ctx.Err() == nil {
		a.rep.problem("rsync: Failed to exec " + a.rep.name(argv[0]) + ": " + reason(perr))
		return &exitError{code: exitIPC, told: true}
	}
	st := proc.Status()
	if err != nil {
		if e := asExit(err); e.closed && st > e.code && !proc.Signaled() {
			// An ssh that has no connection ends with 255.
			e.code = st
			return e
		}
		return err
	}
	if st != 0 {
		if s.status.Load() == 0 && st != exitPartial && st != exitVanished && st != exitDelLimit {
			// Nothing printed so far tells that something is wrong.
			a.rep.problem(fmt.Sprintf("rsync: the transfer is complete, but the program on the other side ended with the status %d", st))
		}
		s.setStatus(st)
	}
	s.finishStats(a.begun)
	return nil
}

// readRest reads the messages that come after the end of the transfer, until
// the program p closes its output. The input of p stays open until then,
// because the openrsync of macOS takes the end of its input for data that is
// left, and ends with the status 14. A program that waits for the end gets it
// after a while.
func (a *app) readRest(s *session, p *sshrun.Proc) {
	ctx, cancel := context.WithCancel(a.ctx)
	task := applet.Go(func() {
		if a.inv.Sleep(ctx, lingerTime) == nil || a.ctx.Err() != nil {
			p.CloseInput()
		}
	})
	_ = guard(s.conn.drain)
	cancel()
	_ = task.Wait()
}

// stop ends the program p, and reports whether it ended soon. A child of p can
// hold the pipe for longer, and the run does not wait for it. With kill false,
// p closed the connection or was told to end, and has some time to end with its
// own status.
func (a *app) stop(p *sshrun.Proc, kill bool) bool {
	if kill {
		p.Kill()
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(a.ctx))
	applet.Go(func() {
		defer cancel()
		p.Wait()
	})
	if a.inv.Sleep(ctx, stopWait) != nil {
		return true
	}
	if kill {
		return false
	}
	p.Kill()
	return a.inv.Sleep(ctx, stopWait) != nil
}

// escape returns the argument arg for the remote shell.
func (a *app) escape(arg string, name bool) string {
	if a.o.oldArgs > 0 && (name || a.o.oldArgs > 1) {
		return arg
	}
	return shellQuote(arg, name)
}
