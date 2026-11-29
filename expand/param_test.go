package expand

import (
	"slices"
	"strings"
	"testing"
)

// paramEnv returns the configuration of the tests of parameters: the
// variables and the arrays of paramSetup, and the parameters "p 1" and q.
func paramEnv() *Config {
	cfg := newConfig(map[string]string{
		"x":  "abcabc",
		"e":  "",
		"sp": "  a  b  ",
		"n":  "2",
		"m":  "aBc",
		"y":  "a.b.c",
		"r":  "x",
	}, "p 1", "q")
	env := cfg.Env.(*testEnv)
	env.vars["a"] = &testVar{kind: Indexed, keys: []string{"0", "1", "2"}, vals: []string{"x", "y z", ""}, attrs: "a"}
	env.vars["s"] = &testVar{kind: Indexed, keys: []string{"1", "5", "9"}, vals: []string{"a", "b", "c"}, attrs: "a"}
	env.vars["A"] = &testVar{kind: Associative, keys: []string{"k"}, vals: []string{"v w"}, attrs: "A"}
	return cfg
}

// paramSetup is the script that gives bash the variables of paramEnv.
const paramSetup = `x=abcabc e= sp="  a  b  " n=2 m=aBc y=a.b.c r=x; a=(x "y z" ""); s=([1]=a [5]=b [9]=c); declare -A A=([k]="v w"); set -- "p 1" q`

// The answers are those of bash 5.3, from printf '<%s>' and each word
// after paramSetup, checked on 2026-11-28.
var paramTests = []struct {
	word string
	want []string
}{
	{`${x}`, []string{"abcabc"}},
	{`${u-d}`, []string{"d"}},
	{`${e-d}`, nil},
	{`"${e-d}"`, []string{""}},
	{`${e:-d}`, []string{"d"}},
	{`${u:-a  b}`, []string{"a", "b"}},
	{`"${u:-a  b}"`, []string{"a  b"}},
	{`${u:-"a  b" c}`, []string{"a  b", "c"}},
	{`"${u:-'a'}"`, []string{"'a'"}},
	{`${x:+alt}`, []string{"alt"}},
	{`${e:+alt}`, nil},
	{`${e+alt}`, []string{"alt"}},
	{`"${u:+alt}"`, []string{""}},
	{`${#x}`, []string{"6"}},
	{`${#a[@]}`, []string{"3"}},
	{`${#a[1]}`, []string{"3"}},
	{`${#@}`, []string{"2"}},
	{`${#}`, []string{"2"}},
	{`${x#a*b}`, []string{"cabc"}},
	{`${x##a*b}`, []string{"c"}},
	{`${x%b*}`, []string{"abca"}},
	{`${x%%b*}`, []string{"a"}},
	{`${y%.*}`, []string{"a.b"}},
	{`${y##*.}`, []string{"c"}},
	{`${x#"a*"}`, []string{"abcabc"}},
	{`${x:2}`, []string{"cabc"}},
	{`${x: -2}`, []string{"bc"}},
	{`${x:1:3}`, []string{"bca"}},
	{`${x:1:-1}`, []string{"bcab"}},
	{`${x:n:n}`, []string{"ca"}},
	{`"${x: -10}"`, []string{""}},
	{`${x/b/X}`, []string{"aXcabc"}},
	{`${x//b/X}`, []string{"aXcaXc"}},
	{`${x/#a/X}`, []string{"Xbcabc"}},
	{`${x/%c/X}`, []string{"abcabX"}},
	{`${x//b}`, []string{"acac"}},
	{`${x/b/<&>}`, []string{"a<b>cabc"}},
	{`${x/b/\&}`, []string{"a&cabc"}},
	{`${x//}`, []string{"abcabc"}},
	{`${x/#/-}`, []string{"-abcabc"}},
	{`${m^}`, []string{"ABc"}},
	{`${m^^}`, []string{"ABC"}},
	{`${m,}`, []string{"aBc"}},
	{`${m,,}`, []string{"abc"}},
	{`${m^^[ab]}`, []string{"ABc"}},
	{`${m~}`, []string{"ABc"}},
	{`${m~~}`, []string{"AbC"}},
	{`${m~a}`, []string{"ABc"}},
	{`${m~~[bB]}`, []string{"abc"}},
	{`${!r~}`, []string{"Abcabc"}},
	{`${x@Q}`, []string{"'abcabc'"}},
	{`${x@U}`, []string{"ABCABC"}},
	{`${m@u}`, []string{"ABc"}},
	{`${m@L}`, []string{"abc"}},
	{`${a@a}`, []string{"a"}},
	{`${!r}`, []string{"abcabc"}},
	{`${!a*}`, []string{"a"}},
	{`"${a[@]}"`, []string{"x", "y z", ""}},
	{`${a[@]}`, []string{"x", "y", "z"}},
	{`"${a[*]}"`, []string{"x y z "}},
	{`"${a[1]}"`, []string{"y z"}},
	{`"${a[-1]}"`, []string{""}},
	{`"${a[-2]}"`, []string{"y z"}},
	{`"${a[n-1]}"`, []string{"y z"}},
	{`"${a}"`, []string{"x"}},
	{`"${!a[@]}"`, []string{"0", "1", "2"}},
	{`"${a[@]:1}"`, []string{"y z", ""}},
	{`"${a[@]/y/Y}"`, []string{"x", "Y z", ""}},
	{`"${s[@]:4}"`, []string{"b", "c"}},
	{`"${s[@]: -2}"`, []string{"c"}},
	{`"${s[*]:5:1}"`, []string{"b"}},
	{`"${!s[@]}"`, []string{"1", "5", "9"}},
	{`"${A[k]}"`, []string{"v w"}},
	{`"${A[@]}"`, []string{"v w"}},
	{`"${!A[@]}"`, []string{"k"}},
	{`"${A[@]@K}"`, []string{`k "v w" `}},
	{`"${a[@]@k}"`, []string{"0", "x", "1", "y z", "2", ""}},
	{`"${a[@]@Q}"`, []string{"'x'", "'y z'", "''"}},
	{`"${@}"`, []string{"p 1", "q"}},
	{`"${@:2}"`, []string{"q"}},
	{`"${@:0:1}"`, []string{"bash"}},
	{`"${@: -1}"`, []string{"q"}},
	{`"${*:1}"`, []string{"p 1 q"}},
	{`"${@/p/P}"`, []string{"P 1", "q"}},
	{`"${@:-x}"`, []string{"p 1", "q"}},
	{`$((n * 3))`, []string{"6"}},
	{`$[n + 1]`, []string{"3"}},
	{`$(( "$n" + 1 ))`, []string{"3"}},
	{`$((n[0] + 1))`, []string{"3"}},
	{`${!}`, nil},
	{`${!-d}`, []string{"d"}},
	{`${!:-d}`, []string{"d"}},
	{`${!+a}`, nil},
	{`"${!}"`, []string{""}},
	{`${x:-${y!}}`, []string{"abcabc"}},
}

func TestParams(t *testing.T) {
	for _, tt := range paramTests {
		got, err := Fields(paramEnv(), tt.word)
		if err != nil {
			t.Errorf("Fields(%q): %v", tt.word, err)
			continue
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("Fields(%q) = %q, want %q", tt.word, got, tt.want)
		}
	}
}

func TestAssignDefault(t *testing.T) {
	cfg := paramEnv()
	got, err := Fields(cfg, "${new:=a b}")
	if err != nil || !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("Fields = %q, %v", got, err)
	}
	if v, _ := cfg.Env.Param("new"); v != "a b" {
		t.Errorf("new = %q", v)
	}
	if got, err = Fields(cfg, "${a[7]:=seven}"); err != nil || !slices.Equal(got, []string{"seven"}) {
		t.Fatalf("Fields = %q, %v", got, err)
	}
	if v, _ := cfg.Env.Lookup("a").Key("7"); v != "seven" {
		t.Errorf("a[7] = %q", v)
	}
}

func TestBraces(t *testing.T) {
	tests := []struct {
		word string
		want []string
	}{
		{"a{b,c}d", []string{"abd", "acd"}},
		{"{1..3}", []string{"1", "2", "3"}},
		{"{3..1}", []string{"3", "2", "1"}},
		{"{1..10..3}", []string{"1", "4", "7", "10"}},
		{"{01..3}", []string{"01", "02", "03"}},
		{"{-1..1}", []string{"-1", "0", "1"}},
		{"{a..e..2}", []string{"a", "c", "e"}},
		{"{z..x}", []string{"z", "y", "x"}},
		{"{a,b{1,2}}", []string{"a", "b1", "b2"}},
		{"{a,b}{c,d}", []string{"ac", "ad", "bc", "bd"}},
		{"{a}", []string{"{a}"}},
		{"'{a,b}'", []string{"{a,b}"}},
		{`"{a,b}"`, []string{"{a,b}"}},
		{"x{,y}", []string{"x", "xy"}},
		{"${x}{1,2}", []string{"abcabc1", "abcabc2"}},
		// A "`" from a sequence is text, and a "\" is an empty word.
		{"{Z..a}", []string{"Z", "[", "", "]", "^", "_", "`", "a"}},
	}
	for _, tt := range tests {
		got, err := Fields(paramEnv(), tt.word)
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("Fields(%q) = %q, %v, want %q", tt.word, got, err, tt.want)
		}
	}
}

func TestTilde(t *testing.T) {
	cfg := newConfig(map[string]string{"PWD": "/w", "OLDPWD": "/o"})
	tests := []struct {
		word string
		want string
	}{
		{"~", "/home/u"},
		{"~/x", "/home/u/x"},
		{"~root/x", "/root/x"},
		{"~nosuchuser", "~nosuchuser"},
		{"~+", "/w"},
		{"~-", "/o"},
		{"~9", "~9"},
		{"x~", "x~"},
		{"'~'", "~"},
		{"a:~", "a:~"},
		{"~:x", "/home/u:x"},
		{"~;x", "~;x"},
		{"~}", "~}"},
		{"y=~", "y=~"},
	}
	for _, tt := range tests {
		got, err := Fields(cfg, tt.word)
		if err != nil || len(got) != 1 || got[0] != tt.want {
			t.Errorf("Fields(%q) = %q, %v, want %q", tt.word, got, err, tt.want)
		}
	}
	if got, _ := Assignment(cfg, "a:~:~/b"); got != "a:/home/u:/home/u/b" {
		t.Errorf("Assignment = %q", got)
	}
}

// TestAssignmentFields expands words that have the form of an assignment,
// as bash 5.3 expands the arguments of echo outside the POSIX mode.
func TestAssignmentFields(t *testing.T) {
	cfg := newConfig(map[string]string{"v": "a b"})
	tests := []struct {
		word string
		want []string
	}{
		{"y=~", []string{"y=/home/u"}},
		{"y=~/z", []string{"y=/home/u/z"}},
		{"foo=bar:~", []string{"foo=bar:/home/u"}},
		{"a[1]=~", []string{"a[1]=/home/u"}},
		{"a+=~", []string{"a+=/home/u"}},
		{"y=~root", []string{"y=/root"}},
		{"y=~x/", []string{"y=~x/"}},
		{"a=a=~", []string{"a=a=~"}},
		{`a=\~`, []string{"a=~"}},
		{`"a"=~`, []string{"a=~"}},
		{"a:~", []string{"a:~"}},
		{"y=$v:~", []string{"y=a", "b:/home/u"}},
		// Brace expansion takes the form of an assignment away.
		{"a={~,b:~}", []string{"a=~", "a=b:~"}},
	}
	for _, tt := range tests {
		got, err := AssignmentFields(cfg, tt.word)
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("AssignmentFields(%q) = %q, %v, want %q", tt.word, got, err, tt.want)
		}
	}
}

// TestQuoteNonASCII quotes values as bash 5.3 prints them in a UTF-8
// locale: a control character of ASCII or Latin-1, and a byte that is not
// valid UTF-8, is an octal escape in $'...'. Other characters stay.
func TestQuoteNonASCII(t *testing.T) {
	tests := []struct {
		v, shell, double, key string
	}{
		{"\xa2x", `$'\242x'`, `$'\242x'`, `$'\242x'`},
		{"é", `'é'`, `"é"`, "é"},
		{" ", "' '", "\" \"", " "},
		{"\u0085", `$'\302\205'`, `$'\302\205'`, `$'\302\205'`},
		{"x\x01y\x7fz", `$'x\001y\177z'`, `$'x\001y\177z'`, `$'x\001y\177z'`},
		{"a\a\x1b\\", `$'a\a\E\\'`, `$'a\a\E\\'`, `$'a\a\E\\'`},
	}
	for _, tt := range tests {
		if got := QuoteShell(tt.v); got != tt.shell {
			t.Errorf("QuoteShell(%q) = %q, want %q", tt.v, got, tt.shell)
		}
		if got := QuoteDouble(tt.v); got != tt.double {
			t.Errorf("QuoteDouble(%q) = %q, want %q", tt.v, got, tt.double)
		}
		if got := QuoteKey(tt.v); got != tt.key {
			t.Errorf("QuoteKey(%q) = %q, want %q", tt.v, got, tt.key)
		}
	}
}

// TestUTF8 expands words in a UTF-8 locale, and in the C locale, as bash
// 5.3 does with LC_ALL=C.UTF-8 and LC_ALL=C: ${#x} and ${x:offset:length}
// count characters, and the case of a character outside ASCII changes in
// the UTF-8 locale only.
func TestUTF8(t *testing.T) {
	vars := map[string]string{"x": "héllo", "k": "테스트", "c": "éLaN", "bad": "\xc3x", "z": "ß", "dz": "ǆ"}
	tests := []struct {
		word        string
		utf8, cWant []string
	}{
		{"${#x} ${#k} ${#bad}", []string{"5", "3", "2"}, []string{"6", "9", "2"}},
		{"${x:1:2}", []string{"él"}, []string{"\xc3\xa9"}},
		{"${x:(-3):2}", []string{"ll"}, []string{"ll"}},
		{"${k:1:1}", []string{"스"}, []string{"\x85"}},
		{"${c^} ${c^^} ${c,,} ${c~~} ${c@U} ${c@L} ${c@u}", []string{"ÉLaN", "ÉLAN", "élan", "ÉlAn", "ÉLAN", "élan", "ÉLaN"},
			[]string{"éLaN", "éLAN", "élan", "élAn", "éLAN", "élan", "éLaN"}},
		{"${bad^^}", []string{"\xc3X"}, []string{"\xc3X"}},
		{"${z^^} ${dz^}", []string{"ß", "Ǆ"}, []string{"ß", "ǆ"}},
	}
	for _, tt := range tests {
		for _, utf := range []bool{true, false} {
			cfg := newConfig(vars)
			cfg.UTF8 = utf
			want := tt.cWant
			if utf {
				want = tt.utf8
			}
			var got []string
			for _, w := range strings.Fields(tt.word) {
				fields, err := Fields(cfg, w)
				if err != nil {
					t.Errorf("UTF8 %t: Fields(%q): %v", utf, w, err)
				}
				got = append(got, fields...)
			}
			if !slices.Equal(got, want) {
				t.Errorf("UTF8 %t: Fields of %q = %q, want %q", utf, tt.word, got, want)
			}
		}
	}
}
