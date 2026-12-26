//go:build !js && !wasip1

package netstat

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// The title lines of the tables of /proc/net.
const (
	inetTitle  = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	unixTitle  = "Num       RefCount Protocol Flags    Type St Inode Path\n"
	routeTitle = "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n"
	epsTitle   = " ENDPT     SOCK   STY SST HBKT LPORT   UID INODE LADDRS\n"
	assocTitle = " ASSOC     SOCK   STY SST ST HBKT ASSOC-ID TX_QUEUE RX_QUEUE UID INODE LPORT RPORT LADDRS <-> RADDRS HBINT INS OUTS\n"
)

// Addresses as /proc/net writes them on a host with the low byte first.
const (
	local4 = "0100007F"
	any4   = "00000000"
	any6   = "00000000000000000000000000000000"
	local6 = "00000000000000000000000001000000"
	link6  = "000080FE00000000FF9C0A5E2F000BFE"
	map6   = "0000000000000000FFFF00000100007F"
	long6  = "B80D0120020001000400030006000500"
)

// row returns a line of a table of sockets.
func row(local, peer string, state, tx, rx int, timer string, retrans, uid, probes, inode int) string {
	return fmt.Sprintf("   0: %s %s %02X %08X:%08X %s %08X %5d %8d %d 2 0000000000000000 0\n", local, peer, state, tx, rx, timer, retrans, uid, probes, inode)
}

// idle is the timer of a socket without one.
const idle = "00:00000000"

// scene returns the files of a system. A name with a slash at its end is a
// link, whose text is its target.
func scene() map[string]string {
	files := map[string]string{
		"etc/services":  "ssh 22/tcp # The Secure Shell\ndomain 53/udp\ndomain 53/tcp\nhttp 80/tcp\nwww-http 80/tcp\nhttps 443/tcp\nafs3-fileserver 7000/tcp\nx11 6000/tcp\n",
		"etc/protocols": "ip 0 IP\nicmp 1 ICMP\ntcp 6 TCP\nipv6-icmp 58 IPv6-ICMP\n",
		"etc/hosts":     "127.0.0.1 localhost\n::1 localhost\n192.0.2.7 a-very-long-name-of-a-host.example\n",
		"etc/passwd":    "root:x:0:0::/root:/bin/sh\nwww-data-of-hail:x:1000:1000::/:/bin/sh\n",
		"proc/net/tcp": inetTitle +
			row(any4+":0016", any4+":0000", 10, 0, 1, idle, 0, 0, 0, 101) +
			row(local4+":0050", any4+":0000", 10, 0, 0, idle, 0, 1000, 0, 102) +
			row(local4+":0016", local4+":9C41", 1, 36, 0, "01:00000019", 2, 0, 1, 103) +
			row(local4+":9C41", local4+":0016", 1, 0, 36, "02:000AFC60", 0, 1000, 0, 104) +
			row(local4+":9C42", local4+":0050", 6, 0, 0, "03:00001755", 0, 0, 0, 0) +
			row("070200C0:9C43", "096433C6:01BB", 2, 1, 0, "04:00000049", 3, 1000, 0, 105) +
			row("070200C0:9C44", "096433C6:01BB", 9, 0, 0, "07:00000001", 0, 7, 0, 106),
		"proc/net/tcp6": inetTitle +
			row(any6+":0016", any6+":0000", 10, 0, 0, idle, 0, 0, 0, 107) +
			row(local6+":0016", local6+":9C41", 4, 0, 0, idle, 0, 0, 0, 108) +
			row(link6+":0016", link6+":9C41", 5, 0, 0, idle, 0, 0, 0, 109) +
			row(map6+":0016", map6+":9C41", 11, 0, 0, idle, 0, 0, 0, 110) +
			row(long6+":0016", long6+":9C41", 8, 0, 0, idle, 0, 0, 0, 111),
		"proc/net/udp": inetTitle +
			row(local4+":0035", any4+":0000", 7, 0, 960, idle, 0, 0, 0, 112) +
			row(local4+":A029", local4+":0035", 1, 0, 0, idle, 0, 0, 0, 113) +
			row(local4+":A02A", local4+":0035", 3, 0, 0, "01:000000FF", 9, 0, 0, 114) + "x\n",
		"proc/net/udp6":      inetTitle + row(any6+":14E9", any6+":0000", 7, 0, 0, idle, 0, 0, 0, 115),
		"proc/net/udplite":   inetTitle + row(local4+":0035", any4+":0000", 7, 0, 0, idle, 0, 0, 0, 116),
		"proc/net/udplite6":  inetTitle + row(any6+":0035", any6+":0000", 7, 0, 0, idle, 0, 0, 0, 117),
		"proc/net/raw":       inetTitle + row(any4+":0001", any4+":0000", 7, 0, 0, idle, 0, 0, 0, 118) + row(local4+":00C8", local4+":0000", 1, 0, 0, idle, 4, 0, 0, 119),
		"proc/net/raw6":      inetTitle + row(any6+":003A", any6+":0000", 7, 0, 0, idle, 0, 0, 0, 120),
		"proc/net/sctp/eps":  epsTitle + "       0        0 2   10  29   7000    1000 121 127.0.0.1 10.0.0.1 \n       0        0 2   7  29   7001    0 122 0.0.0.0 \n",
		"proc/net/rt_cache":  "Iface\tDestination\tGateway \tFlags\t\tRefCnt\tUse\tMetric\tSource\t\tMTU\tWindow\tIRTT\tTOS\tHHRef\tHHUptod\tSpecDst\n",
		"proc/net/sctp/snmp": "SctpCurrEstab                   \t1\nSctpActiveEstabs                \t0\nSctpOutSCTPPacks                \t12\nSctpInPktSoftirq                \t3\nSctpT1InitExpireds              \t0\n",
		"proc/net/sctp/assocs": assocTitle +
			"       0        0 2   10  3  0    1        5        6     1000 123 7000  40000  127.0.0.1 10.0.0.1 <-> *127.0.0.1 10.0.0.2 10.0.0.3 \t    7500    10    10   10    0    0        0        1        0   212992   212992\n",
		"proc/net/unix": unixTitle +
			"0000000000000000: 00000002 00000000 00010000 0001 01 201 /run/a.sock\n" +
			"0000000000000000: 00000003 00000000 00000000 0001 03 202 /run/a.sock\n" +
			"0000000000000000: 00000002 00000000 00010000 0005 01 203 @abstract\n" +
			"0000000000000000: 00000002 00000000 00020000 0002 01 204\n" +
			"0000000000000000: 00000002 00000000 00060000 0003 02 205\n" +
			"0000000000000000: 00000002 00000000 00000000 0004 04 206\n" +
			"0000000000000000: 00000002 00000000 00000000 0009 00 207\n" +
			"0000000000000000: 0000000A 00000000 00000000 0001 05 12345678901\n",
		"proc/net/route": routeTitle +
			"eth0\t00000000\t010200C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n" +
			"averylongname12\t0000000A\t00000000\t0001\t0\t0\t0\t000000FF\t1440\t5000\t300\n" +
			"*\t0000070A\t00000000\t0201\t0\t0\t0\t0000FFFF\t0\t0\t0\n" +
			"lo\t0100007F\t00000000\t0005\t0\t0\t4294967295\tFFFFFFFF\t0\t0\t0\n",
		"proc/net/ipv6_route": "20010db8000100020000000000000000 40 00000000000000000000000000000000 00 00000000000000000000000000000000 00000100 00000001 00000000 00000001     eth0\n" +
			"00000000000000000000000000000000 00 00000000000000000000000000000000 00 fe800000000000000000000000000001 00000400 00000005 00000007 00450003     eth0\n" +
			"00000000000000000000000000000000 00 00000000000000000000000000000000 00 00000000000000000000000000000000 ffffffff 00000001 00000000 00200200       lo\n" +
			"00000000000000000000000000000001 80 00000000000000000000000000000000 00 00000000000000000000000000000000 00000000 00000012 00000000 80200001       lo\n" +
			"20010db8000100020003000400050006 7f 20010db8000000000000000000000000 20 20010db8000100020003000400050006 00000100 00000002 00000003 ffffffff     eth0\n",
		"proc/net/igmp":  "Idx\tDevice    : Count Querier\tGroup    Users Timer\tReporter\n1\tlo        :     1      V3\n\t\t\t\t010000E0     1 0:00000000\t\t0\n2\teth0      :     1      V3\n\t\t\t\tFB0000E0    12 0:00000000\t\t0\n",
		"proc/net/igmp6": "1    lo              ff020000000000000000000000000001     1 0000000C 0\n2    eth0            ff0200000000000000000001ff5b8d62     3 0000000C 0\n",
		"proc/net/snmp": "Ip: Forwarding DefaultTTL InReceives InHdrErrors InDiscards ReasmOKs OutRequests\nIp: 2 64 10 0 0 3 9\n" +
			"Icmp: InMsgs InErrors InCsumErrors InDestUnreachs InEchos OutMsgs OutErrors OutDestUnreachs\nIcmp: 2 0 1 1 0 3 0 2\n" +
			"IcmpMsg: InType3 OutType3\nIcmpMsg: 1 2\nTcp: RtoAlgorithm ActiveOpens InSegs InCsumErrors\nTcp: 1 7 100 4\n" +
			"Udp: InDatagrams NoPorts IgnoredMulti\nUdp: 5 0 6\nUdpLite: InDatagrams\nUdpLite: 1\n",
		"proc/net/netstat": "TcpExt: SyncookiesSent TW TCPHPHits TCPNew\nTcpExt: 0 3 0 5\nIpExt: InOctets\nIpExt: 18446744073709551615\n",
		"proc/net/snmp6": "Ip6InReceives                   \t11\nIp6InHdrErrors                  \t0\nIp6InOctets                     \t700\nIcmp6InMsgs                     \t0\n" +
			"Icmp6InDestUnreachs             \t0\nIcmp6InRouterSolicits           \t2\nIcmp6OutEchos                   \t1\nIcmp6InType135                  \t4\nUdp6InDatagrams                 \t0\nUdpLite6InDatagrams             \t1\n",
	}
	for pid, p := range map[string]struct {
		cmdline, comm string
		inodes        []int
	}{
		"100": {"/usr/sbin/sshd\x00-D\x00", "sshd", []int{101, 107, 103}},
		"200": {"sshd: someone [priv]\x00", "sshd", []int{202}},
		"300": {"bin/a-long-name-of-a-program\x00", "a-long-name-of-", []int{104, 121, 123}},
		"400": {"", "gone", []int{112}},
	} {
		files["proc/"+pid+"/cmdline"] = p.cmdline
		files["proc/"+pid+"/comm"] = p.comm + "\n"
		files["proc/"+pid+"/stat"] = pid + " (" + p.comm + ") S 1 1 1 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 1 0 0\n"
		for i, inode := range p.inodes {
			files["proc/"+pid+"/fd/"+strconv.Itoa(3+i)+"/"] = "socket:[" + strconv.Itoa(inode) + "]"
		}
	}
	return files
}

// without returns files without those whose names have one of names in them.
func without(files map[string]string, names ...string) map[string]string {
	out := maps.Clone(files)
	maps.DeleteFunc(out, func(name, _ string) bool {
		return slices.ContainsFunc(names, func(s string) bool { return strings.Contains(name, s) })
	})
	return out
}

// memory returns a file system in memory with files.
func memory(t testing.TB, files map[string]string) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMem()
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
	mkdir("proc")
	mkdir("etc")
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if link, ok := strings.CutSuffix(name, "/"); ok {
			mkdir(path.Dir(link))
			if err := mem.Symlink(files[name], link); err != nil {
				t.Fatal(err)
			}
			continue
		}
		mkdir(path.Dir(name))
		f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(files[name]))
		_ = f.Close()
	}
	return mem
}

// fakeNet gives the routes of the file proc/net/route, and links.
type fakeNet struct {
	routes string
	links  []applet.Link
	addrs  []applet.Addr
}

func (f fakeNet) Dump(kind applet.NetKind, _ int) (*applet.NetObjects, error) {
	objs := &applet.NetObjects{Links: slices.Clone(f.links), Addrs: f.addrs}
	index := make(map[string]int)
	for i, line := range strings.Split(strings.TrimSpace(f.routes), "\n") {
		w := strings.Fields(line)
		if i == 0 || len(w) < 11 {
			continue
		}
		if index[w[0]] == 0 && w[0] != "*" {
			index[w[0]] = 100 + i
			objs.Links = append(objs.Links, applet.Link{Index: 100 + i, Name: w[0]})
		}
		num := func(j, base int) uint32 { v, _ := strconv.ParseUint(w[j], base, 32); return uint32(v) }
		addr := func(j int) netip.Addr {
			b, _ := hex.DecodeString(w[j])
			slices.Reverse(b)
			a, _ := netip.AddrFromSlice(b)
			return a
		}
		r := applet.Route{
			Family: 2, Dst: addr(1), Table: 254, Type: 1, OutIndex: index[w[0]], Metric: num(6, 10), HasMetrics: true,
			Window: num(9, 10), RTT: num(10, 10) << 3,
		}
		mask := addr(7).As4()
		r.DstLen, _ = net.IPMask(mask[:]).Size()
		if flags := num(3, 16); flags&2 != 0 {
			r.Gateway = addr(2)
		} else if flags&0x200 != 0 {
			r.Type = 7
		}
		if mtu := num(8, 10); mtu != 0 {
			r.AdvMSS = mtu - 40
		}
		objs.Routes = append(objs.Routes, r)
	}
	if kind != applet.NetRoutes {
		objs.Routes = nil
	}
	return objs, nil
}

func (fakeNet) Change(applet.NetChange) error { return errors.ErrUnsupported }

func (fakeNet) NSID(any) (int32, error) { return 0, errors.ErrUnsupported }

// resolver knows the names of the file etc/hosts of scene.
type resolver struct{}

func (resolver) Lookup(context.Context, string, string) ([]string, error) {
	return nil, errors.ErrUnsupported
}

func (resolver) LookupCNAME(context.Context, string) (string, error) {
	return "", errors.ErrUnsupported
}

func (resolver) LookupAddr(_ context.Context, addr string) (string, error) {
	switch addr {
	case "127.0.0.1", "::1":
		return "localhost", nil
	case "192.0.2.7":
		return "a-very-long-name-of-a-host.example", nil
	}
	return "", &net.DNSError{Err: "no such host", Name: addr, IsNotFound: true}
}

// answer is what a program answers to a command line.
type answer struct {
	Run, Stdout, Stderr string
	Status              int
}

// runWith runs the applet on the host h with the command line run.
func runWith(ctx context.Context, t testing.TB, fsys *vfs.Mem, h applet.Host, run string) answer {
	t.Helper()
	var stdout, stderr bytes.Buffer
	h.Users = &applet.FileUsers{FS: fsys}
	h.Resolver = resolver{}
	res := Netstat.Run(ctx, &applet.Invocation{
		Applet: "netstat", Args: strings.Fields(run), Env: applet.Environ{"LC_ALL=C.UTF-8"}, Dir: "/", FS: fsys, Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Host: h,
	})
	return answer{Run: run, Stdout: stdout.String(), Stderr: maskUsage(stderr.String()), Status: res.Status}
}

// runNetstat runs the applet on a Linux system with files.
func runNetstat(t testing.TB, files map[string]string, run string) answer {
	t.Helper()
	mem := memory(t, files)
	procs := &applet.FileProcs{FS: mem}
	return runWith(t.Context(), t, mem, applet.Host{
		Procs: procs, SocketTable: &applet.ProcSockets{Procs: procs}, NetConfig: fakeNet{routes: files["proc/net/route"]},
	}, run)
}

// maskUsage replaces the usage of a program, which is its own (D53).
func maskUsage(s string) string {
	for _, word := range []string{"usage:", "Usage:"} {
		if i := strings.Index(s, word); i >= 0 {
			return s[:i] + "USAGE\n"
		}
	}
	return s
}

// scenes are the systems of the cases. A case names one before its command
// line, as in "bare: netstat -s".
func scenes() map[string]map[string]string {
	return map[string]map[string]string{
		"":     scene(),
		"bare": without(scene(), "proc/net"),
		"old":  without(scene(), "6", "sctp", "udplite", "rt_cache"),
	}
}

// split returns the files and the command line of a case.
func split(run string) (files map[string]string, args string) {
	name, rest, ok := strings.Cut(run, ": ")
	if !ok {
		name, rest = "", run
	}
	return scenes()[name], rest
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

// golden is an answer in golden.yaml, with its lines.
type golden struct {
	Run    string   `yaml:"run"`
	Stdout []string `yaml:"stdout,omitempty"`
	Stderr []string `yaml:"stderr,omitempty"`
	Status int      `yaml:"status"`
}

// little says that this host has its low byte first, as the addresses in
// scene.
var little = hostOrder()

func hostOrder() bool {
	a := nativeAddr4(0x0100007f)
	return a == netip.AddrFrom4([4]byte{127, 0, 0, 1})
}

// TestGolden runs the command lines of testdata/cases.yaml, and compares the
// answers with those of netstat of net-tools 2.10 in testdata/golden.yaml.
// [TestRecord] writes that file.
func TestGolden(t *testing.T) {
	if !little {
		t.Skip("the files hold the addresses of a host with the low byte first")
	}
	var runs []string
	readYAML(t, "cases.yaml", &runs)
	var answers []golden
	readYAML(t, "golden.yaml", &answers)
	want := make(map[string]golden)
	for _, a := range answers {
		want[a.Run] = a
	}
	for _, run := range runs {
		t.Run(run, func(t *testing.T) {
			w, ok := want[run]
			if !ok {
				t.Fatal("no answer in golden.yaml. Record it again")
			}
			files, args := split(run)
			got := runNetstat(t, files, args)
			for _, x := range []struct {
				name, got string
				want      []string
			}{{"stdout", got.Stdout, w.Stdout}, {"stderr", got.Stderr, w.Stderr}} {
				text := ""
				for _, l := range x.want {
					text += l + "\n"
				}
				if x.got != text {
					t.Errorf("%s\ngot:\n%s\nwant:\n%s", x.name, x.got, text)
				}
			}
			if got.Status != w.Status {
				t.Errorf("status %d, want %d", got.Status, w.Status)
			}
		})
	}
}

// TestLinks checks the table of the links against rows that the reference
// printed for links of the same state.
func TestLinks(t *testing.T) {
	stats := func(n uint64) *applet.LinkStats {
		return &applet.LinkStats{RxPackets: n, RxErrors: 1, RxDropped: 2, RxMissedErrors: 3, RxFIFOErrors: 4, TxPackets: 5, TxErrors: 6, TxDropped: 7, TxFIFOErrors: 8}
	}
	conf := fakeNet{
		links: []applet.Link{
			{Index: 1, Name: "lo", Flags: 0x49, MTU: 65536, Stats: stats(50)},
			{Index: 2, Name: "eth10", Flags: 0x1043, MTU: 1500, Stats: stats(0)},
			{Index: 3, Name: "eth2", Flags: 0x17a7 | 0x8000 | 0x40, MTU: 1500, Stats: stats(123456789)},
			{Index: 4, Name: "down", Flags: 0x82, MTU: 1500, Stats: stats(0)},
			{Index: 5, Name: "bad\x1bname", Flags: 0x1, MTU: 1500},
		},
		addrs: []applet.Addr{{Index: 3, Label: "eth2:10"}, {Index: 3, Label: "eth2:2"}, {Index: 3, Label: "eth2"}},
	}
	mem := memory(t, nil)
	title := "Kernel Interface table\nIface             MTU    RX-OK RX-ERR RX-DRP RX-OVR    TX-OK TX-ERR TX-DRP TX-OVR Flg\n"
	want := title +
		"bad?name         1500      - no statistics available -                        U\n" +
		"eth2             1500 123456789      1      5 4             5      6      7      8 ABDMmdPNORU\n" +
		"eth2:2           1500      - no statistics available -                        ABDMmdPNORU\n" +
		"eth2:10          1500      - no statistics available -                        ABDMmdPNORU\n" +
		"eth10            1500        0      1      5 4             5      6      7      8 BMRU\n" +
		"lo              65536       50      1      5 4             5      6      7      8 LRU\n"
	got := runWith(t.Context(), t, mem, applet.Host{NetConfig: conf}, "netstat -i")
	if got.Stdout != want || got.Status != 0 || got.Stderr != "" {
		t.Errorf("got %+v\nwant %s", got, want)
	}
	got = runWith(t.Context(), t, mem, applet.Host{NetConfig: conf}, "netstat -ia")
	if !strings.Contains(got.Stdout, "\ndown             1500        0      1      5 4             5      6      7      8 BO\n") {
		t.Errorf("-ia: %s", got.Stdout)
	}
	if got := runWith(t.Context(), t, mem, applet.Host{}, "netstat -i"); got.Status != 1 || got.Stderr == "" {
		t.Errorf("a system without links: %+v", got)
	}
}

func TestCompareNames(t *testing.T) {
	names := []string{"1a", "E1", "a.9", "a.10", "a:1", "d007", "d07", "d7", "e1x2", "e1x10", "eth", "eth2", "eth10", "lo"}
	for i := range names {
		for j := range names {
			got := compareNames(names[i], names[j])
			if (got < 0) != (i < j) || (got == 0) != (i == j) {
				t.Errorf("compareNames(%q, %q) = %d", names[i], names[j], got)
			}
		}
	}
}

// partTable is a system that gives fewer fields than Linux.
type partTable struct {
	has     applet.SocketFields
	sockets map[applet.SocketKind][]applet.Socket
}

func (p partTable) ListSockets(_ context.Context, q applet.SocketQuery) (*applet.SocketList, error) {
	list, ok := p.sockets[q.Kind]
	if !ok {
		return nil, fmt.Errorf("sockets of the kind %v: %w", q.Kind, errors.ErrUnsupported)
	}
	out := &applet.SocketList{Has: p.has}
	for _, s := range list {
		if q.Family == 0 || s.Family == q.Family || s.Family == 0 {
			out.Sockets = append(out.Sockets, s)
		}
	}
	return out, nil
}

func (partTable) ListMulticast() ([]applet.GroupMember, error) {
	return []applet.GroupMember{{Link: "en0", Group: netip.MustParseAddr("ff02::fb")}, {Link: "en0", Group: netip.MustParseAddr("224.0.0.251")}}, nil
}

// TestOtherSystems checks what the applet prints and refuses on a system that
// gives fewer fields.
func TestOtherSystems(t *testing.T) {
	end := netip.MustParseAddrPort
	windows := partTable{has: applet.SocketOwners, sockets: map[applet.SocketKind][]applet.Socket{
		applet.SocketTCP: {
			{Kind: applet.SocketTCP, Family: 4, State: applet.SocketListening, Local: end("0.0.0.0:135"), Peer: end("0.0.0.0:0"), Owners: []applet.SocketOwner{{PID: 900, Command: "svchost.exe"}}},
			{Kind: applet.SocketTCP, Family: 4, State: applet.SocketEstablished, Local: end("192.0.2.7:50000"), Peer: end("198.51.100.9:443")},
		},
		applet.SocketUDP: {{Kind: applet.SocketUDP, Family: 6, State: applet.SocketClosed, Local: end("[::]:5353"), Peer: end("[::]:0")}},
	}}
	mac := partTable{has: applet.SocketOwners | applet.SocketQueues | applet.SocketUser | applet.SocketListen, sockets: map[applet.SocketKind][]applet.Socket{
		applet.SocketTCP: {{Kind: applet.SocketTCP, Family: 4, State: applet.SocketListening, SendQ: 128, Local: end("127.0.0.1:22"), Peer: end("0.0.0.0:0"), UID: 501}},
		applet.SocketRaw: {{Kind: applet.SocketRaw, Family: 4, State: applet.SocketClosed, Protocol: 1, Local: end("0.0.0.0:0"), Peer: end("0.0.0.0:0")}},
		applet.SocketUnix: {
			{Kind: applet.SocketUnix, State: applet.SocketListening, Type: applet.SocketStream, Path: "/var/run/a"},
			{Kind: applet.SocketUnix, State: applet.SocketEstablished, Type: applet.SocketDgram},
		},
	}}
	openbsd := mac
	openbsd.has &^= applet.SocketListen
	const inet = "Active Internet connections (servers and established)\nProto Recv-Q Send-Q Local Address           Foreign Address         State      "
	const domain = "Active UNIX domain sockets (servers and established)\nProto RefCnt Flags       Type       State         I-Node   Path\n"
	for _, tt := range []struct {
		name, run string
		table     applet.SocketTable
		stdout    string
		stderr    string
		status    int
	}{
		{"windows", "netstat -anp", windows, inet + " PID/Program name    \n" +
			"tcp        -      - 0.0.0.0:135             0.0.0.0:*               LISTEN      900/svchost.exe     \n" +
			"tcp        -      - 192.0.2.7:50000         198.51.100.9:443        ESTABLISHED -                   \n" +
			"udp6       -      - :::5353                 :::*                                -                   \n" +
			strings.Replace(domain, "Path", "PID/Program name     Path", 1), "", 0},
		{"windows", "netstat -tane", windows, "", "netstat: -e: the system does not give this for sockets of the kind tcp\n", 1},
		{"windows", "netstat -tano", windows, "", "netstat: -o: the system does not give this for sockets of the kind tcp\n", 1},
		{"windows", "netstat -xa", windows, domain, "netstat: no support for `AF UNIX' on this system.\n", 1},
		{"windows", "netstat -w", windows, "", "netstat: no support for `AF INET (raw)' on this system.\n", 1},
		{"windows", "netstat -s", windows, "", "netstat: -s: the system does not give the counters of the protocols in /proc\n", 1},
		{"windows", "netstat -r", windows, "", "netstat: -r: ", 1},
		{"mac", "netstat -ane", mac, inet + " User       Inode     \n" +
			"tcp        0      0 127.0.0.1:22            0.0.0.0:*               LISTEN      501        -         \n" +
			"raw        0      0 0.0.0.0:1               0.0.0.0:*               7           0          -         \n" + domain +
			"unix  -      [ ACC ]     STREAM     LISTENING     -        /var/run/a\nunix  -      [ ]         DGRAM      CONNECTED     -        \n", "", 0},
		{"mac", "netstat -gn", mac, "IPv6/IPv4 Group Memberships\nInterface       RefCnt Group\n--------------- ------ ---------------------\n" +
			"en0             -      224.0.0.251\nen0             -      ff02::fb\n", "", 0},
		{"openbsd", "netstat -xl", openbsd, "", "netstat: the system does not say which sockets of the kind unix listen\n", 1},
	} {
		got := runWith(t.Context(), t, memory(t, nil), applet.Host{SocketTable: tt.table}, tt.run)
		if got.Status != tt.status || !strings.HasPrefix(got.Stderr, tt.stderr) || tt.stderr == "" && got.Stderr != "" || tt.stdout != "" && got.Stdout != tt.stdout {
			t.Errorf("%s: %s: status %d, stderr %q, stdout:\n%s\nwant %d, %q\n%s", tt.name, tt.run, got.Status, got.Stderr, got.Stdout, tt.status, tt.stderr, tt.stdout)
		}
	}
}

// stopClock ends the context of a run at the second sleep.
type stopClock struct {
	sleeps int
	stop   context.CancelFunc
}

func (*stopClock) Now() time.Time { return time.Unix(0, 0) }

func (c *stopClock) Sleep(ctx context.Context, _ time.Duration) error {
	if c.sleeps++; c.sleeps == 2 {
		c.stop()
	}
	return ctx.Err()
}

// TestContinuous checks that -c lists again, and stops with the context.
func TestContinuous(t *testing.T) {
	mem := memory(t, scene())
	procs := &applet.FileProcs{FS: mem}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	got := runWith(ctx, t, mem, applet.Host{Clock: &stopClock{stop: cancel}, Procs: procs, SocketTable: &applet.ProcSockets{Procs: procs}}, "netstat -tnc")
	if n := strings.Count(got.Stdout, "Active Internet"); n != 2 {
		t.Errorf("%d lists, want 2: %+v", n, got)
	}
}

// FuzzFiles gives the applet files of /proc/net with random text.
func FuzzFiles(f *testing.F) {
	for name, text := range scene() {
		if strings.HasPrefix(name, "proc/net/") {
			f.Add(text)
		}
	}
	f.Fuzz(func(t *testing.T, text string) {
		files := scene()
		for name := range files {
			if strings.HasPrefix(name, "proc/net/") && name != "proc/net/route" {
				files[name] = text
			}
		}
		for _, run := range []string{"netstat -aneop", "netstat -s", "netstat -s6", "netstat -r6nFC", "netstat -gn"} {
			got := runNetstat(t, files, run)
			for _, c := range []byte(got.Stdout + got.Stderr) {
				if c < ' ' && c != '\n' || c == 0x7f {
					t.Fatalf("%s: the byte %#x in the output", run, c)
				}
			}
		}
	})
}
