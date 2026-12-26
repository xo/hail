package nmap

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// TestMessages checks the errors of the command line, and that no option of
// the reference is left out without a word.
func TestMessages(t *testing.T) {
	for _, tt := range []struct {
		args   string
		status int
		want   string
	}{
		{"-sS 192.0.2.1", 1, "the option -sS is not in hail: it needs a raw socket. The scan of hail is -sT, which connects to each port"},
		{"-sU 192.0.2.1", 1, "the option -sU is not in hail: hail scans TCP only"},
		{"-sTV 192.0.2.1", 1, "the option -sV is not in hail: it needs the data files of Nmap"},
		{"-A 192.0.2.1", 1, "the option -A is not in hail: it needs the data files of Nmap"},
		{"-O 192.0.2.1", 1, "the option -O is not in hail: it needs the data files of Nmap"},
		{"-sC 192.0.2.1", 1, "the option -sC is not in hail: hail has no scripts for a scan"},
		{"--script=http-title 192.0.2.1", 1, "the option --script is not in hail: hail has no scripts"},
		{"-D 192.0.2.7 192.0.2.1", 1, "the option -D is not in hail: it hides or forges where a scan comes from"},
		{"-S192.0.2.7 192.0.2.1", 1, "the option -S is not in hail: it hides"},
		{"--spoof-mac 0 192.0.2.1", 1, "the option --spoof-mac is not in hail: it hides"},
		{"-sI 192.0.2.7 192.0.2.1", 1, "the option -sI is not in hail: it hides"},
		{"-b x 192.0.2.1", 1, "the option -b is not in hail: it hides"},
		{"-f 192.0.2.1", 1, "the option -f is not in hail: it hides"},
		{"--badsum 192.0.2.1", 1, "the option --badsum is not in hail: it hides"},
		{"--proxies x 192.0.2.1", 1, "the option --proxies is not in hail: it hides"},
		{"-iR 10", 1, "the option -iR is not in hail: it scans hosts of other people at random"},
		{"-PS22 192.0.2.1", 1, "the option -PS22 is not in hail: hail finds hosts with an echo request"},
		{"-e eth0 192.0.2.1", 1, "the option -e is not in hail: the system makes the packets"},
		{"--packet-trace 192.0.2.1", 1, "the option --packet-trace is not in hail"},
		{"-Pz 192.0.2.1", 255, "unknown option -Pz"},
		{"-sQ 192.0.2.1", 255, "unknown option -sQ"},
		{"-z 192.0.2.1", 255, "unknown option -z"},
		{"--nothing 192.0.2.1", 255, "unknown option --nothing"},
		{"--max-r 1 192.0.2.1", 255, "the option --max-r can be --max-rate or --max-retries or --max-rtt-timeout"},
		{"-p", 255, "the option -p needs a value"},
		{"--top-ports", 255, "the option --top-ports needs a value"},
		{"--open=1 192.0.2.1", 255, "the option --open takes no value"},
		{"-oNfile 192.0.2.1", 255, "unknown form of output -oNfile. The forms are -oN, -oG, -oX and -oA, with a space"},
		{"-iLfile", 255, "unknown option -iLfile. -iL reads targets from a file, with a space"},
		{"-oN - -oX - 192.0.2.1", 1, "the standard output takes only one form"},
		{"-oA - 192.0.2.1", 1, "-oA: the standard output takes only one form"},
		{"-oN a -oN b 192.0.2.1", 1, "-oN: the form -oN has a file already"},
		{"-T9 192.0.2.1", 1, "-T takes a number from 0 to 5"},
		{"-F -p 22 192.0.2.1", 1, "-F and -p cannot come together"},
		{"-p 22 -p 23 192.0.2.1", 1, "-p can come only once"},
		{"-sn -p 22 192.0.2.1", 1, "-sn and -sL scan no ports"},
		{"-sT -sL 192.0.2.1", 1, "-sn and -sL scan no ports"},
		{"-p 70000 192.0.2.1", 1, "a port must be a number from 0 to 65535: 70000"},
		{"-p 9-3 192.0.2.1", 1, "the range of ports 9-3 goes down"},
		{"-p nosuch 192.0.2.1", 1, "no port of TCP has the name nosuch"},
		{"-p , 192.0.2.1", 1, "the list of ports is empty"},
		{"-p U:53 192.0.2.1", 1, "hail scans TCP only, so it leaves out the ports of other protocols"},
		{"-p Q:53 192.0.2.1", 1, "unknown protocol in the list of ports: Q:53"},
		{"-p 22 --exclude-ports 1-100 192.0.2.1", 1, "the list of ports is empty"},
		{"--host-timeout 5x 192.0.2.1", 1, "--host-timeout: the time must be a number of seconds"},
		{"--scan-delay -1 192.0.2.1", 1, "--scan-delay: the time must be a number of seconds"},
		{"--host-timeout NaN 192.0.2.1", 1, "--host-timeout: the time must be a number of seconds"},
		{"--max-rate 0 192.0.2.1", 1, "--max-rate: the rate must be a number of probes in a second"},
		{"--min-rate NaN 192.0.2.1", 1, "--min-rate: the rate must be a number of probes in a second"},
		{"--min-rate 9 --max-rate 3 192.0.2.1", 1, "the rate of --min-rate is above the rate of --max-rate"},
		{"--max-retries x 192.0.2.1", 1, "--max-retries: the value must be a whole number"},
		{"--exclude nosuch.example 192.0.2.1", 1, "cannot exclude 'nosuch.example': the name has no address"},
		{"--excludefile none 192.0.2.1", 1, "opening none: "},
		{"-iL none", 1, "opening none: "},
	} {
		r := runFake(t, t.Context(), newFake(t, office), "", strings.Fields(tt.args)...)
		if r.status != tt.status || !strings.HasPrefix(r.err, "nmap: "+tt.want) {
			t.Errorf("%s: status %d, and want %d. The error is %q, and want %q", tt.args, r.status, tt.status, r.err, tt.want)
		}
		if hint := strings.Contains(r.err, "Try 'nmap --help'"); hint != (tt.status == usageStatus) {
			t.Errorf("%s: the error is %q", tt.args, r.err)
		}
	}
}

// TestLeftOut checks the messages of targets that the scan leaves out.
func TestLeftOut(t *testing.T) {
	for target, want := range map[string]string{
		"192.0.2.300":     "this is not an address, a name or a range of addresses",
		"192.0.2":         "this is not an address, a name or a range of addresses",
		"192.0.2.9-3":     "the range 9-3 goes down",
		"192.0.2.0/33":    "the size of the network must be a number from 0 to 32",
		"192.0.2.0/x":     "the size of the network must be a number from 0 to 32",
		"::1":             "this is an address of IPv6, which needs the option -6",
		"nosuch.example":  "the name has no address",
		"192.0.2.1/24/24": "the size of the network must be a number from 0 to 32",
	} {
		r := runFake(t, t.Context(), newFake(t, office), "", "-sL", "-n", target, "192.0.2.1")
		if r.status != 0 || !strings.Contains(r.err, " is left out: "+want+"\n") || !strings.Contains(r.out, "1 IP address (0") {
			t.Errorf("%s: status %d, %q, %q", target, r.status, r.err, r.out)
		}
	}
	r := runFake(t, t.Context(), newFake(t, office), "", "-sL", "-6", "192.0.2.1", "one.example")
	if !strings.Contains(r.err, "-6 asks for IPv6") || !strings.Contains(r.err, "the name has no address of IPv6") ||
		!strings.HasSuffix(r.err, "nmap: there is no target to scan\n") {
		t.Errorf("the error is %q", r.err)
	}
}

// TestParse checks the forms of an option.
func TestParse(t *testing.T) {
	for _, args := range []string{
		"-sT -Pn -n -p 22 -v -v -T4 h", "-Pnn -p22 h -vv -T aggressive", "h -nPn -p22 -v2 -T4 -sT", "-n -Pn -p 22 -vv -T4 -- h",
	} {
		o, err := parse(strings.Fields(args))
		if args == "-Pnn -p22 h -vv -T aggressive" {
			if err == nil {
				t.Errorf("%s: no error", args)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", args, err)
			continue
		}
		if !o.allUp || !o.noNames || o.portList != "22" || o.verbosity != 2 || o.pace.retries != 6 || !slices.Equal(o.targets, []string{"h"}) {
			t.Errorf("%s: %+v", args, o)
		}
	}
	o, err := parse(strings.Fields("--host-t 90m --scan-delay=250ms --max-retries 1 --top 5 h"))
	if err != nil {
		t.Fatal(err)
	}
	if o.pace.hostTime != 90*time.Minute || o.pace.delay != 250*time.Millisecond || o.pace.retries != 1 || o.top != 5 {
		t.Errorf("%+v", o)
	}
}

// TestLacking checks that no option is both in hail and lacking.
func TestLacking(t *testing.T) {
	longs, shorts := long(), short()
	for name := range lacking {
		if _, ok := longs[name]; ok {
			t.Errorf("hail has the option %s, and says that it does not", name)
		}
		if _, ok := shorts[name[0]]; ok && len(name) == 1 {
			t.Errorf("hail has the option %s, and says that it does not", name)
		}
	}
}

// TestHelp checks that the help and the version make no claim to be Nmap, and
// that the help names each option.
func TestHelp(t *testing.T) {
	for _, arg := range []string{"-h", "--help", "-V", "--version"} {
		r := runFake(t, t.Context(), newFake(t, office), "", arg)
		if r.status != 0 || r.err != "" || !strings.Contains(r.out, "scanner of hail") || !strings.Contains(r.out, "is not Nmap") {
			t.Errorf("%s: status %d, %q, %q", arg, r.status, r.out, r.err)
		}
	}
	help := runFake(t, t.Context(), newFake(t, office), "", "--help").out
	for name := range long() {
		if !strings.Contains(help, "-"+name) {
			t.Errorf("the help does not name -%s", name)
		}
	}
	for c := range short() {
		if !strings.Contains(help, "  -"+string(c)) {
			t.Errorf("the help does not name -%c", c)
		}
	}
	for line := range strings.Lines(help) {
		if len(line) > 81 {
			t.Errorf("a line of the help is too long: %s", line)
		}
	}
	r := runFake(t, t.Context(), newFake(t, office), "")
	if r.status != usageStatus || !strings.HasPrefix(r.err, "Usage: nmap ") {
		t.Errorf("no argument: status %d, %q", r.status, r.err)
	}
}
