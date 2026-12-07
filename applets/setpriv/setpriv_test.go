package setpriv

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"

	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/wrap/wraptest"
	"github.com/xo/hail/applets/truefalse"
	"github.com/xo/hail/applets/unshare"
)

// runner runs the programs of the cases as a user that is not root.
var runner = wraptest.User{Programs: applettest.Programs{"true": truefalse.True, "false": truefalse.False}}

// TestGolden runs the cases of setpriv and compares the answers with
// setpriv of util-linux.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Setpriv, "setpriv", runner)
}

// fakePrivs gives fixed privileges.
type fakePrivs applet.Privs

func (f fakePrivs) Privs() (applet.Privs, error) {
	return applet.Privs(f), nil
}

// sample is the privileges of a normal user, as setpriv -ddd printed
// them on a host with Linux 6.18.
var sample = fakePrivs{
	UID: 1000, EUID: 1000, SUID: 1000, GID: 1000, EGID: 1000, SGID: 1000,
	Groups: []int{941, 998, 1000}, Inheritable: 1 << 35, Bounding: 1<<41 - 1,
	Pdeathsig: 1, LastCap: 40,
}

// allCaps is the bounding set of sample, as setpriv writes it.
const allCaps = "chown,dac_override,dac_read_search,fowner,fsetid,kill,setgid,setuid," +
	"setpcap,linux_immutable,net_bind_service,net_broadcast,net_admin,net_raw,ipc_lock," +
	"ipc_owner,sys_module,sys_rawio,sys_chroot,sys_ptrace,sys_pacct,sys_admin,sys_boot," +
	"sys_nice,sys_resource,sys_time,sys_tty_config,mknod,lease,audit_write,audit_control," +
	"setfcap,mac_override,mac_admin,syslog,wake_alarm,block_suspend,audit_read,perfmon,bpf," +
	"checkpoint_restore"

// invoke runs setpriv with args on the host h and the runner r, and
// returns the status and the output.
func invoke(t *testing.T, h applet.Host, r applet.Runner, whole bool, env []string, args ...string) (int, string, string) {
	t.Helper()
	var out, errs bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"setpriv"}, args...), Stdout: &out, Stderr: &errs,
		Env: append(applet.Environ{"LC_ALL=C"}, env...), FS: h.Procs.(*applet.FileProcs).FS, Dir: "/",
		Host: h, Runner: r, Whole: whole,
	}
	res := Setpriv.Run(context.Background(), inv)
	return res.Status, out.String(), errs.String()
}

// fakeHost returns a host with the privileges p and a file system in
// memory that holds the files of files.
func fakeHost(t *testing.T, p applet.Privileges, files map[string]string) applet.Host {
	t.Helper()
	mem := vfs.NewMem()
	for name, data := range files {
		dir := ""
		for _, part := range strings.Split(strings.Trim(path.Dir(name), "/"), "/") {
			dir = path.Join(dir, part)
			_ = mem.Mkdir(dir, 0o755)
		}
		f, err := mem.OpenFile(strings.TrimPrefix(name, "/"), vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(data))
		_ = f.Close()
	}
	return applet.Host{
		Users: &applet.FileUsers{FS: mem, Process: &applet.IDs{UID: 1000, EUID: 1000, GID: 1000, EGID: 1000}},
		Procs: &applet.FileProcs{FS: mem},
		Privs: p,
	}
}

// TestDump prints the privileges of a fake host.
func TestDump(t *testing.T) {
	h := fakeHost(t, sample, nil)
	base := "uid: 1000\neuid: 1000\n%sgid: 1000\negid: 1000\n%sSupplementary groups: 941,998,1000\nno_new_privs: 0\n"
	tail := "Inheritable capabilities: wake_alarm\nAmbient capabilities: [none]\n" +
		"Capability bounding set: " + allCaps + "\nSecurebits: [none]\nParent death signal: %s\n"
	caps := "Effective capabilities: [none]\nPermitted capabilities: [none]\n"
	tests := []struct {
		args  []string
		whole bool
		want  string
	}{
		{[]string{"-d"}, false, fmt.Sprintf(base, "", "") + fmt.Sprintf(tail, "[none]")},
		{[]string{"-d"}, true, fmt.Sprintf(base, "", "") + fmt.Sprintf(tail, "HUP")},
		{[]string{"-dd"}, false, fmt.Sprintf(base, "", "") + caps + fmt.Sprintf(tail, "[none]")},
		{[]string{"--dump", "-dd"}, false, fmt.Sprintf(base, "suid: 1000\n", "sgid: 1000\n") + caps + fmt.Sprintf(tail, "[none]")},
	}
	for _, test := range tests {
		st, out, errs := invoke(t, h, nil, test.whole, nil, test.args...)
		if st != 0 || out != test.want || errs != "" {
			t.Errorf("%q: got %d, %q, %q; want %q", test.args, st, out, errs, test.want)
		}
	}
	odd := sample
	odd.Groups, odd.NoNewPrivs, odd.Securebits, odd.NoAmbient, odd.Pdeathsig = nil, true, 0x2f|0x100, true, 35
	odd.Effective, odd.LastCap = 1<<41|1, 41
	h = fakeHost(t, odd, map[string]string{"/sys/fs/selinux/enforce": "1", "/proc/self/attr/current": "unconfined\n"})
	_, out, _ := invoke(t, h, nil, true, nil, "-dd")
	for _, want := range []string{
		"Supplementary groups: [none]\nno_new_privs: 1\n",
		"Effective capabilities: chown,<0x29>\n",
		"Ambient capabilities: [unsupported]\n",
		"Securebits: noroot,noroot_locked,no_setuid_fixup,no_setuid_fixup_locked,keep_caps_locked,0x100\n",
		"Parent death signal: 35\nSELinux label: unconfined\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("-dd gave %q, want %q in it", out, want)
		}
	}
}

// TestListCaps lists the capabilities up to the last one of the kernel.
func TestListCaps(t *testing.T) {
	_, out, _ := invoke(t, fakeHost(t, sample, nil), nil, false, nil, "--list-caps")
	if want := strings.ReplaceAll(allCaps, ",", "\n") + "\n"; out != want {
		t.Errorf("got %q, want %q", out, want)
	}
	few := sample
	few.LastCap = 2
	_, out, _ = invoke(t, fakeHost(t, few, nil), nil, false, nil, "--list-caps")
	if want := "chown\ndac_override\ndac_read_search\n"; out != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

// recorder is a runner that takes every setting, as root does, and keeps
// the program, the environment and the attributes.
type recorder struct {
	argv []string
	env  applet.Environ
	attr applet.ProcAttr
	err  error
}

func (r *recorder) Run(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	return r.RunAttr(ctx, inv, argv, applet.ProcAttr{})
}

func (r *recorder) RunAttr(_ context.Context, inv *applet.Invocation, argv []string, attr applet.ProcAttr) (applet.Result, error) {
	r.argv, r.env, r.attr = argv, inv.Env, attr
	if r.err != nil {
		return applet.Result{}, r.err
	}
	return applet.Exit(0), nil
}

// users is a database of users and groups in memory.
var users = map[string]string{
	"/etc/passwd": "root:x:0:0::/root:/bin/bash\nbin:x:1:1::/:/usr/bin/nologin\nann:x:1000:100::/home/ann:\n",
	"/etc/group":  "root:x:0:\nbin:x:1:daemon\ndaemon:x:2:bin\nsys:x:3:bin,ann\nusers:x:100:\n",
}

// TestPrivs gives the privileges that root would get.
func TestPrivs(t *testing.T) {
	h := fakeHost(t, sample, users)
	tests := []struct {
		args []string
		want proc.Privs
	}{
		{[]string{"--nnp", "x"}, proc.Privs{NoNewPrivs: true}},
		{[]string{"--ruid", "1", "x"}, proc.Privs{SetRESUID: true, RUID: 1, EUID: -1}},
		{[]string{"--euid", "bin", "x"}, proc.Privs{SetRESUID: true, RUID: -1, EUID: 1}},
		{[]string{"--reuid", "-1", "x"}, proc.Privs{SetRESUID: true, RUID: -1, EUID: -1}},
		{[]string{"--regid", "daemon", "--clear-groups", "x"}, proc.Privs{
			SetRESGID: true, RGID: 2, EGID: 2, SetGroups: true, Groups: []int{},
		}},
		{[]string{"--rgid", "4294967296", "--groups", "sys,7", "x"}, proc.Privs{
			SetRESGID: true, RGID: 0, EGID: -1, SetGroups: true, Groups: []int{3, 7},
		}},
		{[]string{"--reuid", "bin", "--regid", "2", "--init-groups", "x"}, proc.Privs{
			SetRESUID: true, RUID: 1, EUID: 1, SetRESGID: true, RGID: 2, EGID: 2,
			SetGroups: true, Groups: []int{1, 2, 3},
		}},
		{[]string{"--rgid", "1", "--keep-groups", "x"}, proc.Privs{SetRESGID: true, RGID: 1, EGID: -1}},
		{[]string{"--securebits", "+noroot,+noroot_locked,-noroot", "x"}, proc.Privs{SetSecurebits: true, Securebits: 2}},
		{[]string{"--inh-caps", "-all,+chown,+KILL", "x"}, proc.Privs{SetInheritable: true, Inheritable: 1<<0 | 1<<5}},
		{[]string{"--ambient-caps", "+wake_alarm", "x"}, proc.Privs{SetAmbient: true, Ambient: 1 << 35}},
		{[]string{"--bounding-set", "-all,+setpcap", "x"}, proc.Privs{SetBounding: true, Bounding: 1 << 8}},
		{[]string{"--bounding-set", "-chown", "x"}, proc.Privs{SetBounding: true, Bounding: 1<<41 - 2}},
		{[]string{"--pdeathsig", "keep", "x"}, proc.Privs{KeepPdeathsig: true}},
		{[]string{"--pdeathsig", "clear", "x"}, proc.Privs{SetPdeathsig: true}},
		{[]string{"--pdeathsig", "SIGRTMAX-0", "x"}, proc.Privs{SetPdeathsig: true, Pdeathsig: 64}},
		{[]string{"--ptracer", "any", "x"}, proc.Privs{SetPtracer: true, Ptracer: -1}},
		{[]string{"--ptracer", "+42", "x"}, proc.Privs{SetPtracer: true, Ptracer: 42}},
		{[]string{"--apparmor-profile", "p", "x"}, proc.Privs{LSM: "apparmor", Label: "p"}},
	}
	for _, test := range tests {
		rec := &recorder{}
		st, _, errs := invoke(t, h, rec, false, nil, test.args...)
		got := rec.attr.Settings.Privs
		if st != 0 || errs != "" || got == nil || !reflect.DeepEqual(*got, test.want) || !rec.attr.Replace {
			t.Errorf("%q: got %d, %q, %+v; want %+v", test.args, st, errs, got, test.want)
		}
	}
	h = fakeHost(t, sample, map[string]string{"/sys/fs/selinux/enforce": "1"})
	rec := &recorder{}
	if st, _, errs := invoke(t, h, rec, false, nil, "--selinux-label", "l", "x"); st != 0 || rec.attr.Settings.Privs.LSM != "selinux" {
		t.Errorf("--selinux-label: got %d, %q, %+v", st, errs, rec.attr.Settings.Privs)
	}
}

// TestResetEnv builds the environment of --reset-env from the database
// and from /etc/login.defs.
func TestResetEnv(t *testing.T) {
	files := map[string]string{}
	for k, v := range users {
		files[k] = v
	}
	env := []string{"TERM=xterm", "HOME=/x", "NO_COLOR=", "PATH=/p"}
	tests := []struct {
		args []string
		defs string
		want applet.Environ
	}{
		{[]string{"--reset-env", "x"}, "", applet.Environ{
			"TERM=xterm", "NO_COLOR=", "SHELL=/bin/sh", "HOME=/home/ann", "USER=ann", "LOGNAME=ann", "PATH=/usr/local/bin:/bin:/usr/bin",
		}},
		{[]string{"--reset-env", "--ruid", "0", "x"}, "", applet.Environ{
			"TERM=xterm", "NO_COLOR=", "SHELL=/bin/bash", "HOME=/root", "USER=root", "LOGNAME=root",
			"PATH=/usr/local/sbin:/usr/local/bin:/sbin:/bin:/usr/sbin:/usr/bin",
		}},
		{[]string{"--reset-env", "--ruid", "0", "x"}, "# x\nENV_SUPATH\tPATH=/su\nENV_PATH PATH=/user\n", applet.Environ{
			"TERM=xterm", "NO_COLOR=", "SHELL=/bin/bash", "HOME=/root", "USER=root", "LOGNAME=root", "PATH=/su",
		}},
		{[]string{"--reset-env", "--ruid", "0", "x"}, "ENV_ROOTPATH /root\n", applet.Environ{
			"TERM=xterm", "NO_COLOR=", "SHELL=/bin/bash", "HOME=/root", "USER=root", "LOGNAME=root", "PATH=/root",
		}},
		{[]string{"--reset-env", "--ruid", "5000", "x"}, "ENV_PATH \"/user\"\n", applet.Environ{
			"TERM=xterm", "NO_COLOR=", "SHELL=/bin/sh", "HOME=/home/ann", "USER=ann", "LOGNAME=ann", "PATH=/user",
		}},
	}
	for _, test := range tests {
		files["/etc/login.defs"] = test.defs
		rec := &recorder{}
		st, _, errs := invoke(t, fakeHost(t, sample, files), rec, false, env, test.args...)
		if st != 0 || errs != "" || !reflect.DeepEqual(rec.env, test.want) {
			t.Errorf("%q: got %d, %q, %q; want %q", test.args, st, errs, rec.env, test.want)
		}
	}
}

// TestErrors gives the message of each privilege that fails.
func TestErrors(t *testing.T) {
	h := fakeHost(t, sample, users)
	tests := []struct {
		setting proc.Setting
		args    []string
		want    string
	}{
		{proc.SettingLabel, []string{"x"}, "setpriv: write failed: /proc/self/attr/exec: Invalid argument\n"},
		{proc.SettingAppArmor, []string{"x"}, "setpriv: write failed: /proc/self/attr/apparmor/exec: Invalid argument\n"},
		{proc.SettingRESUID, []string{"x"}, "setpriv: setresuid failed: Invalid argument\n"},
		{proc.SettingCaps, []string{"x"}, "setpriv: reactivate capabilities: Invalid argument\n"},
		{proc.SettingRESGID, []string{"x"}, "setpriv: setresgid failed: Invalid argument\n"},
		{proc.SettingGroups, []string{"x"}, "setpriv: setgroups failed: Invalid argument\n"},
		{proc.SettingGroups, []string{"--init-groups", "--ruid", "1", "x"}, "setpriv: initgroups failed: Invalid argument\n"},
		{proc.SettingSecurebits, []string{"x"}, "setpriv: set process securebits failed: Invalid argument\n"},
		{proc.SettingBounding, []string{"x"}, "setpriv: apply bounding set: Invalid argument\n"},
		{proc.SettingInheritable, []string{"x"}, "setpriv: apply capabilities: Invalid argument\n"},
		{proc.SettingPdeathsig, []string{"x"}, "setpriv: set parent death signal failed: Invalid argument\n"},
		{proc.SettingPtracer, []string{"x"}, "setpriv: set ptracer: Invalid argument\n"},
		{proc.SettingNoNewPrivs, []string{"x"}, "setpriv: setting no_new_privs failed: Invalid argument\n"},
	}
	for _, test := range tests {
		rec := &recorder{err: &proc.AttrError{Setting: test.setting, Err: syscall.EINVAL}}
		st, _, errs := invoke(t, h, rec, false, nil, test.args...)
		if st != statusPriv || errs != test.want {
			t.Errorf("%s: got %d, %q; want %q", test.setting, st, errs, test.want)
		}
	}
	for _, test := range []struct {
		err  error
		want int
	}{
		{&fs.PathError{Op: "exec", Path: "x", Err: syscall.ENOENT}, 127},
		{&fs.PathError{Op: "exec", Path: "x", Err: syscall.EACCES}, 126},
	} {
		st, _, errs := invoke(t, h, &recorder{err: test.err}, false, nil, "x")
		if st != test.want || !strings.HasPrefix(errs, "setpriv: failed to execute x: ") {
			t.Errorf("%v: got %d, %q", test.err, st, errs)
		}
	}
	for _, opt := range []string{"--landlock-access", "--landlock-rule", "--seccomp-filter"} {
		st, _, errs := invoke(t, h, &recorder{}, false, nil, opt, "v", "x")
		if st != 1 || errs != "setpriv: "+opt+" is not supported by this setpriv\n" {
			t.Errorf("%s: got %d, %q", opt, st, errs)
		}
	}
}

// helperEnv names the variable that makes the test binary run setpriv as
// a whole process, with the arguments of helperArgs, split at newlines.
const (
	helperEnv  = "SETPRIV_TEST_HELPER"
	helperArgs = "SETPRIV_TEST_ARGS"
)

func TestMain(m *testing.M) {
	if os.Getenv(helperEnv) == "1" {
		inv := applet.Process(Setpriv)
		inv.Args = append([]string{"setpriv"}, strings.Split(os.Getenv(helperArgs), "\n")...)
		// A program that is the test binary again prints the
		// privileges with -d.
		inv.Env = append(slices.DeleteFunc(inv.Env, func(kv string) bool {
			return strings.HasPrefix(kv, helperArgs+"=")
		}), helperArgs+"=-d")
		res := Setpriv.Run(context.Background(), inv)
		os.Exit(res.Status)
	}
	os.Exit(m.Run())
}

// lockedBuffer is a buffer that two tasks of the runner write at once.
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

// asRoot runs setpriv with args as a whole process, as root in a new user
// namespace that unshare -r makes, and returns its status and output.
func asRoot(t *testing.T, args ...string) (int, string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	out := &lockedBuffer{}
	inv := &applet.Invocation{
		Args:  []string{"unshare", "-r", self},
		Stdin: strings.NewReader(""), Stdout: out, Stderr: out, FS: vfs.OS(), Dir: "/",
		Env: applet.Environ{"LC_ALL=C", "PATH=/usr/bin:/bin", helperEnv + "=1",
			helperArgs + "=" + strings.Join(args, "\n")},
		Umask: 0o22, Host: applet.SystemHost(), Runner: &applet.ProcessRunner{Umask: 0o22},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res := unshare.Unshare.Run(ctx, inv)
	return res.Status, out.String()
}

// TestRoot gives setpriv the privileges that root has in a new user
// namespace, and reads them back in the program.
func TestRoot(t *testing.T) {
	if runtime.GOOS != "linux" || os.Geteuid() == 0 {
		t.Skip("the cases are for a user that is not root, on Linux")
	}
	if st, out := asRoot(t, "--nnp", "true"); st != 0 {
		t.Skipf("this host gives no user namespace to a user: %d %q", st, out)
	}
	self, _ := os.Executable()
	status := func(field string) string {
		return "grep " + field + " /proc/self/status"
	}
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"--nnp", "sh", "-c", status("NoNewPrivs")}, "NoNewPrivs:\t1\n"},
		{[]string{"--inh-caps", "-all,+chown", "--ambient-caps", "+chown,+kill", "sh", "-c", status("CapAmb")}, "CapAmb:\t0000000000000001\n"},
		{[]string{"--inh-caps", "-all,+chown", "sh", "-c", status("CapInh")}, "CapInh:\t0000000000000001\n"},
		{[]string{"--bounding-set", "-all,+chown,+kill", "sh", "-c", status("CapBnd")}, "CapBnd:\t0000000000000021\n"},
		{[]string{"--reuid", "0", "--regid", "0", "--keep-groups", "id", "-u"}, "0\n"},
		{[]string{"--ruid", "-1", "--euid", "root", "id", "-u"}, "0\n"},
		{[]string{"--clear-groups", "true"}, "setpriv: setgroups failed: Operation not permitted\n"},
		{[]string{"--reuid", "1", "true"}, "setpriv: setresuid failed: Invalid argument\n"},
		{[]string{"--securebits", "+noroot,+noroot_locked", self}, "Securebits: noroot,noroot_locked\n"},
		{[]string{"--pdeathsig", "TERM", self}, "Parent death signal: TERM\n"},
		{[]string{"--ptracer", "any", "--pdeathsig", "keep", self}, "Parent death signal: [none]\n"},
	}
	for _, test := range tests {
		st, out := asRoot(t, test.args...)
		if !strings.Contains(out, test.want) {
			t.Errorf("%q: got %d, %q; want %q in it", test.args, st, out, test.want)
		}
	}
}
