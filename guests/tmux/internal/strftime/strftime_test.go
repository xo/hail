package strftime

import (
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/internal/oracletest"
)

func TestFormat(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 6, 15, 4, 5, 0, time.FixedZone("WIB", 7*3600))
	for format, want := range map[string]string{
		"": "", "plain": "plain", "%H:%M %d-%b-%y": "15:04 06-Dec-26", "%l:%M %p": " 3:04 PM",
		"%-d|%_d|%e|%5d": "6| 6| 6|00006", "%^a %#p %P": "SUN pm pm", "%F %T %z %Z": "2026-12-06 15:04:05 +0700 WIB",
		"%c": "Sun Dec  6 15:04:05 2026", "%G-W%V-%u %U %W %j": "2026-W49-7 49 48 340", "%%": "%", "%Q %": "%Q %",
		"é%S": "é05",
	} {
		if got := Format(format, at); got != want {
			t.Errorf("%q: expected %q, got: %q", format, want, got)
		}
	}
}

func TestFormatAgreesWithTheCLibrary(t *testing.T) {
	t.Parallel()
	bin := oracletest.Build(t, "libc")
	for _, name := range []string{"UTC", "Asia/Jakarta", "America/St_Johns", "Europe/London"} {
		zone, err := time.LoadLocation(name)
		if err != nil {
			t.Skipf("no time zones on this system: %v", err)
		}
		r := rand.New(rand.NewPCG(5, uint64(len(name))))
		pick := func(s string) string { return string(s[r.IntN(len(s))]) }
		const count = 40000
		formats, lines := make([]string, 0, count), make([]string, 0, count)
		times := make([]time.Time, 0, count)
		for range count {
			f := "%"
			for range r.IntN(3) {
				f += pick("-_0^#+")
			}
			if r.IntN(3) == 0 {
				f += fmt.Sprint(r.IntN(14))
			}
			if r.IntN(6) == 0 {
				f += pick("EO")
			}
			f += pick("aAbBcCdDeFgGhHIjklmMnpPrRsStTuUVwWxXyYzZ%%QNfiLoq+ ")
			if r.IntN(5) == 0 {
				f = "x" + f + "é"
			}
			sec := r.Int64N(5e9) - 5e8
			formats, times = append(formats, f), append(times, time.Unix(sec, 0).In(zone))
			lines = append(lines, fmt.Sprintf("strftime %d %s", sec, oracletest.Hex(f)))
		}
		seen := map[string]bool{}
		bad := 0
		for i, a := range oracletest.Ask(t, bin, []string{"TZ=" + name}, lines) {
			want, err := hex.DecodeString(a)
			if err != nil {
				t.Fatal(err)
			}
			if got := Format(formats[i], times[i]); got != string(want) {
				bad++
				if k := strings.TrimLeft(formats[i], "x%0123456789"); !seen[k] && len(seen) < 25 {
					seen[k] = true
					t.Errorf("%s, %d, %q: expected %q, got: %q", name, times[i].Unix(), formats[i], want, got)
				}
			}
		}
		if bad > 0 {
			t.Errorf("%s: %d of %d differ", name, bad, len(lines))
		}
	}
}
