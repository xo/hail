package interp

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// newCompShell returns a shell in dir that ran setup, and its output.
func newCompShell(t *testing.T, dir, setup string) (*Shell, *bytes.Buffer) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	sh := New(Config{
		Name:   "bash",
		Env:    []string{"PATH=" + dir + "/bin", "HOME=" + dir},
		Dir:    dir,
		Stdin:  strings.NewReader(""),
		Stdout: &stdout,
		Stderr: &stderr,
		Umask:  0o022,
		Path:   "/bin/hail",
		Self:   self,
	})
	if status := sh.RunString(setup); status != 0 {
		t.Fatalf("setup: status %d, stderr %q", status, stderr.String())
	}
	return sh, &stdout
}

// texts returns the Text and the Suffix of each completion, as
// "text|suffix", with "dir" after the suffix of a directory. It takes both
// results of Shell.Complete, and drops the second.
func texts(list []Completion, _ bool) []string {
	out := make([]string, len(list))
	for i, c := range list {
		out[i] = c.Text + "|" + c.Suffix
		if c.Mode.IsDir() {
			out[i] += "dir"
		}
	}
	return out
}

// request returns the request to complete the word that ends line, of
// kind.
func request(line string, kind CompletionKind) CompletionRequest {
	start := strings.LastIndexAny(line, " \t") + 1
	return CompletionRequest{Line: line, Point: len(line), Start: start, Kind: kind}
}

func TestCompleteRestart(t *testing.T) {
	sh, stdout := newCompShell(t, t.TempDir(),
		`_load() { complete -D -W loaded; return 124; }; complete -D -F _load; zz() { printf '<%s>\n' "$@"; }`)
	got := texts(sh.Complete(request("zz l", CompleteArgument)))
	if want := []string{"loaded| "}; !slices.Equal(got, want) {
		t.Errorf("completions = %q, want %q", got, want)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want nothing", stdout.String())
	}
}

// TestCompleteNoSort checks that complete -o nosort and compopt -o nosort
// keep the order of the words, and say so to the line editor.
func TestCompleteNoSort(t *testing.T) {
	sh, _ := newCompShell(t, t.TempDir(),
		`complete -o nosort -W "b c a" zz; complete -W "b c a" yy; _f() { compopt -o nosort; COMPREPLY=(y x); }; complete -F _f xx`)
	tests := []struct {
		line      string
		want      []string
		keepOrder bool
	}{
		{"zz ", []string{"b| ", "c| ", "a| "}, true},
		{"yy ", []string{"a| ", "b| ", "c| "}, false},
		{"xx ", []string{"y| ", "x| "}, true},
	}
	for _, tt := range tests {
		list, keepOrder := sh.Complete(request(tt.line, CompleteArgument))
		if got := texts(list, keepOrder); !slices.Equal(got, tt.want) || keepOrder != tt.keepOrder {
			t.Errorf("%s: completions = %q, keepOrder = %t, want %q and %t", tt.line, got, keepOrder, tt.want, tt.keepOrder)
		}
	}
}

func TestCompleteRestartDiscardsReply(t *testing.T) {
	sh, stdout := newCompShell(t, t.TempDir(),
		`_f() { COMPREPLY=(leak); complete -W word zz; return 124; }; complete -F _f zz; zz() { :; }`)
	got := texts(sh.Complete(request("zz w", CompleteArgument)))
	if want := []string{"word| "}; !slices.Equal(got, want) {
		t.Errorf("completions = %q, want %q", got, want)
	}
	sh.RunString(`[[ -v COMPREPLY ]] && echo leaked || echo unset; echo "${COMP_LINE-none}"`)
	if got := stdout.String(); got != "unset\nnone\n" {
		t.Errorf("stdout = %q, want %q", got, "unset\nnone\n")
	}
}

func TestCompoptInCompletion(t *testing.T) {
	dir := t.TempDir()
	sh, stdout := newCompShell(t, dir,
		`_f() { compopt; compopt -o nospace +o filenames; compopt; compopt zz; COMPREPLY=(xy); }
complete -o filenames -F _f zz; complete -D -F _f; zz() { :; }; yy() { :; }`)
	all := "+o bashdefault +o default +o dirnames %s +o fullquote +o noquote +o nosort %s +o plusdirs"
	line := func(filenames, nospace, name string) string {
		return "compopt " + strings.Replace(strings.Replace(all, "%s", filenames, 1), "%s", nospace, 1) + " " + name + "\n"
	}
	tests := []struct {
		line   string
		name   string
		before string
	}{
		{"zz x", "zz", "-o filenames"},
		{"yy x", "-D", "+o filenames"},
		{"./zz x", "zz", "-o filenames"},
	}
	for _, tt := range tests {
		stdout.Reset()
		got := texts(sh.Complete(request(tt.line, CompleteArgument)))
		if want := []string{"xy|"}; !slices.Equal(got, want) {
			t.Errorf("%s: completions = %q, want %q", tt.line, got, want)
		}
		want := line(tt.before, "+o nospace", tt.name) +
			line("+o filenames", "-o nospace", tt.name) +
			line("-o filenames", "+o nospace", "zz")
		if stdout.String() != want {
			t.Errorf("%s: stdout = %q, want %q", tt.line, stdout.String(), want)
		}
	}
}

func TestCompleteWords(t *testing.T) {
	sh, stdout := newCompShell(t, t.TempDir(),
		`_f() { echo "$1|$2|$3|$COMP_LINE|$COMP_POINT|$COMP_CWORD|${COMP_WORDS[*]}|$COMP_TYPE"; COMPREPLY=(); }; complete -F _f cmd`)
	sh.Complete(CompletionRequest{Line: "cmd a=b c", Point: 9, Start: 8})
	if want := "cmd|c|b|cmd a=b c|9|4|cmd a = b c|9\n"; stdout.String() != want {
		t.Errorf("stdout = %q, want %q", stdout.String(), want)
	}
	stdout.Reset()
	sh.Complete(CompletionRequest{Line: "cmd x ", Point: 6, Start: 6})
	if want := "cmd||x|cmd x |6|2|cmd x |9\n"; stdout.String() != want {
		t.Errorf("stdout = %q, want %q", stdout.String(), want)
	}
}

func TestCompleteDefaults(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"bin", "sub dir", "subway"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"subfile", "bin/zzrun", "bin/zzdata"} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// On Windows a file can run when it starts with #!, as it has no mode
	// bits.
	if err := os.WriteFile(filepath.Join(dir, "bin/zzrun"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, "bin/zzrun"), 0o755); err != nil {
		t.Fatal(err)
	}
	sh, _ := newCompShell(t, dir, `zzfunc() { :; }; alias zzalias=:; zzvar=1`)
	tests := []struct {
		name string
		req  CompletionRequest
		want []string
	}{
		{"files", request("cat sub", CompleteArgument), []string{`sub\ dir|dir`, "subfile| ", "subway|dir"}},
		{"quoted", request(`cat 'sub`, CompleteArgument), []string{`'sub dir|dir`, "'subfile'| ", "'subway|dir"}},
		{"variable directory", request("cat $HOME/subf", CompleteArgument), []string{"$HOME/subfile| "}},
		{"quoted directory", CompletionRequest{Line: `cat "sub dir/../subf`, Point: 20, Start: 4}, []string{`"sub dir/../subfile"| `}},
		{"redirection", CompletionRequest{Line: "echo >subf", Point: 10, Start: 6, Kind: CompleteFile}, []string{"subfile| "}},
		{"commands", request("zz", CompleteCommand), []string{"zzalias| ", "zzfunc| ", "zzrun| "}},
		{"path", request("./b", CompleteCommand), []string{"./bin|dir"}},
		{"variable", CompletionRequest{Line: "echo $zzv", Point: 9, Start: 6, Kind: CompleteVariable}, []string{"zzvar| "}},
		{"braced", CompletionRequest{Line: "echo ${zzv", Point: 10, Start: 7, Kind: CompleteVariable}, []string{"zzvar|}"}},
		{"dollar word", request("cat $zzv", CompleteArgument), []string{"$zzvar| "}},
		{"after an equals sign", request("export X=$HOME/subf", CompleteArgument), []string{"$HOME/subfile| "}},
		{"after a colon", request("echo a:subw", CompleteArgument), []string{"subway|dir"}},
		{"value of an assignment", request("X=subf", CompleteCommand), []string{"subfile| "}},
		{"quoted equals sign", request("echo 'a=subw", CompleteArgument), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := texts(sh.Complete(tt.req))
			if !slices.Equal(got, tt.want) {
				t.Errorf("completions = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCompleteSpecs(t *testing.T) {
	sh, _ := newCompShell(t, t.TempDir(), `complete -W 'alpha beta "a b"' w; complete -o nospace -W 'xa xb' n
complete -E -W empty; complete -I -W initial`)
	tests := []struct {
		name string
		req  CompletionRequest
		want []string
	}{
		{"wordlist", request("w a", CompleteArgument), []string{"a b| ", "alpha| "}},
		{"nospace", request("n x", CompleteArgument), []string{"xa|", "xb|"}},
		{"base name", request("/usr/bin/w b", CompleteArgument), []string{"beta| "}},
		{"open quote", request("w 'a", CompleteArgument), []string{"'a b'| ", "'alpha'| "}},
		{"open double quote", request(`w "b`, CompleteArgument), []string{`"beta"| `}},
		{"open quote and nospace", request("n '", CompleteArgument), []string{"'xa'|", "'xb'|"}},
		{"closed quote", request("w 'b'", CompleteArgument), []string{"beta| "}},
		{"empty line", request("", CompleteCommand), []string{"empty| "}},
		{"initial word", request("in", CompleteCommand), []string{"initial| "}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := texts(sh.Complete(tt.req))
			if !slices.Equal(got, tt.want) {
				t.Errorf("completions = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSplitCompWords(t *testing.T) {
	breaks := " \t\n\"'><=;|&(:"
	tests := []struct {
		line  string
		point int
		words []string
		cword int
	}{
		{"", 0, []string{""}, 0},
		{"ls -l", 5, []string{"ls", "-l"}, 1},
		{"ls ", 3, []string{"ls", ""}, 1},
		{"a=b c", 1, []string{"a", "=", "b", "c"}, 0},
		{`echo "a b" c`, 8, []string{"echo", `"a b"`, "c"}, 1},
		{"x >>y", 5, []string{"x", ">>", "y"}, 2},
		{"a  b", 2, []string{"a", "", "b"}, 1},
	}
	for _, tt := range tests {
		words, cword := splitCompWords(tt.line, tt.point, breaks)
		if !slices.Equal(words, tt.words) || cword != tt.cword {
			t.Errorf("splitCompWords(%q, %d) = %q, %d, want %q, %d", tt.line, tt.point, words, cword, tt.words, tt.cword)
		}
	}
}

func TestCompgenWordList(t *testing.T) {
	check(t, []scriptTest{
		{name: "quotes", script: `compgen -W "a 'b c' \$'d\\te' \"f\$(echo g h)\""`, stdout: "a\nb c\nd\te\nfg h\n"},
		{name: "open quote", script: `compgen -W "x 'y z"`, stdout: "x\ny z\n"},
		{name: "filter and affixes", script: `compgen -W 'ab ac b' -X 'ac' -P '<' -S '>' a`, stdout: "<ab>\n"},
		{name: "keep matches", script: `compgen -W 'ab ac b' -X '!a*'`, stdout: "ab\nac\n"},
		{name: "none", script: `compgen -W 'a' z; echo $?`, stdout: "1\n"},
		{name: "into variable", script: `compgen -V v -W 'a b ac' a; declare -p v`, stdout: "declare -a v=([0]=\"a\" [1]=\"ac\")\n"},
	})
}

// TestCompleteAs completes a word as the keys of bash complete it whatever
// the word is, such as Esc / and Esc $, and runs no specification of
// complete.
func TestCompleteAs(t *testing.T) {
	dir := t.TempDir()
	// On Windows a file can run when it starts with #!, as it has no mode
	// bits.
	for f, data := range map[string]string{"a1.txt": "", "a2.txt": "", "bin/zzrun": "#!/bin/sh\n"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), []byte(data), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "hosts"), []byte("127.0.0.1 alpha beta\n# 10.0.0.1 gamma\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sh, _ := newCompShell(t, dir, `HOSTFILE=hosts; zzvar=1; complete -W never -I; complete -W never -D`)
	for _, tt := range []struct {
		name string
		req  CompletionRequest
		want []string
	}{
		{"file where a command goes", request("a", CompleteFile), []string{"a1.txt| ", "a2.txt| "}},
		{"command after a command", request("echo zz", CompleteCommand), []string{"zzrun| "}},
		{"variable after $", request("echo $zzv", CompleteVariable), []string{"$zzvar| "}},
		{"variable after ${", request("echo ${zzv", CompleteVariable), []string{"${zzvar|}"}},
		{"variable without $", request("echo zzv", CompleteVariable), []string{"zzvar| "}},
		{"host", request("ssh al", CompleteHost), []string{"alpha| "}},
		{"host after @", request("ssh @", CompleteHost), []string{"@alpha| ", "@beta| "}},
		{"pattern", request("ls a*", CompleteGlob), []string{"a1.txt| ", "a2.txt| "}},
		{"pattern with no match", request("ls z*", CompleteGlob), []string{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := texts(sh.CompleteAs(tt.req), false)
			if !slices.Equal(got, tt.want) {
				t.Errorf("completions = %q, want %q", got, tt.want)
			}
		})
	}
	// A list shows a variable after its $, as bash shows it.
	list := sh.CompleteAs(CompletionRequest{Line: "echo $zzv", Point: 9, Start: 6, Kind: CompleteVariable})
	if len(list) != 1 || list[0].Display != "$zzvar" {
		t.Errorf("the completion of $zzv shows %+v, want $zzvar", list)
	}
	// A user after ~ gets the mode of the home directory. /etc/passwd names
	// root where it exists.
	if _, err := os.Stat("/etc/passwd"); err != nil {
		return
	}
	if users := texts(sh.CompleteAs(request("echo ~roo", CompleteUser)), false); !slices.Contains(users, "~root|dir") {
		t.Errorf("the users of ~roo are %q, want ~root", users)
	}
	if users := texts(sh.CompleteAs(request("echo roo", CompleteUser)), false); !slices.Contains(users, "root| ") {
		t.Errorf("the users of roo are %q, want root", users)
	}
}

// TestCompgenDequotes checks that compgen -f takes the quotes and the
// backslashes off its word in an interactive shell with line editing, as
// bash does, and not in any other shell. compgen -d never does. bash-completion quotes the word
// with printf %q, so ~/Dow reaches compgen as \~/Dow.
func TestCompgenDequotes(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "subway"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := `compgen -f -- '\~/subw'; compgen -d -- "'sub"; echo end`
	sh, out := newCompShell(t, dir, "")
	sh.RunString(script)
	if got, want := out.String(), "end\n"; got != want {
		t.Errorf("not interactive: got %q, want %q", got, want)
	}
	out.Reset()
	sh.SetInteractive(true)
	if err := sh.SetOption("emacs", true); err != nil {
		t.Fatal(err)
	}
	sh.RunString(script)
	if got, want := out.String(), "~/subway\nend\n"; got != want {
		t.Errorf("interactive: got %q, want %q", got, want)
	}
}

// TestCompleteQuotedWords checks the words with quotes and backslashes of
// the tests of _comp_compgen_filedir of bash-completion, against what bash
// 5.3 does on a terminal. A function gets the text of readline as $2,
// with its backslashes and after a quote that is not closed. compgen
// dequotes a word that bash-completion quoted again, and readline dequotes
// the directory and the name when the line holds a quote. The directory
// a$b exists, so its $ is not expanded. A name with a character of
// rl_filename_quote_characters is quoted as bash quotes it, and a name
// with none, such as x]y, is not quoted. Each word starts after the first
// space of its line.
func TestCompleteQuotedWords(t *testing.T) {
	word := func(line string) CompletionRequest {
		return CompletionRequest{Line: line, Point: len(line), Start: strings.IndexByte(line, ' ') + 1, Kind: CompleteArgument}
	}
	dir := t.TempDir()
	for _, d := range []string{"a b", "a$b", "ab", "brackets"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"a b/i", "a$b/h", "ab/e", "brackets/[x]", "x]y", "e@f", "g=h"} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// bash-completion takes the @ out of COMP_WORDBREAKS, so that bash
	// does not quote it.
	sh, out := newCompShell(t, dir, `COMP_WORDBREAKS=${COMP_WORDBREAKS//@/}
_two() { printf '[%s]\n' "$2"; }
complete -F _two two
_q() { local q; printf -v q %q "$2"; local IFS=$'\n'; COMPREPLY=($(compgen -f -- "$q")); }
complete -o filenames -F _q q
_f() { local IFS=$'\n'; COMPREPLY=($(compgen -f -- "$2")); }
complete -o filenames -F _f f
_d() { local IFS=$'\n'; COMPREPLY=($(compgen -d -- "$2")); }
complete -o filenames -F _d d
`)
	for _, tt := range []struct{ line, want string }{
		{`two a\ b/`, "[a\\ b/]\n"},
		{`two 'a b/`, "[a b/]\n"},
		{`two "a b/`, "[a b/]\n"},
	} {
		out.Reset()
		sh.Complete(word(tt.line))
		if got := out.String(); got != tt.want {
			t.Errorf("$2 of %q = %q, want %q", tt.line, got, tt.want)
		}
	}
	tests := []struct {
		line string
		want []string
	}{
		{`q a\ b/`, []string{`a\ b/i| `}},
		{`f 'a$b/`, []string{`'a$b/h'| `}},
		{`f "ab/`, []string{`"ab/e"| `}},
		{`d a\ `, []string{`a\ b|dir`}},
		{`f brackets/\[`, []string{`brackets/\[x\]| `}},
		{`f x`, []string{`x]y| `}},
		{`f e`, []string{`e@f| `}},
		{`f g`, []string{`g\=h| `}},
	}
	// A list shows the name as it is, and the line gets it quoted.
	if got, _ := sh.Complete(word(`d a`)); len(got) == 0 || got[0].Text != `a\ b` || got[0].Display != "a b" {
		t.Errorf("the completion of d a is %+v, want the text a\\ b and the display a b", got)
	}
	for _, tt := range tests {
		t.Run(tt.line, func(t *testing.T) {
			got := texts(sh.Complete(word(tt.line)))
			if !slices.Equal(got, tt.want) {
				t.Errorf("completions = %q, want %q", got, tt.want)
			}
		})
	}
}
