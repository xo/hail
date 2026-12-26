// Package sftpserver is the applet sftp-server, which follows OpenSSH. It
// serves the files of the host over the SFTP protocol on its standard input
// and output. sshd starts it for a client. The package
// applets/internal/sftp holds the protocol.
package sftpserver

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sftp"
	"github.com/xo/hail/applets/internal/sshrun"
	"github.com/xo/hail/vfs"
)

// SftpServer is the applet sftp-server.
var SftpServer = &applet.Command{Name: "sftp-server", Run: run}

// optstring is the string of getopt of sftp-server.
const optstring = "d:f:l:P:p:Q:u:cehR"

// server is one run of sftp-server.
type server struct {
	inv *applet.Invocation
	log *sftp.Log
	// facility is the facility of syslog(3), or -1 for a wrong name.
	facility int
	conn     io.WriteCloser
	noConn   bool
	// status is the status of an error in the flags, or -1.
	status int
}

func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	s := &server{inv: inv, facility: facilities["AUTH"], status: -1}
	s.log = &sftp.Log{W: inv.Stderr, Level: sftp.LevelError}
	s.log.Sink = func(l sftp.Level, text string) { s.syslog(ctx, l, text) }
	st := s.run(ctx)
	if s.conn != nil {
		_ = s.conn.Close()
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(st)
}

// usage returns the lines of usage of sftp-server.
func (s *server) usage() string {
	name := s.inv.ShortName()
	return fmt.Sprintf("usage: %s [-ehR] [-d start_directory] [-f log_facility] [-l log_level]\n"+
		"\t[-P denied_requests] [-p allowed_requests] [-u umask]\n"+
		"       %s -Q protocol_feature\n", name, name)
}

// fatal logs a message, and ends the run with status 255.
func (s *server) fatal(format string, args ...any) bool {
	s.log.Printf(sftp.LevelFatal, format, args...)
	s.status = 255
	return false
}

func (s *server) run(ctx context.Context) int {
	inv := s.inv
	srv := &sftp.Server{
		Files: sftp.Files{FS: inv.FS, Dir: inv.Dir, Umask: inv.Umask},
		Users: inv.Host.Users, Log: s.log, Now: inv.Now, Zone: inv.Zone(),
	}
	start, stderr, level := "", false, sftp.LevelError
	levelOK, denied := true, false
	_, err := sshrun.Getopt(inv.Args[1:], optstring, func(c byte, v string) bool {
		switch c {
		case 'Q':
			if !strings.EqualFold(v, "requests") {
				_, _ = io.WriteString(inv.Stderr, "Invalid query type\n")
				s.status = 1
				return false
			}
			_, _ = io.WriteString(inv.Stdout, strings.Join(sftp.Requests(), "\n")+"\n")
			s.status = 0
			return false
		case 'R':
			srv.ReadOnly = true
		case 'c':
			// sftp-server is a shell here, as in "sftp-server -c COMMAND"
			return false
		case 'e':
			stderr = true
		case 'l':
			if level, levelOK = sftp.ParseLevel(v); !levelOK {
				s.log.Errorf("Invalid log level \"%s\"", v)
				break
			}
			s.log.Level = level
		case 'f':
			f, ok := facilities[strings.ToUpper(v)]
			if !ok {
				s.log.Errorf("Invalid log facility \"%s\"", v)
				f = -1
			}
			s.facility = f
		case 'd':
			if !s.user(srv) {
				return false
			}
			var ok bool
			if start, ok = s.startDir(srv, v); !ok {
				return false
			}
		case 'p':
			if srv.Allowed != nil {
				return s.fatal("Permitted requests already set")
			}
			srv.Allowed = strings.Split(v, ",")
		case 'P':
			if denied {
				return s.fatal("Refused requests already set")
			}
			srv.Denied, denied = strings.Split(v, ","), true
		case 'u':
			n, err := strconv.ParseUint(strings.TrimLeft(v, " \t\n\v\f\r"), 8, 32)
			if err != nil || n > 0o777 {
				return s.fatal("Invalid umask \"%s\"", v)
			}
			srv.Files.Umask, srv.Files.ForceUmask = fs.FileMode(n), true
		default:
			_, _ = io.WriteString(inv.Stderr, s.usage())
			s.status = 1
			return false
		}
		return true
	})
	switch {
	case sshrun.Standard(inv, err, s.usage()):
		return 0
	case err != nil:
		// sftp-server does not say which flag is wrong
		_, _ = io.WriteString(inv.Stderr, s.usage())
		return 1
	case s.status >= 0:
		return s.status
	case !levelOK:
		_, _ = io.WriteString(inv.Stderr, "Unrecognized internal syslog level code -1\n")
		return 1
	case stderr:
		s.log.Sink = nil
	case s.facility < 0:
		_, _ = io.WriteString(inv.Stderr, "Unrecognized internal syslog facility code -1\n")
		return 1
	}
	if !s.user(srv) {
		return s.status
	}
	srv.Peer = "UNKNOWN"
	if c, ok := inv.Env.Lookup("SSH_CONNECTION"); ok {
		peer, _, ok := strings.Cut(c, " ")
		if !ok {
			s.log.Errorf("Malformed SSH_CONNECTION variable: \"%s\"", c)
			return 255
		}
		srv.Peer = peer
	}
	if start != "" {
		fi, err := srv.Files.Stat(start)
		if err == nil && !fi.IsDir() {
			err = syscall.ENOTDIR
		}
		if err != nil {
			s.log.Errorf("chdir to \"%s\" failed: %s", start, applet.ErrorText(err))
		} else {
			srv.Files.Dir = vfs.Abs(inv.Dir, start)
		}
	}
	return srv.Serve(ctx, &input{ctx: ctx, inv: inv}, inv.Stdout)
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

// user finds the user of the process.
func (s *server) user(srv *sftp.Server) bool {
	if srv.User.Name != "" {
		return true
	}
	uid := 0
	if u := s.inv.Host.Users; u != nil {
		if ids, err := u.IDs(); err == nil {
			uid = ids.UID
			if srv.User, err = u.LookupUser("", uid, true); err == nil {
				return true
			}
		}
	}
	_, _ = fmt.Fprintf(s.inv.Stderr, "No user found for uid %d\n", uid)
	s.status = 1
	return false
}

// startDir replaces ~, %d, %u, %U and %% in the value v of -d.
func (s *server) startDir(srv *sftp.Server, v string) (string, bool) {
	p, err := sftp.ExpandTilde(srv.Users, srv.User, v)
	if err != nil {
		return "", s.fatal("%s", err)
	}
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		if p[i] != '%' {
			b.WriteByte(p[i])
			continue
		}
		if i++; i == len(p) {
			return "", s.fatal("vdollar_percent_expand: invalid format")
		}
		switch p[i] {
		case '%':
			b.WriteByte('%')
		case 'd':
			b.WriteString(srv.User.Home)
		case 'u':
			b.WriteString(srv.User.Name)
		case 'U':
			b.WriteString(strconv.Itoa(srv.User.UID))
		default:
			return "", s.fatal("vdollar_percent_expand: unknown key %%%c", p[i])
		}
	}
	return b.String(), true
}

// facilities holds the facilities of syslog(3) that OpenSSH names.
var facilities = map[string]int{
	"USER": 1, "DAEMON": 3, "AUTH": 4, "AUTHPRIV": 10,
	"LOCAL0": 16, "LOCAL1": 17, "LOCAL2": 18, "LOCAL3": 19,
	"LOCAL4": 20, "LOCAL5": 21, "LOCAL6": 22, "LOCAL7": 23,
}

// syslog sends the message text to the system log, as syslog(3) does. It
// drops the message when nothing listens there.
func (s *server) syslog(ctx context.Context, l sftp.Level, text string) {
	if s.facility < 0 || s.noConn || s.inv.Host.Net == nil {
		return
	}
	if s.conn == nil {
		conn, err := s.inv.Host.Net.Dial(ctx, "unixgram", "/dev/log")
		if err != nil {
			s.noConn = true
			return
		}
		s.conn = conn
	}
	severity := 7
	switch {
	case l == sftp.LevelFatal:
		severity, text = 2, "fatal: "+text
	case l == sftp.LevelError:
		severity, text = 3, "error: "+text
	case l < sftp.LevelDebug1:
		severity = 6
	}
	const longest = 500
	text = text[:min(len(text), longest)]
	_, _ = fmt.Fprintf(s.conn, "<%d>%s %s[%d]: %s", s.facility<<3|severity,
		s.inv.Now().In(s.inv.Zone()).Format(time.Stamp), s.inv.ShortName(), s.inv.PID(), text)
}
