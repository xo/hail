package date

import (
	"bytes"
	"fmt"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of date and compares the answers with GNU date.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Date)
}

// TestSystemZone gives the time in the zone of the system, for a time in
// winter and one in summer, and compares it with what the system says.
func TestSystemZone(t *testing.T) {
	year := time.Now().UTC().Year()
	for _, month := range []time.Month{time.January, time.July} {
		at := time.Date(year, month, 15, 12, 0, 0, 0, time.UTC).Unix()
		const format = "%Y-%m-%d %H:%M:%S %z"
		var argv []string
		switch runtime.GOOS {
		case "windows":
			argv = []string{"powershell", "-NoProfile", "-Command", fmt.Sprintf(
				"[TimeZoneInfo]::ConvertTime([DateTimeOffset]::FromUnixTimeSeconds(%d), [TimeZoneInfo]::Local).ToString('yyyy-MM-dd HH:mm:ss zzz')", at)}
		case "linux":
			argv = []string{"date", "-d", fmt.Sprintf("@%d", at), "+" + format + " %Z"}
		default:
			argv = []string{"date", "-r", fmt.Sprint(at), "+" + format + " %Z"}
		}
		out, stderr, status := applettest.Reference(t, nil, argv...)
		if status != 0 {
			t.Fatalf("%q ended with the status %d: %s", argv, status, stderr)
		}
		want := strings.TrimSpace(string(out))
		if runtime.GOOS == "windows" {
			// PowerShell writes the offset as -05:00.
			i := strings.LastIndexByte(want, ':')
			want = want[:max(i, 0)] + want[i+1:]
		}
		got := systemDate(t, at, "+"+format+" %Z")
		if runtime.GOOS == "windows" {
			// Windows has no short name to compare with.
			zone := got[strings.LastIndexByte(got, ' ')+1:]
			if !regexp.MustCompile(`^([A-Z]{3,}|[+-][0-9]+)$`).MatchString(zone) {
				t.Errorf("the name of the zone at %d is %q, want an abbreviation", at, zone)
			}
			got = strings.TrimSuffix(got, " "+zone)
		}
		if got != want {
			t.Errorf("the time %d is %q, want %q", at, got, want)
		}
	}
}

// systemDate returns what date prints for the time at in the format format,
// on this system, without TZ.
func systemDate(t *testing.T, at int64, format string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: []string{"date", "-d", fmt.Sprintf("@%d", at), format}, Stdout: &stdout, Stderr: &stderr,
		FS: vfs.OS(), Dir: "/", Env: applet.Environ{"LC_ALL=C"}, Host: applet.SystemHost(), Applet: "date",
	}
	if res := Date.Run(t.Context(), inv); res.Status != 0 {
		t.Fatalf("date ended with the status %d: %s", res.Status, stderr.String())
	}
	return strings.TrimSpace(stdout.String())
}
