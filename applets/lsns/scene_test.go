package lsns

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/goccy/go-yaml"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// flags of clone(2) for the kinds of namespaces.
var cloneFlags = map[string]int{
	"mnt": 0x20000, "net": 0x40000000, "pid": 0x20000000, "uts": 0x4000000, "ipc": 0x8000000, "user": 0x10000000, "cgroup": 0x2000000, "time": 0x80,
}

// The numbers in place of an owner or a parent that the kernel does not show,
// and of one for which it lacks the call.
const (
	hidden = -int64(syscall.EPERM)
	noCall = -25
)

// largeUID is a user ID that an int of a 32-bit system holds as a negative
// number.
var largeUID uint32 = 4000000000

// testNS is a namespace of a scene. netID is the number of a namespace of the
// network, or -1.
type testNS struct {
	kind          string
	owner, parent int64
	uid, netID    int
}

// text returns the text of the file that stands for the namespace id. The
// library testdata/shim.c reads it too.
func (n testNS) text(id int64) string {
	return fmt.Sprintf("namespace %d %d %d %d %d %d\n", cloneFlags[n.kind], id, n.owner, n.parent, n.uid, n.netID)
}

// testProc is a process of a scene. comm is its name, and cmd its command line
// with a space between the arguments. socks holds the namespace of each of its
// sockets.
type testProc struct {
	pid, ppid, uid int
	comm, cmd      string
	ns, socks      []int64
}

// testMount is a mount that keeps the namespace ns. at is as mountinfo writes
// it.
type testMount struct {
	ns int64
	at string
}

// scene is a system.
type scene struct {
	ns     map[int64]testNS
	procs  []testProc
	mounts []testMount
	passwd string
}

// The namespaces that the scenes main and sockets share.
const (
	rootNet = 4026531833 + iota
	rootTime
	rootCgroup
	rootPID
	rootUser
	rootUTS
	rootIPC
	_
	rootMnt
)

// mainScene returns a system with a container and three mounts of namespaces.
func mainScene() *scene {
	box := []int64{4026532000, 4026532001, 4026532002, 4026532003, rootUTS, rootIPC, rootCgroup, rootTime}
	all := []int64{rootNet, rootTime, rootCgroup, rootPID, rootUser, rootUTS, rootIPC, rootMnt}
	return &scene{
		ns: map[int64]testNS{
			rootNet: {"net", rootUser, hidden, 0, -1}, rootTime: {"time", rootUser, hidden, 0, -1}, rootCgroup: {"cgroup", rootUser, hidden, 0, -1},
			rootPID: {"pid", rootUser, hidden, 0, -1}, rootUser: {"user", hidden, hidden, 0, -1}, rootUTS: {"uts", rootUser, hidden, 0, -1},
			rootIPC: {"ipc", rootUser, hidden, 0, -1}, rootMnt: {"mnt", rootUser, hidden, 0, -1},
			4026532000: {"user", rootUser, rootUser, 1000, -1}, 4026532001: {"mnt", 4026532000, hidden, 0, -1},
			4026532002: {"pid", 4026532000, rootPID, 0, -1}, 4026532003: {"net", 4026532000, hidden, 0, 7},
			4026532004: {"net", rootUser, hidden, 0, 3}, 4026532005: {"uts", 4026532000, hidden, 0, -1},
		},
		procs: []testProc{
			{pid: 1, cmd: "/sbin/init splash", ns: all},
			{pid: 2, comm: "kthreadd", ns: all},
			{pid: 10, ppid: 1, uid: 1000, cmd: "/usr/bin/daemon --with a long set of arguments that goes on for some time", ns: all},
			{pid: 20, ppid: 10, uid: 1000, cmd: "sh -c box", ns: box},
			{pid: 21, ppid: 20, uid: 1234, cmd: "sleep 100", ns: box},
			{pid: 22, ppid: 20, uid: 1000, cmd: "top", ns: box},
		},
		mounts: []testMount{{4026532004, "/run/ns/blue"}, {4026532004, "/run/ns/green"}, {4026532005, "/run/ns/host"}, {4026532003, "/run/ns/two"}, {4026532003, "/run/ns/two"}},
		passwd: "root:x:0:0::/root:/bin/sh\nalice:x:1000:1000::/home/alice:/bin/sh\n",
	}
}

// scenes returns the systems of the cases. A case names one before its command
// line, as in "sockets: lsns -t net".
func scenes() map[string]*scene {
	// A system with namespaces that only a socket or a mount keeps, and with
	// some that nothing but another namespace names.
	sockets := mainScene()
	maps.Copy(sockets.ns, map[int64]testNS{
		4026533000: {"user", 4026532000, 4026532000, 1000, -1}, 4026533001: {"user", 4026533000, 4026533000, 1234, -1}, 4026533002: {"user", 4026533001, 4026533001, 1234, -1},
		4026533010: {"net", 4026533000, hidden, 0, -1}, 4026533011: {"net", 4026533002, hidden, 0, 5}, 4026533012: {"pid", 4026533001, 4026533013, 0, -1},
		4026533013: {"pid", 4026533001, 4026532002, 0, -1}, 4026533014: {"net", rootUser, hidden, 0, 2}, 4026533015: {"user", rootUser, rootUser, 1000, -1},
	})
	sockets.procs = append(sockets.procs,
		testProc{pid: 30, ppid: 2, uid: 1234, comm: "nocmd", ns: []int64{4026533001, rootMnt, 4026533012, rootNet, rootUTS, rootIPC, rootCgroup, rootTime}, socks: []int64{4026533010, 4026533011, 4026533011, rootNet}},
		testProc{pid: 31, ppid: 999, cmd: "orphan", ns: []int64{rootNet}, socks: []int64{4026533014}},
		testProc{pid: 32, ppid: 31, uid: 1000, cmd: "two", socks: []int64{4026533014}})
	sockets.mounts = append(sockets.mounts, testMount{4026533015, "/run/ns/user"}, testMount{4026533014, "/run/ns/sock"}, testMount{4026533013, `/run/ns/pid\040x`})

	// Numbers of namespaces that do not follow the order of the trees, a
	// parent with a higher number than its child, and strange command lines.
	order := &scene{
		ns: map[int64]testNS{
			5: {"uts", 10, hidden, 0, -1}, 10: {"user", hidden, hidden, 0, -1}, 11: {"pid", hidden, hidden, 0, -1}, 12: {"mnt", 10, hidden, 0, -1},
			20: {"user", 10, 10, 1000, -1}, 21: {"pid", 20, 11, 0, -1}, 22: {"pid", 20, 23, 0, -1}, 23: {"pid", 20, 24, 0, -1}, 24: {"pid", 30, 11, 0, -1},
			30: {"user", 20, 20, 1001, -1}, 31: {"user", 30, 30, 1002, -1}, 32: {"net", 31, hidden, 0, -1}, 40: {"user", 20, 20, 7, -1}, 41: {"uts", 40, hidden, 0, -1},
			70: {"net", 71, hidden, 0, 9}, 71: {"user", 72, 72, 5, -1}, 72: {"user", 10, 10, 5, -1}, 80: {"pid", 81, 82, 0, -1}, 81: {"user", 10, 10, 3, -1}, 82: {"pid", 81, 11, 0, -1},
		},
		procs: []testProc{
			{pid: 5, ppid: 9, cmd: "/bin/child -x", ns: []int64{10, 11, 12}},
			{pid: 9, ppid: 5000, comm: "par ent)", ns: []int64{10, 11, 12}},
			{pid: 100, ppid: 7, comm: "zombie", socks: []int64{70}},
			{pid: 101, ppid: 9, cmd: "tab\there new\nline esc\x1b[31m uni\u00e9 \\x41 back\\slash", ns: []int64{12, 80}},
			{pid: 102, ppid: 101, uid: int(largeUID), cmd: strings.Repeat("a", 300) + " end", ns: []int64{12}},
			{pid: 103, ppid: 102, cmd: strings.Repeat("x", 9000) + " y", ns: []int64{12}},
		},
		mounts: []testMount{{21, "/run/ns/p"}, {32, "/run/ns/n"}, {41, "/run/ns/uts"}, {22, "/run/ns/p2"}},
		passwd: "root:x:0:0::/root:/bin/sh\n",
	}

	// Wide characters.
	wide := &scene{
		ns: map[int64]testNS{10: {"user", hidden, hidden, 0, -1}, 12: {"mnt", 10, hidden, 0, -1}, 13: {"net", 10, hidden, 0, 5}},
		procs: []testProc{
			{pid: 5, cmd: "日本語テキスト command", ns: []int64{10, 12}},
			{pid: 9, ppid: 5, cmd: "x日本語 a\tb\\x41 é long enough to cut", ns: []int64{12}},
			{pid: 10, ppid: 9, cmd: "x日本語 a\tb\\x41 é long enough to cut", ns: []int64{12}},
		},
		mounts: []testMount{{13, "/run/ns/日本"}, {13, `/run/ns/a\040b`}, {13, "/run/ns/c,d"}},
		passwd: "root:x:0:0::/root:/bin/sh\n",
	}

	// An owner that comes after its namespace, for the trees by parent.
	above := &scene{
		ns: map[int64]testNS{
			40: {"uts", 300, hidden, 0, -1}, 50: {"pid", hidden, hidden, 0, -1}, 60: {"pid", 100, 50, 0, -1}, 70: {"pid", 300, 60, 0, -1},
			100: {"user", hidden, hidden, 0, -1}, 300: {"user", 100, 100, 0, -1},
		},
		procs:  []testProc{{pid: 5, cmd: "x", ns: []int64{50, 100}}, {pid: 6, ppid: 5, cmd: "y", ns: []int64{300, 60}}},
		mounts: []testMount{{70, "/run/ns/a"}, {40, "/run/ns/u"}},
	}

	// Processes with namespaces that others do not have, for the tree by
	// process, and namespaces that only others below them name.
	nested := func(mounts ...testMount) *scene {
		return &scene{
			ns: map[int64]testNS{
				100: {"user", hidden, hidden, 0, -1}, 200: {"user", 100, 100, 0, -1}, 300: {"user", 200, 200, 0, -1}, 400: {"user", 300, 300, 0, -1},
				10: {"pid", 100, hidden, 0, -1}, 20: {"pid", 100, 10, 0, -1}, 30: {"pid", 100, 20, 0, -1}, 40: {"pid", 400, 30, 0, -1},
				500: {"net", 400, hidden, 0, -1}, 501: {"net", 100, hidden, 0, -1}, 502: {"uts", 100, hidden, 0, -1},
			},
			procs: []testProc{
				{pid: 1, cmd: "one", ns: []int64{100, 10}}, {pid: 5, ppid: 1, cmd: "five", ns: []int64{300, 30, 501}}, {pid: 6, ppid: 1, cmd: "six", ns: []int64{300, 30, 502}},
				{pid: 7, ppid: 6, cmd: "seven", ns: []int64{300, 30, 500}},
			},
			mounts: mounts, passwd: "root:x:0:0::/root:/bin/sh\n",
		}
	}
	socket := nested()
	socket.procs[1].socks = []int64{500}

	return map[string]*scene{
		"nested": nested(), "nested mount": nested(testMount{40, "/run/ns/p"}), "nested socket": socket,
		"": mainScene(), "sockets": sockets, "order": order, "wide": wide, "above": above,
		// A kernel without the call for the owner.
		"old": {ns: map[int64]testNS{61: {"cgroup", noCall, hidden, 0, -1}}, procs: []testProc{{pid: 5, cmd: "x", ns: []int64{61}}}},
	}
}

// files returns the files of s, for the library in place of the kernel. A name
// with a slash at its end is a link.
func (s *scene) files() map[string]string {
	files := map[string]string{"etc/passwd": s.passwd, "etc/nsswitch.conf": "passwd: files\n", "run/keep": "", "proc/self/": "5"}
	if len(s.procs) > 0 {
		files["proc/self/"] = strconv.Itoa(s.procs[0].pid)
	}
	for id, n := range s.ns {
		files[fmt.Sprintf("proc/.ns/%d", id)] = n.text(id)
	}
	for _, p := range s.procs {
		dir := fmt.Sprintf("proc/%d/", p.pid)
		files[dir+"stat"] = fmt.Sprintf("%d (%s) S %d 0 0 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 0 0 0\n", p.pid, p.comm, p.ppid)
		files[dir+"comm"], files[dir+"cmdline"] = p.comm+"\n", ""
		if p.cmd != "" {
			files[dir+"cmdline"] = strings.ReplaceAll(p.cmd, " ", "\x00") + "\x00"
		}
		files[dir+".uid"] = strconv.FormatUint(uint64(uint32(p.uid)), 10)
		files[dir+"fd/0"], files[dir+"ns/keep"] = "", ""
		for _, id := range p.ns {
			files[dir+"ns/"+s.ns[id].kind] = s.ns[id].text(id)
		}
		for i, id := range p.socks {
			files[fmt.Sprintf("%sfd/%d", dir, i+3)] = fmt.Sprintf("socket %d\n", id)
		}
	}
	info := "21 20 0:20 / /proc rw - proc proc rw\n"
	for i, m := range s.mounts {
		info += fmt.Sprintf("%d 20 0:4 %s:[%d] %s rw shared:1 - nsfs nsfs rw\n", 30+i, s.ns[m.ns].kind, m.ns, m.at)
		files[unescape(m.at)[1:]] = s.ns[m.ns].text(m.ns)
	}
	files["proc/"+files["proc/self/"]+"/mountinfo"] = info
	return files
}

// memory returns the files of s in memory, with the links and the owners of the
// kernel.
func (s *scene) memory(t testing.TB) *vfs.Mem {
	t.Helper()
	files := s.files()
	for _, name := range slices.Collect(maps.Keys(files)) {
		dir, base := path.Split(name)
		switch text := files[name]; {
		case strings.HasSuffix(dir, "/ns/") && strings.HasPrefix(name, "proc/") && base != "keep":
			var id int64
			_, _ = fmt.Sscanf(text, "namespace %d %d", new(int), &id)
			link := fmt.Sprintf("%s:[%d]", base, id)
			delete(files, name)
			files[name+"/"], files[dir+link] = link, text
		case strings.HasPrefix(text, "socket "):
			delete(files, name)
			files[name+"/"] = "socket:[1]"
		}
	}
	mem := vfs.NewMemAs(0, 0, nil)
	made := map[string]bool{".": true}
	var mkdir func(dir string)
	mkdir = func(dir string) {
		if made[dir] {
			return
		}
		mkdir(path.Dir(dir))
		made[dir] = true
		if err := mem.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		link, ok := strings.CutSuffix(name, "/")
		mkdir(path.Dir(link))
		if ok {
			if err := mem.Symlink(files[name], link); err != nil {
				t.Fatal(err)
			}
			continue
		}
		f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(files[name]))
		_ = f.Close()
	}
	for _, p := range s.procs {
		if err := mem.Chown(fmt.Sprintf("proc/%d", p.pid), p.uid, 0); err != nil {
			t.Fatal(err)
		}
	}
	return mem
}

// fakeNamespaces is the part Namespaces of a scene.
type fakeNamespaces struct{ *scene }

func (s fakeNamespaces) Namespace(f any) (*applet.Namespace, error) {
	b, err := io.ReadAll(f.(io.Reader))
	if err != nil {
		return nil, err
	}
	var id int64
	if _, err := fmt.Sscanf(string(b), "namespace %d %d", new(int), &id); err != nil {
		return nil, err
	}
	return s.describe(id, 8)
}

func (s fakeNamespaces) SocketNamespace(pid, fd int) (*applet.Namespace, error) {
	for _, p := range s.procs {
		if p.pid == pid && fd-3 < len(p.socks) {
			return s.describe(p.socks[fd-3], 8)
		}
	}
	return nil, syscall.EPERM
}

// describe describes the namespace id and no more than depth above it.
func (s fakeNamespaces) describe(id int64, depth int) (*applet.Namespace, error) {
	switch {
	case id == noCall:
		return nil, &applet.NamespaceCallError{Name: "NS_GET_USERNS"}
	case id < 0, depth == 0:
		return nil, nil
	}
	n := s.ns[id]
	d := &applet.Namespace{Kind: applet.NamespaceKind(slices.Index(kinds[:], n.kind)), ID: uint64(id), UID: n.uid, NetID: int32(n.netID)}
	var err error
	if d.Owner, err = s.describe(n.owner, depth-1); err != nil {
		return nil, err
	}
	d.Parent, err = s.describe(n.parent, depth-1)
	return d, err
}

// answer is what a run wrote, and its status.
type answer struct {
	Run    string   `yaml:"run"`
	Stdout []string `yaml:"stdout,omitempty"`
	Stderr []string `yaml:"stderr,omitempty"`
	Status int      `yaml:"status"`
}

// newAnswer returns the answer to the case run.
func newAnswer(run, stdout, stderr string, status int) answer {
	a := answer{Run: run, Status: status}
	for l := range strings.Lines(stdout) {
		a.Stdout = append(a.Stdout, strings.TrimSuffix(l, "\n"))
	}
	for l := range strings.Lines(stderr) {
		a.Stderr = append(a.Stderr, strings.TrimSuffix(l, "\n"))
	}
	return a
}

// split returns the system, the variables and the command line of a case. The
// variable HAIL_COLS holds the width of a terminal.
func split(run string) (s *scene, env, args []string) {
	name, rest, ok := strings.Cut(run, ": ")
	if !ok {
		name, rest = "", run
	}
	args = strings.Fields(rest)
	n := slices.Index(args, "lsns")
	return scenes()[name], args[:n], args[n:]
}

// runScene runs lsns on s.
func runScene(t testing.TB, s *scene, env, args []string) (stdout, stderr string, status int) {
	t.Helper()
	var out, errs bytes.Buffer
	mem := s.memory(t)
	inv := &applet.Invocation{
		Args: args, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errs,
		FS: mem, Dir: "/", Env: append(applet.Environ{"LC_ALL=C.UTF-8"}, env...),
		Host: applet.Host{Namespaces: fakeNamespaces{s}, Procs: &applet.FileProcs{FS: mem}, Users: &applet.FileUsers{FS: mem}},
	}
	if cols, err := strconv.ParseUint(inv.Env.Get("HAIL_COLS"), 10, 16); err == nil {
		inv.Host.Terms = applettest.NewTerms(applet.WinSize{Rows: 24, Cols: uint16(cols)}, &out)
	}
	st := Lsns.Run(context.Background(), inv).Status
	return out.String(), errs.String(), st
}

// readYAML reads a file of testdata.
func readYAML(t testing.TB, name string, to any) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.UnmarshalWithOptions(b, to, yaml.Strict()); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

// compare compares two answers.
func compare(t *testing.T, got, want answer) {
	t.Helper()
	if !slices.Equal(got.Stdout, want.Stdout) || !slices.Equal(got.Stderr, want.Stderr) || got.Status != want.Status {
		t.Errorf("%s\ngot status %d:\n%s\nwant status %d:\n%s", got.Run, got.Status, strings.Join(append(got.Stdout, got.Stderr...), "\n"),
			want.Status, strings.Join(append(want.Stdout, want.Stderr...), "\n"))
	}
}

// TestGolden runs the command lines of testdata/cases.yaml, and compares the
// answers with those of lsns of util-linux 2.42.4 in testdata/golden.yaml.
// TestRecord writes that file.
func TestGolden(t *testing.T) {
	var runs []string
	readYAML(t, "cases.yaml", &runs)
	var answers []answer
	readYAML(t, "golden.yaml", &answers)
	want := make(map[string]answer)
	for _, a := range answers {
		want[a.Run] = a
	}
	for _, run := range runs {
		w, ok := want[run]
		if !ok {
			t.Errorf("%s: no answer in golden.yaml. Record it again", run)
			continue
		}
		s, env, args := split(run)
		stdout, stderr, st := runScene(t, s, env, args)
		compare(t, newAnswer(run, stdout, stderr, st), w)
	}
}

// TestLoop reads namespaces and processes that are above themselves, which the
// kernel never makes. The reference ends with a signal there.
func TestLoop(t *testing.T) {
	s := &scene{
		ns: map[int64]testNS{
			50: {"user", 51, 51, 0, -1}, 51: {"user", 52, 52, 0, -1}, 52: {"user", 50, 50, 0, -1}, 53: {"user", 53, 53, 0, -1},
			60: {"mnt", 50, hidden, 0, -1},
		},
		procs: []testProc{
			{pid: 5, ppid: 6, cmd: "five", ns: []int64{50, 60}}, {pid: 6, ppid: 7, cmd: "six", ns: []int64{51, 60}}, {pid: 7, ppid: 5, cmd: "seven", ns: []int64{52, 60}},
			{pid: 8, ppid: 8, cmd: "eight", ns: []int64{53, 60}},
		},
	}
	for args, want := range map[string]int{"-n": 5, "-nTowner": 5, "-nTparent": 5, "-n 60": 4, "-J -Towner": -1} {
		stdout, stderr, st := runScene(t, s, nil, append([]string{"lsns"}, strings.Fields(args)...))
		if n := strings.Count(stdout, "\n"); stderr != "" || st != 0 || want >= 0 && n != want {
			t.Errorf("lsns %s: got status %d, %q\n%s\nwant %d lines", args, st, stderr, stdout, want)
		}
	}
}

// TestMountsJSON checks that JSON holds every mount of a namespace. The
// reference writes only the first one.
func TestMountsJSON(t *testing.T) {
	stdout, stderr, st := runScene(t, mainScene(), []string{"LIBSMARTCOLS_JSON=lines"}, strings.Fields("lsns -J -t net -P -o NS,NSFS"))
	const want = `{"ns":4026532004,"nsfs":"/run/ns/blue,/run/ns/green"}` + "\n"
	if stdout != want || stderr != "" || st != 0 {
		t.Errorf("got status %d, %q\n%s\nwant\n%s", st, stderr, stdout, want)
	}
}

// TestHiddenMount reads a mount that is under another one, so that its path
// names another namespace.
func TestHiddenMount(t *testing.T) {
	s := mainScene()
	s.mounts = []testMount{{4026532004, "/run/ns/x"}, {4026532005, "/run/ns/x"}}
	stdout, stderr, st := runScene(t, s, nil, strings.Fields("lsns -n -P -o TYPE,NS,NSFS"))
	if want := "uts   4026532005 /run/ns/x\n"; stdout != want || stderr != "" || st != 0 {
		t.Errorf("got status %d, %q, %q, want %q", st, stdout, stderr, want)
	}
}

// TestFilterProcesses filters the processes of one namespace. The reference
// ends there with a message, because it does not set the values for a filter.
func TestFilterProcesses(t *testing.T) {
	for args, want := range map[string]string{
		"-n -r -o PID,COMMAND -Q PPID==20":          "21 sleep\\x20100\n22 top\n",
		"-n -r -Tprocess -o PID -Q PID!=21":         "20\n22\n",
		"-n -r -o PID -Q COMMAND=='top'||USER=='x'": "22\n",
		"-n -r -o PID -Q PID>99":                    "",
	} {
		stdout, stderr, st := runScene(t, mainScene(), nil, append([]string{"lsns", "4026532000"}, strings.Fields(args)...))
		if stdout != want || stderr != "" || st != 0 {
			t.Errorf("lsns %s: got status %d, %q, %q, want %q", args, st, stdout, stderr, want)
		}
	}
	stdout, stderr, st := runScene(t, mainScene(), nil, strings.Fields("lsns 4026532000 -Q COMMAND==5"))
	if want := "lsns: failed to apply filter: Invalid argument\n"; stdout != "" || stderr != want || st != 1 {
		t.Errorf("got status %d, %q, %q, want %q", st, stdout, stderr, want)
	}
}

// TestLeftOut checks the messages for what lsns does not do.
func TestLeftOut(t *testing.T) {
	var out, errs bytes.Buffer
	inv := &applet.Invocation{Args: []string{"lsns"}, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errs, FS: vfs.NewMem(), Dir: "/"}
	st := Lsns.Run(context.Background(), inv).Status
	if want := "lsns: cannot list the namespaces: " + errors.ErrUnsupported.Error(); out.Len() > 0 || !strings.HasPrefix(errs.String(), want) || st != 1 {
		t.Errorf("got status %d, %q, %q, want %q", st, out.String(), errs.String(), want)
	}
}

// TestColumns checks the list of the columns.
func TestColumns(t *testing.T) {
	stdout, stderr, st := runScene(t, mainScene(), nil, []string{"lsns", "-H"})
	lines := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
	if stderr != "" || st != 0 || len(lines) != len(columns) {
		t.Fatalf("got status %d, %q\n%s", st, stderr, stdout)
	}
	for i, l := range lines {
		f := strings.Fields(l)
		if len(f) < 3 || f[0] != columns[i].Name || f[1] != "<integer>" && f[1] != "<string>" {
			t.Errorf("got the line %q", l)
		}
	}
}

// TestSystem runs lsns on the system itself.
func TestSystem(t *testing.T) {
	var out, errs bytes.Buffer
	inv := &applet.Invocation{
		Args: []string{"lsns", "-t", "user"}, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errs,
		FS: vfs.OS(), Dir: "/", Env: applet.Environ{"LC_ALL=C"}, Host: applet.SystemHost(),
	}
	st := Lsns.Run(context.Background(), inv).Status
	if inv.Host.Namespaces == nil {
		if st != 1 || out.Len() > 0 || !strings.Contains(errs.String(), "unsupported") {
			t.Errorf("got status %d, %q, %q", st, out.String(), errs.String())
		}
		return
	}
	if st != 0 || errs.Len() > 0 || !strings.HasPrefix(out.String(), "        NS TYPE  NPROCS") && !strings.HasPrefix(strings.TrimSpace(out.String()), "NS TYPE") {
		t.Errorf("got status %d, %q\n%s", st, errs.String(), out.String())
	}
}
