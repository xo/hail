package last

import (
	"encoding/base64"
	"flag"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/utmp"
	"github.com/xo/hail/applets/internal/utmp/utmptest"
)

// write says that TestCanned writes the logs into the cases.
var write = flag.Bool("write", false, "write the canned logs into testdata/applets/last.yaml and lastb.yaml")

// base is the time of the first record of most logs: Friday, 2026-12-11,
// 14:40 UTC.
const base = 1797000000

// The functions below return the records of the canned logs, at the second at
// after base.

func user(at int64, name, line, host string) utmp.Record {
	return utmp.Record{Type: utmp.UserProcess, User: name, Line: line, ID: strings.TrimPrefix(line, "tty"), PID: 4194999, Host: host, Sec: base + at}
}

func logout(at int64, line string) utmp.Record {
	return utmp.Record{Type: utmp.DeadProcess, Line: line, ID: strings.TrimPrefix(line, "tty"), PID: 4194999, Sec: base + at}
}

func boot(at int64) utmp.Record {
	return utmp.Record{Type: utmp.BootTime, User: "reboot", Line: "~", ID: "~~", Host: "6.1.0-arch1-1", Sec: base + at}
}

func down(at int64) utmp.Record {
	return utmp.Record{Type: utmp.RunLevel, User: "shutdown", Line: "~", ID: "~~", Host: "6.1.0-arch1-1", Sec: base + at}
}

func level(at int64, c byte) utmp.Record {
	return utmp.Record{Type: utmp.RunLevel, User: "runlevel", Line: "~", ID: "~~", PID: int(c) | 'N'<<8, Host: "k", Sec: base + at}
}

func clock(at int64, typ int, line string) utmp.Record {
	return utmp.Record{Type: typ, User: "date", Line: line, Sec: base + at}
}

// from returns r with the address addr.
func from(r utmp.Record, addr string) utmp.Record {
	a := netip.MustParseAddr(addr)
	if a.Is4() {
		b := a.As4()
		copy(r.Addr[:], b[:])
	} else {
		r.Addr = a.As16()
	}
	return r
}

const daySecs = 86400

// canned holds the logs of the cases, by their names. No host has the users
// in them. TestCanned checks that the cases hold these bytes.
var canned = map[string][]utmp.Record{
	// A boot, sessions with and without a logout, a shutdown, a crash, and
	// sessions that are still there.
	"story": {
		boot(0),
		level(10, '5'),
		{Type: utmp.LoginProcess, User: "LOGIN", Line: "tty1", ID: "1", PID: 50, Sec: base + 20},
		user(100, "ann-h", "tty1", ""),
		from(user(200, "bob-h", "pts/0", "10.0.0.5"), "10.0.0.5"),
		logout(3900, "pts/0"),
		from(user(3*daySecs, "averyveryverylongusername", "pts/1", "a.very.long.host.name.example.com"), "192.0.2.77"),
		down(3*daySecs + 500),
		boot(3*daySecs + 600),
		user(3*daySecs+700, "cat-h", "tty2", ""),
		boot(3*daySecs + 9000),
		from(user(3*daySecs+9100, "dan-h", "tty3", "::1"), "2001:db8::1"),
		user(3*daySecs+9200, "gui-h", ":0", ":0"),
	},
	// A clock that goes back over an hour, with records of other types on
	// the line "~".
	"clock": {
		boot(0),
		user(100, "ann-h", "tty1", ""),
		clock(200, utmp.OldTime, "|"),
		clock(-5000, utmp.NewTime, "{"),
		logout(-4900, "tty1"),
		user(-4800, "bob-h", "tty2", ""),
		{Type: utmp.OldTime, User: "x", Line: "~", Sec: base - 4700},
		{Type: utmp.NewTime, User: "y", Line: "~", Sec: base - 4600},
		down(-4500),
	},
	// Names with control characters, bytes outside ASCII, and no NUL at
	// their ends.
	"control": {
		user(100, "a\x1b[2Jb", "tt\x1b[31m", "ho\x07st\x1b]0;t"),
		user(100, "n\nl\xff\x7f", "tty\n3", "\xc3\xa9\r\t"),
		user(100, strings.Repeat("u", 32), strings.Repeat("l", 32), strings.Repeat("h", 256)),
	},
	// Each run level, and no run level.
	"levels": {
		boot(0), level(10, 'S'), level(20, '3'), level(30, '6'),
		boot(40), level(50, '5'), user(55, "ann-h", "tty1", ""), level(60, '0'),
		boot(70), level(80, 0),
	},
	// Lines that several sessions use.
	"lines": {
		user(0, "ann-h", "tty1", ""),
		user(100, "bob-h", "tty1", ""),
		user(200, "ann-h", "pts/1", ""),
		logout(250, ""),
		logout(300, "tty1"),
		user(400, "1", "tty2", ""),
		{Type: utmp.UserProcess, User: "none-h", Sec: base + 500},
		{Type: utmp.UserProcess, User: "LOGIN", Line: "tty5", Sec: base + 510},
		{Type: utmp.InitProcess, User: "ini-h", Line: "tty6", Sec: base + 520},
		{Type: utmp.Empty, User: "emp-h", Line: "tty7", Sec: base + 530},
		{Type: utmp.UserProcess, User: "til-h", Line: "~", Sec: base + 540},
		{Type: utmp.UserProcess, User: "til-h", Line: "~x", Sec: base + 550},
	},
	// Sessions of many lengths, and a logout before its login.
	"spans": {
		user(0, "u-0", "a", ""), logout(0, "a"),
		user(0, "u-59", "b", ""), logout(59, "b"),
		user(0, "u-3600", "c", ""), logout(3600, "c"),
		user(0, "u-day", "d", ""), logout(daySecs-1, "d"),
		user(0, "u-long", "e", ""), logout(1234*daySecs+3661, "e"),
		user(100, "u-back1", "f", ""), logout(0, "f"),
		user(4000, "u-back2", "g", ""), logout(0, "g"),
		user(3*daySecs+4000, "u-back3", "h", ""), logout(0, "h"),
	},
	// Addresses of each kind.
	"addresses": {
		user(0, "none", "a", "host"),
		from(user(0, "v4", "b", "host"), "192.0.2.7"),
		from(user(0, "v6", "c", "host"), "2001:db8:0:1::7"),
		from(user(0, "mapped", "d", "host"), "::ffff:192.0.2.8"),
		from(user(0, "v4comp", "e", "host"), "::1.2.3.4"),
		from(user(0, "one", "f", "host"), "::1"),
		from(user(0, "low", "g", "host"), "::2"),
		from(user(0, "third", "h", "host"), "0:0:1::"),
	},
	// Sessions for -s, -t and -p.
	"times": {
		user(1000, "ann-h", "a", ""),
		user(2000, "bob-h", "b", ""),
		logout(3000, "a"),
		user(3500, "cat-h", "a", ""),
		logout(4000, "b"),
		down(5000),
		boot(6000),
		user(7000, "dan-h", "c", ""),
	},
	// Logins that failed.
	"failed": {
		{Type: utmp.LoginProcess, User: "root", Line: "ssh:notty", Host: "192.0.2.7", Addr: [16]byte{192, 0, 2, 7}, Sec: base},
		{Type: utmp.LoginProcess, User: "ann-h", Line: "tty1", Sec: base + 100},
		{Type: utmp.LoginProcess, User: "\x1b[31m", Line: "ssh:notty", Host: "192.0.2.7", Sec: base + 200},
		{Type: utmp.LoginProcess, Line: "tty1", Sec: base + 300},
		boot(400),
	},
}

// TestCanned checks that the files of the cases hold the logs of canned. With
// -write, it writes them there.
func TestCanned(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"last", "lastb"} {
		p := applettest.CasesPath(root, name)
		buf, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		text := string(buf)
		for log, recs := range canned {
			want := base64.StdEncoding.EncodeToString(utmptest.Log(utmp.Linux384, recs...))
			re := regexp.MustCompile(`(\{path: ` + log + `, data64: ")([^"]*)`)
			for _, m := range re.FindAllStringSubmatch(text, -1) {
				if m[2] != want && !*write {
					t.Errorf("%s.yaml: the log %s is not that of the test: run go test ./applets/last -run TestCanned -write", name, log)
				}
			}
			text = re.ReplaceAllString(text, "${1}"+want)
		}
		if *write && text != string(buf) {
			if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}
