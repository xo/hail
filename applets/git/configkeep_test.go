//go:build !tinygo && !js && !wasip1

package git

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// oddConfig is a configuration with comments, sections that no git knows, a
// setting with more than one value, a section in two parts and odd spacing.
const oddConfig = `# the first line
[core]
	repositoryformatversion = 0
	filemode = true ; for scripts
    bare=false
	logallrefupdates = true

[Odd "Sub Section"]
key   =   "a value"   # said twice
	KEY = other
	flag
# before origin
[remote "origin"] # the server
	# its address
	url = src.git # over a file

	fetch = +refs/heads/*:refs/remotes/origin/*
	fetch = +refs/notes/*:refs/notes/*
	tagOpt = --no-tags
	# the end of origin

# before a
[branch "a"]
	remote = origin # as ever
	merge = refs/heads/dev
	description = one\ntwo
	pushRemote = origin
# before b
[branch "b"]
	remote = elsewhere
	rebase = true ; and its reason

; between
[other]
	x = 1
	x = 2
[remote]
	pushDefault = origin
[branch "a"]
	extra = yes
[submodule]
	fetchJobs = 1
# the last line
`

// lines returns the lines that are in a and not in b, and the other way
// around, in the order of the files.
func lines(a, b string) string {
	x, y := strings.SplitAfter(a, "\n"), strings.SplitAfter(b, "\n")
	same := make([][]int, len(x)+1)
	for i := range same {
		same[i] = make([]int, len(y)+1)
	}
	for i := len(x) - 1; i >= 0; i-- {
		for j := len(y) - 1; j >= 0; j-- {
			if same[i][j] = max(same[i+1][j], same[i][j+1]); x[i] == y[j] {
				same[i][j] = same[i+1][j+1] + 1
			}
		}
	}
	var out strings.Builder
	for i, j := 0, 0; i < len(x) || j < len(y); {
		switch {
		case i < len(x) && j < len(y) && x[i] == y[j]:
			i, j = i+1, j+1
		case i < len(x) && (j == len(y) || same[i+1][j] >= same[i][j+1]):
			out.WriteString("-" + x[i])
			i++
		default:
			out.WriteString("+" + y[j])
			j++
		}
	}
	return out.String()
}

// settings returns the settings of the repository dir as Git reads them,
// ordered by their names. The values of one name keep their order.
func (e *env) settings(dir string) []string {
	e.t.Helper()
	list := strings.Split(e.real(dir, "config", "--local", "-z", "--list").ok(), "\x00")
	slices.SortStableFunc(list, func(a, b string) int {
		a, _, _ = strings.Cut(a, "\n")
		b, _, _ = strings.Cut(b, "\n")
		return strings.Compare(a, b)
	})
	return list
}

// TestCommandsKeepConfig runs each command that changes the configuration of
// a repository, and checks that only its own lines change. Git must read the
// same settings as after its own command.
func TestCommandsKeepConfig(t *testing.T) {
	t.Parallel()
	realGit(t)
	base := newEnv(t)
	p := base.newProject("src.git")
	base.newStore("lib.git")
	files := map[string]string{
		".gitmodules": "[submodule \"lib\"]\n\tpath = lib\n\turl = https://example.com/lib.git\n\tbranch = main\n\tshallow = true\n\tupdate = rebase\n\tignore = all\n",
	}
	tree := p.tree(entry{"100644", ".gitmodules", p.object("blob", files[".gitmodules"])}, entry{"160000", "lib", strings.Repeat("12", 20)})
	p.ref("refs/heads/sub", p.commit(tree, "Sub"))
	for _, test := range []struct {
		args []string
		diff string
	}{
		{[]string{"remote", "add", "up", "https://example.com/up.git"}, "+[remote \"up\"]\n+\turl = https://example.com/up.git\n+\tfetch = +refs/heads/*:refs/remotes/up/*\n"},
		{[]string{"remote", "set-url", "origin", "https://example.com/new.git"}, "-\turl = src.git # over a file\n+\turl = https://example.com/new.git # over a file\n"},
		{[]string{"remote", "remove", "origin"}, "" +
			"-[remote \"origin\"] # the server\n-\t# its address\n-\turl = src.git # over a file\n-\n-\tfetch = +refs/heads/*:refs/remotes/origin/*\n-\tfetch = +refs/notes/*:refs/notes/*\n-\ttagOpt = --no-tags\n" +
			"-\tremote = origin # as ever\n-\tmerge = refs/heads/dev\n-\tpushRemote = origin\n-[remote]\n-\tpushDefault = origin\n"},
		{[]string{"branch", "-u", "origin/main", "b"}, "-\tremote = elsewhere\n+\tremote = origin\n+\tmerge = refs/heads/main\n"},
		{[]string{"branch", "-u", "origin/main", "c"}, "+[branch \"c\"]\n+\tremote = origin\n+\tmerge = refs/heads/main\n"},
		{[]string{"branch", "-u", "origin/dev", "a"}, ""},
		{[]string{"branch", "-D", "a"}, "-[branch \"a\"]\n-\tremote = origin # as ever\n-\tmerge = refs/heads/dev\n-\tdescription = one\\ntwo\n-\tpushRemote = origin\n-[branch \"a\"]\n-\textra = yes\n"},
		{[]string{"branch", "-D", "c"}, ""},
		{[]string{"branch", "-m", "a", "new/a"}, "-[branch \"a\"]\n+[branch \"new/a\"]\n-[branch \"a\"]\n+[branch \"new/a\"]\n"},
		{[]string{"branch", "-M", "a", "b"}, "-[branch \"a\"]\n+[branch \"b\"]\n-[branch \"a\"]\n+[branch \"b\"]\n"},
		{[]string{"branch", "--track", "d", "origin/dev"}, "+[branch \"d\"]\n+\tremote = origin\n+\tmerge = refs/heads/dev\n"},
		{[]string{"branch", "-u", "main", "c"}, "+[branch \"c\"]\n+\tremote = .\n+\tmerge = refs/heads/main\n"},
		{[]string{"branch", "-t", "d", "c"}, "+[branch \"d\"]\n+\tremote = .\n+\tmerge = refs/heads/c\n"},
		{[]string{"branch", "--unset-upstream", "a"}, "-\tremote = origin # as ever\n-\tmerge = refs/heads/dev\n"},
		{[]string{"checkout", "-q", "dev"}, "+[branch \"dev\"]\n+\tremote = origin\n+\tmerge = refs/heads/dev\n"},
		{[]string{"checkout", "-q", "-b", "e"}, ""},
		{[]string{"push", "-q", "-u", "origin", "b"}, "-\tremote = elsewhere\n+\tremote = origin\n+\tmerge = refs/heads/b\n"},
		{[]string{"fetch", "-q", "origin"}, ""},
		{[]string{"remote", "rename", "origin", "up"}, "" +
			"-[remote \"origin\"] # the server\n+[remote \"up\"] # the server\n-\tfetch = +refs/heads/*:refs/remotes/origin/*\n+\tfetch = +refs/heads/*:refs/remotes/up/*\n" +
			"-\tremote = origin # as ever\n+\tremote = up # as ever\n-\tpushRemote = origin\n+\tpushRemote = up\n-\tpushDefault = origin\n+\tpushDefault = up\n"},
		{[]string{"remote", "set-url", "--push", "origin", "https://example.com/p.git"}, "+\tpushurl = https://example.com/p.git\n"},
		{[]string{"remote", "set-url", "--add", "origin", "https://example.com/p.git"}, "+\turl = https://example.com/p.git\n"},
		{[]string{"remote", "add", "--no-tags", "-t", "main", "up", "https://example.com/up.git"}, "+[remote \"up\"]\n+\turl = https://example.com/up.git\n+\tfetch = +refs/heads/main:refs/remotes/up/main\n+\ttagOpt = --no-tags\n"},
		{[]string{"commit", "-q", "--allow-empty", "-m", "x"}, ""},
		{[]string{"submodule", "init"}, "+[submodule \"lib\"]\n+\tactive = true\n+\turl = https://example.com/lib.git\n+\tupdate = rebase\n"},
	} {
		t.Run(strings.Join(test.args, " "), func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			if err := os.CopyFS(e.path("src.git"), os.DirFS(base.path("src.git"))); err != nil {
				t.Fatal(err)
			}
			url := e.path("src.git")
			if test.args[0] == "push" {
				if runtime.GOOS == "windows" {
					t.Skip("the server of Git needs CGI")
				}
				e.write("src.git/config", e.read("src.git/config")+"[http]\n\treceivepack = true\n")
				_, url = e.http(e.handler(true), false)
				url = strings.Replace(url, "http://", "http://ann:pw@", 1) + "/src.git"
			}
			for _, dir := range []string{"mine", "real"} {
				from := "main"
				if test.args[0] == "submodule" {
					from = "sub"
				}
				e.git("", "clone", "-q", "-b", from, "src.git", dir).ok()
				for _, b := range []string{"a", "b", "c"} {
					e.git(dir, "branch", "--no-track", b).ok()
				}
				text := strings.Replace(oddConfig, "src.git", filepath.ToSlash(url), 1)
				if runtime.GOOS == "windows" {
					// with true, a script counts as changed, because no file
					// there has the bit
					text = strings.Replace(text, "filemode = true", "filemode = false", 1)
				}
				e.write(dir+"/.git/config", text)
			}
			before := e.read("mine/.git/config")
			e.git("mine", test.args...).ok()
			e.real("real", test.args...).ok()
			after := e.read("mine/.git/config")
			got := strings.ReplaceAll(lines(before, after), filepath.ToSlash(url), "src.git")
			if got != test.diff {
				t.Errorf("the change is\n%s\nwant\n%s", got, test.diff)
			}
			// Git puts a value that it writes again at another place
			if a, b := e.settings("mine"), e.settings("real"); !slices.Equal(a, b) {
				t.Errorf("Git reads %q, want %q", a, b)
			}
			if e.exists("mine/.git/config.lock") {
				t.Error("the lock is still there")
			}
			// the same with the line ends of Windows
			if test.args[0] == "push" || test.args[0] == "commit" || test.args[0] == "checkout" || test.args[0] == "fetch" {
				return
			}
			e.git("", "clone", "-q", "-b", map[bool]string{true: "sub", false: "main"}[test.args[0] == "submodule"], "src.git", "crlf").ok()
			for _, b := range []string{"a", "b", "c"} {
				e.git("crlf", "branch", "--no-track", b).ok()
			}
			e.write("crlf/.git/config", strings.ReplaceAll(before, "\n", "\r\n"))
			e.git("crlf", test.args...).ok()
			if got, want := e.read("crlf/.git/config"), strings.ReplaceAll(after, "\n", "\r\n"); got != want {
				t.Errorf("with CR LF the change is\n%q", lines(want, got))
			}
		})
	}
}

// TestConfigTwoURLs checks that set-url does not drop an address, and that
// it changes one that a setting url.*.insteadOf holds for.
func TestConfigTwoURLs(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.git("", "init", "-q", "r").ok()
	const two = "[remote \"o\"]\n\turl = a\n\turl = b\n"
	e.write("r/.git/config", two)
	e.git("r", "remote", "set-url", "o", "c").fails(128, "more than one value")
	if got := e.read("r/.git/config"); got != two {
		t.Errorf("the file has %q", got)
	}
	e.write("r/.git/config", "[url \"https://example.com/\"]\n\tinsteadOf = x:\n[remote \"o\"]\n\turl = x:a\n\tpushurl = p\n")
	e.git("r", "remote", "set-url", "o", "x:b").ok()
	if got, want := e.read("r/.git/config"), "[url \"https://example.com/\"]\n\tinsteadOf = x:\n[remote \"o\"]\n\turl = x:b\n\tpushurl = p\n"; got != want {
		t.Errorf("the file has %q, want %q", got, want)
	}
}
