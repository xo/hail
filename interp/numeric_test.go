package interp

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/xo/hail/internal/numeric"
)

// germanNumbers is the file LC_NUMERIC of a locale of glibc with the decimal
// sign "," and with "." between the thousands. localedef of glibc 2.44 wrote
// it, from a source of this project.
const germanNumbers = "FBEDIAYAAAAgAAAAIgAAACQAAAAoAAAALAAAADAAAAAsAC4AAwMAACwAAAAuAAAAVVRGLTgA"

// TestNumericLocale runs commands in a locale with a comma as the decimal
// sign (D132). The answers are those of bash 5.3 on 2026-12-30.
func TestNumericLocale(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the locale is one of glibc")
	}
	file, err := base64.StdEncoding.DecodeString(germanNumbers)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "de_DE.UTF-8"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "de_DE.UTF-8", "LC_NUMERIC"), file, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range numeric.Categories() {
		// hail only looks whether the other categories are there.
		if err := os.WriteFile(filepath.Join(dir, "de_DE.UTF-8", c), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const german = "export LC_ALL= LC_NUMERIC=de_DE.UTF-8\n"
	tests := []scriptFileTest{
		{name: "printf writes a comma", script: german + `printf '%.2f %e %g %a|' 1,5 2,5 0,25 1,5; printf '%s %d\n' 1.5 3`,
			want: "1,50 2,500000e+00 0,25 0xcp-3|1.5 3\n"},
		{name: "printf refuses a point", script: german + `printf '%.2f\n' 1.5; echo $?`,
			want: "./t.sh: line 2: printf: 1.5: invalid number\n1,00\n1\n"},
		{name: "the flag '", script: german + `printf "%'d %'.2f %'d %'012d\n" 1234567 1234567,5 -999 1234567`,
			want: "1.234.567 1.234.567,50 -999 0001.234.567\n"},
		{name: "the flag ' in C", script: `LC_ALL=C; printf "%'d %'.2f\n" 1234567 1234567.5`,
			want: "1234567 1234567.50\n"},
		{name: "printf -v", script: german + `printf -v x %.1f 2,5; echo $x`, want: "2,5\n"},
		{name: "EPOCHREALTIME", script: german + `[[ $EPOCHREALTIME =~ ^[0-9]+,[0-9]{6}$ ]]; echo $?; LC_ALL=C; [[ $EPOCHREALTIME == *.* ]]; echo $?`,
			want: "0\n0\n"},
		{name: "time", script: german + `TIMEFORMAT='%0R %1R'; { time :; } 2>&1; TIMEFORMAT=%P; { time :; } 2>&1 | grep -c ,`, want: "0 0,0\n1\n"},
		{name: "times", script: german + `times | { read -r a b; [[ $a == *m*,*s ]]; echo $?; }`, want: "0\n"},
		{name: "read -t takes a point", script: german + `read -t 0.5 x <<<a; echo $? $x; read -t 0,5 x <<<a; echo $?`,
			want: "0 a\n./t.sh: line 2: read: 0,5: invalid timeout specification\n1\n"},
		{name: "a locale that the system lacks", script: `export LC_ALL=fr_FR.UTF-8 2>/dev/null; printf '%.1f\n' 1.5`, want: "1.5\n"},
		{name: "a missing locale keeps the one before", script: german + "LC_NUMERIC=xx 2>/dev/null; printf '%.1f\\n' 1; LC_ALL=xx 2>/dev/null; printf '%.1f\\n' 1; LC_ALL=C; printf '%.1f\\n' 1; LC_ALL=xx 2>/dev/null; printf '%.1f\\n' 1",
			want: "1,0\n1,0\n1.0\n1.0\n"},
		{name: "LANG with a missing LC_NUMERIC", script: "printf '%.1f\\n' 1", env: []string{"LANG=de_DE.UTF-8", "LC_NUMERIC=xx"}, want: "1,0\n"},
		{name: "LANG with a missing LC_TIME", script: "printf '%.1f\\n' 1", env: []string{"LANG=de_DE.UTF-8", "LC_TIME=xx"}, want: "1,0\n"},
		{name: "an empty LC_NUMERIC goes back to the environment", script: "LC_NUMERIC=C; printf '%.1f\\n' 1; LC_NUMERIC=; printf '%.1f\\n' 1; unset LC_NUMERIC; printf '%.1f\\n' 1", env: []string{"LC_NUMERIC=de_DE.UTF-8"},
			want: "1.0\n1,0\n1,0\n"},
		{name: "unset of LANG that is not set", script: "LC_NUMERIC=; unset LANG; printf '%.1f\\n' 1", env: []string{"LC_NUMERIC=de_DE.UTF-8"}, want: "1.0\n"},
		{name: "a missing LANG", script: "printf '%.1f\\n' 1", env: []string{"LANG=xx", "LC_NUMERIC=de_DE.UTF-8"}, want: "1.0\n"},
		{name: "a missing LC_ALL", script: "printf '%.1f\\n' 1", env: []string{"LC_ALL=xx", "LANG=de_DE.UTF-8"}, want: "1.0\n"},
		{name: "a change in a subshell", script: german + "(LC_ALL=C; printf '%.1f\\n' 1); LC_ALL= printf '%.1f\\n' 1; unset LC_NUMERIC LC_ALL; LANG=de_DE.UTF-8; printf '%.1f\\n' 1",
			want: "1.0\n1,0\n1,0\n"},
		{name: "many changes", script: german + "for ((i = 0; i < 40; i++)); do LC_NUMERIC=xx; LC_NUMERIC=C; LC_NUMERIC=de_DE.UTF-8; done 2>/dev/null; printf '%.1f\\n' 1",
			want: "1,0\n"},
		{name: "a local locale", script: german + "f() { local LC_NUMERIC=C; printf '%.1f\\n' 1.5; }\nf; printf '%.1f\\n' 1,5", want: "1.5\n1,5\n"},
		{name: "a locale of one command", script: "export LC_ALL=\nLC_NUMERIC=de_DE.UTF-8 printf '%.1f\\n' 1,5; printf '%.1f\\n' 1.5", want: "1,5\n1.5\n"},
	}
	for i := range tests {
		tests[i].env = append(tests[i].env, "LOCPATH="+dir)
	}
	checkScripts(t, tests)
}

func TestFormatTimesNumeric(t *testing.T) {
	german := numeric.Locale{Point: ",", Thousands: "."}
	got, bad := formatTimes("real %3lR user %2U %%.sys %0S %P", 61500*time.Millisecond, 1250*time.Millisecond, 0, german)
	if want := "real 1m1,500s user 1,25 %.sys 0 2,03"; got != want || bad != 0 {
		t.Errorf("got %q, %q, want %q", got, bad, want)
	}
}
