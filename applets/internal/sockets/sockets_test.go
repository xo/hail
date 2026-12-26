package sockets

import (
	"bytes"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

func TestGetopt(t *testing.T) {
	opts := []Option{
		{Name: "all", Short: 'a', Long: "all"},
		{Name: "query", Short: 'A', Long: "query", Value: true},
		{Name: "query", Long: "socket", Value: true},
		{Name: "numeric", Short: 'n', Long: "numeric"},
		{Name: "numeric-ports", Long: "numeric-ports"},
	}
	for _, tt := range []struct {
		args  string
		posix bool
		want  string
		rest  string
		err   string
	}{
		{"-an", false, "all= numeric=", "", ""},
		{"-aAtcp x -n", false, "all= query=tcp numeric=", "x", ""},
		{"-A tcp x -n", true, "query=tcp", "x -n", ""},
		{"--query=a --socket b --al", false, "query=a query=b all=", "", ""},
		{"--numeric --numeric-p", false, "numeric= numeric-ports=", "", ""},
		{"-a -- -n x", false, "all=", "-n x", ""},
		{"-", false, "", "-", ""},
		{"-x", false, "", "", "invalid option -- 'x'"},
		{"-A", false, "", "", "option requires an argument -- 'A'"},
		{"--query", false, "", "", "option '--query' requires an argument"},
		{"--all=1", false, "", "", "option '--all' doesn't allow an argument"},
		{"--foo", false, "", "", "unrecognized option '--foo'"},
		{"--num", false, "", "", "option '--num' is ambiguous; possibilities: '--numeric' '--numeric-ports'"},
	} {
		var got []string
		rest, err := Getopt(strings.Fields(tt.args), opts, tt.posix, func(name, value string) error {
			got = append(got, name+"="+value)
			return nil
		})
		text := ""
		if err != nil {
			text = err.Error()
		}
		if text != tt.err || err == nil && (strings.Join(got, " ") != tt.want || strings.Join(rest, " ") != tt.rest) {
			t.Errorf("%s: got %q, rest %q, error %q", tt.args, got, rest, text)
		}
	}
	stop := errors.New("stop")
	if _, err := Getopt([]string{"-a", "-n"}, opts, false, func(string, string) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("the error of set: %v", err)
	}
}

func TestAddrText(t *testing.T) {
	for in, want := range map[string]string{
		"127.0.0.1": "127.0.0.1", "::1": "::1", "::": "::", "::ffff:10.0.0.1": "::ffff:10.0.0.1", "::a01:203": "::10.1.2.3", "::203": "::203", "2001:db8::1": "2001:db8::1",
	} {
		if got := AddrText(netip.MustParseAddr(in)); got != want {
			t.Errorf("AddrText(%s) = %q, want %q", in, got, want)
		}
	}
}

func TestClean(t *testing.T) {
	for _, tt := range []struct {
		in, plain, utf8 string
	}{
		{"abc", "abc", "abc"}, {"a\x1b[31m\n", "a?[31m?", "a?[31m?"}, {"é\u009b", "????", "é??"}, {"\xff\x7f", "??", "??"},
	} {
		if got := Clean(tt.in, false); got != tt.plain {
			t.Errorf("Clean(%q, false) = %q, want %q", tt.in, got, tt.plain)
		}
		if got := Clean(tt.in, true); got != tt.utf8 {
			t.Errorf("Clean(%q, true) = %q, want %q", tt.in, got, tt.utf8)
		}
	}
}

// host returns an invocation on a system with files and links.
func host(t *testing.T, files []applettest.File, links map[string]string) *applet.Invocation {
	t.Helper()
	mem := vfs.NewMem()
	if err := applettest.MakeTree(mem, ".", files, 0o22); err != nil {
		t.Fatal(err)
	}
	for name, target := range links {
		if err := mem.Symlink(target, name); err != nil {
			t.Fatal(err)
		}
	}
	return &applet.Invocation{FS: mem, Dir: "/", Stderr: &bytes.Buffer{}, Host: applet.Host{Procs: &applet.FileProcs{FS: mem}}}
}

func TestNames(t *testing.T) {
	inv := host(t, []applettest.File{
		{Path: "etc", Dir: true},
		{Path: "etc/services", Data: "# ports\nssh 22/tcp secure # x\nold 80/tcp\nhttp 80/tcp\ndns 53/udp\nbad 99999/tcp\nbad x\nbad 7\n\x1bx 9/tcp\n"},
		{Path: "etc/protocols", Data: "icmp 1 ICMP\nping 1\n"},
		{Path: "proc", Dir: true}, {Path: "proc/sys", Dir: true}, {Path: "proc/sys/net", Dir: true}, {Path: "proc/sys/net/ipv4", Dir: true},
		{Path: "proc/sys/net/ipv4/ip_local_port_range", Data: "10000\t20000\n"},
	}, nil)
	n := NewNames(inv)
	for _, tt := range []struct {
		port        int
		proto       string
		first, last string
	}{{22, "tcp", "ssh", "ssh"}, {80, "tcp", "old", "http"}, {53, "tcp", "", ""}, {53, "udp", "dns", "dns"}, {9, "tcp", "?x", "?x"}, {7, "tcp", "", ""}} {
		if got, _ := n.Service(tt.port, tt.proto); got != tt.first {
			t.Errorf("Service(%d, %s) = %q, want %q", tt.port, tt.proto, got, tt.first)
		}
		if got, _ := n.LastService(tt.port, tt.proto); got != tt.last {
			t.Errorf("LastService(%d, %s) = %q, want %q", tt.port, tt.proto, got, tt.last)
		}
	}
	if got, _ := n.Service(53, ""); got != "dns" {
		t.Errorf("Service of any protocol = %q", got)
	}
	if port, ok := n.ServicePort("secure", "tcp"); !ok || port != 22 {
		t.Errorf("ServicePort of an alias = %d, %v", port, ok)
	}
	if got, _ := n.Protocol(1); got != "icmp" {
		t.Errorf("Protocol(1) = %q", got)
	}
	if low, high := n.LocalPorts(); low != 10000 || high != 20000 {
		t.Errorf("LocalPorts = %d, %d", low, high)
	}
	if got := n.Link(7); got != "if7" {
		t.Errorf("Link of a system without links = %q", got)
	}
	empty := NewNames(&applet.Invocation{FS: vfs.NewMem(), Dir: "/"})
	if _, ok := empty.Service(22, "tcp"); ok {
		t.Error("a service without /etc/services")
	}
	if low, high := empty.LocalPorts(); low != 32768 || high != 60999 {
		t.Errorf("LocalPorts of another system = %d, %d", low, high)
	}
}

func TestOwners(t *testing.T) {
	inv := host(t, []applettest.File{
		{Path: "proc", Dir: true}, {Path: "proc/10", Dir: true}, {Path: "proc/10/fd", Dir: true}, {Path: "proc/10/stat", Data: "10 (a b) S 1 1 1 0 -1 0\n"},
		{Path: "proc/10/comm", Data: "a b\n"}, {Path: "proc/10/task", Dir: true}, {Path: "proc/10/task/11", Dir: true}, {Path: "proc/10/task/11/fd", Dir: true},
		{Path: "proc/10/task/11/comm", Data: "t\n"}, {Path: "proc/10/task/11/stat", Data: "11 (t) S 1 1 1 0 -1 0\n"},
	}, map[string]string{"proc/10/fd/3": "socket:[7]", "proc/10/fd/4": "/dev/null", "proc/10/fd/5": "socket:[x]", "proc/10/task/11/fd/3": "socket:[7]"})
	x := &applet.Socket{Inode: 7}
	for _, tt := range []struct {
		inodes, threads bool
		want            []Owner
	}{
		{false, false, nil},
		{true, false, []Owner{{PID: 10, FD: 3, Command: "a b"}}},
		{true, true, []Owner{{PID: 10, FD: 3, Command: "a b"}, {PID: 10, TID: 11, FD: 3, Command: "t"}}},
	} {
		o, err := NewOwners(t.Context(), inv, tt.inodes, tt.threads)
		if err != nil {
			t.Fatal(err)
		}
		if got := o.Of(x); !slices.Equal(got, tt.want) {
			t.Errorf("inodes %v, threads %v: %+v, want %+v", tt.inodes, tt.threads, got, tt.want)
		}
		if got := o.Of(&applet.Socket{}); len(got) != 0 {
			t.Errorf("the owners of the inode 0: %+v", got)
		}
	}
	o, err := NewOwners(t.Context(), &applet.Invocation{}, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := o.Of(&applet.Socket{Owners: []applet.SocketOwner{{PID: 5, Command: "x"}}}); len(got) != 1 || got[0].PID != 5 || got[0].Command != "x" {
		t.Errorf("the owners that the system gives: %+v", got)
	}
}
