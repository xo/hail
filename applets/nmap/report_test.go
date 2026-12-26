package nmap

import (
	"embed"
	"encoding/xml"
	"flag"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "write the files of testdata again")

//go:embed testdata
var testdata embed.FS

// TestReports checks each form of the output on the network office. The
// files in testdata hold the output. TestReference compares the same forms
// with the reference.
func TestReports(t *testing.T) {
	for _, tt := range []struct{ name, args string }{
		{"normal", "-r -p 22,80,81,443 two.example 192.0.2.2-4"},
		{"verbose", "-r -v -p 22,81 192.0.2.3-4"},
		{"reasons", "-r -vv -p 22,81 192.0.2.1"},
		{"collapsed", "-r -p 1-100,443 192.0.2.1-2"},
		{"all-hidden", "-r -p 82-140 192.0.2.1"},
		{"open", "-r --open -p 22,80,81 192.0.2.1-4"},
		{"timeout", "-r -Pn -T2 --host-timeout 1s --open -p 1-30 192.0.2.1"},
		{"grep", "-r -p 1-100,443 -oG - 192.0.2.1-3"},
		{"grep-verbose", "-r -v -p 81,443 -oG - 192.0.2.1-4"},
		{"xml", "-r -p 1-100,443 -oX - two.example 192.0.2.2-3"},
		{"xml-verbose", "-r -v -p 22 -oX - 192.0.2.2-4"},
		{"xml-timeout", "-r -n -Pn -T2 --host-timeout 1s -oX - -p 1-30 192.0.2.1"},
		{"hosts", "-sn 192.0.2.1-4"},
		{"hosts-grep", "-sn -oG - 192.0.2.1-4"},
		{"hosts-xml", "-sn -v -oX - 192.0.2.1-4"},
		{"list", "-sL two.example 192.0.2.3"},
		{"list-grep", "-sL -oG - 192.0.2.3-4"},
		{"list-xml", "-sL -oX - 192.0.2.3-4"},
		{"six", "-6 -p 22,23 2001:db8::1"},
		{"none", "-p 22 192.0.2.8/30"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			n := newFake(t, office)
			r := runFake(t, t.Context(), n, "", strings.Fields(tt.args)...)
			if r.status != 0 {
				t.Errorf("status %d, and the error %q", r.status, r.err)
			}
			checkText(t, tt.name, r.out)
			if strings.Contains(tt.args, "-oX") {
				checkXML(t, r.out)
			}
		})
	}
}

// checkText compares got with the file name of testdata.
func checkText(t *testing.T, name, got string) {
	t.Helper()
	name = "testdata/" + name + ".txt"
	if *update {
		if err := os.WriteFile(name, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := testdata.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Errorf("got\n%s\nand the file %s has\n%s", got, name, want)
	}
}

// checkXML checks that s is one document of XML.
func checkXML(t *testing.T, s string) {
	t.Helper()
	d := xml.NewDecoder(strings.NewReader(s))
	for {
		if _, err := d.Token(); err == io.EOF {
			return
		} else if err != nil {
			t.Fatalf("the XML is broken: %v", err)
		}
	}
}

// TestFiles checks the files of -oA and -oN, and the output that stays on the
// screen.
func TestFiles(t *testing.T) {
	r := runFake(t, t.Context(), newFake(t, office), "", "-r", "-p", "22", "-oA", "scan-%Y%m%d-%T%%", "192.0.2.1")
	if r.status != 0 || r.err != "" {
		t.Fatalf("status %d, and the error %q", r.status, r.err)
	}
	if !strings.Contains(r.out, "22/tcp open  ssh\n") {
		t.Errorf("the screen has %q", r.out)
	}
	for end, want := range map[string]string{
		".nmap":  "# Nmap done at Sun Sep  9 01:46:40 2001 -- 1 IP address (1 host up) scanned in 0.02 seconds\n",
		".gnmap": "Ports: 22/open/tcp//ssh///\n",
		".xml":   "</nmaprun>\n",
	} {
		if got := r.file(t, "scan-20010909-014640%"+end); !strings.Contains(got, want) {
			t.Errorf("the file %s has %q", end, got)
		}
	}
	r = runFake(t, t.Context(), newFake(t, office), "", "-oN", "no/such", "192.0.2.1")
	if r.status != 1 || !strings.HasPrefix(r.err, "nmap: opening no/such: ") || r.out != "" {
		t.Errorf("a file that cannot open: status %d, %q, %q", r.status, r.err, r.out)
	}
}

// TestDamage checks that no control character of the command line reaches the
// output, and that the XML stays whole.
func TestDamage(t *testing.T) {
	r := runFake(t, t.Context(), newFake(t, office), "", "-r", "-n", "-p", "22", "-oX", "-", "192.0.2.1", "a\x1b[2J--><b a='\"&\x00\xff")
	checkXML(t, r.out)
	if i := strings.IndexAny(r.out+r.err, "\x1b\x00\xff"); i >= 0 {
		t.Errorf("the output has a control character: %q and %q", r.out, r.err)
	}
	if !strings.Contains(r.err, "is left out: ") {
		t.Errorf("the error is %q", r.err)
	}
}

func TestLatency(t *testing.T) {
	for _, tt := range []struct {
		d    time.Duration
		want string
	}{
		{0, "0.00"},
		{95 * time.Microsecond, "0.000095"},
		{100 * time.Microsecond, "0.00010"},
		{99600 * time.Nanosecond, "0.00010"},
		{7 * time.Microsecond, "0.0000070"},
		{12345 * time.Microsecond, "0.012"},
		{time.Second, "1.0"},
		{1260 * time.Millisecond, "1.3"},
		{12 * time.Second, "12"},
	} {
		if got := latency(tt.d); got != tt.want {
			t.Errorf("latency(%v) is %s, and want %s", tt.d, got, tt.want)
		}
	}
}
