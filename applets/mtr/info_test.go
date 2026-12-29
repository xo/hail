package mtr

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// owners is the resolver of a test that also answers for the owners of
// addresses, and keeps each question.
type owners struct {
	testNames
	// texts holds the records TXT of each name. A name that is not there
	// has none.
	texts map[string][]string
	// hang makes each question wait until its context ends.
	hang bool
	// delay is the time that each answer takes on the real clock.
	delay time.Duration

	mu    sync.Mutex
	asked []string
	// running and most count the questions at the same time.
	running, most int
}

func (o *owners) LookupTXT(ctx context.Context, name string) ([]string, error) {
	o.mu.Lock()
	o.asked = append(o.asked, name)
	o.running++
	o.most = max(o.most, o.running)
	o.mu.Unlock()
	defer func() {
		o.mu.Lock()
		o.running--
		o.mu.Unlock()
	}()
	if o.hang {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	time.Sleep(o.delay)
	if texts, ok := o.texts[name]; ok {
		return texts, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

// questions returns the questions so far, in order of their names.
func (o *owners) questions() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Sorted(slices.Values(o.asked))
}

// newOwners returns a resolver that knows two of the routers of path, and
// the host.
func newOwners() *owners {
	return &owners{texts: map[string][]string{
		"1.113.0.203.origin.asn.cymru.com.": {"64500 64501 | 203.0.113.0/24 | US | arin | 2001-02-03", "1 | x | x | x | x"},
		"3.113.0.203.origin.asn.cymru.com.": {"\x1b[2J | 203.0.113.0/25 | \xc3\xa9 |  | \"a,b\""},
		"7.100.51.198.asn.example.":         {"64999|198.51.100.0/24|DE|ripencc|1999-12-31"},
	}}
}

// The questions about path(3, 2), whose second router is silent.
var pathQuestions = []string{
	"1.113.0.203.origin.asn.cymru.com.", "3.113.0.203.origin.asn.cymru.com.", "7.100.51.198.origin.asn.cymru.com.",
}

// runInfo runs mtr with the words of args and the resolver o.
func runInfo(t *testing.T, n *applettest.PingNet, o applet.Resolver, args string) (stdout, stderr string, status int) {
	t.Helper()
	var out, errOut bytes.Buffer
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	inv := invocation(n, 0, &out, &errOut, strings.Fields(args)...)
	inv.Host.Resolver = o
	res := Mtr.Run(ctx, inv)
	return out.String(), errOut.String(), res.Status
}

// TestInfoReports checks the field of -y in each form of the output, and
// that mtr asks only when the output shows it. The formats are those that
// mtr 0.96 wrote for the same answers.
func TestInfoReports(t *testing.T) {
	const head = "Start: 2001-09-09T01:46:40+0000\nHOST: node                          Snt\n"
	for _, tt := range []struct {
		args, want string
		asked      []string
	}{
		{
			"-r -z", head +
				"  1. AS64500 64501 203.0.113.1        1\n" +
				"  2. AS???         ???                1\n" +
				"  3. AS\\033[2J     203.0.113.3        1\n" +
				"  4. AS???         198.51.100.7       1\n", pathQuestions,
		},
		{
			"-r -y 1", head +
				"  1. 203.0.113.0/24     203.0.113     1\n" +
				"  2. ???                ???           1\n" +
				"  3. 203.0.113.0/25     203.0.113     1\n" +
				"  4. ???                198.51.10     1\n", pathQuestions,
		},
		{
			"-w -z -y 2", "Start: 2001-09-09T01:46:40+0000\nHOST: node               Snt\n" +
				"  1. US  203.0.113.1       1\n" +
				"  2. ??? ???               1\n" +
				"  3. \\303\\251203.0.113.3       1\n" +
				"  4. ??? 198.51.100.7      1\n", pathQuestions,
		},
		{
			"-w -y 3 --ipinfo_provider4 asn.example.", "Start: 2001-09-09T01:46:40+0000\nHOST: node                   Snt\n" +
				"  1. ???     203.0.113.1       1\n" +
				"  2. ???     ???               1\n" +
				"  3. ???     203.0.113.3       1\n" +
				"  4. ripencc 198.51.100.7      1\n",
			[]string{"1.113.0.203.asn.example.", "3.113.0.203.asn.example.", "7.100.51.198.asn.example."},
		},
		{
			"-C -z -m 2", "Mtr_Version,Start_Time,Status,Host,Hop,Ip,Asn,Snt,\n" +
				"MTR.0.96,1000000000,OK,198.51.100.7,1,203.0.113.1,AS64500 64501,1\n" +
				"MTR.0.96,1000000000,OK,198.51.100.7,2,???,AS???,1\n", pathQuestions[:1],
		},
		{"-C -y 4 -m 1", "Mtr_Version,Start_Time,Status,Host,Hop,Ip,Snt,\nMTR.0.96,1000000000,OK,198.51.100.7,1,203.0.113.1,1\n", nil},
		{"-j -y 0 -m 1", "\"host\": \"203.0.113.1\",\n                \"ASN\": \"AS64500 64501\",\n                \"Snt\": 1\n", pathQuestions[:1]},
		{"-j -y 1 -m 1", "\"host\": \"203.0.113.1\",\n                \"Snt\": 1\n", nil},
		{"-x -z -m 1", "HOST=\"203.0.113.1\">\n        <Snt>1</Snt>\n    </HUB>\n", nil},
		{"-l -z -m 1", "x 0 33000\nh 0 203.0.113.1\np 0 10000 33000\n", nil},
		{"-p -z -m 1", "1 203.0.113.1 0 1 1 10 10 10\n", nil},
		// The names of the services alone ask nothing.
		{"-r --ipinfo_provider4 a.example --ipinfo_provider6 b.example -m 1", head + "  1.|-- 203.0.113.1                   1\n", nil},
	} {
		n := applettest.NewPingNet(start)
		n.Answer = path(3, 2)
		o := newOwners()
		stdout, stderr, status := runInfo(t, n, o, "-n -c 1 -o S "+tt.args+" 198.51.100.7")
		if !strings.Contains(stdout, tt.want) || stderr != "" || status != 0 {
			t.Errorf("%s: mtr wrote %q and %q with status %d\nwant        %q", tt.args, stdout, stderr, status, tt.want)
		}
		if got := o.questions(); !slices.Equal(got, tt.asked) {
			t.Errorf("%s: mtr asked for %q, want %q", tt.args, got, tt.asked)
		}
	}
}

// TestInfoPaths checks a router with two addresses, and that mtr asks once
// for each address.
func TestInfoPaths(t *testing.T) {
	n := applettest.NewPingNet(start)
	i := 0
	n.Answer = func(r applettest.PingRequest) []applettest.PingReply {
		i++
		return []applettest.PingReply{{After: time.Millisecond, Answer: applet.PingAnswer{Kind: applet.PingExceeded, From: router(1 + i%2*2), Seq: r.Seq}}}
	}
	o := newOwners()
	stdout, _, _ := runInfo(t, n, o, "-n -r -y 1 -c 6 -m 1 -o S 198.51.100.7")
	if want := "  1. 203.0.113.0/24     203.0.113     6\n     203.0.113.0/25     203.0.113.3\n"; !strings.HasSuffix(stdout, want) {
		t.Errorf("stdout = %q, want the end %q", stdout, want)
	}
	if got := o.questions(); !slices.Equal(got, pathQuestions[:2]) {
		t.Errorf("mtr asked for %q", got)
	}
}

// TestInfoIPv6 checks that a question holds the first 64 bits of an address
// of IPv6 only, and that two addresses with the same ones share it.
func TestInfoIPv6(t *testing.T) {
	const name = "0.0.0.0.2.0.0.0.8.b.d.0.1.0.0.2.origin6.asn.cymru.com."
	n := applettest.NewPingNet(start)
	n.Answer = func(r applettest.PingRequest) []applettest.PingReply {
		from := netip.MustParseAddr([]string{"2001:db8:2::1", "2001:db8:2::ffff"}[r.TTL-1])
		return []applettest.PingReply{{After: time.Millisecond, Answer: applet.PingAnswer{Kind: applet.PingExceeded, From: from, Seq: r.Seq}}}
	}
	o := newOwners()
	o.texts[name] = []string{"65551 | 2001:db8:2::/48 | EU | ripencc | 2001-02-03"}
	stdout, _, _ := runInfo(t, n, o, "-n -r -z -c 1 -m 2 -o S 2001:db8:1::7")
	if strings.Count(stdout, "AS65551       2001:db8:2::") != 2 {
		t.Errorf("stdout = %q", stdout)
	}
	if got := o.questions(); !slices.Equal(got, []string{name}) {
		t.Errorf("mtr asked for %q, want %q", got, name)
	}
}

// TestInfoField checks the fields of an answer.
func TestInfoField(t *testing.T) {
	for _, tt := range []struct {
		text string
		n    int
		want string
		ok   bool
	}{
		{"1 | b | c | d | e", 0, "1", true},
		{"1 | b | c | d | e", 4, "e", true},
		{"1|b|c||e|f", 3, "", true},
		{"1 | b", 2, "", false},
		{"15169", 0, "15169", true},
		{"15169", 1, "", false},
		// The service of another company puts each field in a string of its
		// own, and the strings come as one text.
		{"151698.8.8.024", 0, "", false},
		{"", 0, "", false},
	} {
		if got, ok := infoField(tt.text, tt.n); got != tt.want || ok != tt.ok {
			t.Errorf("infoField(%q, %d) = %q, %v, want %q, %v", tt.text, tt.n, got, ok, tt.want, tt.ok)
		}
	}
	tr := &tracer{o: options{info: networkInfo}, info: &names{found: map[netip.Addr]string{router(1): strings.Repeat("9", 500) + "|"}}}
	if got := tr.infoText(router(1)); len(got) != maxInfo {
		t.Errorf("mtr shows %d characters of a long field, want %d", len(got), maxInfo)
	}
}

// TestInfoErrors checks the messages of wrong values, and of a host with no
// part that reads the records.
func TestInfoErrors(t *testing.T) {
	for args, want := range map[string]string{
		"-r -y 5":                  "mtr: value 5 out of range (0 - 4)\n",
		"-r -y -1":                 "mtr: value -1 out of range (0 - 4)\n",
		"-r -y x":                  "mtr: invalid argument: 'x'\n",
		"-r --ipinfo_provider4 .":  "mtr: invalid argument: '.'\n",
		"-r -z -c 1 198.51.100.7":  "mtr: this system cannot ask DNS for the owner of an address\n",
		"-j -y0 -c 1 198.51.100.7": "mtr: this system cannot ask DNS for the owner of an address\n",
	} {
		n := applettest.NewPingNet(start)
		if _, stderr, status := runInfo(t, n, testNames{}, args); stderr != want || status != 1 || len(n.Sent()) != 0 {
			t.Errorf("%s: stderr = %q with status %d after %d requests, want %q", args, stderr, status, len(n.Sent()), want)
		}
	}
}

// infoScreen runs the screen of mtr with the resolver o. It types each key of
// keys at its time, and returns the frame before each key and the number of
// questions at that time.
//
// The answers of o come from a task, and the clock of n does not wait for
// them. So a key waits until the frame holds its text of wants, for a limited
// number of frames.
func infoScreen(t *testing.T, n *applettest.PingNet, o applet.Resolver, args string, wants []string, keys ...string) (frames []string, asked []int) {
	t.Helper()
	c := applettest.NewConsole(applet.WinSize{Rows: 24, Cols: 80})
	inv := invocation(n, 0, c, io.Discard, strings.Fields(args)...)
	inv.Stdin, inv.Host.Terms, inv.Host.Resolver = c, c.Terms, o
	// keyWait is how long the test gives the task of the keyboard, on the real
	// clock.
	const keyWait = 20 * time.Millisecond
	i, tries, late := 0, 0, 0
	var press func()
	press = func() {
		// A name that comes from a task ends the same wait as a key, so mtr can
		// be here before it took the last key.
		if i > 0 && c.WaitIdle(keyWait) != nil {
			if late++; late > 100 {
				t.Errorf("mtr did not take the key %d", i-1)
				return
			}
			n.At(2*frameWait, press)
			return
		}
		frame := showing(c.Output())
		if tries++; i < len(wants) && !strings.Contains(frame, wants[i]) && tries < 10 {
			// The next answer ends the wait, and mtr draws it after frameWait.
			n.At(frameWait, press)
			return
		}
		frames = append(frames, frame)
		if o, ok := o.(*owners); ok {
			asked = append(asked, len(o.questions()))
		}
		c.Type(keys[i])
		if i, tries = i+1, 0; i < len(keys) {
			n.At(500*time.Millisecond, press)
		}
	}
	n.At(2*time.Second, press)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if res := Mtr.Run(ctx, inv); res != applet.Exit(0) {
		t.Errorf("%s: result = %+v, want the status 0", args, res)
	}
	return frames, asked
}

// TestInfoKeys checks the keys y and z, and that mtr asks nothing before
// one of them.
func TestInfoKeys(t *testing.T) {
	n := applettest.NewPingNet(start)
	n.Answer = path(3, 2)
	o := newOwners()
	o.delay = 20 * time.Millisecond
	before := []string{"n", "n", "a", "d", "d", "d", "d", "j", "j", "h", "x", "r", "p", " ", "c", "c"}
	keys := append(slices.Clone(before), "z", "z", "y", "y", "y", "y", "y", "y", "d", "z", "q")
	wants := []string{
		" 4. target.example (198.51.100.7)", // before z
		" 4. AS???         target.example ",
		" 4. target.example (198.51.100.7)", // z again
		" 1. AS64500 64501 ",
		" 1. 203.0.113.0/24     ",
		" 1. US  ",
		" 1. arin    ",
		" 1. 2001-02-03 ",
		" 4. target.example (198.51.100.7)", // after the last field
		"Last  50 pings",
		"Last  36 pings",
	}
	frames, asked := infoScreen(t, n, o, "198.51.100.7", append(make([]string, len(before)), wants...), keys...)
	if len(frames) != len(keys) {
		t.Fatalf("mtr took %d keys, want %d", len(frames), len(keys))
	}
	for i := range before {
		if asked[i] != 0 || strings.Contains(frames[i], "AS") {
			t.Fatalf("mtr asked %d questions before the key %d, with the frame\n%s", asked[i], i, frames[i])
		}
	}
	if !strings.Contains(frames[10], "y and z send the addresses to the DNS service origin.asn.cymru.com.") {
		t.Errorf("the help does not name the service:\n%s", frames[10])
	}
	if got := o.questions(); !slices.Equal(got, pathQuestions) {
		t.Errorf("mtr asked for %q, want %q", got, pathQuestions)
	}
	for i, want := range wants {
		frame := frames[len(before)+i]
		if !strings.Contains(frame, want) {
			t.Errorf("the frame %d does not hold %q:\n%s", i, want, frame)
		}
	}

	// A host that cannot ask shows no field.
	frames, _ = infoScreen(t, n, testNames{}, "-n 198.51.100.7", nil, "z", "y", "q")
	if len(frames) != 3 || !strings.Contains(frames[2], " 1. 203.0.113.1 ") {
		t.Errorf("the frames are %q", frames)
	}
}

// TestInfoSlow checks that a service that does not answer stops neither the
// requests nor the screen, and that mtr asks a few questions at once only.
func TestInfoSlow(t *testing.T) {
	times := func(args string) (at []time.Duration, o *owners) {
		n := applettest.NewPingNet(start)
		n.Answer = path(20)
		o = newOwners()
		o.hang = true
		infoScreen(t, n, o, args, nil, "h", "x", "q")
		for _, r := range n.Sent() {
			at = append(at, r.At.Sub(start))
		}
		return at, o
	}
	want, _ := times("-n 198.51.100.7")
	got, o := times("-n -z 198.51.100.7")
	if len(got) < 20 || !slices.Equal(got, want) {
		t.Errorf("mtr sent its requests at %v, want %v", got, want)
	}
	if o.most == 0 || o.most > lookups {
		t.Errorf("mtr asked %d questions at once, want at most %d", o.most, lookups)
	}
}
