//go:build linux && !wasip2

package proc

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// allSpaces holds the flags of each file of /proc/PID/ns that the tests enter.
var allSpaces = []struct {
	name  string
	flags uintptr
}{
	{"user", cloneNewUser}, {"cgroup", unix.CLONE_NEWCGROUP}, {"ipc", unix.CLONE_NEWIPC}, {"uts", unix.CLONE_NEWUTS},
	{"net", unix.CLONE_NEWNET}, {"pid", cloneNewPID}, {"mnt", cloneNewNS},
}

// startTarget starts a shell in new namespaces of its own, which waits until the
// test ends, and returns its process ID. It skips the test where the user cannot
// make a user namespace.
func startTarget(t *testing.T) int {
	t.Helper()
	return startTargetAs(t, 0)
}

// startTargetAs does it with the user uid in the namespaces.
func startTargetAs(t *testing.T, uid int) int {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	ns := &Namespaces{UIDMap: []IDMap{{uid, os.Geteuid(), 1}}, GIDMap: []IDMap{{0, os.Getegid(), 1}}}
	for _, s := range allSpaces {
		ns.Clone |= s.flags
	}
	p, err := Start("/bin/sh", []string{"sh", "-c", "read x"}, &Attr{Dir: "/", Files: []*os.File{r, os.Stderr, os.Stderr}, Namespaces: ns})
	_ = r.Close()
	if err != nil {
		_ = w.Close()
		t.Skipf("this host allows no user namespace: %v", err)
	}
	t.Cleanup(func() {
		_ = w.Close()
		if _, err := p.Wait(); err != nil {
			t.Error(err)
		}
	})
	return p.Pid
}

// enterOf returns what enters the namespaces names of the process pid.
func enterOf(t *testing.T, pid int, names string) *Enter {
	t.Helper()
	e := &Enter{}
	for _, s := range allSpaces {
		if !strings.Contains(names, s.name) {
			continue
		}
		f, err := os.Open(fmt.Sprintf("/proc/%d/ns/%s", pid, s.name))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		e.Spaces = append(e.Spaces, EnterSpace{File: f, Flags: s.flags})
	}
	return e
}

// runEntered runs the script in ns, through the starter or not, and returns its
// output and its status.
func runEntered(ns *Namespaces, starter, script string) (string, Status, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return "", Status{}, err
	}
	defer r.Close()
	p, err := Start("sh", []string{"sh", "-c", script}, &Attr{
		Dir: "/", Env: []string{"PATH=/nonexistent:/usr/bin:/bin"}, Files: []*os.File{nil, w, os.Stderr}, Namespaces: ns, Starter: starter,
	})
	_ = w.Close()
	if err != nil {
		return "", Status{}, err
	}
	out, err := io.ReadAll(io.LimitReader(r, 1<<20))
	st, werr := p.Wait()
	return string(out), st, errors.Join(err, werr)
}

// starters are the ways to start a child: in this process, and in a starter.
func starters(t *testing.T) map[string]string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{"direct": "", "starter": self}
}

// TestEnter enters the namespaces of a process, and compares them with those of
// the process.
func TestEnter(t *testing.T) {
	pid := startTarget(t)
	for way, starter := range starters(t) {
		for _, names := range []string{"user", "user net", "user mnt", "user uts ipc cgroup", "user cgroup ipc uts net pid mnt"} {
			t.Run(way+"/"+names, func(t *testing.T) {
				var want, script strings.Builder
				for name := range strings.FieldsSeq(names) {
					if name == "pid" {
						// Without Fork, the program itself is not in the
						// PID namespace, and its children are.
						name = "pid_for_children"
					}
					link, err := os.Readlink(fmt.Sprintf("/proc/%d/ns/%s", pid, name))
					if err != nil {
						t.Fatal(err)
					}
					want.WriteString(link + "\n")
					fmt.Fprintf(&script, "readlink /proc/$$/ns/%s; ", name)
				}
				if strings.Contains(names, "pid") {
					// The first child of this shell gets a PID of the
					// namespace. The shell asks for its own links first.
					script.Reset()
					script.WriteString("exec readlink")
					for name := range strings.FieldsSeq(strings.ReplaceAll(names, "pid", "pid_for_children")) {
						script.WriteString(" /proc/self/ns/" + name)
					}
				}
				got, st, err := runEntered(&Namespaces{Enter: enterOf(t, pid, names)}, starter, script.String()+"\nexit 7")
				wantCode := 7
				if strings.Contains(names, "pid") {
					wantCode = 0
				}
				if err != nil || got != want.String() || st.Code != wantCode {
					t.Errorf("got %q, %v, %v, want %q", got, st, err, want.String())
				}
			})
		}
	}
	noChild(t)
}

// TestEnterFork tests that Fork puts the program into the PID namespace, and that
// the test waits for the program itself.
func TestEnterFork(t *testing.T) {
	pid := startTarget(t)
	for way, starter := range starters(t) {
		e := enterOf(t, pid, "user pid")
		e.Fork = true
		got, st, err := runEntered(&Namespaces{Enter: e}, starter, "echo $$ $PPID; kill -TERM $$")
		var in, parent int
		if n, _ := fmt.Sscan(got, &in, &parent); err != nil || n != 2 || in < 2 || in > 100 || parent != 0 || st.Signal != syscall.SIGTERM {
			t.Errorf("%s: got %q, %v, %v, want a small PID, the parent 0 and SIGTERM", way, got, st, err)
		}
	}
	noChild(t)
}

// TestEnterDirs tests the root, the directories and the IDs of the child.
func TestEnterDirs(t *testing.T) {
	pid := startTarget(t)
	open := func(name string) *os.File {
		f, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		return f
	}
	for way, starter := range starters(t) {
		for _, test := range []struct {
			name string
			set  func(ns *Namespaces)
			want string
		}{
			{"none", func(*Namespaces) {}, "/ 0"},
			{"dir", func(ns *Namespaces) { ns.Enter.Dir = open("/usr/bin") }, "/usr/bin 0"},
			{"path", func(ns *Namespaces) { ns.Enter.OpenDir, ns.Enter.DirPath = true, "usr" }, "/usr 0"},
			{"root", func(ns *Namespaces) { ns.Enter.Root = open("/"); ns.Enter.Dir = open("/usr") }, "/usr 0"},
			{"uid", func(ns *Namespaces) { ns.SetUID = true }, "/ 0"},
			// The target has a map of one group, and cannot set the groups.
			{"groups", func(ns *Namespaces) { ns.SetGID, ns.Enter.LooseGroups = true, true }, "/ 0"},
			// A folder of this user belongs to root in the namespace.
			{"owner", func(ns *Namespaces) {
				ns.SetUID, ns.UID = true, 5
				ns.Enter.Owner, ns.Enter.OwnerUID = open(t.TempDir()), true
			}, "/ 0"},
		} {
			ns := &Namespaces{Enter: enterOf(t, pid, "user mnt")}
			test.set(ns)
			got, _, err := runEntered(ns, starter, `echo "$(pwd -P) $(id -u)"`)
			if err != nil || got != test.want+"\n" {
				t.Errorf("%s, %s: got %q, %v, want %q", way, test.name, got, err, test.want)
			}
		}
	}
	noChild(t)
}

// TestEnterCaps tests that KeepCaps gives the program ambient capabilities, unless
// its user is 0, which gets its capabilities from execve.
func TestEnterCaps(t *testing.T) {
	for _, uid := range []int{0, 5} {
		pid := startTargetAs(t, uid)
		for way, starter := range starters(t) {
			ns := &Namespaces{SetUID: true, UID: uid, KeepCaps: true, Enter: enterOf(t, pid, "user")}
			got, _, err := runEntered(ns, starter, "grep CapAmb /proc/self/status")
			got = strings.TrimSpace(strings.TrimPrefix(got, "CapAmb:"))
			if err != nil || got == "" || (strings.Trim(got, "0") != "") != (uid != 0) {
				t.Errorf("%s: the user %d has the ambient capabilities %q, %v", way, uid, got, err)
			}
		}
	}
}

// TestEnterFails tests the step and the errno of a child that fails, and that no
// process stays behind.
func TestEnterFails(t *testing.T) {
	pid := startTarget(t)
	file, err := os.Open("/etc/passwd")
	if err != nil {
		t.Skip(err)
	}
	defer file.Close()
	for way, starter := range starters(t) {
		for _, test := range []struct {
			name  string
			set   func(ns *Namespaces)
			step  NSStep
			errno syscall.Errno
			space int
		}{
			{"no namespace", func(ns *Namespaces) {
				ns.Enter.Spaces = append(ns.Enter.Spaces, EnterSpace{file, unix.CLONE_NEWNET})
			}, NSEnter, syscall.EINVAL, 1},
			{"not allowed", func(ns *Namespaces) { ns.Enter.Spaces = enterOf(t, pid, "net").Spaces }, NSEnter, syscall.EPERM, 0},
			{"root", func(ns *Namespaces) { ns.Enter.Root = file }, NSRootDir, syscall.ENOTDIR, 0},
			{"dir", func(ns *Namespaces) { ns.Enter.Dir = file }, NSWorkDir, syscall.ENOTDIR, 0},
			{"path", func(ns *Namespaces) { ns.Enter.OpenDir, ns.Enter.DirPath = true, "/nonexistent" }, NSDirPath, syscall.ENOENT, 0},
			{"empty path", func(ns *Namespaces) { ns.Enter.OpenDir = true }, NSDirPath, syscall.ENOENT, 0},
			{"cgroup", func(ns *Namespaces) { ns.Enter.Cgroup = file }, NSCgroup, syscall.EBADF, 0},
			// The target has a map of one group, and cannot set the groups.
			{"groups", func(ns *Namespaces) { ns.SetGID = true; ns.Enter.EarlyGroups = true }, NSGroups, syscall.EPERM, 0},
			{"uid", func(ns *Namespaces) { ns.SetUID, ns.UID = true, 5 }, NSUID, syscall.EINVAL, 0},
			{"uid after a fork", func(ns *Namespaces) {
				ns.SetUID, ns.UID = true, 5
				ns.Enter.Spaces = enterOf(t, pid, "user pid").Spaces
				ns.Enter.Fork = true
			}, NSUID, syscall.EINVAL, 0},
		} {
			if test.errno == syscall.EPERM && os.Geteuid() == 0 {
				// The kernel allows root both.
				continue
			}
			ns := &Namespaces{Enter: enterOf(t, pid, "user")}
			test.set(ns)
			_, _, err := runEntered(ns, starter, "echo ran")
			var ne *NSError
			if !errors.As(err, &ne) || ne.Step != test.step || ne.Err != test.errno || ne.Space != test.space {
				t.Errorf("%s, %s: got %v, want %s: %v", way, test.name, err, test.step, test.errno)
			}
		}
		for _, test := range []struct {
			path  string
			errno syscall.Errno
		}{{"hail-no-such-program", syscall.ENOENT}, {"/etc/passwd", syscall.EACCES}, {"/etc/passwd/x", syscall.ENOTDIR}, {"", syscall.ENOENT}} {
			_, err := Start(test.path, []string{"x"}, &Attr{Namespaces: &Namespaces{Enter: enterOf(t, pid, "user")}, Starter: starter})
			if !errors.Is(err, test.errno) {
				t.Errorf("%s: Start(%q) = %v, want %v", way, test.path, err, test.errno)
			}
		}
	}
	noChild(t)
}

// TestEnterScript tests that a file that the kernel refuses runs in /bin/sh, as
// with execvp, and that the child keeps its descriptors and ignored signals.
func TestEnterScript(t *testing.T) {
	pid := startTarget(t)
	script := t.TempDir() + "/script"
	if err := os.WriteFile(script, []byte("echo \"$0 $1\" >&4; kill -USR1 $$; echo lived >&4; [ -e /proc/$$/fd/3 ] || echo closed >&4\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for way, starter := range starters(t) {
		if runtime.Compiler == "gc" && starter == "" {
			// A child without a starter ignores the signal too.
			way += " in Go"
		}
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		p, err := Start(script, []string{"x", "arg"}, &Attr{
			Files: []*os.File{nil, nil, nil, nil, w}, Ignore: []syscall.Signal{syscall.SIGUSR1}, Starter: starter,
			Namespaces: &Namespaces{Enter: enterOf(t, pid, "user")},
		})
		_ = w.Close()
		if err != nil {
			t.Fatalf("%s: %v", way, err)
		}
		got, _ := io.ReadAll(io.LimitReader(r, 1<<16))
		_ = r.Close()
		if st, err := p.Wait(); err != nil || st.Code != 0 || string(got) != script+" arg\nlived\nclosed\n" {
			t.Errorf("%s: got %q, %v, %v", way, got, st, err)
		}
	}
}

// TestSearchPaths tests where a child looks for its program.
func TestSearchPaths(t *testing.T) {
	for _, test := range []struct {
		name   string
		env    []string
		want   []string
		search bool
	}{
		{"", nil, nil, false},
		{"x", nil, []string{"/bin/x", "/usr/bin/x"}, true},
		{"x", []string{"A=1", "PATH=/a::b", "PATH=/c"}, []string{"/a/x", "x", "b/x"}, true},
		{"x", []string{"PATH="}, []string{"x"}, true},
		{"./x", []string{"PATH=/a"}, []string{"./x"}, false},
	} {
		if got, search := searchPaths(test.name, test.env); !slices.Equal(got, test.want) || search != test.search {
			t.Errorf("searchPaths(%q, %q) = %q, %v, want %q, %v", test.name, test.env, got, search, test.want, test.search)
		}
	}
}

// innerEnv makes TestEnterThread the inner half of itself.
const innerEnv = "HAIL_TEST_ENTER"

// TestEnterThread tests the way without a clone, in which a thread of the starter
// enters the namespaces. It needs the rights of root, so the test runs itself as
// root of a user namespace of its own.
func TestEnterThread(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv(innerEnv) == "" {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		p, err := Start(self, []string{self, "-test.run=^TestEnterThread$", "-test.v"}, &Attr{
			Dir: "/", Env: []string{innerEnv + "=1", "PATH=/usr/bin:/bin", "TMPDIR=" + os.TempDir()}, Files: []*os.File{nil, w, w},
			Namespaces: &Namespaces{Clone: cloneNewUser, UIDMap: []IDMap{{0, os.Geteuid(), 1}}, GIDMap: []IDMap{{0, os.Getegid(), 1}}},
		})
		_ = w.Close()
		if err != nil {
			t.Skipf("this host allows no user namespace: %v", err)
		}
		out, _ := io.ReadAll(io.LimitReader(r, 1<<20))
		if bytes.Contains(out, []byte("--- SKIP: TestEnterThread")) {
			_, _ = p.Wait()
			t.Skipf("the inner test skipped:\n%s", out)
		}
		if st, err := p.Wait(); err != nil || st.Code != 0 || !bytes.Contains(out, []byte("--- PASS: TestEnterThread")) {
			t.Errorf("%v, %v\n%s", st, err, out)
		}
		return
	}
	// The target has namespaces of this user namespace.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	target, err := Start("/bin/sh", []string{"sh", "-c", "read x"}, &Attr{Files: []*os.File{r, w, os.Stderr}, Namespaces: &Namespaces{Clone: unix.CLONE_NEWNET | cloneNewNS | unix.CLONE_NEWUTS | cloneNewPID}})
	if errors.Is(err, syscall.EPERM) {
		// Ubuntu gives a user namespace no rights through AppArmor.
		t.Skipf("this host gives a user namespace no rights: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = syscall.Kill(target.Pid, syscall.SIGKILL)
		_, _ = target.Wait()
	}()
	e := enterOf(t, target.Pid, "net uts pid mnt")
	if e.alone() {
		t.Fatal("this child needs a clone")
	}
	want := ""
	for _, name := range []string{"net", "mnt", "pid_for_children"} {
		link, err := os.Readlink(fmt.Sprintf("/proc/%d/ns/%s", target.Pid, name))
		if err != nil {
			t.Fatal(err)
		}
		want += link + "\n"
	}
	for range 20 {
		got, st, err := runEntered(&Namespaces{Enter: e}, self, "exec readlink /proc/self/ns/net /proc/self/ns/mnt /proc/self/ns/pid_for_children")
		if err != nil || got != want || st.Code != 0 {
			t.Fatalf("got %q, %v, %v, want %q", got, st, err, want)
		}
	}
	// A step that fails after the namespaces changed.
	_, _, err = runEntered(&Namespaces{SetUID: true, UID: 5, Enter: e}, self, "true")
	var ne *NSError
	if !errors.As(err, &ne) || ne.Step != NSUID {
		t.Errorf("got %v, want the step %s", err, NSUID)
	}
}

// TestEnterLoad starts many children in this process while other goroutines
// allocate, collect and start children, so that a child that needs a lock of the
// runtime hangs or fails here.
func TestEnterLoad(t *testing.T) {
	if runtime.Compiler != "gc" {
		t.Skip("a build by TinyGo starts every child this way")
	}
	pid := startTarget(t)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			keep := make([][]byte, 256)
			for n := 0; ; n++ {
				select {
				case <-stop:
					return
				default:
				}
				keep[n%len(keep)] = make([]byte, 1024+n%8192)
				if i == 0 && n%1000 == 0 {
					runtime.GC()
				}
			}
		})
	}
	// The watch covers one child, and the time of all of them has a bound of its
	// own, so that a slow host only runs fewer.
	timer := time.AfterFunc(time.Minute, func() { panic("a child hangs") })
	begin := time.Now()
	for n := range 200 {
		if n > 20 && time.Since(begin) > 5*time.Second {
			break
		}
		timer.Reset(time.Minute)
		if _, st, err := runEntered(&Namespaces{Enter: enterOf(t, pid, "user net")}, "", "exit 7"); err != nil || st.Code != 7 {
			t.Errorf("child %d: %v, %v", n, st, err)
			break
		}
	}
	timer.Stop()
	close(stop)
	wg.Wait()
	noChild(t)
}

// noChild makes sure that the test left no child but the target.
func noChild(t *testing.T) {
	t.Helper()
	for {
		pid, err := syscall.Wait4(-1, nil, syscall.WNOHANG, nil)
		if pid <= 0 {
			if pid == 0 || errors.Is(err, syscall.ECHILD) {
				return
			}
			t.Fatal(err)
		}
		t.Errorf("the child %d stayed behind", pid)
	}
}

// TestChildIsNosplit makes sure that every function that runs in the child is
// marked nosplit, and calls only such functions and system calls. The linker then
// proves that the stack of the child is large enough. Without the mark, a function
// can enter the scheduler of Go in the child, which hangs.
func TestChildIsNosplit(t *testing.T) {
	fset := token.NewFileSet()
	funcs := map[string]*ast.FuncDecl{}
	for _, name := range []string{"spawn_linux.go", "ns_enter_linux.go"} {
		f, err := parser.ParseFile(fset, name, nil, parser.ParseComments)
		if err != nil {
			t.Skip(err)
		}
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok {
				funcs[fn.Name.Name] = fn
			}
		}
	}
	allowed := map[string]bool{
		"RawSyscall6": true, "Pointer": true, "uintptr": true, "int": true, "int32": true, "uint32": true, "byte": true,
		"len": true, "max": true, "Sizeof": true, "Errno": true, "sigset": true,
	}
	seen := map[string]bool{}
	var walk func(name string)
	walk = func(name string) {
		if seen[name] {
			return
		}
		seen[name] = true
		fn := funcs[name]
		if fn.Doc == nil || !strings.Contains(docText(fn.Doc), "//go:nosplit\n") || !strings.Contains(docText(fn.Doc), "//go:norace\n") {
			t.Errorf("%s runs in the child without the marks nosplit and norace", name)
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				called := ""
				switch f := n.Fun.(type) {
				case *ast.Ident:
					called = f.Name
				case *ast.SelectorExpr:
					called = f.Sel.Name
				}
				if funcs[called] != nil {
					walk(called)
				} else if !allowed[called] {
					t.Errorf("%s: %s calls %q in the child", fset.Position(n.Pos()), name, called)
				}
			case *ast.GoStmt, *ast.DeferStmt, *ast.FuncLit:
				t.Errorf("%s: %s uses the runtime in the child", fset.Position(n.Pos()), name)
			}
			return true
		})
	}
	walk("run")
	walk("sigprocmask")
	if len(seen) < 15 {
		t.Errorf("the walk found only %d functions", len(seen))
	}
}

// docText returns the comment with its directives, which Text leaves out.
func docText(g *ast.CommentGroup) string {
	var b strings.Builder
	for _, c := range g.List {
		b.WriteString(c.Text + "\n")
	}
	return b.String()
}
