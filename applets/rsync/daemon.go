package rsync

import (
	"bufio"
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"fmt"
	"hash"
	"io"
	"net"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/crypto/md4"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sshkey"
	"github.com/xo/hail/applets/internal/sshrun"
)

// This file holds the client of a daemon, which gives out modules without a
// shell. The two sides talk in lines before the protocol starts.

// daemonPort is the port that IANA has for rsync.
const daemonPort = 873

// digests holds the ways to hash a password, the best one first.
var digests = []struct {
	name string
	make func() hash.Hash
}{
	{"sha512", sha512.New}, {"sha256", sha256.New}, {"sha1", sha1.New}, {"md5", md5.New}, {"md4", md4.New},
}

// The limits of the lines of a daemon.
const (
	maxLine  = 16 << 10
	maxLines = 1 << 20
)

// daemonInfo is the connection to a daemon.
type daemonInfo struct {
	host, addr, module, path, user string
}

func (d *daemonInfo) escape(c byte) string {
	switch c {
	case 'h':
		return d.host
	case 'a':
		return d.addr
	case 'm':
		return d.module
	case 'P':
		return d.path
	case 'u':
		return d.user
	}
	return ""
}

// link is the way to the daemon.
type link struct {
	r io.Reader
	w io.Writer
	// cut ends the connection, and wait waits for the program that made it.
	cut, wait func()
}

// daemon runs the side of the client with a daemon.
func (a *app) daemon(to remotePlace, sender bool, src []string, dest string) error {
	o := a.o
	where := to.path
	d := &daemonInfo{host: to.host, user: to.user}
	d.module, d.path, _ = strings.Cut(where, "/")
	port := o.port
	if to.port != "" {
		n, err := strconv.ParseUint(to.port, 10, 16)
		if err != nil {
			return usageError("wrong port: %s", a.rep.name(to.port))
		}
		port = int(n)
	}
	l, err := a.reach(to, d, port)
	if err != nil {
		return err
	}
	defer l.wait()
	defer l.cut()
	s := a.session(o, l.r, l.w, sender)
	s.close, s.known, s.daemon = l.cut, true, d
	paths := slices.Clone(src)
	if sender {
		paths = []string{where}
	}
	for i, p := range paths {
		if !strings.Contains(p, "/") {
			paths[i] += "/"
		}
	}
	if !sender {
		// The names of the lists begin below the module.
		src = slices.Clone(src)
		for i, p := range src {
			if _, src[i], _ = strings.Cut(p, "/"); src[i] == "" {
				src[i] = "."
			}
		}
	}
	done := false
	stop, stopTime := a.onCancel(s), s.guardTime()
	err = guardAll(func() (err error) {
		done, err = a.greet(s, d, paths)
		return err
	})
	stopTime()
	stop()
	if err != nil || done {
		return s.why(err)
	}
	if err = a.transfer(s, src, dest); err == nil {
		err = guard(s.conn.flush)
	}
	if err != nil {
		return err
	}
	s.finishStats(a.begun)
	return nil
}

// reach connects to the daemon: over a socket, through a proxy, or with a
// program.
func (a *app) reach(to remotePlace, d *daemonInfo, port int) (*link, error) {
	inv, o := a.inv, a.o
	run := func(inv *applet.Invocation, argv []string) *link {
		inv = sshrun.Share(inv)
		a.rep.out, a.rep.err = inv.Stdout, inv.Stderr
		p := sshrun.Start(a.ctx, inv, argv, nil)
		return &link{p.R, p.W, p.Kill, func() { a.stop(p, true) }}
	}
	if o.shell != "" {
		argv, err := sshrun.Split(o.shell)
		if err != nil || len(argv) == 0 {
			return nil, usageError("wrong remote shell: %s", a.rep.name(o.shell))
		}
		named := false
		for _, arg := range argv[1:] {
			named = named || strings.HasPrefix(arg, "-l")
		}
		if to.user != "" && !named {
			argv = append(argv, "-l", to.user)
		}
		child := *inv
		child.Env = append(child.Env[:len(child.Env):len(child.Env)], "RSYNC_PORT="+strconv.Itoa(port))
		return run(&child, append(argv, to.host, o.rsyncPath, "--server", "--daemon", ".")), nil
	}
	if port == 0 {
		port = daemonPort
	}
	if prog := inv.Env.Get("RSYNC_CONNECT_PROG"); prog != "" {
		prog = strings.NewReplacer("%%", "%", "%H", to.host).Replace(prog)
		shell := inv.Env.Get("RSYNC_SHELL")
		if shell == "" {
			shell = "sh"
		}
		return run(inv, []string{shell, "-c", prog}), nil
	}
	addr := net.JoinHostPort(to.host, strconv.Itoa(port))
	proxy, auth := inv.Env.Get("RSYNC_PROXY"), ""
	dial := addr
	if proxy != "" {
		if i := strings.LastIndexByte(proxy, '@'); i >= 0 {
			auth, proxy = proxy[:i], proxy[i+1:]
		}
		if _, _, err := net.SplitHostPort(proxy); err != nil {
			return nil, &exitError{code: exitSocket, text: "invalid proxy specification: should be HOST:PORT"}
		}
		dial = proxy
	}
	network := "tcp"
	if o.family != 0 {
		network += strconv.Itoa(o.family)
	}
	local := ""
	if o.address != "" {
		local = net.JoinHostPort(o.address, "0")
	}
	ctx, cancel := context.WithCancel(a.ctx)
	c, err := inv.SocketsOf().Dial(ctx, network, local, dial, o.conTimeout)
	if err != nil {
		cancel()
		code := exitSocket
		if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
			code = exitConTimeout
		}
		return nil, &exitError{code: code, text: "failed to connect to " + a.rep.name(dial) + ": " + reason(err), err: err}
	}
	d.addr, _, _ = net.SplitHostPort(c.RemoteAddr().String())
	l := &link{r: c, w: c, cut: func() { _ = c.Close() }, wait: cancel}
	if proxy != "" {
		if err := connectThrough(l, addr, auth); err != nil {
			l.cut()
			l.wait()
			return nil, err
		}
	}
	return l, nil
}

// connectThrough asks a proxy of the web for a connection to addr.
func connectThrough(l *link, addr, auth string) error {
	bad := func(what string) error { return &exitError{code: exitSocket, text: "the proxy: " + what} }
	text := "CONNECT " + addr + " HTTP/1.0\r\n"
	if auth != "" {
		text += "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(auth)) + "\r\n"
	}
	if _, err := io.WriteString(l.w, text+"\r\n"); err != nil {
		return bad(reason(err))
	}
	// The data of the daemon can follow the last line at once.
	r := bufio.NewReader(l.r)
	total := 0
	for first := true; ; first = false {
		line, err := r.ReadSlice('\n')
		if err != nil {
			return bad("no whole answer")
		}
		if total += len(line); total > maxLine {
			return bad("the answer is too long")
		}
		line = trimLine(line)
		if first {
			f := strings.Fields(string(line))
			if len(f) < 2 || !strings.HasPrefix(f[0], "HTTP/") || !strings.HasPrefix(f[1], "2") {
				return bad(fmt.Sprintf("it answered %q", line))
			}
			continue
		}
		if len(line) == 0 {
			l.r = r
			return nil
		}
	}
}

func trimLine(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return b
}

// readLine reads a line of a daemon.
func (c *conn) readLine() string {
	var line []byte
	for {
		var b byte
		if err := guard(func() { b = c.readByte() }); err != nil {
			e := *asExit(err)
			e.code = exitStart
			fail(&e)
		}
		if b == '\n' {
			return string(trimLine(line))
		}
		if line = append(line, b); len(line) > maxLine {
			failf(exitStream, "a line of the daemon is too long")
		}
	}
}

// greet speaks with the daemon until the protocol starts. done is true when
// the daemon has nothing more, after a list of the modules.
func (a *app) greet(s *session, d *daemonInfo, paths []string) (done bool, err error) {
	c, o := s.conn, s.o
	names := make([]string, len(digests))
	for i, h := range digests {
		names[i] = h.name
	}
	c.writeString(fmt.Sprintf("@RSYNCD: %d.0 %s\n", o.protocol, strings.Join(names, " ")))
	c.flush()
	line := c.readLine()
	rest, ok := strings.CutPrefix(line, "@RSYNCD: ")
	fields := strings.Fields(rest)
	version := 0
	if ok && len(fields) > 0 {
		major, _, _ := strings.Cut(fields[0], ".")
		version, _ = strconv.Atoi(major)
	}
	if version == 0 {
		return false, &exitError{code: exitStart, text: "the daemon sent " + s.quoted(line) + " in place of a greeting"}
	}
	s.version, s.announced = min(version, o.protocol), version
	digest := digests[3]
	var before []byte
	if len(fields) == 1 && s.version < 30 {
		// An old daemon knows only MD4, with a seed of 0 before the data.
		digest, before = digests[4], make([]byte, 4)
	}
	if len(fields) > 1 {
		found := false
		for _, h := range digests {
			for _, f := range fields[1:] {
				if !found && f == h.name {
					digest, found = h, true
				}
			}
		}
		if !found {
			return false, &exitError{code: exitStart, text: "the daemon knows no digest of hail"}
		}
	}
	c.writeString(d.module + "\n")
	c.flush()
	for range maxLines {
		line := c.readLine()
		word, isWord := strings.CutPrefix(line, "@RSYNCD: ")
		challenge, asks := strings.CutPrefix(word, "AUTHREQD ")
		switch {
		case isWord && asks:
			user, pass, err := a.login(d)
			if err != nil {
				return false, err
			}
			h := digest.make()
			_, _ = h.Write(before)
			_, _ = h.Write(append(pass, challenge...))
			clear(pass)
			c.writeString(user + " " + base64.RawStdEncoding.EncodeToString(h.Sum(nil)) + "\n")
			c.flush()
		case isWord && word == "OK":
			a.request(s, paths)
			return false, nil
		case isWord && word == "EXIT":
			return true, nil
		case strings.HasPrefix(line, "@ERROR"):
			a.rep.problem(s.show(line))
			return false, &exitError{code: exitStart, told: true}
		default:
			if !o.noMotd {
				// A list of modules has tabs, which move nothing but the cursor.
				words := strings.Split(line, "\t")
				for i, w := range words {
					words[i] = s.show(w)
				}
				a.rep.show(strings.Join(words, "\t"))
			}
		}
	}
	return false, &exitError{code: exitStart, text: "the daemon sends lines without end"}
}

// request sends the arguments of the other side. No shell reads them.
func (a *app) request(s *session, paths []string) {
	o := s.o
	args := []string{"--server"}
	if !s.sender {
		args = append(args, "--sender")
	}
	options := o.serverArgs(s.sender)
	if o.protect == 1 {
		args = append(args, options[0], "", "rsync")
		options = options[1:]
	}
	args = append(append(append(args, options...), "."), paths...)
	end := pick(s.version < 30, "\n", "\x00")
	for _, arg := range args {
		if strings.Contains(arg, end) {
			failf(exitUsage, "the daemon cannot take the argument %s", s.show(arg))
		}
		s.conn.writeString(arg + end)
	}
	s.conn.writeString(end)
	s.conn.flush()
}

// login returns the name and the password of the user for a module.
func (a *app) login(d *daemonInfo) (user string, pass []byte, err error) {
	inv, o := a.inv, a.o
	if d.user == "" {
		for _, name := range []string{"USER", "LOGNAME"} {
			if d.user == "" {
				d.user = inv.Env.Get(name)
			}
		}
		if d.user == "" {
			d.user = "nobody"
		}
	}
	if strings.ContainsAny(d.user, " \n") {
		return "", nil, usageError("wrong name of a user: %s", a.rep.name(d.user))
	}
	if o.passwordFile != "" {
		pass, err = a.passwordOf(o.passwordFile)
		return d.user, pass, err
	}
	if v, ok := inv.Env.Lookup("RSYNC_PASSWORD"); ok {
		return d.user, []byte(v), nil
	}
	pass, ok := sshkey.ReadPassphrase(a.ctx, inv, sshkey.Prompt{Text: "Password: "})
	if !ok {
		return "", nil, &exitError{code: exitStart, text: "no terminal to ask for the password"}
	}
	return d.user, pass, nil
}

// passwordOf returns the first line of the file name.
func (a *app) passwordOf(name string) ([]byte, error) {
	bad := func(what string) error {
		return &exitError{code: exitUsage, text: "the password file " + a.rep.name(name) + ": " + what}
	}
	var r io.Reader = a.inv.Stdin
	if name != "-" {
		f, err := a.inv.Open(name)
		if err != nil {
			return nil, bad(reason(err))
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil {
			return nil, bad(reason(err))
		}
		st := statOf(fi)
		if runtime.GOOS != "windows" && st.mode&0o4 != 0 {
			return nil, bad("everyone can read it")
		}
		if a.side != nil && a.side.root && st.uid != 0 {
			return nil, bad("its owner is not root")
		}
		r = f
	}
	b, err := io.ReadAll(io.LimitReader(r, maxLine))
	if err != nil {
		return nil, bad(reason(err))
	}
	line, _, _ := strings.Cut(string(b), "\n")
	line = strings.TrimSuffix(line, "\r")
	if line == "" {
		return nil, bad("it has no password")
	}
	return []byte(line), nil
}
