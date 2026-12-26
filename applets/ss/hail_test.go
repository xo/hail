//go:build !js && !wasip1

package ss

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// partTable is a system that gives fewer fields than Linux.
type partTable struct {
	has     applet.SocketFields
	sockets []applet.Socket
	kinds   []applet.SocketKind
}

func (p partTable) ListSockets(_ context.Context, q applet.SocketQuery) (*applet.SocketList, error) {
	known := false
	for _, k := range p.kinds {
		known = known || k == q.Kind
	}
	if !known {
		return nil, fmt.Errorf("sockets of the kind %v: %w", q.Kind, errors.ErrUnsupported)
	}
	out := &applet.SocketList{Has: p.has}
	for _, s := range p.sockets {
		if s.Kind == q.Kind && (q.Family == 0 || q.Family == s.Family) && (q.States == 0 || q.States&(1<<s.State) != 0) {
			out.Sockets = append(out.Sockets, s)
		}
	}
	return out, nil
}

// runOn runs ss with the command line run on a system with the sockets table.
func runOn(ctx context.Context, h applet.Host, run string) answer {
	var stdout, stderr bytes.Buffer
	env, args := split(run)
	res := Ss.Run(ctx, &applet.Invocation{
		Args: args, Applet: "ss", FS: vfs.NewMem(), Dir: "/", Env: append(applet.Environ{"LC_ALL=C.UTF-8"}, env...),
		Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Host: h,
	})
	return answer{Run: run, Stdout: stdout.String(), Stderr: maskUsage(stderr.String()), Status: res.Status}
}

// TestOtherSystems checks what ss prints and refuses on a system that gives
// fewer fields than Linux.
func TestOtherSystems(t *testing.T) {
	end := netip.MustParseAddrPort
	windows := partTable{has: applet.SocketOwners, kinds: []applet.SocketKind{applet.SocketTCP, applet.SocketUDP}, sockets: []applet.Socket{
		{Kind: applet.SocketTCP, Family: 4, State: applet.SocketListening, Local: end("0.0.0.0:135"), Peer: end("0.0.0.0:0"), Owners: []applet.SocketOwner{{PID: 900, FD: -1, Command: "svchost.exe"}}},
		{Kind: applet.SocketTCP, Family: 4, State: applet.SocketEstablished, Local: end("192.0.2.7:50000"), Peer: end("198.51.100.9:443")},
		{Kind: applet.SocketUDP, Family: 6, State: applet.SocketClosed, Local: end("[::]:5353"), Peer: end("[::]:0")},
	}}
	mac := partTable{
		has:   applet.SocketOwners | applet.SocketQueues | applet.SocketUser | applet.SocketListen | applet.SocketInode,
		kinds: []applet.SocketKind{applet.SocketTCP, applet.SocketUDP, applet.SocketRaw, applet.SocketUnix},
		sockets: []applet.Socket{
			{Kind: applet.SocketTCP, Family: 4, State: applet.SocketListening, SendQ: 128, Local: end("127.0.0.1:22"), Peer: end("0.0.0.0:0"), UID: 501},
			{Kind: applet.SocketUnix, State: applet.SocketListening, Type: applet.SocketStream, Path: "/var/run/a"},
		},
	}
	for _, tt := range []struct {
		name, run      string
		table          applet.SocketTable
		stdout, stderr string
		status         int
	}{
		{"windows", "ss -tuanp", windows, "Netid State  Recv-Q Send-Q Local Address:Port  Peer Address:PortProcess\n" +
			"udp   UNCONN -      -                  *:5353             *:*   \n" +
			"tcp   LISTEN -      -            0.0.0.0:135        0.0.0.0:*    users:((\"svchost.exe\",pid=900))\n" +
			"tcp   ESTAB  -      -          192.0.2.7:50000 198.51.100.9:443 \n", "", 0},
		{"windows", "ss -tanm", windows, "", "ss: -m: the system does not give this for sockets of the kind tcp\n", 1},
		{"windows", "ss -tani", windows, "", "", 1},
		{"windows", "ss -tano", windows, "", "", 1},
		{"windows", "ss -tane", windows, "", "", 1},
		{"windows", "ss -x", windows, "", "ss: the system does not list sockets of the kind unix\n", 1},
		{"windows", "ss -M", windows, "", "", 1},
		{"mac", "ss -tln", mac, "State  Recv-Q Send-Q Local Address:Port Peer Address:Port\nLISTEN 0      128        127.0.0.1:22        0.0.0.0:*\n", "", 0},
		{"mac", "ss -xl", mac, "Netid State  Recv-Q Send-Q Local Address:Port Peer Address:Port\nu_str LISTEN 0      0         /var/run/a 0               * *\n", "", 0},
		{"windows", "ss -s", windows, "Total: 3\nTCP:   2 (estab 1, closed 0, orphaned -, timewait 0)\n\nTransport Total     IP        IPv6\n" +
			"RAW\t  -         -         -        \nUDP\t  1         0         1        \nTCP\t  2         2         0        \n" +
			"INET\t  3         2         1        \nFRAG\t  -         -         -        \n\n", "", 0},
	} {
		got := runOn(t.Context(), applet.Host{SocketTable: tt.table}, tt.run)
		if got.Status != tt.status || tt.stdout != "" && got.Stdout != tt.stdout || tt.stderr != "" && got.Stderr != tt.stderr || (got.Status != 0) != (got.Stderr != "") {
			t.Errorf("%s: %s: status %d, stderr %q, stdout:\n%s\nwant %d, %q\n%s", tt.name, tt.run, got.Status, got.Stderr, got.Stdout, tt.status, tt.stderr, tt.stdout)
		}
	}
}

// TestDumpFile writes a dump with -D, and reads it again with TCPDIAG_FILE.
func TestDumpFile(t *testing.T) {
	inv := invocation(t, scene(), "ss -ta -D d")
	var stderr bytes.Buffer
	inv.Stdout, inv.Stderr = io.Discard, &stderr
	if res := Ss.Run(t.Context(), inv); res.Status != 0 {
		t.Fatalf("status %d: %s", res.Status, &stderr)
	}
	list := func(run string, h applet.Host) string {
		again := invocation(t, dumps{}, run)
		var out bytes.Buffer
		again.FS, again.Stdout, again.Stderr = inv.FS, &out, &out
		again.Host = h
		if res := Ss.Run(t.Context(), again); res.Status != 0 {
			t.Fatalf("%s: status %d: %s", run, res.Status, &out)
		}
		return out.String()
	}
	got := list("TCPDIAG_FILE=/d ss -tan", inv.Host)
	want := list("ss -tan", inv.Host)
	if got != want || strings.Count(got, "\n") < 5 {
		t.Errorf("from the file:\n%s\nfrom the system:\n%s", got, want)
	}
}

// FuzzFilter gives the parser of the filter random words, and matches the
// result with the sockets of scene.
func FuzzFilter(f *testing.F) {
	for _, s := range []string{
		"( dport = :22 or sport = :443 ) and not src 127/8", "dst unix:/run/* | src unix:*", "dev lo & fwmark = 0x1/0x3", "autobound",
		"state all exclude listening sport >= 1024", "src [::1]:22 dst inet6:*", "src link:*:lo", "dst vsock:2:1024", "src netlink:rtnl:kernel",
		"cgroup /a", "not not not", "( ( (", "src inet:1.2.3.4/33", "dport = :",
	} {
		f.Add(s)
	}
	all := scene()
	f.Fuzz(func(t *testing.T, words string) {
		if len(words) > 4096 {
			return
		}
		inv := invocation(t, all, "ss -an")
		for _, w := range strings.Fields(words) {
			if strings.HasPrefix(w, "-") {
				return
			}
			inv.Args = append(inv.Args, w)
		}
		var stdout, stderr bytes.Buffer
		inv.Stdout, inv.Stderr = &stdout, &stderr
		res := Ss.Run(t.Context(), inv)
		if (res.Status != 0) != (stderr.Len() != 0) {
			t.Errorf("status %d with the message %q", res.Status, &stderr)
		}
		for _, c := range append(stdout.Bytes(), stderr.Bytes()...) {
			if c < ' ' && c != '\n' && c != '\t' || c == 0x7f {
				t.Fatalf("the byte %#x in the output", c)
			}
		}
	})
}
