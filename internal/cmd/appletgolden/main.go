// Command appletgolden records the answers of the reference program of an
// applet to the cases of the applet (D51, W87). For each name it reads
// testdata/applets/NAME.yaml, runs each case under the reference in a
// temporary folder, and writes testdata/applets/golden/NAME.yaml. Run it on
// Linux from the root of the repository:
//
//	go run ./internal/cmd/appletgolden cat head
//
// It refuses a reference whose version is not the pinned release of the
// manifest, from the first line of its --version.
// contrib/build-references.sh builds the pinned releases.
// When the manifest also pins a commit after the release, as for file,
// --version does not show it, so -commit must name that commit to say that
// the reference on PATH is built at it.
//
// Three modes run the applets themselves, on a real folder, outside
// the file system in memory of go test (W87, W107):
//
//	go run ./internal/cmd/appletgolden -build go -dir DIR [NAME...]
//	go run ./internal/cmd/appletgolden -check DIR [NAME...]
//	go run ./internal/cmd/appletgolden -fuzz DIR NAME...
//
// -build puts a program for each applet in the folder DIR: the standalone
// binaries of cmd built with Go or with TinyGo, or a link for each
// applet to a build of hail. -check runs each case
// through the program of its name in DIR, with DIR first on PATH, and
// compares the answer with the golden one. -fuzz runs random arguments and
// random input under the program in DIR and under the reference, and
// compares the two answers.
//
// -turtle takes the runs of the programs out of the tests of
// charmbracelet/turtle and records the answers of the references to them:
//
//	go run ./internal/cmd/appletgolden -turtle DIR
//
// It runs both in a container with no network and no folder of the host
// that it can write, because the tests hold commands such as "rm -r /".
// The package internal/turtle reads the result.
//
// appletgolden is not part of hail (rule 13 of AGENTS.md). -check and -fuzz
// run hail, so they start themselves again inside limits of processes and
// memory, as internal/cmd/compat does (rule 15).
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

func main() {
	commit := flag.String("commit", "", "the commit at which the reference on PATH is built, for a manifest that pins one")
	build := flag.String("build", "", "build a program for each applet into -dir: go, tinygo, hail, hail-tinygo or links")
	dir := flag.String("dir", "", "the folder of the programs that -build makes")
	check := flag.String("check", "", "run the cases through the programs in this folder, and compare with the golden answers")
	fuzz := flag.String("fuzz", "", "compare the programs in this folder with their references on random arguments and input")
	runs := flag.Int("n", 200, "the number of random runs of each applet, with -fuzz")
	seed := flag.Uint64("seed", 1, "the seed of the random runs, with -fuzz")
	out := flag.String("out", "", "write each case that differs into this folder, with -fuzz, or the cases of turtle, with -turtle")
	jobs := flag.Int("jobs", 4, "how many applets run at once, with -check and -fuzz, or build at once, with -build")
	verbose := flag.Bool("v", false, "print each difference, with -check")
	turtleDir := flag.String("turtle", "", "take the cases out of the tests of turtle in this folder, and record the answers of the references, in a container")
	image := flag.String("image", defaultImage, "the image of the container, with -turtle")
	again := flag.Bool("again", false, "keep the cases that -out holds and record only the references again, with -turtle")
	answers := flag.String("answers", "", "record the answers of the references to the cases in this folder, inside the container of -turtle")
	skipped := flag.Bool("skipped", false, "also run the cases that skip the runs in memory, with -check")
	flag.Parse()
	var err error
	switch {
	case *build != "":
		err = buildPrograms(*build, *dir, flag.Args(), *jobs)
	case *check != "":
		if err := needTmpfs(); err != nil {
			fmt.Fprintf(os.Stderr, "appletgolden: %v\n", err)
			os.Exit(1)
		}
		err = checkPrograms(*check, flag.Args(), *jobs, *verbose, *skipped)
	case *fuzz != "":
		err = fuzzPrograms(*fuzz, flag.Args(), fuzzOptions{runs: *runs, seed: *seed, out: *out, jobs: *jobs})
	case *turtleDir != "":
		err = turtleCases(*turtleDir, *out, *image, *jobs, *again)
	case *answers != "":
		err = turtleAnswers(*answers, os.Stdout)
	case flag.NArg() == 0:
		fmt.Fprintln(os.Stderr, "usage: appletgolden [-commit HASH] NAME...")
		fmt.Fprintln(os.Stderr, "       appletgolden -build go|tinygo|hail|hail-tinygo|links -dir DIR [NAME...]")
		fmt.Fprintln(os.Stderr, "       appletgolden -check DIR [-v] [-skipped] [NAME...]")
		fmt.Fprintln(os.Stderr, "       appletgolden -fuzz DIR [-n N] [-seed N] [-out DIR] NAME...")
		fmt.Fprintln(os.Stderr, "       appletgolden -turtle DIR [-again] [-out DIR] [-image IMAGE]")
		os.Exit(2)
	default:
		if err := needTmpfs(); err != nil {
			fmt.Fprintf(os.Stderr, "appletgolden: %v\n", err)
			os.Exit(1)
		}
		for _, name := range flag.Args() {
			if err := record(".", name, *commit); err != nil {
				fmt.Fprintf(os.Stderr, "appletgolden: %s: %v\n", name, err)
				os.Exit(1)
			}
		}
		return
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "appletgolden: %v\n", err)
		os.Exit(1)
	}
}

// record records the answers to the cases of the applet name. commit is
// the commit at which the reference on PATH is built, which must be the
// commit that the manifest pins, if it pins one.
func record(root, name, commit string) error {
	cases, err := applettest.ReadCases(root, name)
	if err != nil {
		return err
	}
	line, err := referenceLine(name)
	if err != nil {
		return err
	}
	known := applet.Known(name)
	if known.Commit != "" && commit != known.Commit {
		return fmt.Errorf("the manifest pins %s %s at commit %s, which --version does not show: build the reference at that commit, put it first on PATH, and give -commit %s", known.Program, known.Release, known.Commit, known.Commit)
	}
	if known.Commit != "" {
		line += " at commit " + known.Commit
	}
	if !isPinned(line, known) {
		if !slices.Contains(noRelease, name) {
			return fmt.Errorf("the reference says %q, and the manifest pins %s %s: put that release first on PATH, as contrib/build-references.sh builds it", line, known.Program, known.Release)
		}
		fmt.Fprintf(os.Stderr, "appletgolden: %s prints no release: make sure that it is of %s %s\n", name, known.Program, known.Release)
	}
	g := applettest.Goldens{Reference: line}
	for _, c := range cases.Cases {
		if c.Root && os.Geteuid() != 0 {
			return fmt.Errorf("case %q: only root can make its files: run the tool as root of a user namespace, with unshare -r", c.Name)
		}
		a, err := runCase(&c)
		if err != nil {
			return fmt.Errorf("case %q: %w", c.Name, err)
		}
		g.Cases = append(g.Cases, *a)
	}
	buf, err := g.Marshal()
	if err != nil {
		return err
	}
	head := fmt.Sprintf("# The answers of %s to the cases in testdata/applets/%s.yaml,\n# recorded by internal/cmd/appletgolden. Do not edit.\n", line, name)
	p := applettest.GoldenPath(root, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, append([]byte(head), buf...), 0o644)
}

// noRelease names the references whose first line does not hold the release
// of their package. xxd prints a date.
var noRelease = []string{"chattr", "lsattr", "nologin", "xxd"}

// isPinned says whether line, the first line that a reference prints about
// its version, is the line of known or names its release as a whole word. So
// "3.12-modified" is not the release 3.12, and "9.12" is not the release 9.1.
func isPinned(line string, known applet.Info) bool {
	release := known.Release
	// The line of tree names its authors after the release, as in
	// "tree v2.3.2 (c) 1996 - 2026 by ...", and the pin holds only the
	// release.
	if known.Line != "" && (line == known.Line || strings.HasPrefix(line, known.Line+" ")) {
		return true
	}
	return slices.ContainsFunc(strings.Fields(line), func(word string) bool {
		word = strings.TrimRight(word, ",;:.)")
		// iproute2 writes iproute2-7.4.0, and less writes no point.
		if i := strings.LastIndex(word, "-"); i >= 0 && strings.HasSuffix(word, "-"+release) {
			word = word[i+1:]
		}
		return strings.TrimPrefix(word, "v") == release
	})
}

// referenceLine returns the first line that the reference of the applet
// name prints for --version, or -V for ip, on the standard output. egrep writes a
// warning to the standard error first. GNU test reads --version as a
// string, and GNU [ answers it, so the line of test comes from [.
func referenceLine(name string) (string, error) {
	prog := name
	if name == "test" {
		prog = "["
	}
	p, err := exec.LookPath(prog)
	if err != nil {
		return "", err
	}
	if known := applet.Known(name); known.Program == "moreutils" {
		// The programs of moreutils print no version. sponge reads
		// --version as flags that it warns of, and ts refuses it. The
		// line names the release that the manifest pins, and the
		// recorder trusts the program on PATH to be that release.
		return fmt.Sprintf("%s (moreutils) %s", name, known.Release), nil
	}
	switch name {
	case "getcap", "setcap":
		// The programs of libcap print no version. The recorder trusts them
		// to be of the release that the manifest pins.
		known := applet.Known(name)
		return fmt.Sprintf("%s (libcap) %s", name, known.Release), nil
	case "funzip", "zipgrep", "bzcmp", "bzdiff", "bzgrep", "bzless", "bzmore":
		// funzip takes any flag as a password, and prints no version, as
		// zipgrep and the scripts of bzip2 print none. The recorder trusts them to be
		// of the same package as unzip and bzip2.
		return applet.Known(name).Line, nil
	}
	if applet.Known(name).Program == "OpenSSH" {
		// Only ssh of OpenSSH prints its version, with -V, and the release
		// of OpenSSL after a comma.
		out, err := exec.Command("ssh", "-V").CombinedOutput()
		line, _, _ := strings.Cut(string(out), ",")
		return strings.TrimSpace(line), err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	flag := "--version"
	switch name {
	case "ip":
		// ip of iproute2 takes only -V.
		flag = "-V"
	case "zipinfo":
		// zipinfo prints its version only at the top of its help.
		flag = "-h"
	case "unzip", "zip":
		// Info-ZIP reads --version as a group of short flags, and prints
		// its version for -v alone.
		flag = "-v"
	case "7z":
		// 7-Zip has no --version. i prints its version first.
		flag = "i"
	case "rar", "unrar":
		// RAR has no --version. Its help prints its version first.
		flag = "-?"
	case "compress", "uncompress":
		// ncompress has no long flags.
		flag = "-V"
	case "nc", "netcat":
		// netcat of Debian has no --version. -h prints its version
		// first, on the standard error.
		flag = "-h"
	case "ping", "ping6":
		// ping of iputils takes only -V.
		flag = "-V"
	case "dig", "drill":
		// dig takes --version as a name, and drill takes only short flags.
		flag = "-v"
	case "entr", "inotifywait":
		// Neither has a flag for its version. The usage of entr prints it on
		// the standard error, and -h of inotifywait prints it first.
		flag = "-h"
	case "nslookup":
		flag = "-version"
	case "clear", "infocmp", "reset", "tabs", "tic", "toe", "tput", "tset":
		// The programs of ncurses take only -V.
		flag = "-V"
	case "ssh", "sshd":
		// The programs of OpenSSH take only -V.
		flag = "-V"
	}
	cmd := exec.CommandContext(ctx, p, flag)
	// The cases give the reference its name as argv[0], and GNU sed names
	// itself in its version by argv[0].
	cmd.Args[0] = prog
	cmd.Env = []string{"LC_ALL=C", "PATH=" + os.Getenv("PATH")}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, _ := cmd.Output()
	if len(out) == 0 || !utf8.Valid(out) || name == "entr" {
		// A reference that writes its version to the standard error.
		// bzip2 does, and then compresses its empty standard input to
		// the standard output.
		out = []byte(stderr.String())
	}
	first, _, _ := strings.Cut(string(out), "\n")
	first = strings.TrimSpace(first)
	switch name {
	case "entr":
		// "release: 5.9"
		first = strings.Replace(first, "release:", "entr", 1)
	case "btop":
		// "btop version: 1.4.8", with the release in bold.
		first = strings.NewReplacer("\x1b[1m", "", "\x1b[0m", "", " version:", "").Replace(first)
	case "clear", "infocmp", "reset", "tabs", "tic", "toe", "tput", "tset":
		// "ncurses 6.6.20251230" names the date of the last patch.
		if i := strings.LastIndex(first, "."); len(first)-i == len(".20251230") {
			first = first[:i]
		}
	case "drill":
		// "drill version 1.9.2 (ldns version 1.9.2)"
		first, _, _ = strings.Cut(first, " (")
		first = strings.Replace(first, " version ", " ", 1)
	case "unzip", "zipinfo":
		// "UnZip 6.00 of 20 April 2009, by Info-ZIP.  Maintained by ..."
		if i := strings.Index(first, ".  "); i >= 0 {
			first = first[:i+1]
		}
	case "zip":
		// Zip prints its copyright first, and then "This is Zip 3.0 ...".
		for line := range strings.Lines(string(out)) {
			if strings.HasPrefix(line, "This is Zip ") {
				first = strings.TrimSpace(line)
				break
			}
		}
	}
	if name == "7z" {
		first = sevenZipFacts(strings.TrimPrefix(string(out), "\n"))
		first, _, _ = strings.Cut(first, "\n")
	}
	if name == "rar" || name == "unrar" {
		first = strings.TrimSpace(rarFacts(string(out)))
		first, _, _ = strings.Cut(first, "\n")
	}
	if name == "test" {
		first = "test" + strings.TrimPrefix(first, "[")
	}
	return first, nil
}

// rarVersion matches the first line of RAR, whose copyright and date rarFacts
// leaves out.
var rarVersion = regexp.MustCompile(`(?m)^((?:UN)?RAR \d+\.\d+)(?: freeware)? .*\n(?:Trial version .*\n)?`)

// rarFacts returns the output s of RAR without its copyright, the date of its
// release and the state of its license, which the applet does not print.
func rarFacts(s string) string {
	s = rarVersion.ReplaceAllString(s, "$1\n")
	return strings.Replace(s, "\nEvaluation copy. Please register.\n", "", 1)
}

// sevenZipFacts returns the output s of 7-Zip without the facts of its build
// and of the machine in its first lines: the copyright, the date, the size
// of a pointer, the processors and the limits. The applet does not print
// them.
func sevenZipFacts(s string) string {
	lines := strings.SplitAfterN(s, "\n", 4)
	for i, l := range lines[:min(len(lines), 3)] {
		if head, _, ok := strings.Cut(l, " : Copyright (c)"); ok && strings.HasPrefix(l, "7-Zip (z)") {
			lines[i] = head + "\n"
		}
		if rest, ok := strings.CutPrefix(l, " 64-bit locale="); ok {
			locale, _, _ := strings.Cut(strings.TrimSuffix(rest, "\n"), " ")
			lines[i] = " locale=" + locale + "\n"
		}
	}
	return strings.Join(lines, "")
}

// runner says how a case runs: under the reference on the PATH of the
// host, or under a program of a folder.
type runner struct {
	// programs is the folder of the programs under test, which comes first
	// on PATH. When it is "", the case runs under the reference.
	programs string
	// timeout bounds one run.
	timeout time.Duration
	// limit is the most bytes of the standard output and of the standard
	// error that a run keeps. A run that writes more fails.
	limit int
	// skipped runs the cases whose field skip skips the runs in memory.
	skipped bool
	// work is the folder of every run, one after the other, in place of a
	// temporary folder for each. Then the program gets only the environment
	// of the case, with no PATH.
	work string
}

// recorder is the runner of the recorder.
var recorder = runner{timeout: 20 * time.Second, limit: 64 << 20}

// umaskLock guards the umask of the process. A run takes it to set the
// umask of its child, and a run that makes folders or a tree takes it to
// read, so that the files of the runs that happen at once keep their modes.
var umaskLock sync.RWMutex

// makeFolders makes a temporary folder and the working directory of a run in
// it, and returns their paths.
func makeFolders() (tmp, work string, err error) {
	umaskLock.RLock()
	defer umaskLock.RUnlock()
	if tmp, err = os.MkdirTemp("", "appletgolden-"); err != nil {
		return "", "", err
	}
	work = filepath.Join(tmp, "w")
	if err := os.Mkdir(work, 0o755); err != nil {
		_ = os.RemoveAll(tmp)
		return "", "", err
	}
	return tmp, work, nil
}

// treeFits fails when the files under dir hold more than limit bytes in
// all, such as the file of 1 TB that truncate makes.
func treeFits(dir string, limit int64) error {
	var total int64
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		if fi, err := d.Info(); err == nil {
			total += fi.Size()
		}
		if total > limit {
			return fmt.Errorf("%w of %d bytes", errTooLong, limit)
		}
		return nil
	})
}

// emptyFolder removes everything in the folder dir, and keeps dir, which can
// be the mount of a container. A run can take the rights of its own folders
// away, so it gives them back first.
func emptyFolder(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		_ = filepath.WalkDir(p, func(p string, d fs.DirEntry, err error) error {
			if d != nil && d.IsDir() {
				_ = os.Chmod(p, 0o700)
			}
			return nil
		})
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	return nil
}

// runCase runs the case c under the reference, in a new temporary folder.
func runCase(c *applettest.Case) (*applettest.Answer, error) {
	return recorder.run(c)
}

// errTooLong is the error of a run that wrote more than the limit.
var errTooLong = errors.New("the run wrote more than the limit")

// run runs the case c in a new temporary folder, under the program that r
// names.
func (r runner) run(c *applettest.Case) (*applettest.Answer, error) {
	umask, err := c.UmaskMode()
	if err != nil {
		return nil, err
	}
	work := r.work
	if work == "" {
		tmp, w, err := makeFolders()
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(tmp)
		work = w
	} else if err := emptyFolder(work); err != nil {
		return nil, err
	}
	fsys, base, err := vfs.OS().Resolve(work)
	if err != nil {
		return nil, err
	}
	if err := r.makeTree(c, fsys, base, work, umask); err != nil {
		return nil, err
	}
	p, err := r.program(c.Args[0])
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), r.timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, p)
	cmd.Args = c.Args
	cmd.Dir = filepath.Join(work, filepath.FromSlash(c.Dir))
	// A child of the program that keeps a pipe open does not hold the run
	// past its time.
	cmd.WaitDelay = 2 * time.Second
	// A variable that names a path under the working directory, such
	// as XDG_CONFIG_HOME=/w/cfg, names it in the temporary folder.
	for _, e := range c.Environ() {
		name, v, _ := strings.Cut(e, "=")
		if v == applettest.Dir || strings.HasPrefix(v, applettest.Dir+"/") {
			v = work + strings.TrimPrefix(v, applettest.Dir)
		}
		cmd.Env = append(cmd.Env, name+"="+v)
	}
	if r.work == "" {
		path := os.Getenv("PATH")
		if r.programs != "" {
			path = r.programs + string(filepath.ListSeparator) + path
		}
		cmd.Env = append(cmd.Env, "PATH="+path)
	}
	cmd.Stdin = strings.NewReader(c.Stdin)
	stdout, stderr := &capped{limit: r.limit}, &capped{limit: r.limit}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	var term *terminal
	if c.Terminal != nil {
		if term, err = startTerminal(cmd, c.Terminal, r.limit); err != nil {
			return nil, err
		}
	}
	umaskLock.Lock()
	old := setUmask(int(umask))
	err = cmd.Start()
	setUmask(old)
	umaskLock.Unlock()
	if err == nil && r.work != "" {
		// The program can end before this call, which then fails.
		_ = limitMemory(cmd.Process.Pid, 1<<30)
	}
	if err == nil {
		if term != nil {
			term.started(r.timeout)
		}
		err = cmd.Wait()
	}
	if term != nil {
		out := term.finish()
		stdout.over = stdout.over || term.out.over
		switch {
		case c.Terminal.Stdout:
			stdout.Reset()
			stdout.Write(out)
		case c.Terminal.Stderr:
			stderr.Reset()
			stderr.Write(out)
		}
	}
	a := &applettest.Answer{Name: c.Name}
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		if ws, ok := exit.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			a.Signal = int(ws.Signal())
			a.Status = 128 + a.Signal
		} else {
			a.Status = exit.ExitCode()
		}
	case errors.Is(err, exec.ErrWaitDelay):
	case err != nil:
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("%w: the program did not end in %v", context.DeadlineExceeded, r.timeout)
	}
	if stdout.over || stderr.over {
		return nil, fmt.Errorf("%w of %d bytes", errTooLong, r.limit)
	}
	forms := workForms(work, cmd.Env)
	a.Stdout = replaceWork(stdout.String(), forms)
	a.Stderr = replaceWork(stderr.String(), forms)
	if c.Args[0] == "7z" {
		a.Stdout, a.Stderr = sevenZipFacts(a.Stdout), sevenZipFacts(a.Stderr)
	}
	if c.Args[0] == "rar" || c.Args[0] == "unrar" {
		a.Stdout, a.Stderr = rarFacts(a.Stdout), rarFacts(a.Stderr)
	}
	if r.programs == "" && isScript(p) {
		a.Stdout, a.Stderr = scriptName(a.Stdout, p), scriptName(a.Stderr, p)
	}
	if r.work != "" {
		if err := treeFits(work, int64(r.limit)); err != nil {
			return nil, err
		}
	}
	files, err := applettest.ReadTree(fsys, base, len(c.Files) > 0)
	if err != nil {
		return nil, err
	}
	for i := range files {
		files[i].Link = replaceWork(files[i].Link, forms)
	}
	if !c.NoTree {
		a.Files = files
	}
	return a, nil
}

// isScript reports whether the program p is a script, such as zgrep of gzip.
func isScript(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	var b [2]byte
	_, err = io.ReadFull(f, b[:])
	return err == nil && string(b[:]) == "#!"
}

// scriptName returns the messages s of the script p, or of a script beside
// it that it runs, as a program would write them. A script knows only its
// whole path and not its argv[0], and the shell adds the number of a line
// to its own messages.
func scriptName(s, p string) string {
	s = strings.ReplaceAll(s, filepath.Dir(p)+string(filepath.Separator), "")
	return regexp.MustCompile(`(?m)^([a-z0-9]+): line [0-9]+: `).ReplaceAllString(s, "$1: ")
}

// workForms returns the forms in which a program can name the folder work,
// longest first. On Windows, an applet of hail names it as Git Bash does,
// as in /c/Users/me/w, and may write it with "/" (D36). env is the
// environment of the program, whose TMP and TEMP give the mount /tmp.
func workForms(work string, env []string) []string {
	forms := []string{work}
	if runtime.GOOS != "windows" {
		return forms
	}
	getenv := func(name string) string {
		for i := len(env) - 1; i >= 0; i-- {
			if v, ok := strings.CutPrefix(env[i], name+"="); ok {
				return v
			}
		}
		return ""
	}
	m := vfs.MSYS{Root: vfs.InstallRoot(), Mounts: vfs.MountsFor(getenv)}
	forms = append(forms, m.Shell(work), filepath.ToSlash(work))
	slices.SortStableFunc(forms, func(a, b string) int { return len(b) - len(a) })
	return slices.Compact(forms)
}

// replaceWork returns s with each of the forms of the folder of the case
// replaced with the folder of the goldens.
func replaceWork(s string, forms []string) string {
	for _, f := range forms {
		s = strings.ReplaceAll(s, f, applettest.Dir)
	}
	return s
}

// makeTree makes the tree of the case c under the folder base of fsys,
// which is the folder work of the host, with the modes of the case.
func (r runner) makeTree(c *applettest.Case, fsys fs.FS, base, work string, umask os.FileMode) error {
	umaskLock.RLock()
	defer umaskLock.RUnlock()
	if err := applettest.MakeTree(fsys, base, c.Files, umask); err != nil {
		return err
	}
	// MakeTree gives each file its mode, and the umask of the process
	// takes bits from it. chmod gives the bits back.
	for _, f := range c.Files {
		if f.Link != "" {
			continue
		}
		mode, err := f.FileMode(umask)
		if err != nil {
			return err
		}
		if err := os.Chmod(filepath.Join(work, f.Path), mode); err != nil {
			return err
		}
	}
	return nil
}

// program returns the path of the program name: the program of that name in
// the folder of the programs under test, or on the PATH of the host. In
// the folder, [ is the program test, which answers as [ when its argv[0]
// is [ (D54). On Windows the program of the folder can end in .exe. A case
// that gives argv[0] a path, such as /usr/bin/cat, runs the same program.
func (r runner) program(name string) (string, error) {
	base := filepath.Base(name)
	if r.programs == "" {
		return exec.LookPath(base)
	}
	for _, n := range []string{base, map[string]string{"[": "test"}[base]} {
		if n == "" {
			continue
		}
		p := filepath.Join(r.programs, n)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
		if runtime.GOOS == "windows" {
			if _, err := os.Stat(p + ".exe"); err == nil {
				return p + ".exe", nil
			}
		}
	}
	return "", fmt.Errorf("%w: no program %s in %s", errNoProgram, base, r.programs)
}

// errNoProgram is the error of a case whose program the folder lacks.
var errNoProgram = errors.New("missing program")

// capped is a buffer that keeps at most limit bytes, and takes the rest
// without keeping it, so that a program that writes without end does not
// fill the memory of the recorder.
type capped struct {
	bytes.Buffer
	limit int
	over  bool
}

// ReadFrom hides the method of [bytes.Buffer], which io.Copy calls in place
// of Write and which reads without a limit.
func (c *capped) ReadFrom(r io.Reader) (int64, error) {
	return io.Copy(struct{ io.Writer }{c}, r)
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.limit - c.Len(); len(p) > room {
		c.over = true
		c.Buffer.Write(p[:max(room, 0)])
		return len(p), nil
	}
	return c.Buffer.Write(p)
}

// terminal is the pseudo-terminal of a case, and the reader of its master.
type terminal struct {
	master, slave *os.File
	// out holds what the program wrote, when done is closed.
	out  capped
	done chan struct{}
	// keys holds the keys of the case, which the writer of the keys
	// writes to the master. keysDone closes when it ends, or is nil when
	// the case has no keys.
	keys     []string
	keysDone chan struct{}
	// last is the time of the last output, in nanoseconds since start.
	last  atomic.Int64
	start time.Time
	// exited closes when the program ended.
	exited    chan struct{}
	closeOnce sync.Once
}

// The waits of the writer of the keys. A key goes to the terminal when the
// output after the last key was quiet for keyQuiet, or when no output came
// for keyIdle, as after a key that writes nothing. The first key waits for
// up to firstIdle, while the program starts.
const (
	keyQuiet  = 150 * time.Millisecond
	keyIdle   = 600 * time.Millisecond
	firstIdle = 3 * time.Second
)

// startTerminal opens a pseudo-terminal for the case terminal t, and puts
// the descriptors of t on it in cmd.
// It keeps at most limit bytes of what the program writes to it.
func startTerminal(cmd *exec.Cmd, t *applettest.Terminal, limit int) (*terminal, error) {
	master, slave, err := openPTY(t)
	if err != nil {
		return nil, fmt.Errorf("opening a pseudo-terminal: %w", err)
	}
	ctty := -1
	if t.Stdin {
		cmd.Stdin = slave
		ctty = 0
	}
	if t.Stdout {
		cmd.Stdout = slave
		if ctty < 0 {
			ctty = 1
		}
	}
	if t.Stderr {
		cmd.Stderr = slave
		if ctty < 0 {
			ctty = 2
		}
	}
	if !t.Ctty {
		ctty = -1
	}
	cmd.SysProcAttr = sessionAttr(ctty)
	if t.Stdin && t.Keys == nil {
		// The character of the end of file, so that a read of the
		// terminal ends. The slave is open, so it waits for a reader.
		if _, err := master.Write([]byte{4}); err != nil {
			master.Close()
			slave.Close()
			return nil, err
		}
	}
	return &terminal{
		master: master,
		slave:  slave,
		out:    capped{limit: limit},
		done:   make(chan struct{}),
		keys:   t.Keys,
		exited: make(chan struct{}),
	}, nil
}

// started closes the slave in the recorder after the reference started, and
// reads the master until every slave is closed. When the case has keys, it
// starts the writer of the keys, which gives up after timeout.
func (t *terminal) started(timeout time.Duration) {
	t.slave.Close()
	t.slave = nil
	t.start = time.Now()
	go func() {
		defer close(t.done)
		buf := make([]byte, 4096)
		for {
			n, err := t.master.Read(buf)
			if n > 0 {
				t.last.Store(int64(time.Since(t.start)))
			}
			t.out.Write(buf[:n])
			if err != nil {
				return
			}
		}
	}()
	if t.keys != nil {
		t.keysDone = make(chan struct{})
		go func() {
			defer close(t.keysDone)
			t.sendKeys(timeout)
		}()
	}
}

// sendKeys writes each key to the master when the output is quiet. After
// the last key, it closes the master when the program does not end, so
// that a read of the terminal ends, as when a person closes the window.
func (t *terminal) sendKeys(timeout time.Duration) {
	end := time.Now().Add(timeout)
	wrote := time.Duration(0)
	idle := firstIdle
	for _, k := range t.keys {
		if !t.waitQuiet(wrote, idle, end) {
			return
		}
		if _, err := t.master.Write([]byte(k)); err != nil {
			return
		}
		wrote, idle = time.Since(t.start), keyIdle
	}
	if !t.waitQuiet(wrote, idle, end) {
		return
	}
	select {
	case <-t.exited:
	case <-t.done:
	case <-time.After(keyIdle):
		t.closeMaster()
	}
}

// waitQuiet waits until the output after the time wrote was quiet for
// keyQuiet, or until no output came for idle after wrote. It returns false
// when the program ended, or at the time end.
func (t *terminal) waitQuiet(wrote, idle time.Duration, end time.Time) bool {
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for time.Now().Before(end) {
		select {
		case <-t.exited:
			return false
		case <-t.done:
			return false
		case <-tick.C:
		}
		now, last := time.Since(t.start), time.Duration(t.last.Load())
		if last > wrote && now-last >= keyQuiet || last <= wrote && now-wrote >= idle {
			return true
		}
	}
	return false
}

// closeMaster closes the master once.
func (t *terminal) closeMaster() {
	t.closeOnce.Do(func() { t.master.Close() })
}

// finish waits for the reader of the master, and returns what the
// reference wrote to the terminal. A child of the reference that holds the
// slave open gets five seconds.
func (t *terminal) finish() []byte {
	if t.slave != nil {
		// The reference did not start.
		t.slave.Close()
		t.closeMaster()
		return nil
	}
	close(t.exited)
	if t.keysDone != nil {
		<-t.keysDone
	}
	select {
	case <-t.done:
	case <-time.After(5 * time.Second):
		t.closeMaster()
		<-t.done
	}
	t.closeMaster()
	return t.out.Bytes()
}
