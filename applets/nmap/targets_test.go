package nmap

import (
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/applets/internal/services"
	"github.com/xo/hail/applets/internal/services/iana"
)

// listTargets returns the first most targets of a source.
func listTargets(t *testing.T, six bool, most int, exclude string, words ...string) []string {
	t.Helper()
	s := &source{finder: finder{six: six}, words: listOf(words), warn: func(text string, err error) { t.Errorf("%s: %v", text, err) }}
	for _, e := range strings.Fields(exclude) {
		sp, err := s.find(t.Context(), e)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.skip.add(sp); err != nil {
			t.Fatal(err)
		}
	}
	var list []string
	for len(list) < most {
		a, err := s.next(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if a == nil {
			break
		}
		list = append(list, a.addr.String())
	}
	return list
}

func TestTargets(t *testing.T) {
	for _, tt := range []struct {
		words, exclude string
		six            bool
		most           int
		want           string
	}{
		{"192.0.2.9", "", false, 9, "192.0.2.9"},
		{"192.0.2.9/30 192.0.2.9", "", false, 9, "192.0.2.8 192.0.2.9 192.0.2.10 192.0.2.11 192.0.2.9"},
		{"10.0-1.0,5.254-", "", false, 9, "10.0.0.254 10.0.0.255 10.0.5.254 10.0.5.255 10.1.0.254 10.1.0.255 10.1.5.254 10.1.5.255"},
		{"10.0.0.-1,7", "", false, 9, "10.0.0.0 10.0.0.1 10.0.0.7"},
		{"255.255.255.254/31", "", false, 9, "255.255.255.254 255.255.255.255"},
		{"10.0.0-1.3/31", "10.0.0.2", false, 9, "10.0.0.3 10.0.1.2 10.0.1.3"},
		// Whole networks go by at once, or this test would take minutes.
		{"0.0.0.0/0", "0.0.0.0/1 128.0.0.0/2 192-254.-.-.- 255.0-254.-.- 255.255.0-254.-", false, 2, "255.255.255.0 255.255.255.1"},
		{"10.0.0.0/8", "10.0.0.0/8", false, 9, ""},
		{"10.0.0.0/8", "10.0.0.0-254", false, 2, "10.0.0.255 10.0.1.0"},
		{"2001:db8::/64", "2001:db8::/65 2001:db8:0:0:8000::1", true, 2, "2001:db8:0:0:8000:: 2001:db8::8000:0:0:2"},
		{"2001:db8::/64", "2001:db8::/32", true, 2, ""},
		{"ffff:ffff:ffff:ffff:ffff:ffff:ffff:fffe/127", "", true, 9,
			"ffff:ffff:ffff:ffff:ffff:ffff:ffff:fffe ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff"},
		{"fe80::1%eth0", "fe80::1%eth1", true, 9, "fe80::1%eth0"},
	} {
		got := strings.Join(listTargets(t, tt.six, tt.most, tt.exclude, strings.Fields(tt.words)...), " ")
		if got != tt.want {
			t.Errorf("%s without %s gives %s, and want %s", tt.words, tt.exclude, got, tt.want)
		}
	}
	if n := len(listTargets(t, false, 1<<20, "", "10.0.0.0/12")); n != 1<<20 {
		t.Errorf("10.0.0.0/12 has %d addresses", n)
	}
}

// TestMemory checks that the size of a network does not count for the memory
// of the source.
func TestMemory(t *testing.T) {
	for _, tt := range []struct {
		word string
		six  bool
	}{{"10.0.0.0/8", false}, {"2001:db8::/64", true}} {
		s := &source{finder: finder{six: tt.six}, words: listOf([]string{tt.word})}
		if _, err := s.next(t.Context()); err != nil {
			t.Fatal(err)
		}
		if n := testing.AllocsPerRun(1000, func() {
			if a, err := s.next(t.Context()); a == nil || err != nil {
				t.Fatal(a, err)
			}
		}); n > 2 {
			t.Errorf("%s: a target takes %v pieces of memory", tt.word, n)
		}
	}
}

// TestLists checks -iL, --exclude and --excludefile.
func TestLists(t *testing.T) {
	for _, tt := range []struct{ args, stdin, want string }{
		{"-iL list", "", "192.0.2.1 192.0.2.2 192.0.2.3"},
		{"192.0.2.9 -iL list", "", "192.0.2.9 192.0.2.1 192.0.2.2 192.0.2.3"},
		{"-iL -", "192.0.2.4\r\n#x\n192.0.2.5", "192.0.2.4 192.0.2.5"},
		{"--excludefile list 192.0.2.0/29", "", "192.0.2.0 192.0.2.4 192.0.2.5 192.0.2.6 192.0.2.7"},
		{"--exclude one.example,192.0.2.4-7 192.0.2.0/29", "", "192.0.2.0 192.0.2.1 192.0.2.3"},
		// Each address of a name stays out, not only the first one.
		{"--exclude two.example 192.0.2.1,2,77", "", "192.0.2.2"},
	} {
		r := runFake(t, t.Context(), newFake(t, office), tt.stdin, append(strings.Fields(tt.args), "-sL", "-n", "-oG", "-")...)
		var got []string
		for line := range strings.Lines(r.out) {
			if a, ok := strings.CutPrefix(line, "Host: "); ok {
				a, _, _ = strings.Cut(a, " ")
				got = append(got, a)
			}
		}
		if g := strings.Join(got, " "); g != tt.want || r.status != 0 {
			t.Errorf("%s: status %d, %s, and want %s. %q", tt.args, r.status, g, tt.want, r.err)
		}
	}
}

// testPorts returns the names of ports of a test.
func testPorts() *names {
	n := &names{read: true}
	n.take(services.Parse(strings.NewReader(etcServices)))
	return n
}

func TestPorts(t *testing.T) {
	n := testPorts()
	for _, tt := range []struct{ list, want string }{
		{"22", "22"},
		{"22,80-82,81", "22,80-82"},
		{"-3,65534-", "1-3,65534-65535"},
		{"0,1", "0-1"},
		{"T:22,U:53,T:80", "22,80"},
		{"http*", "80,443,8080"},
		{"www,ss?", "22,80"},
		{"[1-1024]", "22-23,80-81,443"},
		{"[-80],9", "9,22-23,80"},
		{" 22 , 23 ", "22-23"},
	} {
		set, _, err := n.parsePorts(tt.list)
		if err != nil {
			t.Errorf("%s: %v", tt.list, err)
			continue
		}
		if got := ranges(set.list()); got != tt.want {
			t.Errorf("%s gives %s, and want %s", tt.list, got, tt.want)
		}
	}
	if set, _, err := n.parsePorts("-"); err != nil || len(set.list()) != 65535 {
		t.Errorf("- gives %d ports, %v", len(set.list()), err)
	}
}

// TestCommon checks the list of common ports, and what -F and --top-ports
// take of it.
func TestCommon(t *testing.T) {
	seen := make(map[uint16]bool)
	for _, p := range common {
		if p == 0 || seen[p] {
			t.Errorf("the port %d is in the list twice, or is no port", p)
		}
		seen[p] = true
	}
	all := new(portSet)
	for p := range 65536 {
		all.add(p)
	}
	n := testPorts()
	if got := ranges(n.top(3, all).list()); got != "22,80,443" {
		t.Errorf("the first three ports are %s", got)
	}
	for _, count := range []int{fastPorts, len(common) + 1, 65535} {
		if got := len(n.top(count, all).list()); got != count {
			t.Errorf("%d ports became %d", count, got)
		}
	}
	few, _, err := n.parsePorts("1-10,8080,65000")
	if err != nil {
		t.Fatal(err)
	}
	if got := ranges(n.top(1, few).list()); got != "8080" {
		t.Errorf("the first port of a list is %s", got)
	}
	usual := n.usual()
	for _, p := range []int{22, 81, 8080, 6379} {
		if !usual.has(p) {
			t.Errorf("a scan without -p leaves out the port %d", p)
		}
	}
	if usual.has(1) || usual.has(1025) {
		t.Error("a scan without -p has ports without a name")
	}
}

// TestIANA checks that the names come from the registry when the system has
// no /etc/services.
func TestIANA(t *testing.T) {
	n := &names{read: true}
	n.take(iana.Read())
	for port, want := range map[uint16]string{22: "ssh", 443: "https", 5432: "postgresql"} {
		if got := n.name(port); got != want {
			t.Errorf("the port %d has the name %q", port, got)
		}
	}
	if c := len(n.usual().list()); c < 800 || c > 1600 {
		t.Errorf("a scan without -p has %d ports", c)
	}
}

func TestMatch(t *testing.T) {
	for _, tt := range []struct {
		pattern, name string
		want          bool
	}{
		{"*", "", true},
		{"http*", "http", true},
		{"*a*b", "xaybzb", true},
		{"*a*b", "xaybz", false},
		{"?", "", false},
		{"s?h", "ssh", true},
		{"ssh", "sshd", false},
	} {
		if got := match(tt.pattern, tt.name); got != tt.want {
			t.Errorf("match(%q, %q) is %v", tt.pattern, tt.name, got)
		}
	}
}

func TestMask(t *testing.T) {
	s, err := (&finder{}).find(t.Context(), "10.1.2.3/12")
	if err != nil {
		t.Fatal(err)
	}
	for a, want := range map[string]bool{"10.0.0.0": true, "10.15.255.255": true, "10.16.0.0": false, "11.0.0.0": false} {
		if s.contains(netip.MustParseAddr(a)) != want {
			t.Errorf("10.1.2.3/12 and %s: want %v", a, want)
		}
	}
	if !slices.Equal(listTargets(t, false, 9, "", "10.1.2.3/32"), []string{"10.1.2.3"}) {
		t.Error("a network of 32 bits is not its address")
	}
}
