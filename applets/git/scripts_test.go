//go:build !tinygo && !js && !wasip1

package git

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// scripts holds the calls of git that build tools, version scripts and the
// actions of a CI make. A line that starts with "write NAME" changes a file,
// and "cd DIR" goes to a folder. SRC is the repository, and SHA is its newest
// commit. A question mark at the start of a line means that only the status
// counts, because the output is for a person.
var scripts = map[string]string{
	// the action checkout of GitHub, and what it does after a job
	"actions checkout": `
		version?
		config --global --add safe.directory DIR
		init .?
		remote add origin SRC
		config --local gc.auto 0
		config --local --name-only --get-regexp core\.sshCommand
		submodule foreach --recursive sh -c "git config --local --name-only --get-regexp 'core\.sshCommand' && git config --local --unset-all 'core.sshCommand' || :"
		config --local --name-only --get-regexp http\.https\:\/\/github\.com\/\.extraheader
		submodule foreach --recursive sh -c "git config --local --name-only --get-regexp 'http\.https\:\/\/github\.com\/\.extraheader' && git config --local --unset-all 'http.https://github.com/.extraheader' || :"
		config --local http.https://github.com/.extraheader "AUTHORIZATION: basic ***"
		-c protocol.version=2 fetch --no-tags --prune --no-recurse-submodules --depth=1 origin +SHA:refs/remotes/origin/main?
		branch --list --remote origin/main
		rev-parse refs/remotes/origin/main
		sparse-checkout disable
		checkout --progress --force -B main refs/remotes/origin/main?
		log -1 --format=%H
		log -1 --format='%H'
		rev-parse --symbolic-full-name --verify --quiet HEAD
		submodule sync?
		-c protocol.version=2 submodule update --init --force --depth=1?
		submodule status
		rev-parse --is-shallow-repository
		config --local --get remote.origin.url
		branch --show-current
		tag --points-at HEAD
		checkout --detach?
		branch --delete --force main?
		clean -ffdx
		reset --hard HEAD
		-c protocol.version=2 fetch --prune --unshallow --no-recurse-submodules origin +refs/heads/*:refs/remotes/origin/* +refs/tags/*:refs/tags/*?
		tag --list
		rev-parse refs/remotes/origin/main^{object}
		checkout --progress --force refs/tags/v2.0?
		rev-parse --abbrev-ref HEAD
		config --local --unset-all http.https://github.com/.extraheader
		diff --name-only origin/main...HEAD
		diff --name-only origin/dev origin/main
		diff-tree --no-commit-id --name-only -r HEAD
		rev-list --no-walk --count HEAD
		status --porcelain
		config --global --unset-all safe.directory
	`,
	// git-version-gen of gnulib, setlocalversion of Linux, GIT-VERSION-GEN
	"version scripts": `
		clone -q SRC .
		rev-parse --is-inside-work-tree
		rev-parse --git-dir
		describe --abbrev=4 --match=v* HEAD
		describe --abbrev=4 HEAD
		update-index -q --refresh
		update-index --refresh
		diff-index --name-only HEAD
		diff-index --name-only HEAD --
		diff-index --quiet HEAD --
		diff-files --quiet
		diff --quiet
		diff --quiet HEAD
		diff --cached --quiet
		diff --exit-code
		diff --shortstat
		rev-parse --show-cdup
		rev-parse --verify HEAD
		rev-parse --verify --short HEAD
		rev-parse --short=12 HEAD
		rev-parse --short HEAD
		rev-parse -q --verify refs/tags/v2.0^{commit}
		rev-parse --verify --quiet refs/heads/nothing
		describe --exact-match --match=v2.0
		describe --exact-match
		describe --match=v2.0 --abbrev=40
		rev-list --count HEAD
		rev-list --count v2.0..HEAD
		rev-list --count --first-parent HEAD
		rev-list --count --no-merges HEAD
		rev-list --count --left-right HEAD...origin/dev
		rev-list -1 HEAD
		rev-list -n 1 v2.0
		rev-list --max-count=1 --abbrev-commit HEAD
		rev-list --max-parents=0 HEAD
		rev-list --tags --max-count=1
		rev-list --all --count
		rev-list --max-count=1 --timestamp HEAD
		rev-list -1 --format=%ct HEAD
		show -s --format=%ct
		show -s --format=%ct HEAD
		show -s --format=%ci HEAD
		show -s --format=%cd --date=short HEAD
		show -s --format=%cd --date=format:%Y%m%d HEAD
		show -s --pretty=%an HEAD
		show -s --format=%B v1.0
		show --no-patch --format=%h --abbrev=12
		show --quiet --pretty=format:%h%n%d%n%s%n[%an]
		show -s --pretty=tformat:%aN
		log -1 --format=%ct
		log -1 --format=%cd --date=iso
		log -1 --format=%at HEAD
		log -1 --pretty=%B
		log -1 --pretty=format:%h
		log -n 1 --pretty=format:"%h %ad" --date=short
		log -1 --date=format:%Y-%m-%d --format=%ad
		log --oneline -3
		log --oneline --decorate -2
		log --format=%s v1.0..HEAD
		log -1 --format=%h --abbrev=8
		log -1 --format=%h --no-show-signature
		log --pretty=format:%H --no-merges -2
		log --reverse --format=%h
		log -1 --format=%cI -- README
		log -1 --format=%H --follow -- README
		log --diff-filter=A --format=%h -- README
		log --name-only --format=%h -2
		log --name-status --format=%h -2
		log --all --format=%h --date-order
		log -1 --format=%gd
		symbolic-ref --short HEAD
		symbolic-ref -q HEAD
		symbolic-ref refs/remotes/origin/HEAD
		rev-parse --abbrev-ref HEAD
		rev-parse --abbrev-ref --symbolic-full-name @{u}
		rev-parse --abbrev-ref --symbolic-full-name @{upstream}
		rev-parse --symbolic-full-name HEAD
		rev-parse --absolute-git-dir?
		rev-parse --git-path HEAD
		rev-parse --git-common-dir
		rev-parse --git-path hooks
		rev-parse --is-bare-repository
		rev-parse --show-superproject-working-tree
		rev-parse --show-prefix
		rev-parse --show-object-format
		rev-parse --revs-only HEAD
		rev-parse HEAD:README
		rev-parse HEAD^{tree}
		rev-parse --verify HEAD~1
		rev-parse HEAD README
		rev-parse --tags
		rev-parse --branches
		rev-parse --remotes
		rev-parse --all
		tag -l --sort=-creatordate
		tag --sort=-v:refname --list v*
		tag --contains HEAD
		tag --merged HEAD --sort=-v:refname
		tag --points-at HEAD
		branch --contains HEAD
		branch -r --contains HEAD
		branch --format=%(refname:short)
		branch -a --no-color
		show-ref
		show-ref --tags
		show-ref --tags -d
		show-ref --heads
		show-ref --head
		show-ref v2.0
		show-ref --verify refs/heads/main
		show-ref --verify --quiet refs/heads/main
		show-ref --verify --quiet refs/heads/nothing
		show-ref --quiet nothing
		show-ref --hash main
		show-ref --hash=8 main
		show-ref -s refs/tags/v2.0
		show-ref --dereference v2.0
		show-ref --exists refs/heads/main
		show-ref --verify main
		show-ref --verify refs/heads/nothing
		status --porcelain
		status --porcelain -uno
		status --porcelain --untracked-files=no
		status -s
		status --short --branch
		status -z
		--no-optional-locks status -uno --porcelain
		--no-replace-objects status --porcelain=v1 -uno
		--no-pager log -1 --format=%h
		--literal-pathspecs ls-files README
		-c log.showSignature=false log -1 --format=%h
		-c core.quotepath=off ls-files
		config --get remote.origin.url?
		config --get user.name
		config --get-regexp ^branch\.
		config --list --name-only?
		config --bool core.bare
		remote
		remote get-url origin?
		remote -v?
		ls-remote --exit-code --heads origin main
		ls-remote --tags --refs origin
		ls-remote --get-url origin?
		ls-remote --sort=-v:refname --tags origin
		ls-remote --symref origin HEAD
		cat-file -t HEAD
		cat-file -e HEAD:README
		cat-file -p HEAD:README
		cat-file commit HEAD
		hash-object README
		hash-object -t blob README
		ls-tree HEAD
		ls-tree -r HEAD
		ls-tree -r --name-only HEAD
		ls-tree -r -t HEAD
		ls-tree -d HEAD
		ls-tree -l HEAD
		ls-tree -z HEAD
		ls-tree --name-only HEAD src
		ls-tree --name-only HEAD src/
		ls-tree HEAD README
		ls-tree --full-tree -r HEAD
		ls-files
		ls-files -z
		ls-files -s
		ls-files --stage README
		ls-files --error-unmatch README
		ls-files --error-unmatch nothing
		ls-files --others --exclude-standard
		ls-files -co --exclude-standard
		ls-files -m
		ls-files -d
		ls-files --deleted --modified
		ls-files --recurse-submodules
		ls-files -t
		ls-files --full-name
		ls-files *.txt
		ls-files :(exclude)README
		ls-files . :!README
		ls-files . :^src
		ls-files -z -s -- . :(exclude,attr:export-ignore)
		ls-files :(top)README
		ls-files :(glob)**/*.h
		ls-files :(icase)readme
		ls-files :/
		status --porcelain :!README
		merge-base HEAD origin/dev
		merge-base --is-ancestor v1.0 HEAD
		rev-list v1.0 ^HEAD
		rev-list HEAD --not v2.0
		diff --name-only HEAD~1
		diff --name-only HEAD~1 HEAD
		diff --name-only HEAD~1..HEAD
		diff --name-status HEAD~2 HEAD
		diff --stat HEAD~1 HEAD
		diff --numstat HEAD~1 HEAD
		diff --shortstat HEAD~1 HEAD
		diff --name-only --diff-filter=d HEAD~2 HEAD
		diff --name-only --diff-filter=ACMR HEAD~2
		diff -z --name-only HEAD~1
		diff-tree --no-commit-id --name-only -r HEAD
		diff-tree -r HEAD~1 HEAD
		diff-tree -r --name-status HEAD~1 HEAD
		diff-tree --no-commit-id --name-only -r HEAD~1 HEAD
		diff-index HEAD
		diff-files
		shortlog -sn HEAD
		shortlog -s -n --all
		shortlog -sne HEAD
		check-attr export-ignore README
		check-attr -a README
		check-attr text eol -- README
		show HEAD:README
		update-ref refs/heads/other HEAD
		update-ref -d refs/heads/other
		update-ref HEAD HEAD~1
		update-ref refs/tags/here SHA
		show-ref
		reset -q --hard SHA
		reset -q SHA
		rev-parse HEAD
		write README changed
		diff-index --name-only HEAD
		diff-index --quiet HEAD --
		diff-index HEAD
		diff-files --name-only
		diff-files
		update-index --refresh
		update-index -q --refresh
		diff --quiet
		diff --quiet HEAD
		diff --quiet HEAD -- src
		diff --stat
		diff --shortstat
		diff --name-only
		describe --dirty
		describe --always --dirty --broken
		describe --always --long --dirty --abbrev=10 --tags --match=v*
		describe --dirty=-mod --tags
		status --porcelain -uno
		ls-files -m
		ls-files -t -m
		write other new
		ls-files -o
		ls-files --others --exclude-standard
		ls-files --exclude-standard --others --directory --no-empty-directory
		status --porcelain
		status --porcelain -unormal
		add -A
		diff --cached --name-only
		diff --staged --name-status
		diff-index --cached --name-only HEAD
		diff-index --cached --quiet HEAD
		-c user.name=x -c user.email=y@z commit -q -m x
		add -u
		add --all .
		checkout -q -- .
		checkout -f?
		reset --hard -q
		clean -xdff
		clean -fdxq
	`,
	// the runner of GitLab
	"gitlab runner": `
		init -q --template DIR .
		config fetch.recurseSubmodules false
		config http.https://gitlab.example.com.sslCAInfo /tmp/ca.crt
		remote add origin SRC
		-c http.userAgent=gitlab-runner fetch origin --quiet +refs/heads/main:refs/remotes/origin/main --depth 20 --prune --tags?
		checkout -f -q SHA
		clean -ffdx
		submodule init
		submodule sync --recursive
		submodule update --init --recursive --force
		submodule foreach --recursive "git clean -ffdx"
		submodule foreach --recursive "git reset --hard"
		remote set-url origin SRC
		config core.hooksPath
		config --get-regexp core\..*Path
		rev-parse --verify HEAD
		rev-parse --abbrev-ref HEAD
		diff --name-only HEAD~1 HEAD
		log --pretty=format:%s -n 1
		log -1 --stat --format=%h
		log -p -1 --format=%h
		log -1 --format=%h%x09%an
	`,
	// the plugin Git of Jenkins
	"jenkins": `
		init .?
		fetch --tags --force --progress -- SRC +refs/heads/*:refs/remotes/origin/*?
		config remote.origin.url SRC
		config --add remote.origin.fetch +refs/heads/*:refs/remotes/origin/*
		rev-parse refs/remotes/origin/main^{commit}
		config core.sparsecheckout
		checkout -f SHA?
		branch -a -v --no-abbrev
		branch -D main
		checkout -b main SHA?
		rev-list --no-walk SHA
		rev-parse --is-inside-work-tree
		rev-parse --resolve-git-dir .git
		remote
		config --get remote.origin.url?
		config --local --list?
		reset --hard?
		clean -fdx
		tag -l
		ls-tree HEAD
		show-ref --tags -d
		log --format=raw HEAD
		log --full-history --no-abbrev --format=raw -M -m --raw HEAD~1..HEAD
	`,
	// the script of a release, which writes the changes
	"release notes": `
		clone -q SRC .
		shortlog HEAD
		shortlog -se v1.0..HEAD
		shortlog -sc HEAD
		log --oneline v1.0..v2.0
		log --oneline v1.0...origin/dev
		log --format=- v1.0..HEAD
		log "--format=* %s (%h)" --reverse v1.0..HEAD
		log --format=%(describe) -1
		log --format=%(describe:tags=true) -1
		log --format=%(describe:tags=true,abbrev=0) -1
		log --format=%(describe:match=v1*) -2
		log --format=%(describe:exclude=v2*) -1
		log --format=[%(describe:match=x)] -1
		rev-list --format=%s --max-count=2 HEAD
		rev-list --format=%s --no-commit-header --max-count=2 HEAD
		rev-list --merges HEAD
		rev-list --min-parents=1 --count HEAD
		rev-list --branches --count
		rev-list --remotes=origin --count
		rev-list --branches=no* --count
		rev-list --count origin/main..HEAD
		log --stat -2
		log --numstat --format=%h
		log --shortstat --oneline
		log -p -2
		log --raw -1
		log --name-only -3
		log --name-only --oneline -3
		log --pretty=format:%h --name-only
		log --pretty=format:%h --name-status --diff-filter=AD
		log --pretty=tformat:%h --name-status -- src
		log -z --name-only --format=%h -1
		log --decorate=short -1
		log --decorate --format=%h -1
		archive --format=tar --prefix=x/ v1.0
		archive HEAD src
	`,
	// pip, npm, cargo and the programs of cmake and meson
	"package managers": `
		clone --filter=blob:none --quiet SRC a?
		clone --no-checkout --depth 1 --no-single-branch --progress --config advice.detachedHead=false SRC b?
		cd b
		config advice.detachedHead
		branch -r
		checkout v2.0 --?
		submodule update --recursive --init
		--git-dir=.git rev-parse HEAD^0
		--git-dir=.git show-ref v2.0
		--git-dir=.git fetch --tags --force origin
		--git-dir=.git status --porcelain
		--git-dir=.git checkout origin/dev?
		fetch --refmap +refs/heads/*:refs/remotes/origin/* --refmap +refs/tags/*:refs/tags/* origin v2.0?
		show-ref
		checkout --ignore-other-worktrees v2.0 --?
		cd ..
		clone -q -n SRC same
		cd same
		status --porcelain
		checkout main?
		status --porcelain
		ls-files
		cd ..
		clone -q -n SRC same2
		cd same2
		checkout -q -b other
		status --porcelain
		ls-files
		cd ..
		clone -q -n SRC same3
		cd same3
		write README mine
		checkout -q origin/main --
		status --porcelain
		cd ..
		clone --mirror -q SRC c
		cd c
		config --get remote.origin.mirror
		config --get-all remote.origin.fetch
		show-ref
		remote update?
		fetch --prune origin?
		cd ..
		-c advice.detachedHead=false clone --depth 1 --branch v2.0 SRC d?
		clone --mirror -q SRC d
		clone --bare -q SRC e
		clone -c core.longpaths=true --depth=1 SRC f --recurse-submodules --shallow-submodules?
		init -q --bare g
		cd g
		fetch --no-tags --force --update-head-ok SRC +refs/heads/main:refs/remotes/origin/main +HEAD:refs/remotes/origin/HEAD
		rev-parse refs/remotes/origin/main
		cd ..
		clone -q --no-tags --single-branch SRC h
		cd h
		tag
		show-ref
		submodule foreach --recursive git reset --hard
		submodule foreach -q pwd
		submodule sync --recursive
		remote set-url origin SRC
		remote set-url --push origin SRC
		remote rename origin up
		remote show?
		fetch --all -q
		fetch --tags -q --force
		fetch --depth=1 up main?
		reset --hard FETCH_HEAD
		pull --ff-only -q
		checkout -B new --track up/main?
		switch -c other -q
		restore .
	`,
}

// splitLine splits a line as a shell does. A part in quotes stays one word.
func splitLine(line string) []string {
	var out []string
	var b strings.Builder
	var quote rune
	in := false
	for _, c := range line {
		switch {
		case quote != 0 && c == quote:
			quote = 0
		case quote != 0:
			b.WriteRune(c)
		case c == '"' || c == '\'':
			quote, in = c, true
		case c == ' ':
			if in {
				out = append(out, b.String())
				b.Reset()
			}
			in = false
		default:
			in = true
			b.WriteRune(c)
		}
	}
	if in {
		out = append(out, b.String())
	}
	return out
}

// TestScripts runs the calls of the scripts and compares the answers with
// those of Git.
func TestScripts(t *testing.T) {
	t.Parallel()
	realGit(t)
	for name, script := range scripts {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.newProject("src.git")
			head := strings.TrimSpace(e.real("src.git", "rev-parse", "HEAD").ok())
			homes := map[string][]string{}
			for _, who := range []string{"mine", "real"} {
				e.write(who+"/home/x", "")
				homes[who] = append(append([]string(nil), e.vars...), "HOME="+e.path(who, "home"), "XDG_CONFIG_HOME="+e.path(who, "xdg"))
				if err := os.Mkdir(e.path(who, "w"), 0o777); err != nil {
					t.Fatal(err)
				}
			}
			plain := e.vars
			dir := "w"
			for line := range strings.Lines(script) {
				line = strings.TrimSpace(line)
				if line == "" {
					continue
				}
				if rest, ok := strings.CutPrefix(line, "cd "); ok {
					dir = filepath.ToSlash(filepath.Join(dir, rest))
					continue
				}
				if rest, ok := strings.CutPrefix(line, "write "); ok {
					name, text, _ := strings.Cut(rest, " ")
					e.write("mine/"+dir+"/"+name, text+"\n")
					e.write("real/"+dir+"/"+name, text+"\n")
					continue
				}
				line, person := strings.CutSuffix(line, "?")
				run := func(who string) result {
					e.vars = homes[who]
					defer func() { e.vars = plain }()
					args := splitLine(line)
					for i := range args {
						args[i] = strings.NewReplacer("SRC", filepath.ToSlash(e.path("src.git")), "SHA", head, "DIR", filepath.ToSlash(e.path(who, "w"))).Replace(args[i])
					}
					if who == "mine" {
						return e.git(who+"/"+dir, args...)
					}
					return e.real(who+"/"+dir, args...)
				}
				got, want := run("mine"), run("real")
				if got.status != want.status || !person && got.stdout != want.stdout {
					t.Errorf("git %s\n got %d %.700q %.300q\nwant %d %.700q %.300q", line, got.status, got.stdout, got.stderr, want.status, want.stdout, want.stderr)
				}
			}
		})
	}
}

// TestHistory compares the changes that log, diff and the commands for
// scripts show, for random commits with new names and new kinds of files.
func TestHistory(t *testing.T) {
	t.Parallel()
	realGit(t)
	for seed := range runsOf(t, 10, 1) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			rnd := rand.New(rand.NewPCG(uint64(seed), 303))
			s := e.newStore("r.git")
			names := []string{"a", "b/c", "b/d", "b/e/f", "g h", "iéj", "k.txt", "l/m.txt"}
			files := map[string]string{}
			body := func() string {
				var b strings.Builder
				for range 6 + rnd.IntN(10) {
					fmt.Fprintf(&b, "line %x\n", rnd.Uint64())
				}
				return b.String()
			}
			people := []string{"Ada <ada@example.com>", "ada <ADA@example.com>", "Bo <bo@example.com>"}
			files[".mailmap"] = "Ada L <ada@example.com>\nBo B <bo@example.org> <bo@example.com>\nX <x@example.com> bo <nobody@example.com>\n"
			var commits []string
			for i := range 12 {
				for range 1 + rnd.IntN(3) {
					name := names[rnd.IntN(len(names))]
					old, there := files[name]
					switch n := rnd.IntN(4); {
					case !there:
						files[name] = body()
					case n == 0:
						delete(files, name)
					case n == 1:
						to := names[rnd.IntN(len(names))]
						if _, taken := files[to]; !taken {
							delete(files, name)
							files[to] = old
						}
					default:
						files[name] = old + body()
					}
				}
				var parents []string
				if i > 0 {
					parents = commits[len(commits)-1:]
				}
				text := fmt.Sprintf("tree %s\n", s.files(files))
				for _, p := range parents {
					text += "parent " + p + "\n"
				}
				s.clock += 60
				who := people[rnd.IntN(len(people))]
				text += fmt.Sprintf("author %s %d +0000\ncommitter %s %d +0000\n\nChange %d\n", who, s.clock, who, s.clock, i)
				commits = append(commits, s.object("commit", text))
			}
			for _, name := range []string{"a", "g h", "k.txt", "b/keep"} {
				files[name] = body() + name
			}
			commits = append(commits, s.commit(s.files(files), "Last", commits[len(commits)-1]))
			s.ref("refs/heads/main", commits[len(commits)-1])
			e.real("", "clone", "-q", "r.git", "w").ok()
			for _, line := range []string{
				"log --name-status --format=%h", "log --name-only --oneline", "log --raw --format=%h", "log --raw --no-renames --format=%h --abbrev=40",
				"log --numstat --format=%h", "log --stat --format=%h", "log -p --no-renames --format=%h", "log --format=%h --diff-filter=R", "log --format=%h --diff-filter=d --name-status",
				"log --format=%aN|%aE|%aL|%cN|%cE", "shortlog -sne HEAD", "shortlog HEAD", "log -z --name-status --format=%h",
				"log --follow --format=%h -- a", "log --follow --name-status --format=%h -- k.txt", "log --format=%h -- b/c", "log --format=%h -- *.txt",
				"diff-tree HEAD~3 HEAD", "diff-tree -r HEAD~3 HEAD", "diff-tree -r -M HEAD~3 HEAD", "diff-tree HEAD", "diff-tree -r --root HEAD~12", "diff-tree HEAD~12",
				"diff-tree -r --name-status HEAD~4 HEAD -- b", "diff-tree --no-commit-id --name-only -r HEAD", "diff-tree -z -r HEAD", "diff-tree -p HEAD", "diff-tree --stat HEAD~5 HEAD",
				"diff-tree --quiet HEAD~3 HEAD", "diff-index HEAD~3", "diff-index --cached HEAD~3", "diff-index --cached -M --name-status HEAD~5", "diff-index -z HEAD~3 b", "diff --raw HEAD~2 HEAD",
				"diff --name-status --diff-filter=AMD HEAD~5", "ls-tree -r -t HEAD", "ls-tree HEAD b/", "ls-tree HEAD:b", "ls-tree -r --name-only HEAD~4 b l", "ls-files -s b",
			} {
				e.alike("w", splitLine(line)...)
			}
			e.write("w/a", "new\n")
			e.write("w/n/o", "new\n")
			e.write("w/.gitignore", "*.o\n")
			e.write("w/n/p.o", "new\n")
			for _, line := range []string{
				"diff-index HEAD", "diff-index --cached HEAD", "diff-files", "diff-files -z --name-status", "diff-index -p HEAD", "diff --raw", "diff --raw HEAD~1",
				"ls-files -t -c -m -o", "ls-files -o", "ls-files -o -i --exclude-standard", "ls-files -o --exclude-standard --directory", "ls-files -o n", "update-index --refresh", "status --porcelain",
			} {
				e.alike("w", splitLine(line)...)
			}
			// a staged rename, and a file that only the next commit removes
			e.real("w", "reset", "-q", "--hard").ok()
			e.real("w", "mv", "g h", "moved").ok()
			e.real("w", "mv", "k.txt", "b/new name").ok()
			e.real("w", "rm", "-q", "--cached", "a").ok()
			for _, line := range []string{
				"status --porcelain", "status -s -z", "status -s b", "status --porcelain --no-renames", "diff --cached --name-status", "diff --cached --raw", "diff --cached --stat", "diff HEAD --name-status",
				"diff --cached --name-only --diff-filter=R", "diff-index --cached HEAD", "diff-index -M HEAD", "ls-files -t -m -d -c", "ls-files -o",
			} {
				e.alike("w", splitLine(line)...)
			}
		})
	}
}

// TestStat compares the bars of --stat and the names of files that moved.
func TestStat(t *testing.T) {
	t.Parallel()
	realGit(t)
	for seed := range runsOf(t, 6, 1) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			rnd := rand.New(rand.NewPCG(uint64(seed), 305))
			s := e.newStore("r.git")
			name := func() string {
				parts := make([]string, 1+rnd.IntN(4))
				for i := range parts {
					parts[i] = strings.Repeat(string(rune('a'+rnd.IntN(3))), 1+rnd.IntN(2)*rnd.IntN(20))
				}
				return strings.Join(parts, "/")
			}
			text := func(n int) string {
				var b strings.Builder
				for range n {
					fmt.Fprintf(&b, "%x\n", rnd.Uint64())
				}
				return b.String()
			}
			var last string
			for i := range 8 {
				before, after := map[string]string{}, map[string]string{}
				for j := range 1 + rnd.IntN(6) {
					// a folder of its own, so that no name is also a folder
					top := fmt.Sprintf("%d/", j)
					body, now := text(1+rnd.IntN(150)), name()
					before[top+name()] = body
					switch rnd.IntN(3) {
					case 0:
						after[top+now] = body
					case 1:
						after[top+now] = body + text(rnd.IntN(40))
					default:
						after[top+now] = text(rnd.IntN(300))
					}
				}
				var parents []string
				if last != "" {
					parents = []string{last}
				}
				one := s.commit(s.files(before), "Before", parents...)
				last = s.commit(s.files(after), fmt.Sprint(i), one)
			}
			s.ref("refs/heads/main", last)
			e.alike("r.git", "log", "--stat", "--format=%s")
			e.alike("r.git", "log", "--numstat", "--format=%s")
			e.alike("r.git", "log", "--name-status", "--format=%s")
		})
	}
}

// TestPathspec compares the paths that a pattern chooses.
func TestPathspec(t *testing.T) {
	t.Parallel()
	realGit(t)
	e := newEnv(t)
	s := e.newStore("r.git")
	files := map[string]string{
		"a.c": "1", "b.h": "2", "src/a.c": "3", "src/deep/a.c": "4", "src/deep/B.C": "5", "docs/x/a.md": "6", "docs/y[1].md": "7", "docsy": "8", "[ab].c": "9", "src/a c.txt": "10",
		".gitattributes": "docs/ export-ignore\n*.md export-ignore kind=text -diff\nsrc/deep/** kind=deep\n/a.c !kind text\n[attr]mine kind=mine text\nb.h mine\n",
	}
	tree := s.files(files)
	s.ref("refs/heads/main", s.commit(tree, "One"))
	e.real("", "clone", "-q", "r.git", "w").ok()
	for _, dir := range []string{"w", "w/src"} {
		for _, spec := range []string{
			"*.c", "a.c", "src", "src/", "../a.c", ".", ":/", ":/a.c", ":(top)a.c", ":(top)*.c", ":(glob)*.c", ":(glob)**/*.c", ":(top,glob)**/a.c", ":(top,glob)src/**", ":(icase)*.c",
			":(top,icase)SRC/DEEP/b.c", ":(literal)[ab].c", ":(literal)*.c", "[ab].c", "docs/y[1].md", ":!*.c", ":^src", ":(exclude)deep", ":(top,exclude)src/deep", ":!/src",
			":(attr:export-ignore)", ":(attr:!kind)", ":(attr:-diff)", ":(attr:kind=text)", ":(top,attr:kind=deep)", ":(top,attr:text kind)", ":(top,exclude,attr:export-ignore)",
			":(top,attr:kind=text)docs/x", ":(nothing)a", ":(top", ":(literal,glob)a", "s?c", "sr", "src/*", "deep/*.c", "",
		} {
			e.alike(dir, "ls-files", "--", spec)
			e.alike(dir, "ls-files", "--error-unmatch", "--", spec)
		}
		e.alike(dir, "ls-files", "*.c", ":!a.c", ":^deep")
		e.alike(dir, "--literal-pathspecs", "ls-files", "*.c", "[ab].c")
		e.alike(dir, "check-attr", "-a", "a.c", "deep/a.c", "docs/x/a.md", "b.h")
		e.alike(dir, "check-attr", "kind", "text", "export-ignore", "--", "a.c", "../docs/x/a.md", "../b.h", "none")
		e.alike(dir, "check-attr", "-z", "-a", "../docs/x/a.md")
	}
}

// TestNoRepository checks the commands that work without a repository, when
// GIT_DIR names a folder that is not one yet.
func TestNoRepository(t *testing.T) {
	t.Parallel()
	realGit(t)
	e := newEnv(t)
	e.newProject("src.git")
	if err := os.MkdirAll(e.path("empty", "in"), 0o777); err != nil {
		t.Fatal(err)
	}
	e.set("GIT_DIR", filepath.ToSlash(e.path("empty", "in")))
	e.set("GIT_CEILING_DIRECTORIES", filepath.ToSlash(e.path()))
	e.alike("empty", "ls-remote", "--tags", filepath.ToSlash(e.path("src.git")))
	e.alike("empty", "ls-remote", "-q", "--end-of-options", filepath.ToSlash(e.path("src.git")))
	e.alike("empty", "rev-parse", "HEAD")
	e.alike("empty", "config", "--get", "core.bare")
	for _, format := range []string{"sha1", "nothing"} {
		got, want := e.git("empty", "init", "-q", "--bare", "--object-format="+format), e.real("empty", "init", "-q", "--bare", "--object-format="+format)
		if got.status != want.status {
			t.Errorf("init --object-format=%s: %d %q, want %d %q", format, got.status, got.stderr, want.status, want.stderr)
		}
	}
	if got := e.real("", "rev-parse", "--show-object-format").ok(); got != "sha1\n" {
		t.Errorf("the format is %q", got)
	}
}
