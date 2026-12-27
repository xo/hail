//go:build !tinygo && !js && !wasip1

package git

import (
	"fmt"
	"math/rand/v2"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// both runs git config with args with the applet on the file "mine" and with
// Git on the file "real", which both start as text. It compares the statuses
// and what Git reads in the two files, and returns the two texts.
func (e *env) both(text string, args ...string) (mine, real string) {
	e.t.Helper()
	e.write("mine", text)
	e.write("real", text)
	return e.again(args...)
}

// again is both on the files as they are.
func (e *env) again(args ...string) (mine, real string) {
	e.t.Helper()
	before := e.read("mine")
	// a word such as set comes first
	n := 0
	if len(args) > 0 && slices.Contains([]string{"get", "set", "unset"}, args[0]) {
		n = 1
	}
	with := func(file string) []string {
		return slices.Concat([]string{"config"}, args[:n], []string{"--file", file}, args[n:])
	}
	got, want := e.git("", with("mine")...), e.real("", with("real")...)
	if got.status != want.status || got.stdout != want.stdout {
		e.t.Errorf("config %q on %q: %d %q %q, want %d %q %q", args, before, got.status, got.stdout, got.stderr, want.status, want.stdout, want.stderr)
	}
	mine, real = e.read("mine"), e.read("real")
	if a, b := e.real("", "config", "-z", "--file", "mine", "--list"), e.real("", "config", "-z", "--file", "real", "--list"); a.status != b.status || a.stdout != b.stdout {
		e.t.Errorf("config %q on %q:\n got %q, which has %q\nwant %q, which has %q", args, before, mine, a.stdout, real, b.stdout)
	}
	if e.exists("mine.lock") {
		e.t.Errorf("config %q left the lock", args)
	}
	return mine, real
}

// TestConfigSafeDirectory runs the line that scripts of CI run, and reads the
// file with Git.
func TestConfigSafeDirectory(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, dir := range []string{"/work/a", "*", "/work/b c"} {
		if out := e.git("", "config", "--global", "--add", "safe.directory", dir).ok(); out != "" {
			t.Errorf("the output is %q", out)
		}
	}
	const want = "[safe]\n\tdirectory = /work/a\n\tdirectory = *\n\tdirectory = /work/b c\n"
	if got := e.read(".gitconfig"); got != want {
		t.Errorf("the file has %q, want %q", got, want)
	}
	if got := e.git("", "config", "--global", "--get-all", "safe.directory").ok(); got != "/work/a\n*\n/work/b c\n" {
		t.Errorf("the applet reads %q", got)
	}
	if got := e.real("", "config", "--global", "--get-all", "safe.directory").ok(); got != "/work/a\n*\n/work/b c\n" {
		t.Errorf("Git reads %q", got)
	}
}

// TestConfigFile checks which file config writes.
func TestConfigFile(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.write(".config/git/config", "# mine\n")
	e.git("", "config", "--global", "user.name", "A").ok()
	if got := e.read(".config/git/config"); got != "# mine\n[user]\n\tname = A\n" || e.exists(".gitconfig") {
		t.Errorf("without ~/.gitconfig, the file of XDG has %q", got)
	}
	e.write(".gitconfig", "")
	e.git("", "config", "--global", "user.name", "B").ok()
	if got := e.read(".gitconfig"); got != "[user]\n\tname = B\n" {
		t.Errorf("~/.gitconfig has %q", got)
	}
	e.set("GIT_CONFIG_GLOBAL", e.path("other"))
	e.git("", "config", "--global", "user.name", "C").ok()
	e.set("GIT_CONFIG_SYSTEM", e.path("system"))
	e.git("", "config", "--system", "user.name", "D").ok()
	for _, name := range []string{"other", "system"} {
		if !strings.HasPrefix(e.read(name), "[user]\n\tname = ") {
			t.Errorf("%s has %q", name, e.read(name))
		}
	}
	// the repository, from a folder in it
	e.git("", "init", "-q", "r").ok()
	e.write("r/sub/x", "")
	e.git("r/sub", "config", "a.b", "1").ok()
	e.git("r", "config", "--local", "a.c", "2").ok()
	if got := e.read("r/.git/config"); !strings.HasSuffix(got, "[a]\n\tb = 1\n\tc = 2\n") {
		t.Errorf("the repository has %q", got)
	}
	e.git("r", "status").ok()
	e.git("", "config", "a.b", "1").fails(128, "not a git repository")
	e.git("r", "config", "--global", "--local", "a.b", "1").fails(129, "only one config file")
	e.git("r", "config", "--unset", "--add", "a.b", "1").fails(129, "only one action")

	// faults leave the file alone
	e.write("other.lock", "")
	e.git("", "config", "--global", "x.y", "1").fails(255, "could not lock")
	if err := os.Remove(e.path("other.lock")); err != nil {
		t.Fatal(err)
	}
	e.write("other", "[user\n")
	e.git("", "config", "--global", "x.y", "1").fails(128, "bad config")
	if got := e.read("other"); got != "[user\n" || e.exists("other.lock") {
		t.Errorf("after a fault the file has %q", got)
	}
	e.set("GIT_CONFIG_GLOBAL", e.path("no", "such"))
	e.git("", "config", "--global", "x.y", "1").fails(255, "could not lock")
}

// TestConfigLink checks that a link to the file stays, and the mode of the
// file too.
func TestConfigLink(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if !e.canLink() {
		t.Skip("no symbolic link here")
	}
	e.write("dot/gitconfig", "[a]\n\tb = 1\n")
	if err := os.Chmod(e.path("dot", "gitconfig"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("dot/gitconfig", e.path(".gitconfig")); err != nil {
		t.Fatal(err)
	}
	e.git("", "config", "--global", "a.b", "2").ok()
	if got, err := os.Readlink(e.path(".gitconfig")); err != nil || got != "dot/gitconfig" && runtime.GOOS != "windows" {
		t.Errorf("the link is %q, %v", got, err)
	}
	if got := e.read("dot/gitconfig"); got != "[a]\n\tb = 2\n" {
		t.Errorf("the file has %q", got)
	}
	fi, err := os.Stat(e.path("dot", "gitconfig"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("the mode is %v", fi.Mode())
	}
}

// TestConfigKeeps checks that a change keeps the comments, the blank lines,
// the order and the ends of the lines.
func TestConfigKeeps(t *testing.T) {
	t.Parallel()
	const text = "# top\n[user]\n\tname = A # note\n    email=a@b ; more\n\n; about the editor\n[core]\n    editor = vi\n[user]\n\tname = B\n# end\n"
	for _, test := range []struct {
		text string
		args []string
		want string
	}{
		{text, []string{"user.email", "c@d"}, strings.Replace(text, "a@b", "c@d", 1)},
		{text, []string{"user.name", "C", "^A$"}, strings.Replace(text, "= A", "= C", 1)},
		{text, []string{"core.pager", "less"}, strings.Replace(text, "vi\n", "vi\n\tpager = less\n", 1)},
		{text, []string{"--add", "user.name", "C"}, strings.Replace(text, "= B\n", "= B\n\tname = C\n", 1)},
		{text, []string{"--unset", "core.editor"}, strings.Replace(text, "    editor = vi\n", "", 1)},
		{text, []string{"--unset", "user.name", "!^A$"}, strings.Replace(text, "\tname = B\n", "", 1)},
		{text, []string{"--replace-all", "user.name", "C"}, strings.Replace(strings.Replace(text, "\tname = A # note\n", "", 1), "= B", "= C", 1)},
		{"[a]\r\n\tb = 1\r\n", []string{"a.b", "2"}, "[a]\r\n\tb = 2\r\n"},
		{"[a]\r\n\tb = 1\r\n", []string{"a.c", "2"}, "[a]\r\n\tb = 1\r\n\tc = 2\r\n"},
		{"[a]\r\n\tb = 1\r\n", []string{"c.d", "2"}, "[a]\r\n\tb = 1\r\n[c]\r\n\td = 2\r\n"},
		{"[a]\n\tb # x\n", []string{"a.b", "2"}, ""},
		{"[a] b = 1\n", []string{"a.b", "2"}, ""},
		{"[a]\n[b\n", []string{"a.b", "2"}, ""},
		{"[a]\n\tb = \"1\n", []string{"a.b", "2"}, ""},
		{"b = 1\n[a]\n", []string{"a.b", "2"}, ""},
		{"[a]\n\tb =\n\tc\n", []string{"a.b", "2"}, "[a]\n\tb = 2\n\tc\n"},
		{"[a]\n\tb =\n\tc\n", []string{"a.c", "2"}, "[a]\n\tb =\n\tc = 2\n"},
	} {
		e := newEnv(t)
		e.write("f", test.text)
		r := e.git("", append([]string{"config", "-f", "f"}, test.args...)...)
		if test.want == "" {
			r.fails(128, "bad config")
			test.want = test.text
		} else {
			r.ok()
		}
		if got := e.read("f"); got != test.want {
			t.Errorf("config %q on %q:\n got %q\nwant %q", test.args, test.text, got, test.want)
		}
	}
}

// configValues are values that need quotes or escapes, or that look so.
var configValues = []string{
	"x", "", " a", "a ", "a  b", "a#b", "a;b", `a"b`, `a\b`, `\n`, "a\nb", "a\tb", "\ta", "a\t", "a\rb", "a=b", "caf\u00e9", "[x]", `"`, `\`, "$HOME", "~/x", "true", "\n", "#", "it's",
}

// TestConfigWrite compares the files that config writes with those of Git.
func TestConfigWrite(t *testing.T) {
	t.Parallel()
	realGit(t)
	e := newEnv(t)
	for _, v := range some(configValues, 12) {
		if mine, real := e.both("", "a.b", v); mine != real {
			t.Errorf("for %q the file is %q, want %q", v, mine, real)
		}
	}
	for _, key := range some([]string{
		"A.B", "Sub.One.Key", `sub.a"b.key`, `sub.a\b.key`, "sub.a.b.Key", "sub.a b.key", "a-b.c-d", "sub.caf\u00e9.x", "sub.#.x", "sub.].x",
		"a", ".a", "a.", "a.b c", "a.1b", "a.b_c", "a b.c", "a_b.c", "a.x\ny.b", ".", "a.-b", "",
	}, 12) {
		if mine, real := e.both("", key, "v"); mine != real {
			t.Errorf("for the name %q the file is %q, want %q", key, mine, real)
		}
	}
	const two = "[user]\n\tname = A\n\temail = e\n[core]\n\tx = 1\n[user]\n\tname = B\n"
	for _, test := range some([]struct {
		text string
		args []string
	}{
		{two, []string{"user.name", "C"}},
		{two, []string{"--add", "user.name", "C"}},
		{two, []string{"--replace-all", "user.name", "C"}},
		{two, []string{"--replace-all", "user.name", "C", "A"}},
		{two, []string{"user.name", "C", "Z"}},
		{two, []string{"--unset", "user.name"}},
		{two, []string{"--unset", "user.name", "^B$"}},
		{two, []string{"--unset", "user.name", "!^B$"}},
		{two, []string{"--unset-all", "user.name"}},
		{two, []string{"--unset-all", "user.name", "Z"}},
		{two, []string{"--unset", "core.x"}},
		{two, []string{"--unset", "nope.x"}},
		{two, []string{"--unset", "user.name", "("}},
		{two, []string{"set", "core.x", "2"}},
		{two, []string{"set", "--append", "core.x", "2"}},
		{two, []string{"set", "--all", "user.name", "2"}},
		{two, []string{"unset", "user.name"}},
		{two, []string{"unset", "--all", "user.name"}},
		{two, []string{"get", "--all", "user.name"}},
		{two, []string{"--bool", "core.x", "yes"}},
		{two, []string{"--int", "core.x", "1k"}},
		{two, []string{"--type=bool", "core.x", "zz"}},
		{two, []string{"--type=path", "core.x", "~/a"}},
		{two, []string{"core.x", "1", "2", "3"}},
		{two, []string{"--add", "core.x"}},
		{two, []string{"--unset"}},
		{"[a]\n\tb = 1", []string{"a.c", "2"}},
		{"[a]", []string{"a.c", "2"}},
		{"# x", []string{"a.c", "2"}},
		{"\n\n", []string{"a.c", "2"}},
		{"[a \"X\"]\n\tb = 1\n", []string{"a.x.b", "2"}},
		{"[a \"X\"]\n\tb = 1\n", []string{"a.X.b", "2"}},
		{"[a \"q\\\"r\"]\n\tb = 1\n", []string{`a.q"r.b`, "2"}},
		{"[a.X]\n\tb = 1\n", []string{"a.x.b", "2"}},
		{"[a]\n\tb = 1\n[c]\n\td = 1\n", []string{"--unset", "a.b"}},
		{"[a]\n\ty=1\n\n[b]\n\tx=1\n\n[c]\n\tz=1\n", []string{"--unset", "b.x"}},
		{"[a]\n# u\n\n[b]\n\tx=1\n[c]\n", []string{"--unset", "b.x"}},
		{"[a] # q\n[b]\n\tx=1\n[c]\n", []string{"--unset", "b.x"}},
		{"[a]\n\ty = 1 # t\n[b]\n\tx=1 # u\n", []string{"--unset", "b.x"}},
		{"[b] # keep\n\tx = 1\n", []string{"--unset", "b.x"}},
		{"[b]\n\tx = 1\n#end", []string{"--unset", "b.x"}},
		{"[b]\n\tx = 1\n[b]\n\tx = 2\n", []string{"--unset-all", "b.x"}},
		{"\xef\xbb\xbf[b]\n\tx = 1\n", []string{"b.x", "3"}},
		{"[a]\n\tb = 1 \\\n  2\n\tc = 3\n", []string{"a.c", "2"}},
	}, 12) {
		if mine, real := e.both(test.text, test.args...); mine != real {
			t.Errorf("config %q on %q:\n got %q\nwant %q", test.args, test.text, mine, real)
		}
	}
	for _, text := range some([]string{
		"[a]\n\tb = \"x\n", "[a]\n\tb = 1 \\\n  2 # c\n", "[a]\n\tb = \"1\" \\\n\n\ty = 2\n", "[a]\n\tb = x \\q\n", "[a]\n\tb = 1\\\n", "[a]\n\tb = \" #\" ; \"\n", "[a]\n\tb = 1 [c]\n",
	}, 12) {
		e.both(text, "a.b", "7")
	}
}

// TestConfigRandom makes random changes to a random file, and compares what
// Git reads after each one with the file that Git changed itself. Each
// comment on a line of its own must stay.
func TestConfigRandom(t *testing.T) {
	t.Parallel()
	realGit(t)
	for seed := range runsOf(t, 40, 1) {
		e := newEnv(t)
		rnd := rand.New(rand.NewPCG(uint64(seed), 300))
		any := func(list ...string) string { return list[rnd.IntN(len(list))] }
		value := func() string {
			if v := configValues[rnd.IntN(len(configValues))]; rnd.IntN(3) == 0 && !strings.ContainsAny(v, "\r") {
				return v
			}
			return any("1", "2", "3")
		}
		var b strings.Builder
		comments := 0
		// a header such as [a.s] is out: Git puts a.S.x there, and then does
		// not find it
		for range 2 + rnd.IntN(5) {
			b.WriteString(any("[a]", "[b]", "[A]", "[a \"s\"]", "[a \"S\"]") + any("\n", "\n", "\n\n", " # note\n"))
			for range rnd.IntN(5) {
				switch rnd.IntN(6) {
				case 0:
					comments++
					fmt.Fprintf(&b, "%s%s own %d\n", any("", "\t", "  "), any("#", ";"), comments)
				case 1:
					b.WriteString(any("\n", "  \n", "\ty\n"))
				default:
					b.WriteString(any("\t", "", "    ") + any("x", "y", "X", "zz-1") + any(" = ", "=", " =\t") + quoteValue(value()) + any("\n", "\n", " \n", " ; end\n", " \\\n  more\n"))
				}
			}
		}
		e.write("mine", b.String())
		e.write("real", b.String())
		for range len(some(make([]int, 12), 3)) {
			name := any("a", "b", "A", "a.s", "a.S", "new", "new.\"q\"") + "." + any("x", "y", "zz-1", "n")
			args := [][]string{{name, value()}, {"--add", name, value()}, {"--replace-all", name, value()}, {"--unset", name}, {"--unset-all", name}, {name, value(), any("1", "!1")}, {"--unset-all", name, "1"}}[rnd.IntN(7)]
			mine, _ := e.again(args...)
			for i := range comments {
				if !strings.Contains(mine, fmt.Sprintf(" own %d\n", i+1)) {
					t.Errorf("config %q lost a comment: %q", args, mine)
				}
			}
			if t.Failed() {
				t.Fatalf("seed %d", seed)
			}
		}
	}
}
