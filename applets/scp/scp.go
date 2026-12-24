// Package scp is the applet scp, which follows OpenSSH. It copies files
// between hosts over the SFTP protocol, or with -O over the old protocol of
// rcp. As OpenSSH does, it starts the program ssh for the connection, and
// speaks the protocol on the pipes of ssh. The package
// applets/internal/sftp holds the SFTP protocol, and rcp.go the old one.
package scp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sftp"
	"github.com/xo/hail/applets/internal/sshrun"
)

// Scp is the applet scp.
var Scp = &applet.Command{Name: "scp", Run: run}

// optstring is the string of getopt of scp.
const optstring = "12346ABCTdfOpqRrstvD:F:J:M:P:S:c:i:l:o:X:"

const usage = `usage: scp [-346ABCOpqRrTv] [-c cipher] [-D sftp_server_path] [-F ssh_config]
           [-i identity_file] [-J destination] [-l limit] [-o ssh_option]
           [-P port] [-S program] [-X sftp_option] source ... target
`

// noFile is the text of the error for a file that is not there.
const noFile = "No such file or directory"

// scp is one run of scp.
type scp struct {
	ctx context.Context
	// inv is the invocation. tty is a copy of it that still has the
	// files of the terminal.
	inv *applet.Invocation
	tty applet.Invocation
	log *sftp.Log
	err *sftp.Printer

	// The options.
	old, from, to                           bool
	direct, relayed, verbose, progress      bool
	noCheck, preserve, recursive, dirTarget bool
	server, program                         string
	port                                    int
	rate                                    int64
	buffer, requests                        uint32
	// ssh holds the flags of ssh, and pass the ones that a second ssh on
	// the other host gets with -R.
	ssh, pass []string

	files sftp.Files
	meter *sftp.Meter
	limit *sftp.Limiter
	// errs is true after an error that does not end the run.
	errs bool
	// status is the status of an error that ends the run, or -1.
	status int
}

func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	s := &scp{
		ctx: ctx, inv: sshrun.Share(inv), tty: *inv, progress: true, relayed: true, port: -1, status: -1, program: "ssh",
		ssh:   []string{"-x", "-oPermitLocalCommand=no", "-oClearAllForwardings=yes", "-oRemoteCommand=none", "-oRequestTTY=no", "-oControlMaster=no"},
		files: sftp.Files{FS: inv.FS, Dir: inv.Dir, Umask: inv.Umask},
	}
	s.log = &sftp.Log{W: s.inv.Stderr, Level: sftp.LevelInfo, Prefix: inv.Name() + ": "}
	s.err = &sftp.Printer{W: s.inv.Stderr, UTF8: inv.UTF8()}
	s.run()
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case s.status >= 0:
		return applet.Exit(s.status)
	case s.errs:
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// stop ends the run with the status st.
func (s *scp) stop(st int) bool {
	if s.status < 0 {
		s.status = st
	}
	return false
}

// over reports whether the run ends now.
func (s *scp) over() bool { return s.status >= 0 || s.ctx.Err() != nil }

// fatal ends the run with a message and status 255.
func (s *scp) fatal(format string, args ...any) bool {
	if !s.over() {
		s.log.Printf(sftp.LevelFatal, format, args...)
	}
	return s.stop(255)
}

// fail notes an error with a message.
func (s *scp) fail(format string, args ...any) {
	if !s.over() {
		s.log.Errorf(format, args...)
	}
	s.errs = true
}

// usage writes the lines of usage.
func (s *scp) usage() bool {
	_, _ = io.WriteString(s.inv.Stderr, usage)
	return s.stop(1)
}

// flag reads the flag c with the value v. It returns false after an error.
func (s *scp) flag(c byte, v string) bool {
	both := func(args ...string) {
		s.ssh = append(s.ssh, args...)
		s.pass = append(s.pass, args...)
	}
	switch c {
	case '1':
		s.fatal("SSH protocol v.1 is no longer supported")
	case '2', 's':
	case 'A', '4', '6', 'C':
		both("-" + string(rune(c)))
	case 'D':
		s.server, s.direct = v, true
	case '3':
		s.relayed = true
	case 'R':
		_, _ = io.WriteString(s.inv.Stderr, "warning: remote/remote -R copy mode is deprecated and will soon be removed\n")
		s.relayed = false
	case 'o', 'c', 'i', 'F', 'J':
		both("-"+string(rune(c)), v)
	case 'O':
		s.old = true
	case 'P':
		if s.port = sshrun.Port(s.inv, v); s.port <= 0 {
			s.fatal("bad port \"%s\"\n", v)
		}
	case 'B':
		both("-oBatchmode=yes")
	case 'l':
		n, err := sshrun.Strtonum(v, 1, 100*1024*1024)
		if err != nil {
			s.usage()
			break
		}
		s.rate = n * 1024
	case 'p':
		s.preserve = true
	case 'r':
		s.recursive = true
	case 'S':
		s.program = v
	case 'v':
		both("-v")
		if !s.verbose {
			s.log.Level = sftp.LevelDebug1
		} else if s.log.Level < sftp.LevelDebug3 {
			s.log.Level++
		}
		s.verbose = true
	case 'q':
		both("-q")
		s.progress = false
	case 'X':
		if err := sshrun.XferOption(v, &s.buffer, &s.requests); err != nil {
			s.fatal("%s", err)
		}
	case 'd':
		s.dirTarget = true
	case 'f':
		s.from = true
	case 't':
		s.to = true
	case 'T':
		s.noCheck = true
	default:
		s.usage()
	}
	return s.status < 0
}

// run runs scp.
func (s *scp) run() {
	args, err := sshrun.Getopt(s.inv.Args[1:], optstring, s.flag)
	switch {
	case sshrun.Standard(s.inv, err, usage):
		s.stop(0)
	case err != nil:
		// the level of -q and -v counts only after the flags
		s.log.Errorf("%s", err)
		s.usage()
	}
	if s.over() {
		return
	}
	s.ssh = append(s.ssh, "-oForwardAgent=no")
	if s.rate > 0 {
		s.limit = s.limiter()
		s.limit.Start(copyBuffer)
	}
	if s.from || s.to {
		s.serve(args)
		return
	}
	if len(args) < 2 {
		s.usage()
		return
	}
	if len(args) > 2 {
		s.dirTarget = true
	}
	if s.progress && s.tty.IsTerminal(1) {
		s.meter = &sftp.Meter{W: s.inv.Stdout, UTF8: s.err.UTF8, Columns: s.columns, Now: s.inv.Now}
	}
	sources, target := args[:len(args)-1], args[len(args)-1]
	if sshrun.Colon(target) >= 0 {
		s.toRemote(sources, target)
		return
	}
	if s.dirTarget {
		if err := s.checkDir(target); err != nil {
			s.err.Printf("%s: %s\n", target, applet.ErrorText(err))
			s.stop(1)
			return
		}
	}
	s.toLocal(sources, target)
}

// columns returns the width of the terminal, or 80.
func (s *scp) columns() int {
	if ws, err := s.tty.TerminalSize(1); err == nil {
		return int(ws.Cols)
	}
	return 80
}

func (s *scp) limiter() *sftp.Limiter {
	return &sftp.Limiter{Rate: uint64(s.rate), Now: s.inv.Now, Sleep: s.inv.Sleep}
}

// parse reads an argument. It returns false, after a message, for a wrong
// one. The target has no host for a local file.
func (s *scp) parse(arg string) (sshrun.Target, bool) {
	t, ok, err := sshrun.ParseURI(s.inv, "scp", arg)
	if err != nil {
		s.err.Printf("%s: invalid uri\n", arg)
		s.errs = true
		return t, false
	}
	if ok {
		if !t.HasPath {
			t.Path = "."
		}
		return t, true
	}
	t, _ = sshrun.ParseHostPath(arg)
	return t, true
}

// plainUser reports whether the name of the user of t holds no character
// that is special for a shell. It writes a message when it does.
func (s *scp) plainUser(t sshrun.Target) bool {
	if !t.HasUser {
		return true
	}
	for i := range len(t.User) {
		if c := t.User[i]; c >= 0x80 || strings.IndexByte("'\"` #", c) >= 0 {
			s.err.Printf("%s: invalid user name\n", t.User)
			s.errs = true
			return false
		}
	}
	return true
}

// local runs a program that takes the files of scp, and notes an error when
// it fails.
func (s *scp) local(argv []string) {
	if s.verbose {
		s.err.Printf("Executing: %s\n", assemble(argv))
	}
	res, err := sshrun.Run(s.ctx, s.inv, argv)
	if err != nil {
		s.noProgram(argv[0], err)
	}
	if err != nil || res.Status != 0 || res.Signal != 0 {
		s.errs = true
	}
}

// noProgram writes the error of a program that did not start.
func (s *scp) noProgram(name string, err error) {
	text := applet.ErrorText(err)
	if errors.Is(err, os.ErrNotExist) {
		text = noFile
	}
	_, _ = fmt.Fprintf(s.inv.Stderr, "%s: %s\n", name, text)
}

// assemble joins argv to a line that shows each word, as argv_assemble of
// OpenSSH does.
func assemble(argv []string) string {
	words := make([]string, len(argv))
	for i, a := range argv {
		words[i] = strings.NewReplacer(`\`, `\\`, `'`, `\'`, `"`, `\"`).Replace(a)
		if strings.ContainsAny(a, " \t") {
			words[i] = `"` + words[i] + `"`
		}
	}
	return strings.Join(words, " ")
}

// sshArgs returns the command that runs the command cmd on the host of t.
func (s *scp) sshArgs(t sshrun.Target, cmd string, more ...string) []string {
	argv := append([]string{s.program}, s.ssh...)
	port := t.Port
	if port == -1 {
		port = s.port
	}
	if port != -1 {
		argv = append(argv, "-p", strconv.Itoa(port))
	}
	if t.HasUser {
		argv = append(argv, "-l", t.User)
	}
	argv = append(argv, more...)
	return append(argv, "--", t.Host, cmd)
}

// start starts the program argv for a connection to t.
func (s *scp) start(argv []string, t sshrun.Target, cmd string) *sshrun.Proc {
	s.executing("program", argv[0], t, cmd)
	return sshrun.Start(s.ctx, s.inv, argv, func(err error) {
		if err != nil && s.ctx.Err() == nil {
			s.noProgram(argv[0], err)
		}
	})
}

// executing writes the message of -v about a program.
func (s *scp) executing(what, program string, t sshrun.Target, cmd string) {
	if !s.verbose {
		return
	}
	user := "(unspecified)"
	if t.HasUser {
		user = t.User
	}
	s.err.Printf("Executing: %s %s host %s, user %s, command %s\n", what, program, t.Host, user, cmd)
}

// link is a connection over the SFTP protocol.
type link struct {
	*sftp.Client
	proc *sshrun.Proc
}

// connect connects to the server of t. It returns nil after an error. An
// error of the protocol ends the run.
func (s *scp) connect(t sshrun.Target) *link {
	var argv []string
	if s.direct {
		argv = []string{s.server, "--", t.Host, "sftp"}
		t.HasUser = false
	} else {
		argv = s.sshArgs(t, "sftp", "-s")
	}
	p := s.start(argv, t, "sftp")
	o := sftp.Options{
		Files: s.files, Log: s.log, Buffer: s.buffer, Requests: s.requests, Meter: s.meter,
	}
	if s.rate > 0 {
		o.Limit = s.limiter()
	}
	c, err := sftp.NewClient(s.ctx, p.R, p.W, o)
	l := &link{Client: c, proc: p}
	if err != nil {
		s.close(l)
		return nil
	}
	return l
}

// close ends the connection l, and reports whether ssh ended with status 0.
// It ends the run after an error of the protocol.
func (s *scp) close(l *link) bool {
	if l == nil {
		return true
	}
	if l.Failed() {
		s.stop(255)
	}
	if s.status == 255 {
		l.proc.Kill()
	}
	ok := l.proc.Wait()
	l.Client.Close()
	return ok
}

// toLocal copies sources to the local file target.
func (s *scp) toLocal(sources []string, target string) {
	last := true
	for _, src := range sources {
		if s.over() {
			return
		}
		t, ok := s.parse(src)
		if !ok || !s.plainUser(t) {
			continue
		}
		if t.Host == "" && !t.HasPath {
			argv := []string{"cp"}
			if s.recursive {
				argv = append(argv, "-r")
			}
			if s.preserve {
				argv = append(argv, "-p")
			}
			s.local(append(argv, "--", src, target))
			continue
		}
		if s.old {
			last = s.oldToLocal(t, target)
			continue
		}
		l := s.connect(t)
		if l == nil {
			s.fail("sftp connection failed")
			continue
		}
		s.download(l, t.Path, target)
		last = s.close(l)
	}
	if !last && (!s.old || !s.errs) {
		s.errs = true
	}
}

// toRemote copies sources to target, which is on another host.
func (s *scp) toRemote(sources []string, target string) {
	to, ok := s.parse(target)
	if !ok {
		return
	}
	var dest *link
	var old *rcp
	last := true
	for _, src := range sources {
		if s.over() {
			break
		}
		t, ok := s.parse(src)
		if !ok || !s.plainUser(t) {
			continue
		}
		remote := t.Host != "" || t.HasPath
		switch {
		case remote && !s.relayed:
			s.remoteToRemote(t, to)
		case remote && s.old:
			last = s.oldRelay(t, to)
		case s.old:
			if old == nil {
				if old = s.oldStart(to); old == nil {
					return
				}
			}
			old.source(src)
		default:
			if !remote {
				if _, err := s.files.Stat(src); err != nil {
					s.fatal("stat local \"%s\": %s", src, applet.ErrorText(err))
					break
				}
			}
			if dest == nil {
				if dest = s.connect(to); dest == nil {
					what := "sftp"
					if remote {
						what = "destination"
					}
					s.fatal("Unable to open %s connection", what)
					break
				}
			}
			if !remote {
				s.upload(dest, src, to.Path)
				break
			}
			l := s.connect(t)
			if l == nil {
				s.fatal("Unable to open source connection")
				break
			}
			s.relay(l, dest, t.Path, to.Path)
			if !s.close(l) {
				s.errs = true
			}
		}
	}
	if dest != nil {
		last = s.close(dest)
	}
	if old != nil {
		last = old.end()
	}
	if !last && (!s.old || !s.errs) {
		s.errs = true
	}
}

// remoteToRemote runs scp on the host of from, which copies to the host of
// to, for -R.
func (s *scp) remoteToRemote(from, to sshrun.Target) {
	if !s.plainUser(to) {
		return
	}
	if to.Port != -1 && to.Port != 22 {
		s.fatal("target port not supported with two remote hosts and the -R option")
		return
	}
	argv := append([]string{s.program, "-x", "-oClearAllForwardings=yes", "-n"}, s.pass...)
	if from.Port != -1 {
		argv = append(argv, "-p", strconv.Itoa(from.Port))
	}
	if from.HasUser {
		argv = append(argv, "-l", from.User)
	}
	target := to.Host + ":" + to.Path
	if to.HasUser {
		target = to.User + "@" + target
	}
	s.local(append(argv, "--", from.Host, s.command(), from.Path, target))
}

// command returns the command of scp for the other host.
func (s *scp) command() string {
	cmd := "scp"
	for _, f := range []struct {
		on   bool
		flag string
	}{{s.verbose, " -v"}, {s.recursive, " -r"}, {s.preserve, " -p"}, {s.dirTarget, " -d"}} {
		if f.on {
			cmd += f.flag
		}
	}
	return cmd
}

// remotePath returns the path of a server for the path p of an argument.
// The working directory of the server is the home directory of the user, so
// that "~" is ".". When pattern is true, the result is a pattern of
// [sftp.Client.Glob].
//
// Only the server knows the home directory of another user. OpenSSH gives
// it the whole path, and a hostile server can then answer with a path that
// has another last element, which is the name of the new file on this side.
// This function asks only for the directory, and adds the rest itself. For
// "~USER" alone, name is USER.
func (s *scp) remotePath(l *link, p string, pattern bool) (path, name string, ok bool) {
	rest, tilde := strings.CutPrefix(p, "~")
	if !tilde {
		if p == "" {
			p = "."
		}
		return p, "", true
	}
	user, rest, _ := strings.Cut(rest, "/")
	rest = strings.TrimLeft(rest, "/")
	if user == "" {
		if rest == "" {
			rest = "."
		}
		return rest, "", true
	}
	if !l.CanExpand() {
		s.log.Errorf("server expand-path extension is required for ~user paths in SFTP mode")
		return "", "", false
	}
	home, err := l.Expand("~" + user)
	if err != nil {
		return "", "", false
	}
	if pattern {
		home = sftp.EscapePattern(home)
	}
	if rest == "" {
		return home, user, true
	}
	return sftp.Join(home, rest), "", true
}

// base returns the last element of the path p, or "." for "..", so that a
// copy of ".." goes to the target and not above it.
func base(p string) string {
	p = strings.TrimRight(p, "/")
	p = p[strings.LastIndexByte(p, '/')+1:]
	if p == ".." || p == "" {
		return "."
	}
	return p
}

// upload copies the local file src to the path target of the server.
func (s *scp) upload(l *link, src, target string) {
	fi, err := s.files.Stat(src)
	if err != nil {
		s.fatal("stat local \"%s\": %s", src, applet.ErrorText(err))
		return
	}
	if t := strings.TrimRight(src, "/"); t != "" {
		src = t
	}
	dst, _, ok := s.remotePath(l, target, false)
	if !ok {
		s.stop(255)
		return
	}
	isDir := l.IsDir(dst)
	if s.dirTarget && !isDir {
		s.log.Debugf("target directory \"%s\" does not exist", dst)
		a := sftp.Attr{Flags: sftp.AttrPerm, Perm: sftp.AttrOf(fi).Perm | 0o700}
		if l.Mkdir(dst, a, false) != nil {
			s.stop(255)
			return
		}
		isDir = true
	}
	if isDir {
		dst = sftp.Join(dst, base(src))
	}
	o := sftp.CopyFlags{Preserve: s.preserve, InPlace: true, FollowLinks: true}
	what := "file"
	if fi.IsDir() && s.recursive {
		what = "directory"
		err = l.UploadDir(src, dst, o)
	} else {
		err = l.Upload(src, dst, o)
	}
	if err != nil && !l.Failed() {
		s.fail("failed to upload %s %s to %s", what, src, target)
	}
}

// expand returns the files of the server that the path src names, and the
// name of each on this side.
func (s *scp) expand(l *link, src string) (matches []sftp.Match, names []string, ok bool) {
	pat, name, ok := s.remotePath(l, src, true)
	if !ok {
		s.errs = true
		return nil, nil, false
	}
	return s.glob(l, src, pat, name)
}

// glob returns the files that the pattern pat of the argument src matches.
// name is the name for a match that must not give its own, or "".
func (s *scp) glob(l *link, src, pat, name string) (matches []sftp.Match, names []string, ok bool) {
	matches, err := l.Glob(pat, sftp.GlobNoCheck|sftp.GlobMark)
	if err != nil && !l.Failed() {
		if errors.Is(err, sftp.ErrGlobSpace) {
			s.fail("%s: too many glob matches", src)
		} else {
			s.fail("%s: %s", src, noFile)
		}
	}
	if err != nil {
		return nil, nil, false
	}
	if len(matches) == 1 && matches[0].Attr == nil {
		if _, err := l.Stat(matches[0].Path, true); err != nil {
			if !l.Failed() {
				s.fail("%s: %s", src, noFile)
			}
			return nil, nil, false
		}
	}
	for _, m := range matches {
		n := name
		if n == "" {
			// The pattern gave this name, or the server gave one that
			// the pattern matches, so it never leads out of the target.
			n = base(m.Path)
			if m.Found && !sftp.PlainName(n) {
				s.fail("Server sent suspect path \"%s\"", m.Path)
				return nil, nil, false
			}
		}
		names = append(names, n)
	}
	return matches, names, true
}

// found returns the number of the files in matches that a listing or a
// request for their attributes gave.
func found(matches []sftp.Match) int {
	n := 0
	for _, m := range matches {
		if m.Attr != nil {
			n++
		}
	}
	return n
}

// download copies the files of the server that src names to the local file
// target.
func (s *scp) download(l *link, src, target string) {
	matches, names, ok := s.expand(l, src)
	if !ok {
		return
	}
	fi, err := s.files.Stat(target)
	isDir := err == nil && fi.IsDir()
	if found(matches) > 1 && !isDir {
		if err == nil {
			s.fail("Multiple files match pattern, but destination \"%s\" is not a directory", target)
			return
		}
		if err := s.files.Mkdir(target, 0o777); err != nil {
			s.fail("local mkdir \"%s\": %s", target, applet.ErrorText(err))
			return
		}
		isDir = true
	}
	o := sftp.CopyFlags{Preserve: s.preserve, InPlace: true, FollowLinks: true}
	for i, m := range matches {
		if l.Failed() || s.over() {
			return
		}
		dst := target
		if isDir {
			dst = sftp.Join(target, names[i])
		}
		s.log.Debugf("Fetching %s to %s\n", m.Path, dst)
		if strings.HasSuffix(m.Path, "/") && s.recursive {
			err = l.DownloadDir(m.Path, dst, nil, o)
		} else {
			err = l.Download(m.Path, dst, nil, o)
		}
		if err != nil {
			s.errs = true
		}
	}
}

// relay copies the files of the server from that src names to the path
// target of the server to.
func (s *scp) relay(from, to *link, src, target string) {
	pat, name, ok := s.remotePath(from, src, true)
	dst := ""
	if ok {
		dst, _, ok = s.remotePath(to, target, false)
	}
	if !ok {
		s.stop(255)
		return
	}
	isDir := to.IsDir(dst)
	if !isDir && s.dirTarget {
		if !to.Failed() {
			s.fail("%s: destination is not a directory", target)
		}
		return
	}
	matches, names, ok := s.glob(from, src, pat, name)
	if !ok {
		return
	}
	for i, m := range matches {
		if from.Failed() || to.Failed() || s.over() {
			return
		}
		p := dst
		if isDir {
			p = sftp.Join(dst, names[i])
		}
		s.log.Debugf("Fetching %s to %s\n", m.Path, p)
		o := sftp.CopyFlags{Preserve: s.preserve, FollowLinks: true}
		var err error
		if strings.HasSuffix(m.Path, "/") && s.recursive {
			err = from.CrossloadDir(to.Client, m.Path, p, nil, o)
		} else {
			err = from.Crossload(to.Client, m.Path, p, nil, o)
		}
		if err != nil {
			s.errs = true
		}
	}
}
