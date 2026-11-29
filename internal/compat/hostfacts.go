//go:build unix || windows

package compat

import (
	"bufio"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// substitution puts the facts of the host that runs the harness in a golden
// answer, in place of the facts of the host that recorded it. recordedPath
// is the PATH of the recording, from the golden file.
type substitution func(want *GoldenCase, recordedPath string)

// hostFactCases names the cases whose golden answer holds a fact of the host
// that recorded it, by the path of their YAML file under the folder of
// cases, with "/", and by name. Each case maps to the substitutions that
// put in the facts of the host that runs the harness. The facts are the
// paths and the programs that a search of PATH finds, the name of the host,
// the user, its ID, its home directory and its login shell, and the time
// zone (W32). The limits of resources are in hostLimitCases.
//
// A fact that the harness cannot learn on its host stays as it is in the
// answer, and the case then fails where the host differs.
var hostFactCases = map[string]map[string][]substitution{
	"compat/builtins/command.yaml": {
		"command -V":                 {programPaths("ls")},
		"command -v with full paths": {programPaths("cat")},
		"command with --help":        {programOutput("ls", "--help")},
	},
	"compat/builtins/hash.yaml": {
		"Display not-yet-hashed program": {programPaths("ls")},
	},
	"compat/builtins/printf.yaml": {
		"printf %T (date/time formatting)": {fact(`(?m)^(\d{4}-\d{2}-\d{2})$`, localDate(1234567890, "2006-01-02"))},
	},
	"compat/builtins/pwd.yaml": {
		"pwd -LP": {fact(`(?m)^(/.*)$`, homeDir)},
	},
	"compat/builtins/type.yaml": {
		"Test type with a valid command":                                   {programPaths("ls")},
		"Test type with -a option and a command with multiple definitions": {programPaths("true")},
		"Test type with -p option and an external command":                 {programPaths("ls")},
		"Test type with -P option and an external command":                 {programPaths("ls")},
		"Test type with -f option and a command":                           {programPaths("ls")},
		"Test type -a with hashed path":                                    {programPaths("ls")},
		"Test type -P -a with hashed path":                                 {programPaths("ls")},
		"Test type -p -a with hashed path":                                 {programPaths("ls")},
		"type takes -- and combined options":                               {programCount("true", "file")},
	},
	"compat/path_search.yaml": {
		"empty PATH entry is passed to the command as the working directory": {programFile("env")},
	},
	"compat/prompt.yaml": {
		"Hostname in prompts":                 {fact(`Prompt: '(.*) '`, shortHostName, hostName)},
		"Brackets and var (interactive mode)": {fact(`\x02(.*) > `, userName)},
	},
	"compat/special_parameters.yaml": {
		"$_ - external command exports resolved path via env": {programPaths("env")},
		"$_ - exec passes on the _ the shell inherited":       {programPaths("bash")},
	},
	"compat/well_known_vars.yaml": {
		"Static well-known variables": {fact(`(?m)^EUID: (\d+)$`, effectiveUserID), fact(`(?m)^UID: (\d+)$`, userID)},
		"SHELL":                       {fact(`(?m)(?:="|: )(/.*?)"?$`, loginShell)},
		"dollar-_":                    {programPaths("env")},
	},
}

// HostFacts puts the facts of the host in want, the golden answer to the
// case name of the YAML file file: the limits of resources of
// hostLimitCases, and the facts of hostFactCases. file is the path of the
// YAML file under the folder of cases, with "/". recordedPath is the PATH
// of the recording, from the golden file.
func HostFacts(file, name, recordedPath string, want *GoldenCase) {
	file = path.Clean(file)
	want.Stdout = HostLimits(file, name, want.Stdout)
	for _, sub := range hostFactCases[file][name] {
		sub(want, recordedPath)
	}
}

// hostFact returns a fact of the host, and whether the harness knows it.
type hostFact func() (string, bool)

// fact returns a substitution that puts the facts in the first group of each
// match of the expression expr in the standard output. With one fact, each
// match gets it. With more, the matches get them in order, and the output
// stays as it is when the count of matches is not the count of facts.
func fact(expr string, facts ...hostFact) substitution {
	re := regexp.MustCompile(expr)
	return func(want *GoldenCase, _ string) {
		matches := re.FindAllSubmatchIndex(want.Stdout, -1)
		if len(facts) > 1 && len(matches) != len(facts) {
			return
		}
		var out []byte
		last := 0
		for i, m := range matches {
			f := facts[0]
			if len(facts) > 1 {
				f = facts[i]
			}
			v, ok := f()
			if !ok {
				return
			}
			out = append(out, want.Stdout[last:m[2]]...)
			out = append(out, v...)
			last = m[3]
		}
		want.Stdout = append(out, want.Stdout[last:]...)
	}
}

// programPaths returns a substitution for the paths of the programs names
// in the standard output, as type, command and hash print them. A path is a
// folder of the recorded PATH and the name. Lines that differ only in the
// folder, with the folders in the order of PATH, list every folder that
// holds the program, as type -a does. They become the list of the folders
// of TestPath on this host that hold it. A path alone becomes the first of
// them.
//
// The paths of Windows are those of Git for Windows, which a golden file of
// Linux does not hold, so the substitution does nothing on Windows.
func programPaths(names ...string) substitution {
	return func(want *GoldenCase, recordedPath string) {
		if runtime.GOOS == "windows" {
			return
		}
		want.Stdout = replaceProgramPaths(want.Stdout, filepath.SplitList(recordedPath), names, hostProgramDirs)
	}
}

// pathLine is a line of output with the paths of a program in it.
type pathLine struct {
	// text is the line, with each folder of a path replaced by a NUL.
	text string
	// name is the program, and dir is the index of its folder in the
	// recorded PATH.
	name string
	dir  int
}

// replaceProgramPaths does the work of programPaths. dirsOf returns the
// folders on this host that hold a program.
func replaceProgramPaths(text []byte, recorded, names []string, dirsOf func(string) []string) []byte {
	lines := strings.SplitAfter(string(text), "\n")
	parsed := make([]*pathLine, len(lines))
	for i, line := range lines {
		parsed[i] = parsePathLine(line, recorded, names)
	}
	var out strings.Builder
	for i := 0; i < len(lines); {
		p := parsed[i]
		if p == nil {
			out.WriteString(lines[i])
			i++
			continue
		}
		j := i + 1
		for j < len(lines) && parsed[j] != nil && parsed[j].text == p.text && parsed[j].dir > parsed[j-1].dir {
			j++
		}
		dirs := dirsOf(p.name)
		switch {
		case len(dirs) == 0:
			out.WriteString(strings.Join(lines[i:j], ""))
		case j-i == 1:
			out.WriteString(strings.ReplaceAll(p.text, "\x00", dirs[0]))
		default:
			for _, d := range dirs {
				out.WriteString(strings.ReplaceAll(p.text, "\x00", d))
			}
		}
		i = j
	}
	return []byte(out.String())
}

// parsePathLine finds the paths of the programs names in line, each in a
// folder of recorded. It returns nil for a line with no such path, or with
// the paths of more than one program or folder.
func parsePathLine(line string, recorded, names []string) *pathLine {
	var p *pathLine
	var b strings.Builder
	last := 0
	for i := 0; i < len(line); i++ {
		if line[i] != '/' || (i > 0 && isPathByte(line[i-1])) {
			continue
		}
		d, name, ok := matchPath(line[i:], recorded, names)
		if !ok {
			continue
		}
		if p != nil && (p.name != name || p.dir != d) {
			return nil
		}
		p = &pathLine{name: name, dir: d}
		b.WriteString(line[last:i])
		b.WriteByte(0)
		last = i + len(recorded[d])
		i = last + len(name)
	}
	if p == nil {
		return nil
	}
	b.WriteString(line[last:])
	p.text = b.String()
	return p
}

// matchPath reports whether s starts with the path of one of the programs
// names in a folder of recorded, and returns the index of the folder and
// the name.
func matchPath(s string, recorded, names []string) (int, string, bool) {
	for d, dir := range recorded {
		rest, ok := strings.CutPrefix(s, dir+"/")
		if dir == "" || !ok {
			continue
		}
		for _, name := range names {
			if strings.HasPrefix(rest, name) && (len(rest) == len(name) || !isPathByte(rest[len(name)])) {
				return d, name, true
			}
		}
	}
	return 0, "", false
}

// isPathByte reports whether c can be part of the name of a file in the
// output of the cases, next to a path.
func isPathByte(c byte) bool {
	return c == '/' || c == '.' || c == '-' || c == '_' || c == '+' ||
		'0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// hostProgramDirs returns the folders of TestPath on this host that hold an
// executable file name, in the order of TestPath, as type -a lists them.
func hostProgramDirs(name string) []string {
	var dirs []string
	for _, dir := range filepath.SplitList(TestPath) {
		fi, err := os.Stat(filepath.Join(dir, name))
		if err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0 {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// programCount returns a substitution for a run of lines line in the
// standard output, one for each folder that holds the program name, as
// type -at prints them. The run becomes one line for each folder of
// TestPath on this host that holds the program.
func programCount(name, line string) substitution {
	return func(want *GoldenCase, _ string) {
		if runtime.GOOS == "windows" {
			return
		}
		dirs := hostProgramDirs(name)
		if len(dirs) == 0 {
			return
		}
		run := regexp.MustCompile(`(?m)^(?:` + regexp.QuoteMeta(line) + `\n)+`)
		if len(run.FindAllIndex(want.Stdout, -1)) != 1 {
			return
		}
		want.Stdout = run.ReplaceAllLiteral(want.Stdout, []byte(strings.Repeat(line+"\n", len(dirs))))
	}
}

// programFile returns a substitution for the file name that a case copies
// from the program name, which a search of PATH finds. The file gets the
// contents of the program on this host.
func programFile(name string) substitution {
	return func(want *GoldenCase, _ string) {
		if runtime.GOOS == "windows" {
			return
		}
		dirs := hostProgramDirs(name)
		if len(dirs) == 0 {
			return
		}
		body, err := os.ReadFile(filepath.Join(dirs[0], name))
		if err != nil {
			return
		}
		// The files are those of the golden set too, so they change in a
		// copy.
		want.Files = slices.Clone(want.Files)
		for i := range want.Files {
			if string(want.Files[i].Path) == name && want.Files[i].Type == "file" {
				want.Files[i].Contents = body
			}
		}
	}
}

// programOutput returns a substitution for the standard output of a case
// that runs the program name with args and prints its output alone, such as
// the help of ls. The output becomes what the program of this host prints,
// in the environment of a case.
func programOutput(name string, args ...string) substitution {
	return func(want *GoldenCase, _ string) {
		if runtime.GOOS == "windows" {
			return
		}
		dirs := hostProgramDirs(name)
		if len(dirs) == 0 {
			return
		}
		cmd := exec.Command(filepath.Join(dirs[0], name), args...)
		// A shell runs the program with the name that the case gives as
		// argv[0], and a help text names the program so.
		cmd.Args[0] = name
		cmd.Env = []string{"LC_ALL=C", "PATH=" + TestPath}
		out, err := cmd.Output()
		if err != nil {
			return
		}
		want.Stdout = out
	}
}

// passwdEntry is the entry of the user of the process in /etc/passwd.
type passwdEntry struct {
	name, home, shell string
}

// currentUser returns the entry of the user of the process in /etc/passwd,
// which bash reads through getpwuid. A user that the file does not name,
// and a system without the file, give false.
var currentUser = sync.OnceValues(func() (passwdEntry, bool) {
	uid := os.Getuid()
	if uid < 0 {
		return passwdEntry{}, false
	}
	f, err := os.Open("/etc/passwd")
	if err != nil {
		return passwdEntry{}, false
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		fields := strings.Split(s.Text(), ":")
		if len(fields) == 7 && fields[2] == strconv.Itoa(uid) {
			return passwdEntry{name: fields[0], home: fields[5], shell: fields[6]}, true
		}
	}
	return passwdEntry{}, false
})

// userName is the name of the user, as \u of a prompt shows it.
func userName() (string, bool) {
	u, ok := currentUser()
	return u.name, ok
}

// homeDir is the home directory of the user, which bash gives ~ when HOME is
// not set.
func homeDir() (string, bool) {
	u, ok := currentUser()
	return u.home, ok
}

// loginShell is the login shell of the user, which bash gives SHELL when the
// environment does not set it.
func loginShell() (string, bool) {
	u, ok := currentUser()
	return u.shell, ok
}

// userID is the ID of the user, as UID holds it.
func userID() (string, bool) {
	uid := os.Getuid()
	return strconv.Itoa(uid), uid >= 0
}

// effectiveUserID is the effective ID of the user, as EUID holds it.
func effectiveUserID() (string, bool) {
	uid := os.Geteuid()
	return strconv.Itoa(uid), uid >= 0
}

// hostName is the name of the host, as \H of a prompt shows it.
func hostName() (string, bool) {
	name, err := os.Hostname()
	return name, err == nil
}

// shortHostName is the name of the host up to the first dot, as \h of a
// prompt shows it.
func shortHostName() (string, bool) {
	name, ok := hostName()
	name, _, _ = strings.Cut(name, ".")
	return name, ok
}

// localDate returns the fact of the time sec, in seconds since 1970, in the
// time zone of the host, with the layout of package time. A case starts
// without TZ, so the time zone is that of /etc/localtime, or UTC when the
// file is missing.
func localDate(sec int64, layout string) hostFact {
	return func() (string, bool) {
		loc, ok := localZone()
		if !ok {
			return "", false
		}
		return time.Unix(sec, 0).In(loc).Format(layout), true
	}
}

// localZone returns the time zone of /etc/localtime. The harness does not
// use time.Local, which reads TZ, because the environment of the harness
// is not the environment of a case.
var localZone = sync.OnceValues(func() (*time.Location, bool) {
	if runtime.GOOS == "windows" {
		return nil, false
	}
	data, err := os.ReadFile("/etc/localtime")
	if errors.Is(err, fs.ErrNotExist) {
		return time.UTC, true
	}
	if err != nil {
		return nil, false
	}
	loc, err := time.LoadLocationFromTZData("localtime", data)
	if err != nil {
		return nil, false
	}
	return loc, true
})
