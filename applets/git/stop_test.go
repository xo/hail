//go:build !tinygo && !js && !wasip1

package git

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
)

// stuck returns a handler that gives h until a client asks for a pack. It
// then sends the start of an answer, calls asked, and never ends.
func stuck(h http.Handler, asked func()) http.Handler {
	var once sync.Once
	n := 0
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			if n++; n > 1 {
				// the first question of the protocol 2 is the list of
				// the references
				w.Header().Set("Content-Type", "application/x-git-upload-pack-result")
				_, _ = w.Write([]byte("000dpackfile\n"))
				w.(http.Flusher).Flush()
				once.Do(asked)
				<-r.Context().Done()
				return
			}
		}
		h.ServeHTTP(w, r)
	})
}

// TestCancel stops a clone while the server sends the pack, and checks that
// no folder is left.
func TestCancel(t *testing.T) {
	e := newEnv(t)
	e.newProject("src.git")
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	_, start := e.http(stuck(e.handler(false), func() { cancel(&applet.SignalCause{Signal: syscall.SIGINT}) }), false)
	if err := os.Mkdir(e.path("w"), 0o777); err != nil {
		t.Fatal(err)
	}
	r := e.gitContext(ctx, "", "clone", start+"/src.git", "w/deep/c")
	if ctx.Err() == nil {
		t.Fatalf("the server got no question for the pack: %d %q", r.status, r.stderr)
	}
	if r.status == 0 {
		t.Errorf("status 0: %q", r.stderr)
	}
	if e.exists("w/deep") || !e.exists("w") {
		t.Errorf("after the interrupt: deep %v, w %v", e.exists("w/deep"), e.exists("w"))
	}
}

// TestSignal is TestCancel for a process that gets SIGINT.
func TestSignal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a test cannot send Ctrl-C to one process of Windows")
	}
	e := newEnv(t)
	e.newProject("src.git")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(self, e.path("git")); err != nil {
		t.Fatal(err)
	}
	asked := make(chan struct{})
	_, start := e.http(stuck(e.handler(false), func() { close(asked) }), false)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, e.path("git"), "clone", start+"/src.git", "c")
	cmd.Dir, cmd.Env = e.home, e.vars
	var out lockedBuffer
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-asked:
	case <-ctx.Done():
	}
	if !e.exists("c") {
		t.Error("the clone did not make its folder")
	}
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		t.Fatalf("the clone did not end after SIGINT: %q", out.String())
	}
	if err == nil || e.exists("c") {
		t.Errorf("after SIGINT: %v, the folder is there: %v, %q", err, e.exists("c"), out.String())
	}
}

// TestNoSystemFiles checks that git reads no configuration of the host when
// the environment names another, and starts no program of a configuration.
func TestNoSystemFiles(t *testing.T) {
	e := newEnv(t)
	e.newProject("src.git")
	e.git("", "clone", "-q", "src.git", "c").ok()
	touch := "touch " + filepath.ToSlash(e.path("ran"))
	e.write(".gitconfig", "[user]\n\tname = Conf\n[core]\n\tpager = "+touch+"\n\teditor = "+touch+"\n\tfsmonitor = "+touch+"\n\tsshCommand = "+touch+"\n[credential]\n\thelper = !"+touch+
		"\n[diff]\n\texternal = "+touch+"\n[filter \"x\"]\n\tsmudge = "+touch+"\n\tclean = "+touch+"\n[alias]\n\tst = status\n")
	e.write("c/.git/info/attributes", "* filter=x diff=x\n")
	for _, name := range []string{"post-checkout", "post-merge", "pre-push", "reference-transaction"} {
		e.write("c/.git/hooks/"+name, "#!/bin/sh\n"+touch+"\n")
		if err := os.Chmod(e.path("c", ".git", "hooks", name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.git("c", "config", "user.name").ok(); got != "Conf\n" {
		t.Errorf("user.name: %q", got)
	}
	e.write("c/README", "x")
	for _, args := range [][]string{{"status"}, {"diff"}, {"log"}, {"checkout", "--", "."}, {"checkout", "dev"}, {"pull"}, {"fetch"}} {
		e.git("c", args...).ok()
	}
	e.git("c", "ls-remote", "ssh://127.0.0.1:1/x")
	e.git("c", "st").fails(1, "'st' is an alias")
	if e.exists("ran") {
		t.Error("the applet started a program of the configuration")
	}
	if r := e.git("c", "log", "--format=%an", "-1"); !strings.HasPrefix(r.ok(), "Ada") {
		t.Errorf("log: %q", r.stdout)
	}
}
