package applet_test

import (
	"bytes"
	"context"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/free"
	"github.com/xo/hail/applets/fuser"
	"github.com/xo/hail/applets/killall"
	"github.com/xo/hail/applets/pgrep"
	"github.com/xo/hail/applets/pidof"
	"github.com/xo/hail/applets/pmap"
	"github.com/xo/hail/applets/ps"
	"github.com/xo/hail/applets/pstree"
	"github.com/xo/hail/applets/pwdx"
	"github.com/xo/hail/applets/top"
	"github.com/xo/hail/applets/uptime"
	"github.com/xo/hail/applets/vmstat"
	"github.com/xo/hail/vfs"
)

// sentSignals records the signals, and sends none.
type sentSignals struct{ pids []int }

func (s *sentSignals) Kill(pid int, _ syscall.Signal) error {
	s.pids = append(s.pids, pid)
	return nil
}

// fixedClock is a clock that does not move.
type fixedClock struct{ applet.Clock }

func (fixedClock) Now() time.Time { return time.Unix(1090, 0) }

// TestHostProcsApplets runs the applets that read processes over the part
// Procs of a system without /proc, whose answers are fixed. It checks that
// they find what they need in the files that the part writes.
func TestHostProcsApplets(t *testing.T) {
	for _, test := range []struct {
		cmd    *applet.Command
		args   string
		status int
		want   []string
	}{
		{ps.Ps, "ps -e -o pid,ppid,pgid,sid,stat,ni,nlwp,vsz,rss,time,etimes,wchan:8,comm", 0,
			[]string{"50 1 40 42 D<l -5 7 1024 40 00:00:03 80 select a (b) c", "1 0 0 0 R 0 1 0 0 00:00:00"}},
		{ps.Ps, "ps -p 50 -o ruid,euid,suid,rgid,egid,sgid,args", 0, []string{"1000 1001 1002 100 101 102 sh -c"}},
		{ps.Ps, "ps -p 1 -o user,tty,comm", 0, []string{"? ? init"}},
		{pgrep.Pgrep, "pgrep -l -x init", 0, []string{"1 init"}},
		{pgrep.Pgrep, "pgrep -P 1", 0, []string{"50"}},
		{pgrep.Pgrep, "pgrep a-name-past-16-bytes", 1, []string{"longer than 16 characters"}},
		{pidof.Pidof, "pidof sh", 0, []string{"50 1"}},
		{killall.Killall, "killall -v init", 0, []string{"Killed init(1) with signal 15"}},
		{pstree.Pstree, "pstree -p", 0, []string{"init(1)", "a (b) c(50)"}},
		{pwdx.Pwdx, "pwdx 50", 0, []string{"50: /cwd"}},
		{pwdx.Pwdx, "pwdx 51", 1, []string{"51: No such process"}},
		{pmap.Pmap, "pmap 50", 0, []string{"0000000000001000 8K r-x-- sh", "0000000000005000 4K rw--- [ anon ]", "total 12K"}},
		{pmap.Pmap, "pmap -x 50", 0, []string{"0000000000001000 8 4 1 r-x-- sh"}},
		{fuser.Fuser, "fuser /tmp/x", 0, []string{"/tmp/x: 1 50"}},
		{fuser.Fuser, "fuser 80/tcp", 1, []string{"Cannot read the sockets of the system: Unsupported operation"}},
		{free.Free, "free -b", 0, []string{"Mem: 1073741824", "Swap: 7340032 0 7340032"}},
		{uptime.Uptime, "uptime", 0, []string{"up 1 min", "load average: 1.50, 0.25, 0.00"}},
		{vmstat.Vmstat, "vmstat", 0, []string{"procs"}},
		{vmstat.Vmstat, "vmstat -s", 0, []string{"1048576 K total memory", "1000 boot time", "3 forks"}},
		{top.Top, "top -b -n 1", 0, []string{"load average: 1.50, 0.25, 0.00", "init", "50 "}},
	} {
		t.Run(test.args, func(t *testing.T) {
			mem := vfs.NewMem()
			if err := mem.Mkdir("tmp", 0o755); err != nil {
				t.Fatal(err)
			}
			f, err := vfs.OpenFile(mem, "tmp/x", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
			if err != nil {
				t.Fatal(err)
			}
			f.Close()
			var out bytes.Buffer
			inv := &applet.Invocation{
				Args: strings.Fields(test.args), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out, Env: applet.Environ{"LC_ALL=C", "TERM=dumb"},
				FS: mem, Dir: "/", Host: applet.Host{Procs: applet.SampleProcs(), Signals: &sentSignals{}, Clock: fixedClock{applet.SystemHost().Clock}},
			}
			status := test.cmd.Run(context.Background(), inv).Status
			// The width of a column is the affair of the tests of the applet.
			got := strings.Join(strings.Fields(out.String()), " ")
			if status != test.status {
				t.Errorf("status %d, want %d", status, test.status)
			}
			for _, want := range test.want {
				if !strings.Contains(got, want) {
					t.Errorf("no %q in:\n%s", want, out.String())
				}
			}
		})
	}
}
