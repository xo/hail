package interp

// This file holds the builtin z, which follows z.sh of github.com/rupa/z at
// the commit that applets/manifest.yaml pins (D51). It is written in Go and
// runs no script. z.sh is a function _z that runs awk, sed, date, mv and
// sort. The builtin does what those programs do, in the order in which z.sh
// runs them, so that its output, its status and its data file are those of
// _z of z.sh under bash. z.sh is under the WTFPL, and no line of it is here.
// zawk.go holds the rules of awk that z.sh depends on.
//
// Without _Z_DATA, the data file is hail/z in the state directory of the
// user, and not ~/.z as in z.sh (D116). statedir.go finds it.
//
// The builtin is off until shopt -s hailz turns it on, because bash has no
// builtin of that name. z: true in config.yaml turns on hailz (EnableZ).
// enable -f also turns on the builtin, as for the other loadable builtins
// of hail, but does not record the directories.

import (
	"cmp"
	"fmt"
	"io/fs"
	"math"
	"os/user"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/xo/hail/regex"
	"github.com/xo/hail/syntax"
	"github.com/xo/hail/vfs"
)

// zComplete sets the completion of z, as z.sh sets it with complete -C.
const zComplete = `complete -o filenames -C 'z --complete "$COMP_LINE"' z`

func init() {
	z := loadables["z"]
	z.run = builtinZ
	loadables["z"] = z
}

// zMaxRank is the rank below every rank, with which the search for the
// best match starts in z.sh.
const zMaxRank = -9999999999

// EnableZ turns on the option hailz of shopt. An interactive hail calls it
// when config.yaml holds z: true. It turns on z in a build without an
// applet too, whose shopt does not list hailz.
func (s *Shell) EnableZ() {
	s.opts.shopt["hailz"] = true
	s.zChanged(true)
}

// zChanged turns on or off the builtin z, its completion, and the record of
// the working directory before each prompt (BeforePrompt), as shopt turns
// hailz on or off. On, it warns when the data file is a directory, as z.sh
// does when bash sources it. It keeps $?.
func (s *Shell) zChanged(on bool) {
	status := s.status
	defer func() { s.status = status }()
	if !on {
		if s.loaded["z"] {
			s.RunString("complete -r z 2>/dev/null")
		}
		delete(s.loaded, "z")
		s.zRecords = false
		return
	}
	if s.loaded == nil {
		s.loaded = make(map[string]bool)
	}
	s.loaded["z"] = true
	s.zRecords = true
	data, _ := s.zData()
	if s.unaryTest(syntax.UnaryPredicateFileExistsAndIsDir, data) {
		_, _ = s.writeOut("z", "ERROR: z.sh's datafile ("+data+") is a directory.\n")
	}
	s.RunString(zComplete)
}

// zRecord records the working directory in the data file of z, as the hook
// that z.sh adds to PROMPT_COMMAND does before each prompt. It records the
// physical directory, unless _Z_NO_RESOLVE_SYMLINKS is set, and nothing when
// _Z_NO_PROMPT_COMMAND is set. z.sh reads those two variables once, when
// bash sources it, and hail reads them before each prompt. The hook of z.sh
// sends every message to /dev/null, and so does zRecord.
func (s *Shell) zRecord() {
	if !s.zRecords || !s.loaded["z"] || s.disabled["z"] || s.zVar("_Z_NO_PROMPT_COMMAND") != "" {
		return
	}
	dir := s.dir
	if s.zVar("_Z_NO_RESOLVE_SYMLINKS") == "" || s.opts.on("physical") {
		// The hook runs pwd -P, which prints nothing when it fails.
		var err error
		if dir, err = s.realPath(s.dir); err != nil {
			dir = ""
		}
	}
	z := s.newZRun()
	z.quiet = true
	z.run([]string{"z", "--add", dir})
}

// now returns the time, which a test can fix.
func (s *Shell) now() time.Time {
	if s.fam.now != nil {
		return s.fam.now()
	}
	return time.Now()
}

// zRun is one run of the builtin z.
type zRun struct {
	s *Shell
	// data is the path of the data file, after one symbolic link. It is
	// empty when _Z_DATA and the home directory are both unset.
	data string
	// dir is the directory to make before a write of the data file, or ""
	// when _Z_DATA names the file.
	dir string
	// utf8 is true in a locale of UTF-8, in which gawk reads characters
	// and not bytes.
	utf8 bool
	// quiet drops the messages, as the hook of z.sh does.
	quiet bool
}

// newZRun returns a run of z in the shell s.
func (s *Shell) newZRun() *zRun {
	return &zRun{s: s, utf8: s.utf8Locale()}
}

// builtinZ is z, the function _z of z.sh. z --add DIR records DIR, as the
// hook does before each prompt. z --complete LINE prints the directories
// that complete LINE. Otherwise it reads the options and the words, and
// changes to the best directory that matches the words, or lists the
// matches.
func builtinZ(s *Shell, args []string) (int, error) {
	return s.newZRun().run(args)
}

// run runs z with the arguments args, args[0] being its name.
func (z *zRun) run(args []string) (int, error) {
	s := z.s
	z.data, z.dir = s.zData()
	if s.unaryTest(syntax.UnaryPredicateFileExistsAndIsSymlink, z.data) {
		// z.sh reads the link with readlink, and takes its text.
		fsys, name, err := s.resolve(z.data)
		target := ""
		if err == nil {
			target, err = fs.ReadLink(fsys, name)
		}
		if err != nil {
			z.errorf("readlink: %s: %s\n", z.data, errText(err))
		}
		z.data = strings.TrimRight(target, "\n")
	}
	if s.zVar("_Z_OWNER") == "" && s.unaryTest(syntax.UnaryPredicateFileExistsAndIsRegularFile, z.data) &&
		s.foreignFile(z.data) {
		// z.sh does not touch a data file of another user, unless
		// _Z_OWNER names the owner.
		return 0, nil
	}
	switch {
	case len(args) > 1 && args[1] == "--add":
		z.add(strings.Join(args[2:], s.ifsSeparator()))
		return 0, nil
	case len(args) > 1 && args[1] == "--complete" && s.unaryTest(syntax.UnaryPredicateFileExistsAndIsNotZeroLength, z.data):
		line := ""
		if len(args) > 2 {
			line = args[2]
		}
		return z.complete(line)
	}
	return z.jump(args[1:])
}

// zVar returns the value of the variable name, or "".
func (s *Shell) zVar(name string) string {
	v, _ := s.vars.get(name)
	return v
}

// ifsSeparator returns the text that "$*" puts between the parameters: the
// first character of IFS, a space when IFS is unset, and nothing when it is
// empty.
func (s *Shell) ifsSeparator() string {
	ifs, ok := s.vars.get("IFS")
	if !ok {
		return " "
	}
	if ifs == "" {
		return ""
	}
	_, n := utf8.DecodeRuneInString(ifs)
	return ifs[:n]
}

// errorf writes a message of _z, or of a program that z.sh runs, such as
// the list of -l, the help of -h or a message of sed. It writes them to
// the standard error, as _z of z.sh does. hail has no alias z='_z 2>&1',
// which sends them to the standard output in bash.
func (z *zRun) errorf(format string, args ...any) {
	if !z.quiet {
		_, _ = fmt.Fprintf(z.s.files.writer(2), format, args...)
	}
}

// dirs returns the lines of the data file whose directory exists, as
// _z_dirs of z.sh reads them with read: without a backslash that escapes a
// character, without the blanks at either end, and without a last line
// that has no newline.
func (z *zRun) dirs() []string {
	if !z.s.unaryTest(syntax.UnaryPredicateFileExistsAndIsRegularFile, z.data) {
		return nil
	}
	data, err := z.s.readFile(z.data)
	if err != nil {
		z.errorf("%s%s: %s\n", z.s.prefix(), z.data, errText(err))
		return nil
	}
	var lines []string
	for _, line := range readLines(string(data)) {
		dir, _, _ := strings.Cut(line, "|")
		if z.s.unaryTest(syntax.UnaryPredicateFileExistsAndIsDir, dir) {
			lines = append(lines, line)
		}
	}
	return lines
}

// readLines splits data into the lines that read without -r gives, with
// the default IFS: a backslash escapes the character after it, and a
// backslash before a newline joins two lines. The blanks at either end of
// a line go, unless a backslash escapes them. NUL bytes go. Text after the
// last newline is no line, because read fails there.
func readLines(data string) []string {
	var lines []string
	var b []byte
	// keep is the length of b up to its last escaped byte, which the
	// trimming at the end keeps.
	keep := 0
	for i := 0; i < len(data); i++ {
		c := data[i]
		switch {
		case c == '\\' && i+1 < len(data):
			i++
			if data[i] != '\n' {
				b = append(b, data[i])
				keep = len(b)
			}
		case c == '\\':
			// A backslash at the end of the file ends the input.
		case c == '\n':
			lines = append(lines, trimRead(b, keep))
			b, keep = b[:0], 0
		case c == 0:
		case (c == ' ' || c == '\t') && len(b) == 0:
			// read drops the blanks at the start of a line.
		default:
			b = append(b, c)
		}
	}
	return lines
}

// trimRead returns b without the blanks at its end that come after the
// byte at keep-1, the last byte that a backslash escaped.
func trimRead(b []byte, keep int) string {
	end := len(b)
	for end > keep && (b[end-1] == ' ' || b[end-1] == '\t') {
		end--
	}
	return string(b[:end])
}

// add records the directory dir in the data file, as z --add does: dir gets
// one more point and the time now. A line whose rank is below 1 goes. When
// the sum of the ranks is above _Z_MAX_SCORE, 9000 by default, every rank
// is multiplied by 0.99. z.sh writes the file with awk into a temporary
// file and moves it over the data file with mv.
func (z *zRun) add(dir string) {
	s := z.s
	if home, _ := s.vars.get("HOME"); dir == home || dir == "/" {
		return
	}
	if v := s.vars.lookup("_Z_EXCLUDE_DIRS"); v != nil && v.Len() > 0 {
		for _, exclude := range v.Values() {
			if strings.HasPrefix(dir, exclude) {
				return
			}
		}
	}
	if z.data == "" {
		return
	}
	if z.dir != "" {
		// A directory that cannot be made gives the message of writeTemp.
		s.makeStateDir(z.dir)
	}
	random, _ := s.getVar("RANDOM")
	temp := z.data + "." + random
	score := s.zVar("_Z_MAX_SCORE")
	if score == "" {
		score = "9000"
	}
	now := float64(s.now().Unix())
	// z.sh sends the warnings of awk to /dev/null here.
	dir = awkEscapes(dir, nil, nil)
	ranks := newZTable()
	ranks.set(dir, awkNumber(1), awkNumber(now))
	count := 0.0
	for _, line := range z.dirs() {
		name, rank := awkField(line, 1), awkInput(awkField(line, 2))
		if awkCompare(rank, awkNumber(1)) < 0 {
			continue
		}
		if name == dir {
			ranks.set(name, awkNumber(rank.Num()+1), awkNumber(now))
		} else {
			ranks.set(name, rank, awkInput(awkField(line, 3)))
		}
		count += rank.Num()
	}
	aging := awkCompare(awkNumber(count), awkInput(awkEscapes(score, nil, nil))) > 0
	var b strings.Builder
	for _, name := range ranks.names {
		e := ranks.entries[name]
		rank := e.rank
		if aging {
			rank = awkNumber(0.99 * rank.Num())
		}
		b.WriteString(name + "|" + rank.String() + "|" + e.time.String() + "\n")
	}
	if err := z.writeTemp(temp, b.String()); err != nil {
		z.errorf("%s%s: %s\n", s.prefix(), temp, errText(err))
		if !s.unaryTest(syntax.UnaryPredicateFileExistsAndIsRegularFile, z.data) {
			// z.sh then runs mv, which fails, and rm.
			z.errorf("mv: cannot stat '%s': No such file or directory\n", temp)
		}
		z.removeFile(temp)
		return
	}
	if owner := s.zVar("_Z_OWNER"); owner != "" {
		z.chown(temp, owner)
	}
	z.move(temp, z.data)
}

// writeTemp writes text to the file name, as the redirection >| does.
func (z *zRun) writeTemp(name, text string) error {
	fsys, n, err := z.s.resolve(name)
	if err != nil {
		return err
	}
	f, err := z.s.createFile(fsys, n, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666&^z.s.umask)
	if err != nil {
		return err
	}
	_, err = f.Write([]byte(text))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// chown gives the file name to the user owner and the group of that user,
// as z.sh does with chown and id -ng when _Z_OWNER is set.
func (z *zRun) chown(name, owner string) {
	u, err := user.Lookup(owner)
	if err != nil {
		z.errorf("id: '%s': no such user\n", owner)
		z.errorf("chown: invalid user: '%s:'\n", owner)
		return
	}
	uid, uerr := strconv.Atoi(u.Uid)
	gid, gerr := strconv.Atoi(u.Gid)
	if uerr != nil || gerr != nil {
		return
	}
	fsys, n, err := z.s.resolve(name)
	if err == nil {
		err = vfs.Chown(fsys, n, uid, gid)
	}
	if err != nil {
		z.errorf("chown: changing ownership of '%s': %s\n", name, errText(err))
	}
}

// move moves the file from over the file to, as mv -f does. When to is a
// directory, the file goes into it. When the move fails, z.sh removes from.
func (z *zRun) move(from, to string) {
	if z.s.unaryTest(syntax.UnaryPredicateFileExistsAndIsDir, to) {
		to = strings.TrimRight(to, "/") + "/" + path.Base(from)
	}
	fsys, oldName, err := z.s.resolve(from)
	if err == nil {
		var tsys fs.FS
		var newName string
		tsys, newName, err = z.s.resolve(to)
		if err == nil && tsys != fsys {
			err = syscall.EXDEV
		}
		if err == nil {
			err = vfs.Rename(fsys, oldName, newName)
		}
	}
	if err != nil {
		z.errorf("mv: cannot move '%s' to '%s': %s\n", from, to, errText(err))
		z.removeFile(from)
	}
}

// removeFile removes the file name, as rm -f does, without a message.
func (z *zRun) removeFile(name string) {
	if fsys, n, err := z.s.resolve(name); err == nil {
		_ = vfs.Remove(fsys, n)
	}
}

// complete prints the directories of the data file that match line, the
// command line that completion gives. z.sh drops the first two characters
// of line, the name of the command and a space. It matches without regard
// to case when the rest has no capital letter, and takes each space as
// ".*".
func (z *zRun) complete(line string) (int, error) {
	q := z.substr(awkEscapes(line, nil, nil), 3)
	ignoreCase := q == z.lower(q)
	q = strings.ReplaceAll(q, " ", ".*")
	var re *regex.Regexp
	var b strings.Builder
	for _, dir := range z.dirs() {
		if re == nil {
			var err error
			if re, err = regex.Compile(q, z.reFlags()); err != nil {
				// z.sh sends the error of awk to /dev/null.
				return 2, nil
			}
		}
		name := awkField(dir, 1)
		text := name
		if ignoreCase {
			text = z.lower(name)
		}
		match, err := re.Match(text)
		if err != nil {
			return 2, nil
		}
		if match {
			b.WriteString(name + "\n")
		}
	}
	return z.s.writeOut("z", b.String())
}

// reFlags returns the flags of a regular expression of awk, an ERE in the
// locale of the shell.
func (z *zRun) reFlags() regex.Flags {
	if z.utf8 {
		return regex.Extended | regex.UTF8
	}
	return regex.Extended
}

// lower returns s in lower case, as tolower of gawk does: each ASCII
// letter in the C locale, and each letter in a locale of UTF-8.
func (z *zRun) lower(s string) string {
	if z.utf8 {
		return strings.ToLower(s)
	}
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// substr returns s from its character at start, counted from 1, as substr
// of gawk does.
func (z *zRun) substr(s string, start int) string {
	if !z.utf8 {
		return s[min(start-1, len(s)):]
	}
	for i := range s {
		if start--; start == 0 {
			return s[i:]
		}
	}
	return ""
}

// length returns the number of characters of s, as length of gawk does.
func (z *zRun) length(s string) int {
	if z.utf8 {
		return utf8.RuneCountInString(s)
	}
	return len(s)
}

// jump reads the options and the words of z, and goes to the best match,
// prints it with -e, or lists the matches with -l. It follows the loop of
// z.sh over its arguments, with its quirks: an empty argument ends the
// options, and -x removes the working directory from the data file at
// once.
func (z *zRun) jump(args []string) (int, error) {
	s := z.s
	pwd := s.zVar("PWD")
	var fnd, typ, last string
	var echo, list bool
	word := func(i int) string {
		if i < len(args) {
			return args[i]
		}
		return ""
	}
	join := func(a, b string) string {
		if a == "" {
			return b
		}
		return a + " " + b
	}
	for i := 0; word(i) != ""; {
		a := args[i]
		switch {
		case a == "--":
			for word(i) != "" {
				i++
				fnd = join(fnd, word(i))
			}
		case strings.HasPrefix(a, "-"):
			for _, c := range a[1:] {
				switch c {
				case 'c':
					fnd = "^" + pwd + " " + fnd
				case 'e':
					echo = true
				case 'h':
					cmd := s.zVar("_Z_CMD")
					if cmd == "" {
						cmd = "z"
					}
					z.errorf("%s [-cehlrtx] args\n", cmd)
					return 0, nil
				case 'l':
					list = true
				case 'r':
					typ = "rank"
				case 't':
					typ = "recent"
				case 'x':
					z.remove(pwd)
				}
			}
		default:
			fnd = join(fnd, a)
		}
		last = word(i)
		if i < len(args) {
			i++
		}
	}
	if fnd == "" || fnd == "^"+pwd+" " {
		list = true
	}
	if strings.HasPrefix(last, "/") && !list && s.unaryTest(syntax.UnaryPredicateFileExistsAndIsDir, last) {
		// A completion is a whole path, and z goes there.
		if st, err := builtinCd(s, []string{"cd", last}); st == 0 || err != nil {
			return st, err
		}
	}
	if !s.unaryTest(syntax.UnaryPredicateFileExistsAndIsRegularFile, z.data) {
		return 1, nil
	}
	q := awkEscapes(fnd, make(map[byte]bool), func(text string) {
		z.errorf("awk: warning: %s\n", text)
	})
	best, ok := z.match(q, typ, list)
	if !ok {
		return 1, nil
	}
	best = strings.TrimRight(best, "\n")
	switch {
	case best == "":
		return 0, nil
	case echo:
		return s.writeOut("z", best+"\n")
	}
	return builtinCd(s, []string{"cd", best})
}

// zMatch is a directory that matches, and its rank.
type zMatch struct {
	name string
	rank awkValue
}

// match finds the directories of the data file that match q, the words of
// z joined by spaces, and ranks them by typ: "rank", "recent" or "" for
// frecency. It prefers the matches that hold the case of q. With list, it
// writes the matches to the standard error, sorted by rank, and returns
// "". Otherwise it returns the best match, or the root that every match
// has in common when typ is "". It returns false when nothing matches, as
// awk in z.sh exits with status 1.
func (z *zRun) match(q, typ string, list bool) (string, bool) {
	now := float64(z.s.now().Unix())
	q = strings.ReplaceAll(q, " ", ".*")
	var re, ire *regex.Regexp
	matches, imatches := newZTable(), newZTable()
	var best, ibest string
	hi, ihi := awkNumber(zMaxRank), awkNumber(zMaxRank)
	for _, line := range z.dirs() {
		name := awkField(line, 1)
		var rank awkValue
		switch typ {
		case "rank":
			rank = awkInput(awkField(line, 2))
		case "recent":
			rank = awkNumber(awkInput(awkField(line, 3)).Num() - now)
		default:
			rank = awkNumber(frecent(awkInput(awkField(line, 2)).Num(), awkInput(awkField(line, 3)).Num(), now))
		}
		if re == nil {
			var err error
			if re, err = regex.Compile(q, z.reFlags()); err != nil {
				z.errorf("awk: cmd. line:47: (FILENAME=- FNR=1) fatal: invalid regexp: %v: /%s/\n", err, q)
				return "", false
			}
		}
		match, err := re.Match(name)
		if err != nil {
			z.errorf("awk: %v\n", err)
			return "", false
		}
		if match {
			matches.set(name, rank, awkValue{})
		} else {
			if ire == nil {
				var err error
				if ire, err = regex.Compile(z.lower(q), z.reFlags()); err != nil {
					z.errorf("awk: cmd. line:49: (FILENAME=- FNR=1) fatal: invalid regexp: %v: /%s/\n", err, z.lower(q))
					return "", false
				}
			}
			match, err := ire.Match(z.lower(name))
			if err != nil {
				z.errorf("awk: %v\n", err)
				return "", false
			}
			if match {
				imatches.set(name, rank, awkValue{})
			}
		}
		if m := matches.rank(name); m.True() && awkCompare(m, hi) > 0 {
			best, hi = name, m
		} else if m := imatches.rank(name); m.True() && awkCompare(m, ihi) > 0 {
			ibest, ihi = name, m
		}
	}
	switch {
	case awkInput(best).True():
		return z.output(matches, best, typ, list), true
	case awkInput(ibest).True():
		return z.output(imatches, ibest, typ, list), true
	}
	return "", false
}

// frecent relates the rank of a directory to the time since its last use,
// as the function frecent of z.sh does. The conversions keep the compiler
// from fusing a multiplication and an addition, which awk does not do.
func frecent(rank, last, now float64) float64 {
	dx := now - last
	return math.Trunc(float64(10000*rank) * (3.75 / (float64(float64(0.0001*dx)+1) + 0.25)))
}

// output lists the matches, or returns the directory to go to.
func (z *zRun) output(matches *zTable, best, typ string, list bool) string {
	common := z.common(matches)
	if !list {
		if common != "" && typ == "" {
			return common
		}
		return best
	}
	if common != "" {
		z.errorf("%-10s %s\n", "common:", common)
	}
	var lines []string
	for _, name := range matches.names {
		if m := matches.entries[name].rank; m.True() {
			lines = append(lines, z.pad(m.String())+" "+name+"\n")
		}
	}
	slices.SortFunc(lines, compareNumeric)
	z.errorf("%s", strings.Join(lines, ""))
	return ""
}

// pad pads s with spaces to 10 characters, as %-10s of gawk does.
func (z *zRun) pad(s string) string {
	if n := z.length(s); n < 10 {
		return s + strings.Repeat(" ", 10-n)
	}
	return s
}

// compareNumeric compares two lines as sort -n does in the C locale: by the
// number at the start of each, and then byte by byte.
func compareNumeric(a, b string) int {
	if c := cmp.Compare(sortNumber(a), sortNumber(b)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

// sortNumber returns the number at the start of line, as sort -n reads it:
// blanks, an optional minus sign, digits, and a point with more digits. A
// line with no number is 0.
func sortNumber(line string) float64 {
	t := strings.TrimLeft(line, " \t")
	i := 0
	if i < len(t) && t[i] == '-' {
		i++
	}
	for i < len(t) && isDigit(t[i]) {
		i++
	}
	if i < len(t) && t[i] == '.' {
		i++
		for i < len(t) && isDigit(t[i]) {
			i++
		}
	}
	n, err := strconv.ParseFloat(strings.TrimSuffix(t[:i], "."), 64)
	if err != nil {
		return 0
	}
	return n
}

// common returns the shortest match when it starts every other match, and
// is not "/", or "".
func (z *zRun) common(matches *zTable) string {
	short := ""
	for _, name := range matches.names {
		if matches.entries[name].rank.True() && (short == "" || z.length(name) < z.length(short)) {
			short = name
		}
	}
	if short == "/" {
		return ""
	}
	for _, name := range matches.names {
		if matches.entries[name].rank.True() && !strings.HasPrefix(name, short) {
			return ""
		}
	}
	return short
}

// remove removes the lines of the working directory dir from the data file,
// as z.sh does with sed -i and the expression \:^DIR|.*:d. dir is a BRE
// there, as in z.sh.
func (z *zRun) remove(dir string) {
	s := z.s
	flags := regex.Flags(0)
	if z.utf8 {
		flags = regex.UTF8
	}
	re, err := regex.Compile("^"+dir+"|.*", flags)
	if err != nil {
		z.errorf("sed: -e expression #1, char %d: %v\n", len(dir)+8, err)
		return
	}
	info, err := s.stat(z.data, false)
	switch {
	case err != nil:
		z.errorf("sed: can't read %s: %s\n", z.data, errText(err))
		return
	case !info.Mode().IsRegular():
		z.errorf("sed: couldn't edit %s: not a regular file\n", z.data)
		return
	}
	data, err := s.readFile(z.data)
	if err != nil {
		z.errorf("sed: can't read %s: %s\n", z.data, errText(err))
		return
	}
	var b strings.Builder
	for rest := string(data); rest != ""; {
		line, after, nl := strings.Cut(rest, "\n")
		rest = after
		match, err := re.Match(line)
		if err != nil {
			z.errorf("sed: %v\n", err)
			return
		}
		if match {
			continue
		}
		b.WriteString(line)
		if nl {
			b.WriteByte('\n')
		}
	}
	// sed writes a new file in the same directory and renames it over the
	// old one, with the mode of the old one.
	random, _ := s.getVar("RANDOM")
	temp := path.Dir(z.data) + "/sed" + random
	if err := z.writeTemp(temp, b.String()); err != nil {
		z.errorf("sed: couldn't open temporary file %s: %s\n", temp, errText(err))
		return
	}
	if fsys, n, err := s.resolve(temp); err == nil {
		_ = vfs.Chmod(fsys, n, info.Mode().Perm())
	}
	z.move(temp, z.data)
}

// zTable is an array of awk indexed by the names of directories. It keeps
// the order in which the names came, where awk has an order of its own.
type zTable struct {
	names   []string
	entries map[string]*zEntry
}

// zEntry is the rank and the time of a directory.
type zEntry struct {
	rank, time awkValue
}

// newZTable returns an empty zTable.
func newZTable() *zTable {
	return &zTable{entries: make(map[string]*zEntry)}
}

// set sets the rank and the time of name.
func (t *zTable) set(name string, rank, time awkValue) {
	e, ok := t.entries[name]
	if !ok {
		e = &zEntry{}
		t.entries[name] = e
		t.names = append(t.names, name)
	}
	e.rank, e.time = rank, time
}

// rank returns the rank of name, or an empty value.
func (t *zTable) rank(name string) awkValue {
	if e, ok := t.entries[name]; ok {
		return e.rank
	}
	return awkValue{}
}
