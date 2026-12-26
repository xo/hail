package logger

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of logger and compares the answers with logger
// of util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Logger)
}

// fixedClock is a clock at a fixed time, in step with a time server.
type fixedClock struct{}

func (fixedClock) Now() time.Time {
	return time.Date(2026, 12, 6, 17, 38, 17, 212765000, time.FixedZone("", 7*3600))
}

func (fixedClock) Sleep(context.Context, time.Duration) error { return nil }

func (fixedClock) Synced() (bool, int64, bool) { return true, 1102500, true }

// users is a part Users with one user.
type users struct{}

func (users) IDs() (applet.IDs, error) { return applet.IDs{UID: 1000, EUID: 1000}, nil }

func (users) LookupUser(string, int, bool) (applet.User, error) {
	return applet.User{Name: "ken", UID: 1000}, nil
}

func (users) LookupGroup(string, int, bool) (applet.Group, error) {
	return applet.Group{}, applet.ErrNotFound
}

// conn records what logger sends.
type conn struct {
	bytes.Buffer
	network, addr string
}

func (c *conn) Close() error { return nil }

// network is a part Net that records one connection, or fails.
type network struct {
	c   *conn
	err error
}

func (n *network) Dial(_ context.Context, nw, addr string) (io.WriteCloser, error) {
	if n.err != nil {
		return nil, n.err
	}
	n.c = &conn{network: nw, addr: addr}
	return n.c, nil
}

// TestMessages holds what logger of util-linux 2.42.4 wrote with -s, at a
// fixed time, for the user ken on the host ken-desktop.example.
func TestMessages(t *testing.T) {
	tests := []struct {
		args  []string
		stdin string
		want  string
	}{
		{[]string{"hello"}, "", "<13>Dec  6 17:38:17 ken: hello\n"},
		{[]string{"-t", "tg", "-p", "local0.err", "hi", "there"}, "", "<131>Dec  6 17:38:17 tg: hi there\n"},
		{[]string{"--rfc3164", "--id=55", "x"}, "", "<13>Dec  6 17:38:17 ken-desktop ken[55]: x\n"},
		{[]string{"--rfc5424", "--id=7", "x"}, "", `<13>1 2026-12-06T17:38:17.212765+07:00 ken-desktop.example ken 7 - [timeQuality tzKnown="1" isSynced="1" syncAccuracy="1102500"] x` + "\n"},
		{[]string{"--rfc5424", "--msgid", "M", "--sd-id", "a@1", "--sd-param", `b="c"`, "x"}, "", `<13>1 2026-12-06T17:38:17.212765+07:00 ken-desktop.example ken - M [timeQuality tzKnown="1" isSynced="1" syncAccuracy="1102500"][a@1 b="c"] x` + "\n"},
		{[]string{"--rfc5424=notime,notq,nohost", "x"}, "", "<13>1 - - ken - - - x\n"},
		{[]string{"--rfc5424=notq,notime", "--octet-count", "x"}, "", "39 <13>1 - ken-desktop.example ken - - - x\n"},
		{[]string{"--rfc5424=notime", "--sd-id", "a@1", "--sd-id", "b@2", "x"}, "", "<13>1 - ken-desktop.example ken - - - x\n"},
		{nil, "a\n\nb", "<13>Dec  6 17:38:17 ken: a\n<13>Dec  6 17:38:17 ken: \n<13>Dec  6 17:38:17 ken: b\n"},
		{[]string{"-e"}, "a\n\nb\n", "<13>Dec  6 17:38:17 ken: a\n<13>Dec  6 17:38:17 ken: b\n"},
		{[]string{"-S", "3", "abcdef"}, "", "<13>Dec  6 17:38:17 ken: abc\n"},
		{[]string{"-S", "5"}, "abcdefghijkl\n", "<13>Dec  6 17:38:17 ken: abcde\n<13>Dec  6 17:38:17 ken: fghij\n<13>Dec  6 17:38:17 ken: kl\n"},
		{[]string{"-S", "0", "abc"}, "", "<13>Dec  6 17:38:17 ken: \n"},
		{[]string{"--prio-prefix", "-p", "local1.info"}, "<10>a\nb\n<20>c\nd\n<x>e\n<999>f\n<8>\n<3>g\n<192>h\n",
			"<10>Dec  6 17:38:17 ken: a\n<10>Dec  6 17:38:17 ken: b\n<20>Dec  6 17:38:17 ken: c\n<20>Dec  6 17:38:17 ken: d\n" +
				"<142>Dec  6 17:38:17 ken: <x>e\n<142>Dec  6 17:38:17 ken: <999>f\n<8>Dec  6 17:38:17 ken: \n" +
				"<139>Dec  6 17:38:17 ken: g\n<142>Dec  6 17:38:17 ken: <192>h\n"},
		{[]string{"-t", "", "x"}, "", "<13>Dec  6 17:38:17 : x\n"},
		{[]string{"a", "b", "", "c"}, "", "<13>Dec  6 17:38:17 ken: a b  c\n"},
	}
	for _, test := range tests {
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"logger", "--no-act", "-s"}, test.args...),
			Env:  applet.Environ{"TZ=<+07>-7"}, FS: vfs.OS(),
			Stdin: strings.NewReader(test.stdin), Stdout: &out, Stderr: &out,
			Host: applet.Host{
				Clock: fixedClock{}, Users: users{},
				System: &applet.FixedSystem{Info: applet.Uname{Nodename: "ken-desktop.example"}},
			},
		}
		st := Logger.Run(context.Background(), inv).Status
		if out.String() != test.want || st != 0 {
			t.Errorf("%v: got %q, %d; want %q", test.args, out.String(), st, test.want)
		}
	}
}

// TestPriority reads the priorities of -p as logger of util-linux 2.42.4
// reads them.
func TestPriority(t *testing.T) {
	for s, want := range map[string]int{
		"7": 15, "kern.3": 11, "16.6": 22, "mark.info": 198, "Kern.Info": 14, "user.none": 8,
		"warn": 12, "security.panic": 32, "user.error": 11, "8.3": 11, "192.1": 193, "0.0": 8,
		"LOCAL7.DEBUG": 191, "kern.emerg": 8,
	} {
		if got, err := priority(s, 13); err != nil || got != want {
			t.Errorf("%q: %d, %v; want %d", s, got, err, want)
		}
	}
	for _, s := range []string{"8", "13", "user.10", "ntp.info", "local8.info", "user.", "user.info.x", "-1", "9.1", "200.1", "0x10.1", "user.*"} {
		if got, err := priority(s, 13); err == nil {
			t.Errorf("%q: %d, want an error", s, got)
		}
	}
}

// TestSend checks where logger sends a message.
func TestSend(t *testing.T) {
	tests := []struct {
		args          []string
		network, addr string
		data          string
	}{
		{[]string{"x"}, "unixgram", "/dev/log", "<13>Dec  6 17:38:17 ken: x"},
		{[]string{"-u", "/run/s", "x"}, "unixgram", "/run/s", "<13>Dec  6 17:38:17 ken: x"},
		{[]string{"-n", "h", "--rfc5424=notime", "x"}, "udp", "h:514", "<13>1 - ken-desktop.example ken - - - x"},
		{[]string{"-n", "h", "-P", "99", "-T", "--rfc3164", "x"}, "tcp", "h:99", "<13>Dec  6 17:38:17 ken-desktop ken: x\n"},
	}
	for _, test := range tests {
		var out bytes.Buffer
		nw := &network{}
		inv := &applet.Invocation{
			Args: append([]string{"logger"}, test.args...),
			Env:  applet.Environ{"TZ=<+07>-7"}, FS: vfs.OS(),
			Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
			Host: applet.Host{
				Clock: fixedClock{}, Users: users{}, Net: nw,
				System: &applet.FixedSystem{Info: applet.Uname{Nodename: "ken-desktop.example"}},
			},
		}
		st := Logger.Run(context.Background(), inv).Status
		if st != 0 || nw.c == nil || nw.c.network != test.network || nw.c.addr != test.addr || nw.c.String() != test.data {
			t.Errorf("%v: status %d, %+v, %q", test.args, st, nw.c, out.String())
		}
	}
}
