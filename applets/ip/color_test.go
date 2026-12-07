package ip

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// runColor runs ip against the fake of newFake, with the environment env.
// Its standard output is a terminal when tty is true.
func runColor(t *testing.T, tty bool, env []string, args ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	var terms applet.Terminals
	if tty {
		terms = applettest.NewTerms(applet.WinSize{Cols: 80, Rows: 24}, &stdout)
	}
	inv := &applet.Invocation{
		Args:   append([]string{"ip"}, args...),
		Stdout: &stdout, Stderr: &stderr,
		Env:    append(applet.Environ{"LC_ALL=C"}, env...),
		Applet: "ip",
		Host:   applet.Host{NetConfig: newFake(), Terms: terms},
	}
	if res := Ip.Run(context.Background(), inv); res.Status != 0 || stderr.Len() != 0 {
		t.Fatalf("ip %q: status %d %q", args, res.Status, stderr.String())
	}
	return stdout.String()
}

func TestColors(t *testing.T) {
	const (
		cyan    = "\x1b[1;36m"
		yellow  = "\x1b[1;33m"
		magenta = "\x1b[1;35m"
		blue    = "\x1b[1;94m"
		green   = "\x1b[1;32m"
		red     = "\x1b[1;31m"
		clear   = "\x1b[0m"
	)
	tests := []struct {
		tty  bool
		env  []string
		args []string
		want string
	}{
		{false, nil, []string{"-c", "link", "show", "eth0"}, "2: " + cyan + "eth0: " + clear + "<NO-CARRIER,BROADCAST,MULTICAST,UP> mtu 1500 qdisc fq_codel state " +
			red + "DOWN " + clear + "mode DEFAULT group default qlen 1000\n" +
			"    link/ether " + yellow + "02:00:00:00:00:01" + clear + " brd " + yellow + "ff:ff:ff:ff:ff:ff" + clear + "\n" +
			"    altname enx020000000001\n"},
		{false, nil, []string{"-c=always", "-br", "link", "show", "veth0"}, cyan + "veth0@if2        " + clear + green + "UP             " + clear +
			yellow + "02:00:00:00:00:01 " + clear + "<BROADCAST,MULTICAST,UP,LOWER_UP> \n"},
		{false, nil, []string{"-color", "-br", "addr", "show", "lo"}, cyan + "lo               " + clear + "UNKNOWN        " +
			magenta + "127.0.0.1" + clear + "/8 " + blue + "::1" + clear + "/128 \n"},
		{false, nil, []string{"-c", "addr", "show", "veth0"}, "    inet " + magenta + "192.0.2.5" + clear + "/24 metric 100 brd " + magenta + "192.0.2.255 " + clear + "scope global dynamic veth0\n"},
		{false, nil, []string{"-c", "route"}, "default via " + magenta + "192.0.2.1 " + clear + "dev " + cyan + "veth0 " + clear + "proto dhcp src " +
			magenta + "192.0.2.5 " + clear + "metric 100 \n" +
			magenta + "192.0.2.0/24 " + clear + "dev " + cyan + "veth0 " + clear + "proto kernel scope link src " + magenta + "192.0.2.5 " + clear + "linkdown \n"},
		{false, nil, []string{"-c", "neigh", "show", "dev", "veth0"}, magenta + "192.0.2.1 " + clear + "lladdr " + yellow + "02:00:00:00:00:01 " + clear + "REACHABLE \n"},
		{false, []string{"COLORFGBG=0;15"}, []string{"-c", "-br", "link", "show", "veth0"}, "\x1b[36mveth0@if2        \x1b[0m\x1b[32mUP             \x1b[0m" +
			"\x1b[33m02:00:00:00:00:01 \x1b[0m<BROADCAST,MULTICAST,UP,LOWER_UP> \n"},
		{false, []string{"COLORFGBG=15;0"}, []string{"-c", "-br", "link", "show", "veth0"}, cyan + "veth0@if2        " + clear},
		{false, nil, []string{"-c=auto", "-br", "link", "show", "lo"}, "lo               UNKNOWN        00:00:00:00:00:00 <LOOPBACK,UP,LOWER_UP> \n"},
		{false, nil, []string{"-br", "link", "show", "lo"}, "lo               UNKNOWN        00:00:00:00:00:00 <LOOPBACK,UP,LOWER_UP> \n"},
		{true, nil, []string{"-br", "link", "show", "lo"}, cyan + "lo               " + clear},
		{true, []string{"NO_COLOR=1"}, []string{"-br", "link", "show", "lo"}, "lo               UNKNOWN        00:00:00:00:00:00 <LOOPBACK,UP,LOWER_UP> \n"},
		{true, []string{"NO_COLOR=1"}, []string{"-c=auto", "-br", "link", "show", "lo"}, cyan + "lo               " + clear},
		{true, []string{"NO_COLOR=1"}, []string{"-c", "-br", "link", "show", "lo"}, cyan + "lo               " + clear},
		{true, nil, []string{"-c=never", "-br", "link", "show", "lo"}, "lo               UNKNOWN        00:00:00:00:00:00 <LOOPBACK,UP,LOWER_UP> \n"},
		{true, nil, []string{"-c", "-j", "link", "show", "lo"}, `[{"ifindex":1,"ifname":"lo",`},
	}
	for _, test := range tests {
		out := runColor(t, test.tty, test.env, test.args...)
		if !strings.Contains(out, test.want) {
			t.Errorf("ip %q tty %v env %q:\n%q\nwant it to hold:\n%q", test.args, test.tty, test.env, out, test.want)
		}
		if test.want[0] != '\x1b' && !strings.Contains(test.want, "\x1b") && strings.Contains(out, "\x1b") {
			t.Errorf("ip %q tty %v env %q: wrote colors:\n%q", test.args, test.tty, test.env, out)
		}
	}
}

func TestLightBackground(t *testing.T) {
	for v, want := range map[string]bool{
		"": false, "7": false, "15;0": false, "0;8": false, "15;default;0": false,
		"0;15": true, "0;7": true, "0;16": true, "0;default;15": true,
	} {
		if got := lightBackground(v); got != want {
			t.Errorf("lightBackground(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestColorOption(t *testing.T) {
	for opt, want := range map[string]colorChoice{
		"-c": colorAlways, "-color": colorAlways, "-c=always": colorAlways, "-co=auto": colorAuto, "-color=never": colorNever,
	} {
		if got, ok := colorOption(opt); !ok || got != want {
			t.Errorf("colorOption(%q) = %v %v, want %v", opt, got, ok, want)
		}
	}
	for _, opt := range []string{"-c=bogus", "-colorx", "-cx"} {
		if _, ok := colorOption(opt); ok {
			t.Errorf("colorOption(%q) accepted it", opt)
		}
	}
}
