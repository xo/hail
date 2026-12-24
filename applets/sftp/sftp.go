// Package sftp is the applet sftp, which follows OpenSSH. It copies files
// from and to a host over the SFTP protocol, with commands that it reads
// from the user or from a batch file. As OpenSSH does, it starts the program
// ssh for the connection, and speaks the protocol on the pipes of ssh. The
// package applets/internal/sftp holds the protocol.
package sftp

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/xo/hail/applet"
	proto "github.com/xo/hail/applets/internal/sftp"
	"github.com/xo/hail/applets/internal/sshrun"
	"github.com/xo/hail/vfs"
)

// Sftp is the applet sftp.
var Sftp = &applet.Command{Name: "sftp", Run: run}

// optstring is the string of getopt of sftp.
const optstring = "1246AafhNpqrvCc:D:i:l:o:s:S:b:B:F:J:P:R:X:"

// maxLine is the longest line of a command. The rest of a longer line is
// the next command, as in OpenSSH.
const maxLine = 2047

// client is one run of sftp.
type client struct {
	ctx context.Context
	// inv is the invocation. tty is a copy of it that still has the
	// files of the terminal.
	inv *applet.Invocation
	tty applet.Invocation
	log *proto.Log
	out *proto.Printer

	// The options.
	quiet, batch                       bool
	resume, fsync, preserve, recursive bool
	subsystem, direct                  string
	hasSubsystem, hasDirect, noisy     bool
	// batchFile holds the commands, or is nil for the standard input.
	batchFile            vfs.File
	limit                int64
	bufferSize, requests uint32
	port, debug          int
	ssh                  []string

	conn *proto.Client
	// meter is the progress meter, which the command progress puts in
	// and out of use.
	meter    *proto.Meter
	progress bool
	// interactive is true when the user types the commands.
	interactive   bool
	in            *bufio.Reader
	pwd, startDir string
	users, groups map[uint32]string
	// status is the status of an error that ends the run, or -1.
	status int
}

func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	s := &client{
		ctx: ctx, inv: sshrun.Share(inv), tty: *inv,
		port: -1, status: -1, progress: true,
		users: map[uint32]string{}, groups: map[uint32]string{},
	}
	s.log = &proto.Log{W: s.inv.Stderr, Level: proto.LevelInfo}
	s.out = &proto.Printer{W: s.inv.Stdout, UTF8: inv.UTF8()}
	st := s.run()
	if s.batchFile != nil {
		_ = s.batchFile.Close()
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(st)
}

// usage returns the lines of usage of sftp.
func (s *client) usage() string {
	return "usage: " + s.inv.ShortName() + ` [-46AaCfNpqrv] [-B buffer_size] [-b batchfile] [-c cipher]
          [-D sftp_server_command] [-F ssh_config] [-i identity_file]
          [-J destination] [-l limit] [-o ssh_option] [-P port]
          [-R num_requests] [-S program] [-s subsystem | sftp_server]
          [-X sftp_option] destination
`
}

// fail writes the lines of usage, and gives the status 1.
func (s *client) fail() int {
	_, _ = io.WriteString(s.inv.Stderr, s.usage())
	return 1
}

// fatal writes a message, and gives the status 255.
func (s *client) fatal(format string, args ...any) int {
	s.log.Printf(proto.LevelFatal, format, args...)
	s.status = 255
	return 255
}

// number reads the value of -B or -R.
func number(v string) (uint32, bool) {
	n, err := strconv.ParseInt(strings.TrimLeft(v, " \t\n\v\f\r"), 10, 64)
	if errors.Is(err, strconv.ErrRange) {
		err = nil
	}
	if err != nil || n == 0 {
		return 0, false
	}
	if n < 0 || n > 1<<31 {
		n = 1 << 31
	}
	return uint32(n), true
}

// flag reads the flag c with the value v. It returns false after an error.
func (s *client) flag(c byte, v string) bool {
	switch c {
	case 'A', '4', '6', 'C':
		s.ssh = append(s.ssh, "-"+string(rune(c)))
	case 'F', 'J', 'c', 'i', 'o':
		s.ssh = append(s.ssh, "-"+string(rune(c)), v)
	case 'q':
		s.log.Level = proto.LevelError
		s.quiet, s.progress = true, false
		s.ssh = append(s.ssh, "-q")
	case 'P':
		if s.port = sshrun.Port(s.inv, v); s.port <= 0 {
			s.fatal("Bad port \"%s\"\n", v)
		}
	case 'v':
		if s.debug < 3 {
			s.ssh = append(s.ssh, "-v")
			s.log.Level = proto.LevelDebug1 + proto.Level(s.debug)
		}
		s.debug++
	case '1':
		s.fatal("SSH protocol v.1 is no longer supported")
	case '2':
	case 'a':
		s.resume = true
	case 'B':
		var ok bool
		if s.bufferSize, ok = number(v); !ok {
			s.fatal("Invalid buffer size \"%s\"", v)
		}
	case 'b':
		if s.batch {
			s.fatal("Batch file already specified.")
			break
		}
		if v != "-" {
			f, err := s.inv.Open(v)
			if err != nil {
				s.fatal("%s (%s).", applet.ErrorText(err), v)
				break
			}
			s.batchFile = f
		}
		s.progress, s.quiet, s.batch = false, true, true
		s.ssh = append(s.ssh, "-obatchmode yes")
	case 'f':
		s.fsync = true
	case 'N':
		s.noisy = true
	case 'p':
		s.preserve = true
	case 'D':
		s.direct, s.hasDirect = v, true
	case 'l':
		n, err := sshrun.Strtonum(v, 1, 100*1024*1024)
		if err != nil {
			s.status = s.fail()
			break
		}
		s.limit = n * 1024
	case 'r':
		s.recursive = true
	case 'R':
		var ok bool
		if s.requests, ok = number(v); !ok {
			s.fatal("Invalid number of requests \"%s\"", v)
		}
	case 's':
		s.subsystem, s.hasSubsystem = v, true
	case 'S':
		s.ssh[0] = v
	case 'X':
		if err := sshrun.XferOption(v, &s.bufferSize, &s.requests); err != nil {
			s.fatal("%s", err)
		}
	default:
		s.status = s.fail()
	}
	return s.status < 0
}

// destination reads the operands, and returns the target and the path of
// the local file after it, or false after an error.
func (s *client) destination(args []string) (t sshrun.Target, ok bool) {
	if len(args) == 0 || len(args) > 2 {
		s.status = s.fail()
		return t, false
	}
	t, ok, err := sshrun.ParseURI(s.inv, "sftp", args[0])
	switch {
	case err != nil:
		s.status = s.fail()
		return t, false
	case ok && t.Port != -1:
		s.port = t.Port
	case !ok:
		if t, ok = sshrun.ParseHostPath(args[0]); ok {
			break
		}
		if t, ok = sshrun.ParseUserHost(args[0]); ok {
			break
		}
		t = sshrun.Target{Host: sshrun.CleanHost(args[0])}
	}
	if t.Host == "" {
		_, _ = io.WriteString(s.inv.Stderr, "Missing hostname\n")
		s.status = s.fail()
		return t, false
	}
	return t, true
}

// run runs sftp, and returns its status.
func (s *client) run() int {
	s.ssh = []string{"ssh", "-oForwardX11 no", "-oPermitLocalCommand no", "-oClearAllForwardings yes", "-oControlMaster no"}
	args, err := sshrun.Getopt(s.inv.Args[1:], optstring, s.flag)
	switch {
	case sshrun.Standard(s.inv, err, s.usage()):
		return 0
	case err != nil:
		s.log.Errorf("%s", err)
		return s.fail()
	case s.status >= 0:
		return s.status
	}
	if s.noisy {
		s.quiet = false
	}
	var t sshrun.Target
	argv, name := s.ssh, s.direct
	if s.hasDirect {
		if argv, err = sshrun.Split(s.direct); err != nil {
			return s.fatal("Parse -D arguments: %s", err)
		}
		if len(argv) == 0 {
			return s.fatal("No sftp server specified via -D")
		}
	} else {
		var ok bool
		if t, ok = s.destination(args); !ok {
			return s.status
		}
		name = t.Host
		argv = append(argv, "-oForwardAgent no")
		if s.port != -1 {
			argv = append(argv, "-oPort "+strconv.Itoa(s.port))
		}
		if t.HasUser {
			argv = append(argv, "-l", t.User)
		}
		if !strings.Contains(s.subsystem, "/") {
			argv = append(argv, "-s")
		}
		if !s.hasSubsystem {
			s.subsystem = "sftp"
		}
		argv = append(argv, "--", t.Host, s.subsystem)
	}
	return s.connect(argv, name, t, args)
}

// connect starts the program argv for the connection, and runs the
// commands.
func (s *client) connect(argv []string, name string, t sshrun.Target, args []string) int {
	if s.batchFile != nil {
		s.in = bufio.NewReader(s.batchFile)
	} else {
		in := s.tty
		s.in = bufio.NewReader(&input{ctx: s.ctx, inv: &in})
	}
	var leaving atomic.Bool
	p := sshrun.Start(s.ctx, s.inv, argv, func(err error) {
		if s.ctx.Err() != nil || leaving.Load() {
			return
		}
		if err != nil {
			_, _ = fmt.Fprintf(s.inv.Stderr, "exec: %s: %s\n", argv[0], startError(err))
		}
		if !s.quiet {
			_, _ = io.WriteString(s.inv.Stderr, "\rConnection closed.  \n")
		}
	})
	o := proto.Options{
		Files: proto.Files{FS: s.inv.FS, Dir: s.inv.Dir, Umask: s.inv.Umask},
		Log:   s.log, Out: s.out, Buffer: s.bufferSize, Requests: s.requests,
	}
	if s.limit > 0 {
		o.Limit = &proto.Limiter{Rate: uint64(s.limit), Now: s.inv.Now, Sleep: s.inv.Sleep}
	}
	s.progress = s.progress && s.tty.IsTerminal(2)
	if s.tty.IsTerminal(1) {
		s.meter = &proto.Meter{W: s.inv.Stdout, UTF8: s.out.UTF8, Columns: func() int { return s.columns(1) }, Now: s.inv.Now}
	}
	if s.progress {
		o.Meter = s.meter
	}
	conn, err := proto.NewClient(s.ctx, p.R, p.W, o)
	s.conn = conn
	st := 255
	switch {
	case err == nil:
		if !s.quiet {
			verb := "Connected"
			if s.hasDirect {
				verb = "Attached"
			}
			_, _ = fmt.Fprintf(s.inv.Stderr, "%s to %s.\n", verb, name)
		}
		st = s.commands(t, args)
	case !conn.Failed():
		s.fatal("Couldn't initialise connection to server")
	}
	leaving.Store(true)
	if conn.Failed() || s.status == 255 {
		st = 255
		p.Kill()
	}
	p.Wait()
	conn.Close()
	return st
}

// startError returns the text of the error of a program that did not
// start.
func startError(err error) string {
	if errors.Is(err, os.ErrNotExist) {
		return "No such file or directory"
	}
	return applet.ErrorText(err)
}

// columns returns the width of the terminal on the descriptor fd, or 80.
func (s *client) columns(fd int) int {
	if ws, err := s.tty.TerminalSize(fd); err == nil {
		return int(ws.Cols)
	}
	return 80
}

// input reads the standard input until the context ends.
type input struct {
	ctx context.Context
	inv *applet.Invocation
}

func (i *input) Read(p []byte) (int, error) {
	n, stopped, err := i.inv.ReadInput(p, i.ctx.Done())
	if stopped {
		return 0, io.EOF
	}
	return n, err
}

// line reads the next line of the commands. It returns false at the end.
func (s *client) line() (string, bool) {
	var b strings.Builder
	for b.Len() < maxLine {
		c, err := s.in.ReadByte()
		if err != nil {
			return b.String(), b.Len() > 0
		}
		if c == '\n' {
			break
		}
		b.WriteByte(c)
	}
	text, _, _ := strings.Cut(b.String(), "\x00")
	return text, true
}

// dead reports whether the run ends now: after the end of the connection or
// a signal.
func (s *client) dead() bool {
	return s.conn.Failed() || s.ctx.Err() != nil || s.status >= 0
}

// commands runs the commands of the user, and returns the status.
func (s *client) commands(t sshrun.Target, args []string) int {
	pwd, err := s.conn.Realpath(".")
	if err != nil {
		if s.conn.Failed() {
			return 255
		}
		return s.fatal("Need cwd")
	}
	s.pwd, s.startDir = pwd, pwd
	if t.HasPath {
		dir := s.absolute(t.Path)
		if !s.conn.IsDir(dir) || len(args) > 1 {
			var dst *string
			if len(args) > 1 {
				dst = &args[1]
			}
			return exit(s.get(command{path1: &dir, path2: dst}))
		}
		if !s.quiet {
			s.out.Printf("Changing to: %s\n", dir)
		}
		if s.dispatch("cd \""+dir+"\"", true, false) != 0 {
			return 1
		}
	}
	s.interactive = !s.batch && s.tty.IsTerminal(0)
	for !s.dead() {
		if s.interactive {
			_, _ = io.WriteString(s.inv.Stdout, "sftp> ")
		}
		line, ok := s.line()
		if !ok {
			if s.interactive {
				_, _ = io.WriteString(s.inv.Stdout, "\n")
			}
			return 0
		}
		switch s.dispatch(line, s.batch, !s.interactive) {
		case dispatchFailed:
			return 1
		case dispatchQuit:
			return 0
		}
	}
	return max(s.status, 0)
}

// exit returns the status for the result ok.
func exit(ok bool) int {
	if ok {
		return 0
	}
	return 1
}
