package last

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"os"

	"github.com/xo/hail/applets/internal/utmp"
)

// noon is the time of the clock of TestParseTime, with a zone that changes
// its clock.
var noon = time.Date(2026, 12, 11, 12, 34, 56, 789000000, time.UTC)

func TestParseTime(t *testing.T) {
	const layout = "2006-01-02 15:04:05"
	for s, want := range map[string]string{
		"now":                     "2026-12-11 12:34:56",
		"today":                   "2026-12-11 00:00:00",
		"yesterday":               "2026-12-10 00:00:00",
		"tomorrow":                "2026-12-12 00:00:00",
		"20261211144001":          "2026-12-11 14:40:01",
		"2026121114405":           "2026-12-11 14:40:05",
		"2026-12-11 14:40:01":     "2026-12-11 14:40:01",
		"2026-12-11 14:40:01.123": "2026-12-11 14:40:01",
		"2026-12-11T14:40:01":     "2026-12-11 14:40:01",
		"2026-12-11 14:40":        "2026-12-11 14:40:00",
		"2026-12-11":              "2026-12-11 00:00:00",
		"26-12-11":                "2026-12-11 00:00:00",
		"99-2-1":                  "1999-02-01 00:00:00",
		"2026-2-1":                "2026-02-01 00:00:00",
		"2026-02-30":              "2026-03-02 00:00:00",
		"14:40":                   "2026-12-11 14:40:00",
		"14:40:01":                "2026-12-11 14:40:01",
		" 14:40":                  "2026-12-11 14:40:00",
		"@0":                      "1970-01-01 00:00:00",
		"-0s":                     "2026-12-11 12:34:56",
		"14:40:61":                "2026-12-11 14:41:01",
		"Fri 2026-12-11":          "2026-12-11 00:00:00",
		"Friday 2026-12-11 14:40": "2026-12-11 14:40:00",
		"@1797000000":             "2026-12-11 14:40:00",
		"@1797000000.5":           "2026-12-11 14:40:00",
		"-5m":                     "2026-12-11 12:29:56",
		"-5min":                   "2026-12-11 12:29:56",
		"-6h":                     "2026-12-11 06:34:56",
		"-6hours":                 "2026-12-11 06:34:56",
		"-2days":                  "2026-12-09 12:34:56",
		"-1w":                     "2026-12-04 12:34:56",
		"-1.5h":                   "2026-12-11 11:04:56",
		"-1h30m":                  "2026-12-11 11:04:56",
		"-1h 30m":                 "2026-12-11 11:04:56",
		"-3 s":                    "2026-12-11 12:34:53",
		"+5min":                   "2026-12-11 12:39:56",
		"+1d":                     "2026-12-12 12:34:56",
		"5 minutes ago":           "2026-12-11 12:29:56",
		"2 days ago":              "2026-12-09 12:34:56",
		"":                        "",
		"x":                       "",
		"-5":                      "",
		"5":                       "",
		"ago":                     "",
		" ago":                    "",
		"-":                       "",
		"+":                       "",
		"@":                       "",
		"@x":                      "",
		"-1M":                     "",
		"-5m ago":                 "",
		"NOW":                     "",
		" now":                    "",
		"14:40 ":                  "",
		"24:00":                   "",
		"25:00":                   "",
		"14:60":                   "",
		"2026-13-11":              "",
		"2026-12-32":              "",
		"2026-12-11 14":           "",
		"2026-12-11T14:40":        "",
		"-1h30":                   "",
		"2026-12-11 14:40:00Z":    "",
		"2026-12-11 14:40:00 UTC": "",
		"Mon 2026-12-11":          "",
		"Friday":                  "",
		"20261211":                "",
		"202612111440":            "",
		"12/11/26":                "",
		"Dec 11 2026":             "",
		"1797000000":              "",
	} {
		sec, ok := parseTime(s, noon)
		got := ""
		if ok {
			got = time.Unix(sec, 0).UTC().Format(layout)
		}
		if got != want {
			t.Errorf("parseTime(%q) = %q, want %q", s, got, want)
		}
	}
}

// TestParseTimeReference compares parseTime with last of util-linux 2.42.4,
// when it is on PATH. A log has a record at the second that hail reads, one
// before it and one after it, and -t must show the first two.
func TestParseTimeReference(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.Compiler == "tinygo" {
		t.Skip("the test needs last of util-linux")
	}
	if out, err := exec.Command("last", "--version").Output(); err != nil || !strings.HasSuffix(strings.TrimSpace(string(out)), "util-linux 2.42.4") {
		t.Skip("last of util-linux 2.42.4 is not on PATH")
	}
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip(err)
	}
	log := filepath.Join(t.TempDir(), "log")
	// The reference takes a time of 0 as no time, so "@0" is not here.
	for _, s := range []string{
		"now", "today", "yesterday", "tomorrow", "20261211144001", "2026121114405", "202612111440", "20261211",
		"2026-12-11 14:40:01", "2026-12-11 14:40", "2026-12-11T14:40:01", "2026-12-11T14:40", "2026-12-11", "26-12-11", "99-2-1", "68-2-1", "69-2-1", "2026-2-1", "126-2-1", "6-2-1",
		"2026-02-30", "2026-02-31 14:40", "2027-03-14 02:30", "2026-11-01 01:30", "14:40", "14:40:01", "14:40:60", "14:40:61", "14:40:62", "4:4", "4:4:4",
		"Fri 2026-12-11", "fri 2026-12-11", "Friday 2026-12-11", "Fri 2026-12-11 14:40", "Mon 2026-12-11", "Fri 14:40", "Fri  2026-12-11", "Frid 2026-12-11", "Fri,2026-12-11",
		"@1797000000", "@1797000000.5", "@1", "@1797000000.", "@ 1797000000", "@1797000000s", "@+5", "@-5", "@1797000000 ",
		"-5m", "-5min", "-5minute", "-5minutes", "-6h", "-6hr", "-6hour", "-6hours", "-2d", "-2day", "-2days", "-1w", "-1week", "-1weeks", "-1month", "-2months", "-1y", "-1year", "-1years",
		"-3s", "-3sec", "-3second", "-3seconds", "-3000ms", "-3000msec", "-3000000us", "-3000000usec", "-1.5h", "-1h30m", "-1h 30m", "-1h  30m ", "-3 s", "- 3s", "-0.5h", "-.5h", "-1.h", "-0s", "-5", "-1M", "-1H",
		"-1h30", "-30 1h", "-1h-30m", "-1ns", "+5min", "+1d", "+ 1d", "5 minutes ago", "5 min ago", "2 days ago", "1h 30m ago", "5 ago", "0 ago", "5minago", "5min  ago", "-5m ago", "ago", " ago",
		"NOW", " now", "now ", "14:40 ", " 14:40", "24:00", "23:59", "14:60", "2026-13-11", "2026-00-11", "2026-12-00", "2026-12-32", "2026-12-11 14", "2026-12-11 14:40:00Z", "2026-12-11 14:40:00 UTC", "2026-12-11 14:40:00+0100",
		"2026-12-11 14:40:01.123", "2026-12-11 14:40:01.", "14:40:01.5", "2026-12-11 14:40:01.999999", "2026-12-11 14:40:01,5", "2026-12-11  14:40", "2026-12-11 ", "2026-12-11T",
		"Fri2026-12-11", " 2026-12-11", "14: 40", "14 :40", "2026- 12-11", "2026-12-1114:40", "2026-12-11\t14:40", "2026-12-11T14:40:01.5", "2026-12-11T 14:40:01", "14:40:01,5", "@1797000000,5", "@1797000000.x", "@1797000000.5.5",
		"-1,5h", "-1 h", "-1h,30m", "Fri", "Fri ", "Fri 20261211144001", "Fri today", "@1.5", "@-1.5", "-1.5", "+0s", "-.h", "-5 m", "@.5", "-1h30m20s", "-1hour30min", "-1mon", "-1month2days", "-1fortnight", "2026-12-11 14:40:1", "2026-12-11 4:4:4",
		"002026-12-11", "02026-12-11", "2026-012-11", "99999999-1-1", "-9999999999999s", "@99999999999999999999", "0-1-1", "00-1-1", "100-1-1", "1000-1-1", "20261211 144001", " 20261211144001", "-1h30m ", "5 min  ago", "5min ago ",
		"Friday", "12/11/26", "Dec 11 2026", "1797000000", "5", "-", "+", "@", "@x", "x", "",
	} {
		now := time.Now().In(zone)
		sec, ok := parseTime(s, now)
		run := func() (string, bool) {
			var data []byte
			for i := int64(-1); i <= 1; i++ {
				r := utmp.Record{Type: utmp.UserProcess, User: "u" + string(rune('b'+i)), Line: "tty1", Sec: sec + i}
				data = append(data, r.Bytes()...)
			}
			if err := os.WriteFile(log, data, 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("last", "-1", "-t", s, "-f", log)
			cmd.Env = append(os.Environ(), "TZ=America/New_York", "LC_ALL=C")
			out, err := cmd.Output()
			user, _, _ := strings.Cut(string(out), " ")
			return user, err == nil
		}
		user, real := run()
		// The clock of a time from now can go on by a second between hail
		// and the reference.
		if ok != real || ok && user != "ub" && (user != "uc" || time.Unix(sec, 0).Equal(now.Truncate(time.Second)) == false && !strings.ContainsAny(s, "+-ag")) {
			t.Errorf("%q: hail reads %v, %v, and the reference shows %q, %v", s, time.Unix(sec, 0).In(zone), ok, user, real)
		}
	}
}
