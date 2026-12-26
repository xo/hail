//go:build !tinygo && !js && !wasip1

package git

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-git/go-git/v6/plumbing/client"
	"github.com/go-git/go-git/v6/plumbing/transport"
	xfile "github.com/go-git/go-git/v6/plumbing/transport/file"
	xgit "github.com/go-git/go-git/v6/plumbing/transport/git"
	xhttp "github.com/go-git/go-git/v6/plumbing/transport/http"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/netrc"
	"github.com/xo/hail/applets/internal/sshrun"
)

// maxSecret is the most bytes of the file .netrc and of the answer of
// GIT_ASKPASS.
const maxSecret = 1 << 20

// network opens the connections to other repositories. go-git gives it each
// URL, and it takes the sockets, the authorities of TLS and the program ssh
// from the invocation.
type network struct {
	g *git
	// repo gives the settings, or is nil.
	repo *repo
	http *http.Transport
	// progress shows how much came, or is nil.
	progress *meter
	// login holds the answers of GIT_ASKPASS by origin.
	mu    sync.Mutex
	login map[string]*xhttp.BasicAuth
	// roots holds the authorities of http.sslCAInfo in PEM, or nil.
	roots []byte
	// insecure is true when the settings turn off the check of the
	// certificate.
	insecure bool
	// sub is above zero while go-git gets a submodule.
	sub int
}

// schemes are the forms of a URL that the applet reads.
var schemes = []string{"http", "https", "ssh", "git", "file"}

// clientOptions returns the options that make go-git use the network of the
// applet, for the settings of the repository r, which can be nil.
func (g *git) clientOptions(r *repo) ([]client.Option, error) {
	if g.net == nil {
		n := &network{g: g, repo: r, login: map[string]*xhttp.BasicAuth{}}
		if err := n.readTLS(); err != nil {
			return nil, err
		}
		n.http = &http.Transport{
			Proxy:               n.httpProxy,
			DialContext:         n.dial,
			DialTLSContext:      n.dialTLS,
			MaxIdleConnsPerHost: 2,
			IdleConnTimeout:     30 * time.Second,
		}
		g.net = n
	}
	opts := make([]client.Option, 0, len(schemes))
	for _, s := range schemes {
		opts = append(opts, client.WithTransport(s, g.net))
	}
	return opts, nil
}

// close closes the connections that are idle.
func (n *network) close() { n.http.CloseIdleConnections() }

// readTLS reads the settings of TLS.
func (n *network) readTLS() error {
	g := n.g
	if v, ok := g.inv.Env.Lookup("GIT_SSL_NO_VERIFY"); ok {
		n.insecure, _ = parseBool(v)
	} else {
		n.insecure = !g.isTrue(n.repo, "http.sslverify", true)
	}
	file := g.inv.Env.Get("GIT_SSL_CAINFO")
	if file == "" {
		file, _ = g.lookup(n.repo, "http.sslcainfo")
	}
	if file == "" {
		return nil
	}
	f, err := g.inv.Open(file)
	if err != nil {
		return fatalf("cannot read the certificates in '%s': %s", file, errText(err))
	}
	defer f.Close()
	if n.roots, err = io.ReadAll(io.LimitReader(f, 16<<20)); err != nil {
		return fatalf("cannot read the certificates in '%s': %s", file, errText(err))
	}
	return nil
}

// rewrite returns the URL raw after the settings url.BASE.insteadOf. The
// longest match wins.
func (g *git) rewrite(r *repo, raw string) string {
	best, base := "", ""
	for _, s := range g.all(r) {
		if strings.EqualFold(s.section, "url") && strings.EqualFold(s.key, "insteadof") &&
			strings.HasPrefix(raw, s.value) && len(s.value) > len(best) {
			best, base = s.value, s.sub
		}
	}
	return base + raw[len(best):]
}

// Handshake starts a session with the repository of req.
func (n *network) Handshake(ctx context.Context, req *transport.Request) (transport.Session, error) {
	u := req.URL
	// go-git gives the URL of a submodule as it is in the repository
	for _, form := range forms(u) {
		to := n.g.rewrite(n.repo, form)
		if to == form {
			continue
		}
		v, err := transport.ParseURL(to)
		if err != nil {
			return nil, fatalf("bad URL: %s", to)
		}
		c := *req
		c.URL = v
		req, u = &c, v
		break
	}
	switch u.Scheme {
	case "http", "https":
		return n.overHTTP(ctx, req)
	case "ssh":
		conn, err := n.ssh(req)
		if err != nil {
			return nil, err
		}
		return n.stream(conn, req)
	case "git":
		conn, err := xgit.NewTransport(xgit.Options{DialContext: n.dial}).Connect(ctx, req)
		if err != nil {
			return nil, n.explainDial(err, u.Hostname())
		}
		return n.stream(conn, req)
	case "file":
		if req.Command != transport.UploadPackService {
			return nil, fatalf("git of hail does not push to a folder of this computer, because it runs no hook there")
		}
		// a repository names its submodules, so it could name a private
		// folder of this computer. Git refuses that too
		if v, _ := n.g.lookup(n.repo, "protocol.file.allow"); n.sub > 0 && v != "always" {
			return nil, fatalf("transport 'file' not allowed for a submodule. The setting protocol.file.allow=always allows it")
		}
		conn, err := xfile.NewTransport(xfile.Options{Loader: loader{n.g}}).Connect(ctx, req)
		if err != nil {
			return nil, err
		}
		return n.stream(conn, req)
	}
	return nil, fatalf("unable to find remote helper for '%s'", u.Scheme)
}

// forms returns the ways to write the URL u: as a URL, and for ssh as
// user@host:path.
func forms(u *url.URL) []string {
	list := []string{u.String()}
	if u.Scheme == "ssh" && u.Port() == "" {
		user := ""
		if u.User != nil && u.User.Username() != "" {
			user = u.User.Username() + "@"
		}
		list = append(list, user+u.Host+":"+strings.TrimPrefix(u.Path, "/"))
	}
	return list
}

// stream starts a session over conn.
func (n *network) stream(conn transport.Conn, req *transport.Request) (transport.Session, error) {
	s, err := transport.NewStreamSession(conn, req.Command)
	if err != nil {
		if c, ok := conn.(*sshConn); ok {
			if serr := c.failure(); serr != nil {
				return nil, serr
			}
		}
		return nil, err
	}
	return s, nil
}

// counted counts the bytes that come over a connection.
type counted struct {
	net.Conn
	m *meter
}

func (c *counted) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.m.add(n)
	return n, err
}

// dial connects to address. net/http calls it for a server and for a proxy.
func (n *network) dial(_ context.Context, network, address string) (net.Conn, error) {
	// the context of a request ends with the request, and the connection
	// goes on, so the one of the run ends it
	conn, err := n.g.inv.SocketsOf().Dial(n.g.ctx, network, "", address, 0)
	if err != nil {
		return nil, err
	}
	if n.progress == nil {
		return conn, nil
	}
	return &counted{conn, n.progress}, nil
}

// dialTLS connects to address and starts TLS, through a tunnel of the proxy
// when the environment names one.
func (n *network) dialTLS(ctx context.Context, netw, address string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	proxy, err := n.proxyFor("https", host)
	if err != nil {
		return nil, err
	}
	var conn net.Conn
	if proxy == nil {
		conn, err = n.dial(ctx, netw, address)
	} else {
		conn, err = n.tunnel(ctx, proxy, address)
	}
	if err != nil {
		return nil, err
	}
	tc, problems, err := n.g.inv.TLSClient(n.g.ctx, conn, applet.TLSOptions{ServerName: host, Roots: n.roots})
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("starting TLS with %s: %w", host, err)
	}
	if len(problems) > 0 && !n.insecure {
		_ = tc.Close()
		return nil, &certError{host, problems[0]}
	}
	return tc, nil
}

// certError is a certificate that the applet does not trust.
type certError struct {
	host    string
	problem applet.CertProblem
}

func (e *certError) Error() string {
	why := "is not valid"
	switch e.problem {
	case applet.CertUnknownIssuer:
		why = "comes from an authority that this computer does not trust"
	case applet.CertExpired:
		why = "has expired"
	case applet.CertNotYetValid:
		why = "is not valid yet"
	case applet.CertHostname:
		why = "is for another host"
	}
	return "the certificate of " + e.host + " " + why
}

// proxyFor returns the proxy for the host host, or nil.
func (n *network) proxyFor(scheme, host string) (*url.URL, error) {
	env := n.g.inv.Env
	list, ok := env.Lookup("no_proxy")
	if !ok {
		list = env.Get("NO_PROXY")
	}
	if netrc.NoProxy(list, host) {
		return nil, nil
	}
	p, set := n.g.lookup(n.repo, "http.proxy")
	if !set {
		names := []string{"http_proxy", "all_proxy", "ALL_PROXY"}
		if scheme == "https" {
			names = []string{"https_proxy", "HTTPS_PROXY", "all_proxy", "ALL_PROXY"}
		}
		for _, name := range names {
			if p = env.Get(name); p != "" {
				break
			}
		}
	}
	if p == "" {
		return nil, nil
	}
	if !strings.Contains(p, "://") {
		p = "http://" + p
	}
	u, err := url.Parse(p)
	if err != nil || u.Hostname() == "" {
		return nil, fatalf("bad URL of a proxy: %s", p)
	}
	if u.Scheme != "http" {
		return nil, fatalf("git of hail uses a proxy of HTTP only, and not '%s'", p)
	}
	if u.Port() == "" {
		u.Host = net.JoinHostPort(u.Hostname(), "1080")
	}
	return u, nil
}

// httpProxy is the function Proxy of the transport of net/http. dialTLS
// makes the tunnel for https itself.
func (n *network) httpProxy(req *http.Request) (*url.URL, error) {
	if req.URL.Scheme != "http" {
		return nil, nil
	}
	return n.proxyFor("http", req.URL.Hostname())
}

// tunnel connects to address through the proxy.
func (n *network) tunnel(ctx context.Context, proxy *url.URL, address string) (net.Conn, error) {
	conn, err := n.dial(ctx, "tcp", proxy.Host)
	if err != nil {
		return nil, fmt.Errorf("connecting to the proxy: %w", err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "CONNECT %s HTTP/1.1\r\nHost: %s\r\nUser-Agent: git/%s\r\n", address, address, version)
	if proxy.User != nil {
		pass, _ := proxy.User.Password()
		fmt.Fprintf(&b, "Proxy-Authorization: Basic %s\r\n", base64.StdEncoding.EncodeToString([]byte(proxy.User.Username()+":"+pass)))
	}
	b.WriteString("\r\n")
	if _, err = io.WriteString(conn, b.String()); err == nil {
		// the server speaks after the client in TLS, so nothing of it is
		// in the buffer after the answer of the proxy
		var resp *http.Response
		resp, err = http.ReadResponse(bufio.NewReader(io.LimitReader(conn, 64<<10)), &http.Request{Method: http.MethodConnect})
		if err == nil && resp.StatusCode/100 != 2 {
			err = fmt.Errorf("the proxy answered %s", applet.SafeText(resp.Status))
		}
	}
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("opening a tunnel through the proxy: %w", err)
	}
	return conn, nil
}

// overHTTP starts a session over HTTP. When the server asks for a login, it
// gets the one of GIT_ASKPASS, once.
func (n *network) overHTTP(ctx context.Context, req *transport.Request) (transport.Session, error) {
	tr := xhttp.NewTransport(xhttp.Options{
		Client:      &http.Client{Transport: n.http},
		Credentials: n.credentials,
	})
	s, err := tr.Handshake(ctx, req)
	if errors.Is(err, transport.ErrAuthenticationRequired) && n.g.inv.Env.Get("GIT_ASKPASS") != "" {
		if aerr := n.askLogin(req.URL); aerr != nil {
			return nil, aerr
		}
		s, err = tr.Handshake(ctx, req)
	}
	if err != nil {
		return nil, n.explainDial(err, req.URL.Hostname())
	}
	return s, nil
}

// credentials returns the login for the server of req: the answer of
// GIT_ASKPASS, or the entry of ~/.netrc, which can be ~/_netrc on Windows.
func (n *network) credentials(_ context.Context, req *client.CredentialRequest) (*client.Credential, error) {
	origin := req.TargetOrigin
	n.mu.Lock()
	auth := n.login[origin.Scheme+"://"+origin.Host]
	n.mu.Unlock()
	if auth == nil {
		home := n.g.inv.Env.Get("HOME")
		if home == "" {
			return nil, nil
		}
		f, err := n.g.inv.Open(home + "/.netrc")
		if errors.Is(err, fs.ErrNotExist) && runtime.GOOS == "windows" {
			// the name that Git for Windows also knows
			f, err = n.g.inv.Open(home + "/_netrc")
		}
		if err != nil {
			return nil, nil
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, maxSecret))
		if err != nil {
			return nil, nil
		}
		user, pass, ok, err := netrc.Login(string(b), origin.Hostname(), "")
		if err != nil || !ok {
			return nil, nil
		}
		auth = &xhttp.BasicAuth{Username: user, Password: pass}
	}
	return &client.Credential{Authorizer: auth.Authorizer}, nil
}

// askLogin asks the program of GIT_ASKPASS for the login of the server of
// u.
func (n *network) askLogin(u *url.URL) error {
	origin := u.Scheme + "://" + u.Host
	user := u.User.Username()
	var err error
	if user == "" {
		if user, err = n.askPass("Username for '" + origin + "': "); err != nil {
			return err
		}
	}
	pass, err := n.askPass("Password for '" + u.Scheme + "://" + url.User(user).String() + "@" + u.Host + "': ")
	if err != nil {
		return err
	}
	n.mu.Lock()
	n.login[origin] = &xhttp.BasicAuth{Username: user, Password: pass}
	n.mu.Unlock()
	return nil
}

// limited keeps the first bytes that a program writes.
type limited struct {
	b   strings.Builder
	max int
}

func (l *limited) Write(p []byte) (int, error) {
	l.b.Write(p[:min(len(p), l.max-l.b.Len())])
	return len(p), nil
}

// askPass runs the program of GIT_ASKPASS with the question prompt, and
// returns the first line of its output.
func (n *network) askPass(prompt string) (string, error) {
	prog := n.g.inv.Env.Get("GIT_ASKPASS")
	out := &limited{max: maxSecret}
	child := *n.g.inv
	child.Stdout = out
	res, err := sshrun.Run(n.g.ctx, &child, []string{prog, prompt})
	if err != nil || res.Status != 0 || res.Signal != 0 {
		return "", fatalf("the program of GIT_ASKPASS gave no answer: %s", prog)
	}
	line, _, _ := strings.Cut(out.b.String(), "\n")
	return strings.TrimSuffix(line, "\r"), nil
}

// explainDial makes the error of a connection short.
func (n *network) explainDial(err error, host string) error {
	if n.g.ctx.Err() != nil {
		return err
	}
	var dns *net.DNSError
	var cert *certError
	var op *net.OpError
	switch {
	case errors.As(err, &cert):
		return fatalf("%s", cert)
	case errors.As(err, &dns):
		return fatalf("Could not resolve host: %s", host)
	case errors.As(err, &op) && op.Op == "dial":
		return fatalf("Failed to connect to %s: %s", host, errText(op.Err))
	}
	return err
}

// sshConn is a session with a program of git on another host, over the pipes
// of the program ssh. ssh of hail reads ssh_config and known_hosts, asks
// the agent, and checks the key of the host.
type sshConn struct {
	p    *sshrun.Proc
	host string
	r    io.Reader

	once sync.Once
	err  error
	ok   bool
}

// ssh starts the program ssh for the repository of req.
func (n *network) ssh(req *transport.Request) (*sshConn, error) {
	g, u := n.g, req.URL
	argv, err := n.sshProgram()
	if err != nil {
		return nil, err
	}
	host := u.Hostname()
	if u.User != nil && u.User.Username() != "" {
		host = u.User.Username() + "@" + host
	}
	// a host that starts with "-" would be an option of ssh
	if strings.HasPrefix(host, "-") || strings.HasPrefix(u.Hostname(), "-") || u.Hostname() == "" {
		return nil, fatalf("strange hostname '%s' blocked", host)
	}
	if u.Port() != "" {
		argv = append(argv, "-p", u.Port())
	}
	child := *g.inv
	if v := transport.GitProtocolEnv(req.Protocol); v != "" {
		argv = append(argv, "-o", "SendEnv=GIT_PROTOCOL")
		child.Env = append(slices.Clone(g.inv.Env), "GIT_PROTOCOL="+v)
	}
	dir := u.Path
	if rest, ok := strings.CutPrefix(dir, "/~"); ok {
		dir = "~" + rest
	}
	argv = append(argv, host, req.Command+" "+shellQuote(dir))
	c := &sshConn{host: u.Hostname()}
	c.p = sshrun.Start(g.ctx, &child, argv, func(err error) { c.err = err })
	c.r = c.p.R
	if n.progress != nil {
		c.r = &countedReader{c.p.R, n.progress}
	}
	return c, nil
}

// sshProgram returns the command that starts ssh.
func (n *network) sshProgram() ([]string, error) {
	g := n.g
	if v := g.inv.Env.Get("GIT_SSH_COMMAND"); v != "" {
		words, err := applet.ShellWords(v)
		if err != nil || len(words) == 0 {
			return nil, fatalf("cannot read GIT_SSH_COMMAND: %s", v)
		}
		return words, nil
	}
	if v := g.inv.Env.Get("GIT_SSH"); v != "" {
		return []string{v}, nil
	}
	if v, ok := g.lookup(n.repo, "core.sshcommand"); ok {
		g.notef("warning: git of hail runs no program that the configuration names. It does not use core.sshCommand '%s'. Use GIT_SSH_COMMAND", v)
	}
	if _, err := g.inv.LookPath("ssh"); err != nil {
		// no file named ssh is on PATH, and hail has one
		if self := g.inv.SelfOf("ssh"); self != nil {
			return self, nil
		}
	}
	return []string{"ssh"}, nil
}

// shellQuote returns s in quotes for the shell of the other host.
func shellQuote(s string) string {
	return "'" + strings.NewReplacer("'", `'\''`, "!", `'\!'`).Replace(s) + "'"
}

func (c *sshConn) Reader() io.Reader      { return c.r }
func (c *sshConn) Writer() io.WriteCloser { return sshWriter{c} }

// wait ends the program and waits for it.
func (c *sshConn) wait() {
	c.once.Do(func() { c.ok = c.p.Wait() })
}

func (c *sshConn) Close() error {
	c.wait()
	return nil
}

// failure returns the error of a program ssh that did not work, or nil. ssh
// wrote its own message before.
func (c *sshConn) failure() error {
	c.wait()
	switch {
	case c.err != nil:
		return fatalf("cannot run ssh: %s", errText(c.err))
	case !c.ok:
		return fatalf("Could not read from the repository at %s. Check that it exists and that you have access to it", c.host)
	}
	return nil
}

// sshWriter writes to the program ssh.
type sshWriter struct{ c *sshConn }

func (w sshWriter) Write(p []byte) (int, error) { return w.c.p.W.Write(p) }

func (w sshWriter) Close() error {
	if c, ok := w.c.p.W.(io.Closer); ok {
		return c.Close()
	}
	return nil
}

// countedReader counts the bytes that come from ssh.
type countedReader struct {
	r io.Reader
	m *meter
}

func (c *countedReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.m.add(n)
	return n, err
}

// meter shows on the standard error how many bytes came.
type meter struct {
	g    *git
	mu   sync.Mutex
	n    int64
	last time.Time
	open bool
}

func (m *meter) add(n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.n += int64(n)
	now := m.g.inv.Now()
	if m.n < 256<<10 || now.Sub(m.last) < 500*time.Millisecond {
		return
	}
	m.last, m.open = now, true
	_, _ = fmt.Fprintf(m.g.inv.Stderr, "\rReceiving: %.1f MiB", float64(m.n)/(1<<20))
}

// end ends the line of the meter.
func (m *meter) end() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.open {
		m.open = false
		_, _ = fmt.Fprintf(m.g.inv.Stderr, "\rReceiving: %.1f MiB, done.\n", float64(m.n)/(1<<20))
	}
}

// sideband shows the messages of the server, each line after "remote: ". A
// server can send any byte, so a control character does not go through.
type sideband struct {
	w     io.Writer
	start bool
}

func (s *sideband) Write(p []byte) (int, error) {
	var b strings.Builder
	for _, c := range p {
		if s.start && c != '\n' && c != '\r' {
			b.WriteString("remote: ")
			s.start = false
		}
		switch {
		case c == '\n', c == '\r':
			b.WriteByte(c)
			s.start = true
		case c >= ' ' && c < 0x7f, c == '\t':
			b.WriteByte(c)
		default:
			b.WriteByte('?')
		}
	}
	_, err := io.WriteString(s.w, b.String())
	return len(p), err
}

// showProgress starts the messages of the server and the count of bytes,
// when the run shows its progress: with on, or on a terminal without quiet.
func (g *git) showProgress(on, quiet bool) io.Writer {
	if quiet || !on && !g.inv.IsTerminal(2) {
		return nil
	}
	if g.net != nil {
		g.net.progress = &meter{g: g}
	}
	return &sideband{w: g.inv.Stderr, start: true}
}

// storedURL returns the URL raw of a command line in the form for the
// configuration. On Windows, a path of the shell such as /c/src becomes a
// path of Windows, because Git for Windows reads the configuration too
// (D36). Git Bash changes such a path before it starts Git.
func storedURL(raw string) string {
	if strings.HasPrefix(raw, "/") {
		return hostTop(raw)
	}
	return raw
}

// remoteURL returns the URL raw of a command line in the form for the
// configuration and in the form that go-git gets. A local path becomes an
// absolute one.
func (g *git) remoteURL(r *repo, raw string) (keep, use string, err error) {
	keep, use = raw, g.rewrite(r, raw)
	u, err := transport.ParseURL(use)
	if err != nil {
		return "", "", fatalf("bad URL: %s", raw)
	}
	switch {
	case u.Scheme == "file" && !strings.HasPrefix(use, "file:"):
		at, err := g.local(use)
		if errors.Is(err, transport.ErrRepositoryNotFound) {
			return "", "", fatalf("repository '%s' does not exist", raw)
		}
		if err != nil {
			return "", "", err
		}
		if use == raw {
			keep = g.clean(raw)
			if !g.isDir(keep) {
				keep = at.git
			}
			keep = hostTop(keep)
		}
		return keep, at.git, nil
	case u.Scheme == "ssh" && strings.HasPrefix(u.Hostname(), "-"):
		return "", "", fatalf("strange hostname '%s' blocked", u.Hostname())
	case !slices.Contains(schemes, u.Scheme):
		return "", "", fatalf("unable to find remote helper for '%s'", u.Scheme)
	}
	return keep, use, nil
}
