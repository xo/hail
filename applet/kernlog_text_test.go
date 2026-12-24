package applet

import (
	"strings"
	"testing"
)

// TestLinuxMessages reads the buffers of the systems that write other lines
// than Linux. The forms come from msgbuf_addstr of FreeBSD, addtstamp and
// klogpri of NetBSD, and the manual of dmesg of each.
func TestLinuxMessages(t *testing.T) {
	tests := []struct{ name, raw, want string }{
		{"FreeBSD", "---<<BOOT>>---\nCopyright (c) 1992-2023 The FreeBSD Project.\n<118>Starting syslogd.\n<6>pid 812 (sh), jid 0, uid 0: exited on signal 6\n",
			"<5>---<<BOOT>>---\n<5>Copyright (c) 1992-2023 The FreeBSD Project.\n<118>Starting syslogd.\n<6>pid 812 (sh), jid 0, uid 0: exited on signal 6\n"},
		{"FreeBSD with kern.msgbuf_show_timestamp=1", "[1] ada0 at ahcich0\n<118>[12] Starting cron.\n",
			"<5>[    1.000000] ada0 at ahcich0\n<118>[   12.000000] Starting cron.\n"},
		{"FreeBSD with kern.msgbuf_show_timestamp=2", "<118>[12.034567] Starting cron.\n",
			"<118>[   12.034567] Starting cron.\n"},
		{"NetBSD", "[   1.0000000] Copyright (c) 1996\n[   2.2770000] wd0 at atabus0\n[   2.0277001] cd0\n<3>[ 123.4567899] panic\n",
			"<5>[    1.000000] Copyright (c) 1996\n<5>[    2.277000] wd0 at atabus0\n<5>[    2.027700] cd0\n<3>[  123.456789] panic\n"},
		{"NetBSD with other values of kern.log_ts_prec", "[   2.] none\n[   2.5] one\n[   2.277] three\n[   2.277000001] nine\n",
			"<5>[    2.000000] none\n<5>[    2.500000] one\n<5>[    2.277000] three\n<5>[    2.277000] nine\n"},
		{"DragonFly", "\x00\x00\x00Copyright (c) 2003-2022 The DragonFly Project.\n<118>Mounting root\r\n",
			"<5>Copyright (c) 2003-2022 The DragonFly Project.\n<118>Mounting root\n"},
		{"macOS", "[   10.123456]: AppleKeyStore: ready\nplain text\n",
			"<5>[   10.123456] AppleKeyStore: ready\n<5>plain text\n"},
		{"no times", "[drm] ready\n[1.2.3] x\n[ x\n[]\n<x>y\n<99999999999>z\n\n",
			"<5>[drm] ready\n<5>[1.2.3] x\n<5>[ x\n<5>[]\n<5><x>y\n<5><99999999999>z\n<5>\n"},
		{"empty", "", ""},
		{"zeros", "\x00\x00", ""},
	}
	for _, tt := range tests {
		if got := string(linuxMessages([]byte(tt.raw))); got != tt.want {
			t.Errorf("%s: got\n%s\nwant\n%s", tt.name, got, tt.want)
		}
	}
}

// TestMicroseconds reads the digits after the point. An earlier version
// read the 7 digits of NetBSD as a number of microseconds, so that 2.277
// seconds became 2 seconds and 2770000 microseconds.
func TestMicroseconds(t *testing.T) {
	for frac, want := range map[string]int{
		"": 0, "0000000": 0, "2770000": 277000, "0277000": 27700, "277": 277000,
		"5": 500000, "000001": 1, "0000019": 1, "999999999": 999999,
	} {
		if got := microseconds(frac); got != want {
			t.Errorf("microseconds(%q) = %d, want %d", frac, got, want)
		}
	}
}

// FuzzLinuxMessages checks that each message keeps its line, and has a
// priority.
func FuzzLinuxMessages(f *testing.F) {
	f.Add([]byte("<118>[   2.2770000] x\n[1] y\n"))
	f.Add([]byte("<>[.]\n<1"))
	f.Fuzz(func(t *testing.T, raw []byte) {
		got := string(linuxMessages(raw))
		in := strings.TrimSuffix(strings.ReplaceAll(string(raw), "\x00", ""), "\n")
		if in == "" {
			if got != "" {
				t.Fatalf("got %q for no message", got)
			}
			return
		}
		if a, b := strings.Count(in, "\n")+1, strings.Count(got, "\n"); a != b {
			t.Fatalf("%d lines became %d", a, b)
		}
		for line := range strings.SplitSeq(strings.TrimSuffix(got, "\n"), "\n") {
			if !strings.HasPrefix(line, "<") {
				t.Fatalf("%q has no priority", line)
			}
		}
	})
}
