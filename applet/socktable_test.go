package applet

import (
	"context"
	"encoding/binary"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/xo/hail/vfs"
)

// structure is a structure of a kernel that a test builds.
type structure []byte

func (s structure) u8(off int, v byte)     { s[off] = v }
func (s structure) u16(off int, v uint16)  { binary.NativeEndian.PutUint16(s[off:], v) }
func (s structure) u32(off int, v uint32)  { binary.NativeEndian.PutUint32(s[off:], v) }
func (s structure) u64(off int, v uint64)  { binary.NativeEndian.PutUint64(s[off:], v) }
func (s structure) port(off int, v uint16) { binary.BigEndian.PutUint16(s[off:], v) }

// addr puts the address a at the end of the 16 bytes at off, as struct
// in_addr_4in6 holds it.
func (s structure) addr(off int, a string) {
	b := netip.MustParseAddr(a).AsSlice()
	copy(s[off+16-len(b):], b)
}

// path puts a struct sockaddr_un with the path p at off.
func (s structure) path(off int, p string) {
	s[off], s[off+1] = byte(len(p)+3), 1
	copy(s[off+2:], p)
}

// macTable returns a table pcblist_n of macOS with one socket of TCP that
// listens and one with a peer.
func macTable() []byte {
	gen := make(structure, macGenSize)
	gen.u32(0, macGenSize)
	out := append([]byte(nil), gen...)
	add := func(kind uint32, size int, fill func(s structure)) {
		s := make(structure, align8(size))
		s.u32(0, uint32(size))
		s.u32(4, kind)
		fill(s)
		out = append(out, s...)
	}
	add(macItemInet, 104, func(s structure) {
		s.port(18, 22)
		s.u8(44, bsdVflag4|bsdVflag6)
	})
	add(macItemSocket, macSocketSize, func(s structure) {
		s.u32(20, bsdAcceptConn)
		s.u16(44, 1)
		s.u16(48, 128)
		s.u32(68, 77)
	})
	add(macItemRecvBuf, 32, func(s structure) { s.u32(8, 99) })
	add(macItemSendBuf, 32, func(structure) {})
	add(0x008, 40, func(structure) {})
	add(macItemTCP, 208, func(s structure) { s.u32(36, 1) })
	add(macItemInet, 104, func(s structure) {
		s.port(18, 50000)
		s.port(16, 443)
		s.addr(64, "192.0.2.7")
		s.addr(48, "198.51.100.9")
		s.u8(44, bsdVflag4)
	})
	add(macItemSocket, macSocketSize, func(s structure) {
		s.u32(64, 501)
		s.u32(68, 78)
	})
	add(macItemRecvBuf, 32, func(s structure) { s.u32(8, 5) })
	add(macItemSendBuf, 32, func(s structure) { s.u32(8, 6) })
	add(macItemTCP, 208, func(s structure) { s.u32(36, 4) })
	return append(out, gen...)
}

// v6Only is the attribute that the readers add.
func v6Only(v byte) []SocketAttr { return []SocketAttr{{Type: inetDiagV6Only, Value: []byte{v}}} }

// end returns the address and the port s.
func end(s string) netip.AddrPort { return netip.MustParseAddrPort(s) }

func TestDecodeMacSockets(t *testing.T) {
	got, err := decodeMacSockets(SocketTCP, macTable())
	want := []Socket{
		{
			Kind: SocketTCP, Family: 6, State: SocketListening, Type: SocketStream, Protocol: 6, RecvQ: 1, SendQ: 128,
			Local: end("[::]:22"), Peer: end("[::]:0"), Owners: []SocketOwner{{PID: 77, FD: -1}}, Attrs: v6Only(0),
		},
		{
			Kind: SocketTCP, Family: 4, State: SocketEstablished, Type: SocketStream, Protocol: 6, RecvQ: 5, SendQ: 6,
			Local: end("192.0.2.7:50000"), Peer: end("198.51.100.9:443"), UID: 501, Owners: []SocketOwner{{PID: 78, FD: -1}},
		},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v\nwant %+v", got, err, want)
	}
	if _, err := decodeMacSockets(SocketTCP, macTable()[:190]); !errors.Is(err, errLayout) {
		t.Errorf("a table that ends early: %v", err)
	}
}

// freebsdTable returns a table pcblist of TCP of FreeBSD with one socket, and
// the table of files that names its process.
func freebsdTable() (sockets, files []byte) {
	gen := make(structure, 32)
	gen.u64(0, 32)
	s := make(structure, fbsdTCPSize)
	s.u64(0, fbsdTCPSize)
	s.port(8+254, 22)
	s.port(8+252, 50000)
	s.addr(8+272, "fe80:2::1")
	s.addr(8+256, "fe80:2::2")
	s.u8(8+392, bsdVflag6)
	s.u32(568, 4)
	so := s[16:]
	so.u64(8, 0xfffff80001234500)
	so.u32(120, 1001)
	so.u32(168, 7)
	so.u32(204, 8)
	f := make(structure, 2*fbsdFileSize)
	for i, kind := range []uint16{1, dtypeSocket} {
		g := f[i*fbsdFileSize:]
		g.u64(0, fbsdFileSize)
		g.u32(8, 77)
		g.u32(16, uint32(3+i))
		g.u16(32, kind)
		g.u64(56, 0xfffff80001234500)
	}
	return append(append(append([]byte(nil), gen...), s...), gen...), f
}

func TestDecodeFreeBSDSockets(t *testing.T) {
	table, files := freebsdTable()
	got, err := decodeFreeBSDSockets(SocketTCP, table)
	if err != nil {
		t.Fatal(err)
	}
	owners, err := decodeFreeBSDSocketFiles(files)
	if err != nil {
		t.Fatal(err)
	}
	addOwners(got, owners)
	want := []Socket{{
		Kind: SocketTCP, Family: 6, State: SocketEstablished, Type: SocketStream, Protocol: 6, RecvQ: 7, SendQ: 8, Interface: 2,
		Local: end("[fe80::1]:22"), Peer: end("[fe80::2]:50000"), UID: 1001, Cookie: 0xfffff80001234500,
		Owners: []SocketOwner{{PID: 77, FD: 4}}, Attrs: v6Only(1),
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	if _, err := decodeFreeBSDSockets(SocketUDP, table); !errors.Is(err, errLayout) {
		t.Errorf("a table with other records: %v", err)
	}
}

func TestDecodeNetBSDSockets(t *testing.T) {
	s := make(structure, nbsdPCBSize)
	s.u64(16, 0xffff800012345600)
	s.u32(24, afInet)
	s.u32(44, 3)
	s.u32(48, 4)
	s.u64(56, 1)
	s.u64(64, 2)
	copy(s[72:], []byte{16, afInet, 0, 22, 127, 0, 0, 1})
	copy(s[336:], []byte{16, afInet, 0xc3, 0x50, 127, 0, 0, 2})
	got, err := decodeNetBSDSockets(SocketTCP, s)
	want := []Socket{{
		Kind: SocketTCP, Family: 4, State: SocketEstablished, Type: SocketStream, Protocol: 6, RecvQ: 1, SendQ: 2,
		Local: end("127.0.0.1:22"), Peer: end("127.0.0.2:50000"), Cookie: 0xffff800012345600,
	}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v\nwant %+v", got, err, want)
	}
	u := make(structure, nbsdPCBSize)
	u.u32(28, SocketDgram)
	u.path(72, "/var/run/log")
	got, err = decodeNetBSDSockets(SocketUnix, u)
	want = []Socket{{Kind: SocketUnix, State: SocketClosed, Type: SocketDgram, Path: "/var/run/log"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v\nwant %+v", got, err, want)
	}
	f := make(structure, nbsdFileSize)
	f.u32(16, dtypeSocket)
	f.u64(64, 5)
	f.u32(104, 77)
	f.u32(108, 3)
	owners, err := decodeNetBSDSocketFiles(f)
	if err != nil || !reflect.DeepEqual(owners, map[uint64][]SocketOwner{5: {{PID: 77, FD: 3}}}) {
		t.Errorf("owners %v, %v", owners, err)
	}
}

func TestDecodeOpenBSDSockets(t *testing.T) {
	file := func(fill func(s structure)) []byte {
		s := make(structure, obsdFileSize)
		s.u32(16, dtypeSocket)
		fill(s)
		return s
	}
	tcp := file(func(s structure) {
		s.u32(40, 1000)
		s.u16(272, SocketStream)
		s.u32(288, 6)
		s.u32(292, afInet)
		s.port(304, 22)
		copy(s[308:], []byte{127, 0, 0, 1})
		s.u32(376, 77)
		s.u32(380, 3)
		copy(s[400:], "sshd")
		s.u32(596, 1)
	})
	path := file(func(s structure) {
		s.u16(272, SocketStream)
		s.u32(292, diagUnix)
		s.u32(276, bsdIsConnected)
		copy(s[488:], "/dev/log")
	})
	other := make([]byte, obsdFileSize)
	table := append(append(append([]byte(nil), tcp...), path...), other...)
	got, err := decodeOpenBSDSockets(SocketTCP, table)
	want := []Socket{{
		Kind: SocketTCP, Family: 4, State: SocketListening, Type: SocketStream, Protocol: 6, Local: end("127.0.0.1:22"), Peer: end("0.0.0.0:0"),
		UID: 1000, Owners: []SocketOwner{{PID: 77, FD: 3, Command: "sshd"}},
	}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v\nwant %+v", got, err, want)
	}
	got, err = decodeOpenBSDSockets(SocketUnix, table)
	want = []Socket{{Kind: SocketUnix, State: SocketEstablished, Type: SocketStream, Path: "/dev/log", UID: -1}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v\nwant %+v", got, err, want)
	}
	all := []Socket{{Kind: SocketTCP, Local: end("127.0.0.1:22"), Peer: end("0.0.0.0:0"), UID: -1}, {Kind: SocketTCP, Local: end("127.0.0.1:23"), UID: -1}}
	owned, _ := decodeOpenBSDSockets(SocketTCP, tcp)
	joinOwners(all, owned)
	if len(all[0].Owners) != 1 || all[1].Owners != nil || all[0].UID != 1000 || all[1].UID != -1 {
		t.Errorf("owners %+v", all)
	}
}

func TestDecodeWindowsSockets(t *testing.T) {
	b := make(structure, 4+2*24)
	b.u32(0, 2)
	r := b[4:]
	r.u32(0, 2)
	r.port(8, 135)
	r.u32(16, 0x1234)
	r.u32(20, 900)
	r = b[28:]
	r.u32(0, 5)
	copy(r[4:], []byte{192, 0, 2, 7})
	r.port(8, 50000)
	copy(r[12:], []byte{198, 51, 100, 9})
	r.port(16, 443)
	r.u32(20, 901)
	got, err := decodeWindowsSockets(SocketTCP, 4, b)
	want := []Socket{
		{
			Kind: SocketTCP, Family: 4, State: SocketListening, Type: SocketStream, Protocol: 6, Local: end("0.0.0.0:135"), Peer: end("0.0.0.0:0"),
			Owners: []SocketOwner{{PID: 900, FD: -1}},
		},
		{
			Kind: SocketTCP, Family: 4, State: SocketEstablished, Type: SocketStream, Protocol: 6, Local: end("192.0.2.7:50000"),
			Peer: end("198.51.100.9:443"), Owners: []SocketOwner{{PID: 901, FD: -1}},
		},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v\nwant %+v", got, err, want)
	}
	u := make(structure, 4+28)
	u.u32(0, 1)
	copy(u[4:], netip.MustParseAddr("fe80::1").AsSlice())
	u.u32(20, 9)
	u.port(24, 5353)
	u.u32(28, 902)
	got, err = decodeWindowsSockets(SocketUDP, 6, u)
	want = []Socket{{
		Kind: SocketUDP, Family: 6, State: SocketClosed, Type: SocketDgram, Protocol: 17, Local: end("[fe80::1]:5353"), Peer: end("[::]:0"),
		Interface: 9, Owners: []SocketOwner{{PID: 902, FD: -1}},
	}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v\nwant %+v", got, err, want)
	}
	b.u32(0, 3)
	if _, err := decodeWindowsSockets(SocketTCP, 4, b); !errors.Is(err, errLayout) {
		t.Errorf("a count that is too high: %v", err)
	}
}

// procNet returns a part Procs with the files files of /proc/net.
func procNet(t testing.TB, files map[string]string) Procs {
	t.Helper()
	mem := vfs.NewMem()
	for _, d := range []string{"proc", "proc/net", "proc/net/sctp"} {
		if err := mem.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range files {
		f, err := vfs.OpenFile(mem, "proc/net/"+name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(data))
		_ = f.Close()
	}
	return &FileProcs{FS: mem}
}

// little says that this host has its low byte first. The addresses of
// /proc/net have the order of the host.
var little = binary.NativeEndian.Uint16([]byte{1, 0}) == 1

func TestProcSockets(t *testing.T) {
	if !little {
		t.Skip("the addresses of the files are those of a host with the low byte first")
	}
	p := &ProcSockets{Procs: procNet(t, map[string]string{
		"tcp": "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n" +
			"   0: 0100007F:0016 00000000:0000 0A 00000000:00000001 00:00000000 00000000  1000        0 777 1 0000 100 0 0 10 0\n" +
			"a line of another kind\n" +
			"   1: 0100007F:0016 0200007F:C350 01 00000024:00000000 02:000000C8 00000003     0        2 778 1 0000 100 0 0 10 0\n",
		"tcp6": "  sl  local_address\n   0: 0000000000000000FFFF00000100007F:0050 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 779 1\n",
		"unix": "Num       RefCount Protocol Flags    Type St Inode Path\n" +
			"00000000a1b2c3d4: 00000002 00000000 00010000 0001 01 601 /run/a b\n0000000000000000: 00000003 00000000 00000000 0001 03 602\n",
		"icmp":     "  sl  local_address\n   0: 0100007F:0007 0200007F:0000 01 00000000:00000000 00:00000000 00000000  1000        0 780 2 0000000000000000 0\n",
		"sctp/eps": " ENDPT     SOCK   STY SST HBKT LPORT   UID INODE LADDRS\n",
		"sctp/assocs": " ASSOC     SOCK   STY SST ST HBKT ASSOC-ID TX_QUEUE RX_QUEUE UID INODE LPORT RPORT LADDRS <-> RADDRS\n" +
			"  e1 0 2 1 3 0 9 0 0 501 7000 29 40 127.0.0.1 <-> *127.0.0.2 1000 2 2 0 0 0 0 0\n",
		"netlink": "sk               Eth Pid        Groups   Rmem     Wmem     Dump  Locks    Drops    Inode\n0000000000000000 0   2400       00000001 5        0        0     2        0        801     \n",
		"packet":  "sk               RefCnt Type Proto  Iface R Rmem   User   Inode\n0000000000000000 3      3    0003   2     1 9      0      701   \n",
	})}
	list, err := p.ListSockets(t.Context(), SocketQuery{Kind: SocketTCP})
	if err != nil {
		t.Fatal(err)
	}
	want := []Socket{
		{Kind: SocketTCP, Family: 4, State: SocketListening, Local: end("127.0.0.1:22"), Peer: end("0.0.0.0:0"), RecvQ: 1, UID: 1000, Inode: 777},
		{Kind: SocketTCP, Family: 4, State: SocketEstablished, Local: end("127.0.0.1:22"), Peer: end("127.0.0.2:50000"), SendQ: 36, Inode: 778, Timer: 2, Expires: 2000, Retrans: 3, Probes: 2},
		{Kind: SocketTCP, Family: 6, State: SocketListening, Local: end("[::ffff:127.0.0.1]:80"), Peer: end("[::]:0"), Inode: 779},
	}
	if list.Malformed != 1 || len(list.Sockets) != len(want) {
		t.Fatalf("%d bad lines, sockets %+v", list.Malformed, list.Sockets)
	}
	for i, w := range want {
		g := list.Sockets[i]
		g.Type, g.Protocol, g.RefCount = 0, 0, 0
		if !reflect.DeepEqual(g, w) {
			t.Errorf("got %+v\nwant %+v", g, w)
		}
	}
	list, err = p.ListSockets(t.Context(), SocketQuery{Kind: SocketUnix})
	if err != nil || len(list.Sockets) != 2 || list.Sockets[0].Path != "/run/a b" || list.Sockets[0].State != SocketListening || list.Sockets[1].State != SocketEstablished || list.Sockets[0].Address != 0xa1b2c3d4 || list.Sockets[1].Address != 0 {
		t.Errorf("unix: %+v, %v", list, err)
	}
	list, err = p.ListSockets(t.Context(), SocketQuery{Kind: SocketNetlink})
	if err != nil || len(list.Sockets) != 1 || list.Sockets[0].LocalID != 2400 || list.Sockets[0].Groups != 1 || list.Sockets[0].Inode != 801 {
		t.Errorf("netlink: %+v, %v", list, err)
	}
	list, err = p.ListSockets(t.Context(), SocketQuery{Kind: SocketPacket})
	if err != nil || len(list.Sockets) != 1 || list.Sockets[0].Interface != 2 || list.Sockets[0].RecvQ != 9 {
		t.Errorf("packet: %+v, %v", list, err)
	}
	list, err = p.ListSockets(t.Context(), SocketQuery{Kind: SocketICMP, Family: 4})
	if err != nil || len(list.Sockets) != 1 || list.Sockets[0].Inode != 780 || list.Sockets[0].Local != end("127.0.0.1:7") || list.Sockets[0].Protocol != 1 {
		t.Errorf("icmp: %+v, %v", list, err)
	}
	list, err = p.ListSockets(t.Context(), SocketQuery{Kind: SocketSCTP})
	if err != nil || len(list.Sockets) != 1 || list.Sockets[0].Address != 0xe1 || list.Sockets[0].ID != 9 || list.Sockets[0].Inode != 7000 {
		t.Errorf("sctp: %+v, %v", list, err)
	}
	for _, k := range []SocketKind{SocketUDP, SocketVsock, SocketXDP, SocketMPTCP} {
		if _, err := p.ListSockets(t.Context(), SocketQuery{Kind: k}); !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("%v: %v", k, err)
		}
	}
}

// TestSystemSockets opens sockets and finds them in the tables of the system.
// It runs on every system.
func TestSystemSockets(t *testing.T) {
	table := (&Invocation{Host: SystemHost()}).SocketTableOf()
	if _, err := table.ListSockets(t.Context(), SocketQuery{Kind: SocketTCP}); errors.Is(err, errors.ErrUnsupported) {
		t.Skip(err)
	}
	// The package net of TinyGo does not say which port it got.
	host := SystemHost().Sockets
	l, err := host.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	defer l.Close()
	c, err := host.Dial(t.Context(), "tcp", "", l.Addr().String(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	s, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	u, err := host.ListenPacket(t.Context(), "udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	find := func(ctx context.Context, q SocketQuery, local, peer string) (*SocketList, *Socket) {
		list, err := table.ListSockets(ctx, q)
		if err != nil {
			t.Fatalf("%v: %v", q.Kind, err)
		}
		for i := range list.Sockets {
			x := &list.Sockets[i]
			if x.Local.String() == local && (peer == "" || x.Peer.String() == peer) {
				return list, x
			}
		}
		t.Fatalf("no socket of the kind %v at %s in %d sockets", q.Kind, local, len(list.Sockets))
		return nil, nil
	}
	list, x := find(t.Context(), SocketQuery{Kind: SocketTCP}, l.Addr().String(), "0.0.0.0:0")
	if x.State != SocketListening || x.Family != 4 {
		t.Errorf("the listener: %+v", x)
	}
	if list.Has&SocketUser != 0 && x.UID != os.Getuid() {
		t.Errorf("the user of the listener is %d, want %d", x.UID, os.Getuid())
	}
	owned := func(x *Socket) {
		t.Helper()
		if list.Has&SocketOwners == 0 {
			return
		}
		for _, o := range x.Owners {
			if o.PID == os.Getpid() {
				return
			}
		}
		if runtime.GOOS == "netbsd" && os.Getuid() != 0 {
			return
		}
		t.Errorf("the process %d is not an owner: %+v", os.Getpid(), x.Owners)
	}
	owned(x)
	list, x = find(t.Context(), SocketQuery{Kind: SocketTCP, Family: 4}, c.LocalAddr().String(), c.RemoteAddr().String())
	if x.State != SocketEstablished || list.Has&SocketQueues != 0 && x.RecvQ != 5 {
		t.Errorf("the client: %+v", x)
	}
	owned(x)
	_, x = find(t.Context(), SocketQuery{Kind: SocketUDP}, u.LocalAddr().String(), "")
	if x.State != SocketClosed {
		t.Errorf("the socket of UDP: %+v", x)
	}
	owned(x)
	list, err = table.ListSockets(t.Context(), SocketQuery{Kind: SocketTCP, States: 1 << SocketListening})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range list.Sockets {
		if x.State != SocketListening {
			t.Errorf("the state %d of a query for the sockets that listen", x.State)
		}
	}
	if runtime.GOOS == "windows" {
		if _, err := table.ListSockets(t.Context(), SocketQuery{Kind: SocketUnix}); !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("unix: %v", err)
		}
		return
	}
	// The path of a socket has about 100 bytes at most.
	dir, err := os.MkdirTemp("", "ss")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "s")
	ul, err := host.Listen(t.Context(), "unix", path)
	if err != nil {
		t.Skip(err)
	}
	defer ul.Close()
	list, err = table.ListSockets(t.Context(), SocketQuery{Kind: SocketUnix})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range list.Sockets {
		if strings.HasSuffix(x.Path, path) {
			if x.Type != SocketStream || list.Has&SocketListen != 0 && x.State != SocketListening {
				t.Errorf("the socket of the kind unix: %+v", x)
			}
			return
		}
	}
	t.Errorf("no socket with the path %s", path)
}

// FuzzSocketTables gives the readers of each system tables with random bytes.
func FuzzSocketTables(f *testing.F) {
	fb, files := freebsdTable()
	f.Add(macTable(), byte(0))
	f.Add(fb, byte(1))
	f.Add(files, byte(2))
	f.Add(make([]byte, nbsdPCBSize), byte(3))
	f.Add(make([]byte, obsdFileSize), byte(4))
	f.Add(make([]byte, 60), byte(5))
	f.Fuzz(func(t *testing.T, b []byte, which byte) {
		for kind := SocketTCP; kind <= SocketICMP; kind++ {
			var out []Socket
			switch which % 7 {
			case 0:
				out, _ = decodeMacSockets(kind, b)
			case 1:
				out, _ = decodeFreeBSDSockets(kind, b)
			case 2:
				_, _ = decodeFreeBSDSocketFiles(b)
				_, _ = decodeNetBSDSocketFiles(b)
			case 3:
				out, _ = decodeNetBSDSockets(kind, b)
			case 4:
				out, _ = decodeOpenBSDSockets(kind, b)
			case 5:
				out, _ = decodeWindowsSockets(kind, 4+2*int(which&8>>3), b)
			case 6:
				out, _, _ = DecodeSocketDump(kind, b)
				for _, x := range out {
					for _, a := range x.Attrs {
						_ = SocketAttrs(a.Value)
					}
				}
			}
			if len(out) > len(b) {
				t.Errorf("%d sockets from %d bytes", len(out), len(b))
			}
		}
	})
}

// FuzzProcSockets gives the reader of /proc/net files with random text.
func FuzzProcSockets(f *testing.F) {
	f.Add("sl local\n   0: 0100007F:0016 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 777 1\n")
	f.Add("Num\n0000000000000000: 00000002 00000000 00010000 0001 01 601 /run/a b\n")
	f.Add("ENDPT\n 0 0 2 10 29 7000 0 501 127.0.0.1 10.0.0.1\n")
	f.Fuzz(func(t *testing.T, text string) {
		files := make(map[string]string)
		for _, name := range []string{"tcp", "tcp6", "udp", "raw6", "icmp", "unix", "packet", "netlink", "sctp/eps", "sctp/assocs"} {
			files[name] = text
		}
		p := &ProcSockets{Procs: procNet(t, files)}
		for kind := SocketTCP; kind <= SocketICMP; kind++ {
			_, _ = p.ListSockets(t.Context(), SocketQuery{Kind: kind})
		}
	})
}
