//go:build !tinygo && !js && !wasip1

package git

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// hasReal reports whether Git is on PATH.
func hasReal() bool {
	p, err := exec.LookPath("git")
	if err != nil {
		return false
	}
	out, err := exec.Command(p, "--version").Output()
	return err == nil && !strings.Contains(string(out), "hail")
}

// check compares the clone dir with a clone of Git from url with the same
// options, where Git is on PATH. In every case it checks that the applet
// finds no change in it.
func (e *env) check(dir, url string, opts ...string) {
	e.t.Helper()
	bare := false
	for _, o := range opts {
		bare = bare || o == "--bare"
	}
	if !bare {
		if out := e.git(dir, "status", "--porcelain").ok(); out != "" && !contains(opts, "-n") {
			e.t.Errorf("%q: changes after the clone: %q", opts, out)
		}
	}
	if !hasReal() {
		return
	}
	want := dir + ".real"
	args := append([]string{"-c", "advice.detachedHead=false", "clone", "-q", "--ref-format=files"}, opts...)
	r := e.real("", append(args, url, want)...)
	r.ok()
	e.real(dir, "fsck", "--full", "--strict").ok()
	if !bare {
		e.same(dir, want)
		if out := e.real(dir, "status", "--porcelain").ok(); out != "" && !contains(opts, "-n") {
			e.t.Errorf("%q: Git finds changes after the clone: %q", opts, out)
		}
	}
	for _, args := range [][]string{
		{"for-each-ref", "--format=%(objectname) %(refname) %(symref)"}, {"symbolic-ref", "-q", "HEAD"}, {"rev-parse", "HEAD"},
		{"rev-parse", "--is-shallow-repository"}, {"log", "--format=%H %s"}, {"ls-files", "-s"},
		{"config", "--get-regexp", "^(remote|branch|submodule)\\."}, {"submodule", "status", "--recursive"},
	} {
		if bare && (args[0] == "submodule" || args[0] == "config") {
			continue
		}
		a, b := e.real(dir, args...), e.real(want, args...)
		if args[0] == "config" {
			// the order of the sections does not count
			a.stdout, b.stdout = sorted(a.stdout), sorted(b.stdout)
			if runtime.GOOS == "windows" {
				// Git keeps the "\\" of the path that somebody typed
				b.stdout = strings.ReplaceAll(b.stdout, `\`, "/")
			}
		}
		if args[0] == "for-each-ref" && single(opts) {
			// go-git follows no tag when it gets one branch
			a.stdout, b.stdout = tagLine.ReplaceAllString(a.stdout, ""), tagLine.ReplaceAllString(b.stdout, "")
		}
		if a.stdout != b.stdout || a.status != b.status {
			e.t.Errorf("clone %q: git %q:\n got %d %q\nwant %d %q", opts, args, a.status, a.stdout, b.status, b.stdout)
		}
	}
}

// tagLine matches a tag in the list of the references.
var tagLine = regexp.MustCompile(`(?m)^.* refs/tags/.*\n`)

// sorted returns the lines of s in order.
func sorted(s string) string {
	lines := strings.Split(s, "\n")
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

// single reports whether a clone with the options opts gets one branch.
func single(opts []string) bool {
	return contains(opts, "--single-branch") || strings.Contains(strings.Join(opts, " "), "--depth") && !contains(opts, "--no-single-branch")
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// TestClone clones with each set of options from a path, from a server of
// this library and from the server of Git.
func TestClone(t *testing.T) {
	t.Parallel()
	options := [][]string{
		nil, {"-b", "dev"}, {"--branch", "v1.0"}, {"-b", "v2.0"}, {"-b", "topic/a", "--single-branch"}, {"--single-branch"}, {"--no-tags"},
		{"-o", "up"}, {"-n"}, {"--bare"},
	}
	shallow := [][]string{{"--depth", "1"}, {"--depth=2", "-b", "dev"}, {"--depth", "1", "-b", "v1.0"}, {"--depth", "1", "-b", "v2.0"}, {"--depth", "1", "--no-single-branch"}}
	if runtime.GOOS != "linux" {
		// Each clone is compared with some 20 runs of Git. A run takes 0.2
		// seconds on a Mac, and the whole list more than ten minutes.
		options, shallow = [][]string{nil, {"-b", "dev"}, {"--branch", "v1.0"}, {"--bare"}}, shallow[:1]
	}
	for _, kind := range []string{"path", "file", "http", "real http"} {
		t.Run(kind, func(t *testing.T) {
			e := newEnv(t)
			p := e.newProject("src.git")
			url, sets := e.path("src.git"), options
			switch kind {
			case "file":
				url, sets = "file://"+filepath.ToSlash(url), append(options, shallow...)
				if runtime.GOOS == "windows" {
					url = strings.Replace(url, "file://", "file:///", 1)
				}
			case "http", "real http":
				if runtime.GOOS == "windows" && kind != "http" {
					t.Skip("CGI needs a program of the system")
				}
				_, start := e.http(e.handler(kind != "http"), false)
				url, sets = start+"/src.git", append(options, shallow...)
			}
			for i, opts := range sets {
				dir := "c" + string(rune('a'+i))
				r := e.git("", append(append([]string{"clone"}, opts...), url, dir)...)
				r.ok()
				if !strings.HasPrefix(r.stderr, "Cloning into ") || r.stdout != "" {
					t.Errorf("clone: %q %q", r.stdout, r.stderr)
				}
				e.check(dir, url, opts...)
			}
			if got := e.git("ca", "rev-parse", "HEAD").ok(); got != p.third+"\n" {
				t.Errorf("HEAD is %s", got)
			}
			if got := e.read("ca/src/main.c"); !strings.Contains(got, "two") {
				t.Errorf("main.c: %q", got)
			}
			if got := e.git("cc", "rev-parse", "HEAD").ok(); got != p.first+"\n" {
				t.Errorf("HEAD at v1.0 is %s", got)
			}
		})
	}
}

// TestCloneName checks the folder that clone chooses.
func TestCloneName(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]string{
		"https://example.com/a/b.git": "b", "https://example.com/a/b": "b", "https://example.com/a/b.git/": "b", "git@example.com:a/b.git": "b",
		"git@example.com:b": "b", "../src": "src", "/x/src/.git": "src", "https://example.com/a/b%20c.git": "b c", "ssh://h/~/x": "x",
	} {
		if got, err := folderOf(raw, false); got != want || err != nil {
			t.Errorf("%s: %q, %v, want %q", raw, got, err, want)
		}
	}
	if got, _ := folderOf("https://example.com/a/b.git", true); got != "b.git" {
		t.Errorf("bare: %q", got)
	}
	for _, raw := range []string{"https://example.com/a/-x", "https://example.com/a/..", "/"} {
		if got, err := folderOf(raw, false); err == nil {
			t.Errorf("%s: %q", raw, got)
		}
	}
}

// TestCloneFails checks that a clone that fails leaves nothing, and leaves
// alone what was there.
func TestCloneFails(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p := e.newProject("src.git")
	e.write("full/file", "mine")
	e.git("", "clone", "src.git", "full").fails(128, "already exists and is not an empty directory")
	if e.read("full/file") != "mine" {
		t.Error("the clone changed a folder that was there")
	}
	e.write("afile", "mine")
	e.git("", "clone", "src.git", "afile").fails(128, "already exists")
	e.git("", "clone", "nowhere", "a/b/c").fails(128, "repository 'nowhere' does not exist")
	e.git("", "clone", "-b", "nothing", "src.git", "a/b/c").fails(128, "Remote branch nothing not found")
	if e.exists("a") {
		t.Error("a clone that failed left the folders that it made")
	}
	if err := os.Mkdir(e.path("empty"), 0o777); err != nil {
		t.Fatal(err)
	}
	e.git("", "clone", "-b", "nothing", "src.git", "empty").fails(128)
	if list, err := os.ReadDir(e.path("empty")); err != nil || len(list) != 0 {
		t.Errorf("the empty folder that was there: %v, %v", list, err)
	}
	// an object that is missing stops the clone in its middle
	h := e.git("", "--git-dir=src.git", "rev-parse", p.third+":src/main.c").ok()
	if err := os.Remove(e.path("src.git", "objects", h[:2], strings.TrimSpace(h[2:]))); err != nil {
		t.Fatal(err)
	}
	r := e.git("", "clone", "src.git", "broken")
	if r.status == 0 || e.exists("broken") {
		t.Errorf("a broken source: %d %q, folder %v", r.status, r.stderr, e.exists("broken"))
	}
	r = e.git("", "clone", "src.git", "empty")
	if list, err := os.ReadDir(e.path("empty")); r.status == 0 || err != nil || len(list) != 0 {
		t.Errorf("a broken source: %d, %v, %v", r.status, list, err)
	}
}

// TestCloneEmpty clones a repository with no commit, and one whose HEAD
// names a branch that is not there.
func TestCloneEmpty(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.newStore("empty.git")
	r := e.git("", "clone", "empty.git", "c")
	r.ok()
	if !strings.Contains(r.stderr, "warning: You appear to have cloned an empty repository.") {
		t.Errorf("no warning: %q", r.stderr)
	}
	// go-git does not ask for the name of a branch without a commit, so the
	// clone has the default name
	if got := e.read("c/.git/HEAD"); got != "ref: refs/heads/master\n" {
		t.Errorf("HEAD: %q", got)
	}
	e.write("c/f", "x")
	e.git("c", "add", "f").ok()
	e.git("c", "commit", "-qm", "First").ok()

	h := s.commit(s.files(map[string]string{"a": "b"}), "One")
	s.ref("refs/heads/other", h)
	r = e.git("", "clone", "empty.git", "d")
	r.ok()
	if !strings.Contains(r.stderr, "warning: remote HEAD refers to nonexistent ref, unable to checkout") {
		t.Errorf("no warning: %q", r.stderr)
	}
}

// TestFetchCommit gets one commit by its name, as the scripts of a CI
// service do.
func TestFetchCommit(t *testing.T) {
	t.Parallel()
	for _, realServer := range []bool{false, true} {
		e := newEnv(t)
		p := e.newProject("src.git")
		if realServer && (!hasReal() || runtime.GOOS == "windows") {
			continue
		}
		_, start := e.http(e.handler(realServer), false)
		e.git("", "init", "-q", "w").ok()
		e.git("w", "remote", "add", "origin", start+"/src.git").ok()
		e.git("w", "fetch", "-q", "--depth", "1", "origin", p.second).ok()
		e.git("w", "checkout", "-q", "FETCH_HEAD").ok()
		if got := e.git("w", "log", "--format=%H").ok(); got != p.second+"\n" {
			t.Errorf("the log of a commit with the depth 1: %q", got)
		}
		if out := e.git("w", "status", "--porcelain").ok(); out != "" || !e.exists("w/NEWS") {
			t.Errorf("status: %q", out)
		}
		e.git("w", "fetch", "--depth=1", "origin", "refs/tags/v1.0").ok()
		e.git("w", "checkout", "-q", "FETCH_HEAD").ok()
		if e.exists("w/NEWS") {
			t.Error("NEWS is in v1.0")
		}
		e.git("w", "fetch", "-q", "--no-tags", "--depth=1", "origin", "+refs/heads/dev:refs/remotes/origin/dev").ok()
		if got := e.git("w", "rev-parse", "origin/dev").ok(); got != p.dev+"\n" {
			t.Errorf("origin/dev: %q", got)
		}
		e.git("w", "fetch", "-q", "--unshallow", "origin", "main").ok()
		if got := e.git("w", "rev-list", "--count", "FETCH_HEAD").ok(); got != "3\n" {
			t.Errorf("after --unshallow: %q", got)
		}
		e.git("w", "fetch", "origin", strings.Repeat("12", 20)).fails(128)
		e.git("w", "fetch", "origin", "no-such").fails(128, "couldn't find remote ref no-such")
		if hasReal() {
			e.real("w", "fsck").ok()
		}
	}
}

// TestTransports clones over https, git:// and ssh.
func TestTransports(t *testing.T) {
	t.Parallel()
	t.Run("https", func(t *testing.T) {
		e := newEnv(t)
		e.newProject("src.git")
		s, start := e.http(e.handler(false), true)
		// the certificate is not known yet
		e.git("", "clone", start+"/src.git", "c").fails(128, "certificate")
		if e.exists("c") || s.lines() != "" {
			t.Error("the applet spoke to a server that it does not know")
		}
		e.git("", "-c", "http.sslVerify=false", "clone", "-q", start+"/src.git", "c0").ok()
		e.git("", "-c", "http.sslCAInfo="+e.path("ca.pem"), "clone", "-q", start+"/src.git", "c1").ok()
		e.set("SSL_CERT_FILE", e.path("ca.pem"))
		e.git("", "clone", "-q", start+"/src.git", "c2").ok()
		e.set("SSL_CERT_FILE", "")
		e.set("GIT_SSL_CAINFO", e.path("ca.pem"))
		e.git("", "clone", "-q", start+"/src.git", "c3").ok()
		e.same("c1", "c3")
	})
	t.Run("git", func(t *testing.T) {
		e := newEnv(t)
		e.newProject("src.git")
		start := e.daemon()
		e.git("", "clone", "-q", start+"/src.git", "c").ok()
		e.git("", "clone", "-q", "--depth", "1", start+"/src.git", "d").ok()
		e.same("c", "d")
		e.git("", "clone", start+"/none.git", "x").fails(128)
	})
	t.Run("ssh", func(t *testing.T) {
		e := newEnv(t)
		p := e.newProject("src.git")
		s, start, known := e.sshServer()
		url := start + "/src.git"
		// the key of the host is not known, and no terminal can ask
		if runtime.GOOS == "windows" {
			// a session of sshd.exe has a console that nobody sees, and ssh
			// would wait there for an answer
			e.set("GIT_SSH_COMMAND", "ssh -o BatchMode=yes")
		}
		r := e.git("", "clone", url, "c")
		r.fails(128, "Host key verification failed")
		if e.exists("c") || s.lines() != "" {
			t.Error("the applet spoke to a host that it does not know")
		}
		e.write(".ssh/known_hosts", known)
		cfg := e.path("sshcfg")
		e.write("sshcfg", "UserKnownHostsFile "+filepath.ToSlash(e.path(".ssh", "known_hosts"))+"\nIdentityFile "+filepath.ToSlash(e.path(".ssh", "id_ed25519"))+"\n")
		e.set("GIT_SSH_COMMAND", "ssh -F '"+cfg+"'")
		e.git("", "clone", "-q", url, "c").ok()
		if got := e.git("c", "rev-parse", "HEAD").ok(); got != p.third+"\n" {
			t.Errorf("HEAD: %q", got)
		}
		if got := s.lines(); !strings.Contains(got, "git-upload-pack '/src.git'") {
			t.Errorf("the server saw %q", got)
		}
		e.git("", "clone", start+"/none.git", "x").fails(128)
		if e.exists("x") {
			t.Error("a clone that failed left a folder")
		}
		e.write("c/new", "x\n")
		e.git("c", "add", "new").ok()
		e.git("c", "commit", "-qm", "New").ok()
		e.git("c", "push", "-q", "origin", "HEAD:refs/heads/new").ok()
		if got, want := e.git("", "--git-dir=src.git", "rev-parse", "refs/heads/new").ok(), e.git("c", "rev-parse", "HEAD").ok(); got != want {
			t.Errorf("after the push: %q, want %q", got, want)
		}
		// the programs ssh of the system: on Windows, the one of Git for
		// Windows and the one of Windows
		var programs []string
		if p, err := exec.LookPath("ssh"); err == nil {
			programs = append(programs, p)
		}
		if p := filepath.Join(os.Getenv("SystemRoot"), "System32", "OpenSSH", "ssh.exe"); runtime.GOOS == "windows" {
			if _, err := os.Stat(p); err == nil && !slices.Contains(programs, p) {
				programs = append(programs, p)
			}
		}
		if len(programs) == 0 {
			t.Log("this system has no ssh")
		}
		for i, p := range programs {
			t.Logf("ssh is %s", p)
			e.set("PATH", filepath.Dir(p))
			s.lines()
			dir := fmt.Sprint("sys", i)
			e.git("", "clone", "-q", url, dir).ok()
			e.git(dir, "fetch", "-q", "origin").ok()
			if got := s.lines(); !strings.Contains(got, "git-upload-pack '/src.git'") {
				t.Errorf("%s: the server saw %q", p, got)
			}
		}
	})
	t.Run("ssh host", func(t *testing.T) {
		e := newEnv(t)
		for _, raw := range []string{"ssh://-oProxyCommand=touch%20x/a", "-oProxyCommand=touch x:a", "ssh://a@-x/b"} {
			if r := e.git("", "clone", "--", raw, "c"); r.status == 0 || e.exists("x") || e.exists("c") {
				t.Errorf("%s: %d %q", raw, r.status, r.stderr)
			}
		}
	})
}

// TestLogin checks that a login comes from the URL, from ~/.netrc or from
// GIT_ASKPASS, and that no password is in an output or in a file.
func TestLogin(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.newProject("src.git")
	h := e.handler(false)
	_, start := e.http(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "ann" || p != "s3cret" {
			w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}), false)
	host := strings.TrimPrefix(start, "http://")
	hidden := func(r result) {
		t.Helper()
		if strings.Contains(r.stdout+r.stderr, "s3cret") {
			t.Errorf("git %q shows the password: %q %q", r.args, r.stdout, r.stderr)
		}
	}
	r := e.git("", "clone", start+"/src.git", "c")
	r.fails(128, "the server asks for a login")
	r = e.git("", "clone", "http://ann:wrong@"+host+"/src.git", "c")
	r.fails(128)
	r = e.git("", "clone", "http://ann:s3cret@"+host+"/none.git", "c")
	r.fails(128)
	hidden(r)
	r = e.git("", "clone", "http://ann:s3cret@"+host+"/src.git", "c")
	r.ok()
	hidden(r)
	hidden(e.git("c", "fetch", "origin", "nothing"))
	hidden(e.git("c", "remote", "-v"))
	hidden(e.git("c", "ls-remote"))
	hidden(e.git("c", "config", "--list"))

	name := ".netrc"
	if runtime.GOOS == "windows" {
		name = "_netrc"
	}
	e.write(name, "machine 127.0.0.1 login ann password s3cret\n")
	r = e.git("", "clone", start+"/src.git", "d")
	r.ok()
	if strings.Contains(e.read("d/.git/config"), "s3cret") {
		t.Error("the password of ~/.netrc is in the configuration")
	}
	if err := os.Remove(e.path(name)); err != nil {
		t.Fatal(err)
	}
	e.write("ask", askScript)
	if err := os.Chmod(e.path("ask"), 0o700); err != nil {
		t.Fatal(err)
	}
	e.set("GIT_ASKPASS", e.path("ask"))
	// On Windows, the shell is sh of PATH, and hail where PATH has none
	for _, dir := range []string{"f", "g"} {
		r = e.git("", "clone", start+"/src.git", dir)
		r.ok()
		hidden(r)
		if got, want := strings.ReplaceAll(e.read("asked"), "\r", ""), "Username for '"+start+"': \nPassword for 'http://ann@"+host+"': \n"; got != want {
			t.Errorf("asked %q, want %q", got, want)
		}
		if err := os.Remove(e.path("asked")); err != nil {
			t.Fatal(err)
		}
		e.set("PATH", e.path("f"))
	}
}

// TestProxy checks that http_proxy and no_proxy count.
func TestProxy(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.newProject("src.git")
	proxy, addr := e.http(e.handler(false), false)
	_, direct := e.http(e.handler(false), false)
	e.set("http_proxy", addr)
	e.git("", "clone", "-q", "http://example.invalid/src.git", "c").ok()
	if got := proxy.lines(); !strings.Contains(got, "GET http://example.invalid/src.git/info/refs") {
		t.Errorf("the proxy saw %q", got)
	}
	e.set("no_proxy", "127.0.0.1")
	e.git("", "clone", "-q", direct+"/src.git", "d").ok()
	if got := proxy.lines(); got != "" {
		t.Errorf("the proxy saw %q for a host of no_proxy", got)
	}
	e.set("http_proxy", "")
	e.git("", "-c", "http.proxy="+addr, "clone", "-q", "http://example.invalid/src.git", "f").ok()
}

// TestDeltas clones a history whose pack has long chains of deltas, and
// checks each object. Git makes the pack where it is on PATH, and go-git
// makes one in every case.
func TestDeltas(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.newStore("src.git")
	lines := make([]string, 400)
	for i := range lines {
		lines[i] = strings.Repeat("line ", i%7) + string(rune('a'+i%26))
	}
	files, last := map[string]string{}, ""
	for i := range 60 {
		lines[i*5] = "changed in " + strings.Repeat("x", i)
		files["big.txt"] = strings.Join(lines, "\n")
		files["copy"+string(rune('a'+i%20))] = files["big.txt"] + "\nend"
		var parents []string
		if last != "" {
			parents = []string{last}
		}
		last = s.commit(s.files(files), "Change", parents...)
	}
	s.ref("refs/heads/main", last)
	sources := []string{"src.git"}
	if hasReal() {
		// one pack with offsets, and one where each delta names its
		// object, also a later one
		e.real("", "clone", "-q", "--bare", "--ref-format=files", "src.git", "ofs.git").ok()
		e.real("ofs.git", "repack", "-adfq", "--depth=200").ok()
		e.real("", "clone", "-q", "--bare", "--ref-format=files", "src.git", "ref.git").ok()
		e.real("ref.git", "-c", "repack.useDeltaBaseOffset=false", "repack", "-adfq", "--depth=50").ok()
		sources = append(sources, "ofs.git", "ref.git")
	}
	_, start := e.http(e.handler(hasReal() && runtime.GOOS != "windows"), false)
	for i, src := range sources {
		dir := "c" + string(rune('0'+i))
		e.git("", "clone", "-q", start+"/"+src, dir).ok()
		if got := e.git(dir, "rev-list", "--count", "HEAD").ok(); got != "60\n" {
			t.Errorf("%s: %q commits", src, got)
		}
		if e.read(dir+"/big.txt") != files["big.txt"] {
			t.Errorf("%s: big.txt is wrong", src)
		}
		if packs, err := filepath.Glob(e.path(dir, ".git", "objects", "pack", "*")); err != nil || len(packs) != 3 {
			t.Errorf("%s: the folder of the packs: %q", src, packs)
		}
		if hasReal() {
			e.real(dir, "fsck", "--full", "--strict").ok()
			e.real(dir, "verify-pack", "-v", ".git/objects/pack/"+filepath.Base(glob1(t, e.path(dir, ".git", "objects", "pack", "*.idx")))).ok()
		}
	}
}

// glob1 returns the one file that matches the pattern.
func glob1(t *testing.T, pattern string) string {
	t.Helper()
	list, err := filepath.Glob(pattern)
	if err != nil || len(list) != 1 {
		t.Fatalf("%s: %q, %v", pattern, list, err)
	}
	return list[0]
}
