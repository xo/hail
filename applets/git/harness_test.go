//go:build !tinygo && !js && !wasip1

package git

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-git/go-billy/v6/osfs"
	"github.com/go-git/go-git/v6/backend"
	"github.com/go-git/go-git/v6/plumbing/protocol/packp"
	"github.com/go-git/go-git/v6/plumbing/transport"
	"golang.org/x/crypto/ssh"

	"github.com/xo/hail/applet"
	hailssh "github.com/xo/hail/applets/ssh"
	"github.com/xo/hail/internal/sshtest"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

// TestMain lets the binary of the tests be the starter of the children, and
// the programs ssh and git of hail.
func TestMain(m *testing.M) {
	proc.RunStarter(os.Args)
	switch strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") {
	case "ssh":
		applet.Main(hailssh.SSH)
	case "git":
		applet.Main(Git)
	case "sh":
		// the runner starts hail as sh for a script on Windows
		askAsShell()
	}
	os.Exit(m.Run())
}

// askScript is a program for GIT_ASKPASS.
const askScript = "#!/bin/sh\necho \"$1\" >> \"$HOME/asked\"\ncase $1 in User*) echo ann;; *) echo s3cret;; esac\n"

// askAsShell does what the shell does with askScript. The binary of the
// tests has no shell in it.
func askAsShell() {
	b, err := os.ReadFile(os.Args[1])
	if err != nil || string(b) != askScript || len(os.Args) != 3 {
		fmt.Fprintf(os.Stderr, "sh: %q, %v\n", os.Args, err)
		os.Exit(2)
	}
	f, err := os.OpenFile(filepath.Join(os.Getenv("HOME"), "asked"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		fmt.Fprintf(os.Stderr, "sh: %v\n", err)
		os.Exit(1)
	}
	fmt.Fprintln(f, os.Args[2])
	_ = f.Close()
	if strings.HasPrefix(os.Args[2], "User") {
		fmt.Println("ann")
	} else {
		fmt.Println("s3cret")
	}
	os.Exit(0)
}

// lockedBuffer is a buffer that two tasks write at once.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// env is the place of one test: a folder with a home, and the environment
// of every git in it. No git reads the configuration of the host.
type env struct {
	t    *testing.T
	home string
	vars []string
	// input is the standard input of each run.
	input string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	home := t.TempDir()
	if p, err := filepath.EvalSymlinks(home); err == nil {
		home = p
	}
	vars := []string{
		"LC_ALL=C", "TZ=UTC0", "HOME=" + home, "PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Ada", "GIT_AUTHOR_EMAIL=ada@example.com", "GIT_AUTHOR_DATE=1700000500 +0100",
		"GIT_COMMITTER_NAME=Bob", "GIT_COMMITTER_EMAIL=bob@example.com", "GIT_COMMITTER_DATE=1700000600 +0200",
		"GIT_TERMINAL_PROMPT=0",
	}
	// ssh of Windows stops without a message when ProgramData is not set
	for _, name := range []string{"SystemRoot", "ProgramData", "TMPDIR", "TMP", "TEMP"} {
		if v := os.Getenv(name); v != "" {
			vars = append(vars, name+"="+v)
		}
	}
	return &env{t: t, home: home, vars: vars}
}

// set sets a variable of the environment.
func (e *env) set(name, value string) { e.vars = append(e.vars, name+"="+value) }

// path returns the path of name in the place.
func (e *env) path(name ...string) string {
	return filepath.Join(append([]string{e.home}, name...)...)
}

// write writes a file, and the folders before it.
func (e *env) write(name, data string) {
	e.t.Helper()
	p := e.path(filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o777); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0o666); err != nil {
		e.t.Fatal(err)
	}
}

// read returns the content of a file.
func (e *env) read(name string) string {
	e.t.Helper()
	b, err := os.ReadFile(e.path(filepath.FromSlash(name)))
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

// exists reports whether something has the name.
func (e *env) exists(name string) bool {
	_, err := os.Lstat(e.path(filepath.FromSlash(name)))
	return err == nil
}

// result is the end of a run.
type result struct {
	t              *testing.T
	args           []string
	status         int
	stdout, stderr string
}

// ok fails the test unless the status is 0, and returns the output.
func (r result) ok() string {
	r.t.Helper()
	if r.status != 0 {
		r.t.Fatalf("git %q: status %d, stdout %q, stderr %q", r.args, r.status, r.stdout, r.stderr)
	}
	return r.stdout
}

// fails fails the test unless the status is status and the errors hold each
// text.
func (r result) fails(status int, texts ...string) {
	r.t.Helper()
	if r.status != status {
		r.t.Fatalf("git %q: status %d, want %d, stdout %q, stderr %q", r.args, r.status, status, r.stdout, r.stderr)
	}
	for _, s := range texts {
		if !strings.Contains(r.stderr, s) {
			r.t.Fatalf("git %q: stderr %q lacks %q", r.args, r.stderr, s)
		}
	}
}

// invocation returns the invocation of the applet in the folder dir.
func (e *env) invocation(dir string, stdout, stderr io.Writer, args ...string) *applet.Invocation {
	e.t.Helper()
	self, err := os.Executable()
	if err != nil {
		e.t.Fatal(err)
	}
	p := e.path(filepath.FromSlash(dir))
	if runtime.GOOS == "windows" {
		p = vfs.HostMSYS().Shell(p)
	}
	return &applet.Invocation{
		Args: append([]string{"git"}, args...), Stdin: strings.NewReader(e.input), Stdout: stdout, Stderr: stderr,
		FS: vfs.OS(), Dir: p, Env: applet.Environ(e.vars), Umask: 0o22, Host: applet.SystemHost(),
		Runner: &applet.ProcessRunner{Umask: 0o22, Starter: self}, Applet: "git", Direct: true,
		Self: []string{self, "--applet=git"},
	}
}

// git runs the applet in the folder dir.
func (e *env) git(dir string, args ...string) result {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(e.t.Context(), 2*time.Minute)
	defer cancel()
	return e.gitContext(ctx, dir, args...)
}

func (e *env) gitContext(ctx context.Context, dir string, args ...string) result {
	e.t.Helper()
	stdout, stderr := &lockedBuffer{}, &lockedBuffer{}
	res := Git.Run(ctx, e.invocation(dir, stdout, stderr, args...))
	return result{e.t, args, res.Status, stdout.String(), stderr.String()}
}

// findGit looks for git of the system once, because each start of a program
// takes long on some systems.
var findGit = sync.OnceValues(func() (string, string) {
	p, err := exec.LookPath("git")
	if err != nil {
		return "", "no git on PATH to compare with"
	}
	if out, err := exec.Command(p, "--version").Output(); err != nil || bytes.Contains(out, []byte("hail")) {
		return "", fmt.Sprintf("the git on PATH is not Git: %q, %v", out, err)
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		// the git on PATH only starts another one, which is in this folder
		if out, err := exec.Command(p, "--exec-path").Output(); err == nil {
			if direct, err := exec.LookPath(filepath.Join(strings.TrimSpace(string(out)), "git")); err == nil {
				p = direct
			}
		}
	}
	return p, ""
})

// realGit returns the path of git of the system, or skips the test.
func realGit(t *testing.T) string {
	t.Helper()
	p, why := findGit()
	if p == "" {
		t.Skip(why)
	}
	return p
}

// real runs git of the system in the folder dir.
func (e *env) real(dir string, args ...string) result {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(e.t.Context(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, realGit(e.t), append([]string{"-c", "protocol.file.allow=always"}, args...)...)
	cmd.Dir, cmd.Env = e.path(filepath.FromSlash(dir)), e.vars
	var stdout, stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(e.input), &stdout, &stderr
	err := cmd.Run()
	if cmd.ProcessState == nil {
		e.t.Fatal(err)
	}
	return result{e.t, append([]string{"(real)"}, args...), cmd.ProcessState.ExitCode(), stdout.String(), stderr.String()}
}

// store writes the objects of a repository by hand, so that a test can make
// a tree that no git makes.
type store struct {
	e   *env
	dir string
	// clock is the time of the next commit.
	clock int64
}

// newStore makes the bare repository dir, whose branch is main.
func (e *env) newStore(dir string) *store {
	e.t.Helper()
	s := &store{e: e, dir: dir, clock: 1700000000}
	e.write(dir+"/HEAD", "ref: refs/heads/main\n")
	e.write(dir+"/config", "[core]\n\trepositoryformatversion = 0\n\tbare = true\n[uploadpack]\n\tallowAnySHA1InWant = true\n")
	for _, d := range []string{"objects/pack", "refs/heads", "refs/tags"} {
		if err := os.MkdirAll(e.path(dir, filepath.FromSlash(d)), 0o777); err != nil {
			e.t.Fatal(err)
		}
	}
	return s
}

// object writes an object and returns its name.
func (s *store) object(kind, data string) string {
	s.e.t.Helper()
	raw := fmt.Sprintf("%s %d\x00%s", kind, len(data), data)
	sum := sha1.Sum([]byte(raw))
	name := hex.EncodeToString(sum[:])
	var b bytes.Buffer
	w := zlib.NewWriter(&b)
	_, _ = w.Write([]byte(raw))
	_ = w.Close()
	s.e.write(s.dir+"/objects/"+name[:2]+"/"+name[2:], b.String())
	return name
}

// entry is an entry of a tree: its mode, its name and its object.
type entry struct{ mode, name, hash string }

// tree writes the entries as they are.
func (s *store) tree(entries ...entry) string {
	s.e.t.Helper()
	var b strings.Builder
	for _, e := range entries {
		h, err := hex.DecodeString(e.hash)
		if err != nil {
			s.e.t.Fatal(err)
		}
		b.WriteString(e.mode + " " + e.name + "\x00" + string(h))
	}
	return s.object("tree", b.String())
}

// files writes a tree of files. A name that ends in "*" can run, and one
// that ends in "@" is a link.
func (s *store) files(files map[string]string) string {
	s.e.t.Helper()
	dirs := map[string]map[string]string{}
	var list []entry
	for name, data := range files {
		if dir, rest, ok := strings.Cut(name, "/"); ok {
			if dirs[dir] == nil {
				dirs[dir] = map[string]string{}
			}
			dirs[dir][rest] = data
			continue
		}
		mode := "100644"
		if n, ok := strings.CutSuffix(name, "*"); ok {
			name, mode = n, "100755"
		} else if n, ok := strings.CutSuffix(name, "@"); ok {
			name, mode = n, "120000"
		}
		list = append(list, entry{mode, name, s.object("blob", data)})
	}
	for dir, files := range dirs {
		list = append(list, entry{"40000", dir, s.files(files)})
	}
	key := func(e entry) string {
		if e.mode == "40000" {
			return e.name + "/"
		}
		return e.name
	}
	slices.SortFunc(list, func(a, b entry) int { return strings.Compare(key(a), key(b)) })
	return s.tree(list...)
}

// commit writes a commit, a minute after the last one.
func (s *store) commit(tree, msg string, parents ...string) string {
	s.e.t.Helper()
	s.clock += 60
	var b strings.Builder
	b.WriteString("tree " + tree + "\n")
	for _, p := range parents {
		b.WriteString("parent " + p + "\n")
	}
	fmt.Fprintf(&b, "author Ada <ada@example.com> %d +0100\ncommitter Bob <bob@example.com> %d +0200\n\n%s\n", s.clock-30, s.clock, msg)
	return s.object("commit", b.String())
}

// tag writes an annotated tag and its reference.
func (s *store) tag(name, commit, msg string) string {
	s.e.t.Helper()
	h := s.object("tag", fmt.Sprintf("object %s\ntype commit\ntag %s\ntagger Bob <bob@example.com> %d +0200\n\n%s\n", commit, name, s.clock, msg))
	s.ref("refs/tags/"+name, h)
	return h
}

// ref writes a reference.
func (s *store) ref(name, hash string) {
	s.e.t.Helper()
	s.e.write(s.dir+"/"+name, hash+"\n")
}

// canLink reports whether the test can make a symbolic link here.
func (e *env) canLink() bool {
	p := e.path("probe-link")
	err := os.Symlink("x", p)
	_ = os.Remove(p)
	return err == nil
}

// project is a repository with a history that looks like the one of a small
// program.
type project struct {
	*store
	first, second, third, dev string
	tag                       string
}

// newProject makes the project in the bare repository dir.
func (e *env) newProject(dir string) *project {
	e.t.Helper()
	p := &project{store: e.newStore(dir)}
	files := map[string]string{
		"README":              "A small program.\n",
		"src/main.c":          "#include <stdio.h>\n\nint main(void)\n{\n\tputs(\"one\");\n\treturn 0;\n}\n",
		"src/deep/er/x.h":     "#define X 1\n",
		"configure*":          "#!/bin/sh\necho ok\n",
		".gitignore":          "*.o\n/build/\n",
		"doc/caf\u00e9 1.txt": "caf\u00e9\n",
		"empty":               "",
		"no-newline":          "end",
		"data.bin":            "\x00\x01\x02\xff",
	}
	if e.canLink() {
		files["latest@"] = "src/main.c"
		files["src/up@"] = "../README"
	}
	p.first = p.commit(p.files(files), "Add the program\n\nIt prints one line.")
	p.ref("refs/tags/v1.0", p.first)
	files["src/main.c"] = strings.Replace(files["src/main.c"], "one", "two", 1)
	files["NEWS"] = "Two.\n"
	p.second = p.commit(p.files(files), "Print two", p.first)
	p.tag = p.store.tag("v2.0", p.second, "Version 2.0")
	delete(files, "empty")
	files["README"] += "More text.\n"
	p.third = p.commit(p.files(files), "Remove a file", p.second)
	p.ref("refs/heads/main", p.third)
	files["dev.txt"] = "dev\n"
	p.dev = p.commit(p.files(files), "Begin the next version", p.second)
	p.ref("refs/heads/dev", p.dev)
	p.ref("refs/heads/topic/a", p.second)
	return p
}

// item is one file of a folder.
type item struct {
	mode fs.FileMode
	data string
}

// treeOf returns each file and each link of the folder dir, without .git.
func (e *env) treeOf(dir string) map[string]item {
	e.t.Helper()
	m := map[string]item{}
	root := e.path(filepath.FromSlash(dir))
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if filepath.Base(p) == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		it := item{mode: fi.Mode()}
		switch {
		case fi.Mode()&fs.ModeSymlink != 0:
			it.mode = fs.ModeSymlink
			it.data, err = os.Readlink(p)
		case fi.Mode().IsRegular():
			var b []byte
			b, err = os.ReadFile(p)
			it.data = string(b)
		}
		m[rel] = it
		return err
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return m
}

// same fails the test unless the two folders hold the same files.
func (e *env) same(a, b string) {
	e.t.Helper()
	ma, mb := e.treeOf(a), e.treeOf(b)
	for name, x := range ma {
		if y, ok := mb[name]; !ok || x != y {
			e.t.Errorf("%s: %v %q in %s, %v %q in %s", name, x.mode, x.data, a, y.mode, y.data, b)
		}
	}
	for name := range mb {
		if _, ok := ma[name]; !ok {
			e.t.Errorf("%s is only in %s", name, b)
		}
	}
}

// loader returns the loader of a server for the folder of e.
func (e *env) loader() transport.Loader {
	return transport.NewFilesystemLoader(osfs.New(e.home), false)
}

// keyPair is a key of a user or of a host: its signer and its file.
type keyPair struct {
	signer ssh.Signer
	file   string
}

func newKey(t *testing.T) keyPair {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromSigner(priv)
	if err != nil {
		t.Fatal(err)
	}
	return keyPair{s, string(sshtest.MarshalKey(priv, "test"))}
}

// server is a server of a test, and what clients asked of it.
type server struct {
	addr string
	mu   sync.Mutex
	log  []string
}

func (s *server) note(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.log = append(s.log, line)
}

// lines returns what the clients asked, and forgets it.
func (s *server) lines() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := strings.Join(s.log, "\n")
	s.log = nil
	return out
}

// handler returns the handler of HTTP for the repositories in the place.
// With realServer, git http-backend of the system answers.
func (e *env) handler(realServer bool) http.Handler {
	if realServer {
		return &cgi.Handler{
			Path: realGit(e.t), Args: []string{"http-backend"}, Dir: e.home,
			Env: append(slices.Clone(e.vars), "GIT_PROJECT_ROOT="+e.home, "GIT_HTTP_EXPORT_ALL=1"),
			// the environment of the host stays out
			InheritEnv: nil, Stderr: io.Discard,
		}
	}
	return backend.New(e.loader())
}

// http starts a server of HTTP, and with TLS one of HTTPS whose certificate
// every later run trusts.
func (e *env) http(h http.Handler, tls bool) (*server, string) {
	e.t.Helper()
	s := &server{}
	hs := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.note(r.Method + " " + r.URL.String() + " " + r.Header.Get("Authorization"))
		h.ServeHTTP(w, r)
	}))
	hs.Config.ErrorLog = nil
	if tls {
		hs.StartTLS()
		e.write("ca.pem", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: hs.Certificate().Raw})))
	} else {
		hs.Start()
	}
	e.t.Cleanup(hs.Close)
	s.addr = hs.Listener.Addr().String()
	return s, hs.URL
}

// daemon starts a server of the protocol git://.
func (e *env) daemon() string {
	e.t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = l.Close() })
	b := backend.New(e.loader())
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				var req packp.GitProtoRequest
				if req.Decode(c) == nil {
					_ = b.Serve(e.t.Context(), c, c, backend.RequestFromProto(&req))
				}
			}()
		}
	}()
	return "git://" + l.Addr().String()
}

// sshServer starts a server of SSH for the repositories, which takes the
// key of the user of ~/.ssh/id_ed25519, and puts a link with the name ssh
// first on PATH. It returns the start of a URL, and the line of known_hosts.
func (e *env) sshServer() (s *server, start, known string) {
	e.t.Helper()
	s = &server{}
	host, user := newKey(e.t), newKey(e.t)
	e.write(".ssh/id_ed25519", user.file)
	if err := os.Chmod(e.path(".ssh", "id_ed25519"), 0o600); err != nil {
		e.t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if !bytes.Equal(k.Marshal(), user.signer.PublicKey().Marshal()) {
			return nil, fmt.Errorf("another key")
		}
		return nil, nil
	}}
	cfg.AddHostKey(host.signer)
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = l.Close() })
	b := backend.New(e.loader())
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go serveSSH(e.t.Context(), c, cfg, b, s)
		}
	}()
	self, err := os.Executable()
	if err != nil {
		e.t.Fatal(err)
	}
	if err := os.MkdirAll(e.path("bin"), 0o777); err != nil {
		e.t.Fatal(err)
	}
	name := "ssh"
	if runtime.GOOS == "windows" {
		name = "ssh.exe"
	}
	if err := os.Symlink(self, e.path("bin", name)); err != nil {
		e.t.Skipf("no link: %v", err)
	}
	e.set("PATH", e.path("bin")+string(filepath.ListSeparator)+os.Getenv("PATH"))
	_, port, _ := net.SplitHostPort(l.Addr().String())
	line := "[127.0.0.1]:" + port + " " + string(ssh.MarshalAuthorizedKey(host.signer.PublicKey()))
	return s, "ssh://me@127.0.0.1:" + port, line
}

// serveSSH answers one connection.
func serveSSH(ctx context.Context, c net.Conn, cfg *ssh.ServerConfig, b *backend.Backend, s *server) {
	defer c.Close()
	conn, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	defer conn.Close()
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			_ = nc.Reject(ssh.UnknownChannelType, "no")
			continue
		}
		ch, reqs, err := nc.Accept()
		if err != nil {
			return
		}
		go func() {
			defer ch.Close()
			proto := ""
			for req := range reqs {
				switch req.Type {
				case "env":
					var kv struct{ Name, Value string }
					if ssh.Unmarshal(req.Payload, &kv) == nil && kv.Name == "GIT_PROTOCOL" {
						proto = kv.Value
					}
					_ = req.Reply(true, nil)
				case "exec":
					var x struct{ Command string }
					_ = ssh.Unmarshal(req.Payload, &x)
					_ = req.Reply(true, nil)
					s.note(proto + " " + x.Command)
					status := uint32(0)
					service, arg, _ := strings.Cut(x.Command, " ")
					err := b.Serve(ctx, ch, ch, &backend.Request{
						URL: &url.URL{Path: strings.Trim(arg, "'")}, Service: service, GitProtocol: proto,
					})
					if err != nil {
						fmt.Fprintf(ch.Stderr(), "server: %v\n", err)
						status = 128
					}
					_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ N uint32 }{status}))
					return
				default:
					_ = req.Reply(false, nil)
				}
			}
		}()
	}
}
