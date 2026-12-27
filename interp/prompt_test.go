package interp

import (
	"bytes"
	"os"
	"testing"
	"time"
)

// TestPromptExpansion expands prompts through ${x@P}, as bash does in a
// shell that is not interactive.
func TestPromptExpansion(t *testing.T) {
	// \$ is # for root, as when the tests run as root in a VM. With
	// promptvars, the $ of another user comes with a backslash, which the
	// second pass drops.
	dollar, quoted := "$", "\\$"
	if os.Geteuid() == 0 {
		dollar, quoted = "#", "#"
	}
	check(t, []scriptTest{
		{name: "escapes", script: `p='a\$\101\\b\e\a\r'; printf '%q\n' "${p@P}"`, stdout: "$'a" + dollar + "A\\\\b\\E\\a\\r'\n"},
		{name: "new line", script: `p='a\nb'; printf '%q\n' "${p@P}"`, stdout: "$'a\\nb'\n"},
		{name: "brackets dropped", script: `p='\[x\]y'; echo "${p@P}"`, stdout: "xy\n"},
		{name: "working directory", script: `HOME=/usr; cd /usr/bin; p='\w \W'; echo "${p@P}"; cd /; echo "${p@P}"`, stdout: "~/bin bin\n/ /\n",
			windows: "/usr/bin is a directory of Unix, and TestWinPromptDir checks Windows"},
		{name: "dirtrim", script: `mkdir -p a/b/c/d; HOME=$PWD; cd a/b/c/d; p='\w'; PROMPT_DIRTRIM=2; echo "${p@P}"; PROMPT_DIRTRIM=1; echo "${p@P}"`,
			stdout: "~/a/b/c/d\n~/.../d\n"},
		{name: "second pass", script: `x=XVAL; p='$x $(echo sub) $((1+2)) \$x'; echo "${p@P}"`, stdout: "XVAL sub 3 " + dollar + "x\n"},
		{name: "no promptvars", script: `x=XVAL; shopt -u promptvars; p='$x \$'; echo "${p@P}"`, stdout: "$x " + dollar + "\n"},
		{name: "directory not expanded again", script: `HOME=$PWD; mkdir '$x'; cd '$x'; x=XVAL; p='\w$x'; echo "${p@P}"`, stdout: "~/$xXVAL\n"},
		{name: "failure shows the text", script: `p='[$((1 +))] \$'; echo "${p@P}"; echo after`,
			stdout: "[$((1 +))] " + quoted + "\nafter\n", stderr: "bash: line 1: 1 +: arithmetic syntax error: operand expected (error token is \"+\")\n"},
		{name: "shell name", script: `p='\s'; echo "${p@P}"`, stdout: "bash\n"},
		{name: "version", script: `p='\v \V'; echo "${p@P}"`, stdout: "5.3 5.3.20\n"},
		{name: "date", script: `TZ=UTC; p='\D{%Y}'; [[ ${p@P} == $(date -u +%Y) ]] && echo same`, stdout: "same\n"},
		{name: "posix zone", script: `declare -x TZ='<+0545>-5:45'; p='\D{%z %Z}'; echo "${p@P}"`, stdout: "+0545 +0545\n"},
		{name: "ps4", script: `x=X; PS4='+$x\$ '; set -x; : a; set +x`, stderr: "+X" + dollar + " : a\n+X" + dollar + " set +x\n"},
		{name: "ps4 substitution", script: `PS4='+$(echo s)> '; set -x; : a; set +x`, stderr: "+s> : a\n+s> set +x\n"},
	})
}

// TestPromptInteractive expands PS1 in an interactive shell that edits its
// lines, where \[ and \] become the bytes 1 and 2, and \n gives a carriage
// return too. hail turns the option emacs on for such a shell, as bash does.
func TestPromptInteractive(t *testing.T) {
	var stderr bytes.Buffer
	sh := New(Config{
		Name:   "bash",
		Env:    []string{"HOME=" + t.TempDir()},
		Dir:    "/",
		Stdout: &bytes.Buffer{},
		Stderr: &stderr,
	})
	sh.SetInteractive(true)
	if err := sh.SetOption("emacs", true); err != nil {
		t.Fatal(err)
	}
	// The command that sets the prompts is the first command, so the next
	// prompt shows 2 for \#.
	sh.RunString(`PS1='\[\e[1m\]\w\n\#> '; PS2='more> '`)
	if got, want := sh.Prompt("PS1"), "\x01\x1b[1m\x02/\r\n2> "; got != want {
		t.Errorf("PS1 = %q, want %q", got, want)
	}
	if got := sh.Prompt("PS2"); got != "more> " {
		t.Errorf("PS2 = %q, want %q", got, "more> ")
	}
	if got := sh.Prompt("NOTSET"); got != "" {
		t.Errorf("a prompt that is not set = %q, want \"\"", got)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q", stderr.String())
	}
}

// TestLocation reads the time zone of the shell from TZ. A variable that is
// not exported does not count.
func TestLocation(t *testing.T) {
	winter := time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC)
	summer := time.Date(2026, time.July, 15, 12, 0, 0, 0, time.UTC)
	sh := New(Config{Name: "bash", Dir: "/", Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}})
	system := winter.In(sh.location()).Format("MST -0700")
	for _, tt := range []struct {
		script string
		at     time.Time
		want   string
	}{
		{"TZ='<+0545>-5:45'", winter, system},
		{"export TZ", winter, "+0545 +0545"},
		{"TZ=EST5EDT", winter, "EST -0500"},
		{"TZ=EST5EDT", summer, "EDT -0400"},
		{"TZ=CET-1CEST,M3.5.0,M10.5.0/3", summer, "CEST +0200"},
		{"TZ=AEST-10AEDT,M10.1.0,M4.1.0/3", winter, "AEDT +1100"},
		{"TZ=Asia/Tokyo", summer, "JST +0900"},
		{"TZ=:Asia/Tokyo", summer, "JST +0900"},
		{"TZ=", summer, "UTC +0000"},
		{"TZ=Foo/Bar", summer, "Foo +0000"},
		{"unset TZ", winter, system},
	} {
		sh.RunString(tt.script)
		if got := tt.at.In(sh.location()).Format("MST -0700"); got != tt.want {
			t.Errorf("%s: the zone at %v is %q, want %q", tt.script, tt.at, got, tt.want)
		}
	}
}

// TestStrftimeWidths formats with the flags and the widths of GNU.
func TestStrftimeWidths(t *testing.T) {
	at := time.Date(2026, time.November, 28, 9, 5, 0, 0, time.UTC)
	tests := map[string]string{
		"[%5a][%12B][%8Z][%15F][%10x][%1d][%4C][%3u]": "[  Sat][    November][     UTC][     2026-11-28][  11/28/26][28][0020][006]",
		"[%-z][%_z][%z][%^P][%#a][%#Z][%^a]":          "[+0][+   0][+0000][am][SAT][utc][SAT]",
		"[%-d][%_H][%05e]":                            "[28][ 9][00028]",
	}
	for layout, want := range tests {
		if got := strftime(layout, at); got != want {
			t.Errorf("strftime(%q) = %q, want %q", layout, got, want)
		}
	}
}
