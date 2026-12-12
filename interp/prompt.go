package interp

// This file follows src/prompt.rs of brush-core: the expansion of a prompt
// string, such as PS1. brush-core keeps the escapes in its parser of
// prompts, in prompt.rs of brush-parser. hail follows decode_prompt_string
// of parse.y in bash 5.3 instead, because the YAML cases test where bash
// and brush differ.
//
// A prompt expands in two passes, as in bash. The first pass replaces each
// escape, such as \w or \u, with its text. With shopt promptvars on, the
// text of an escape that the user can choose, such as the name of a
// directory, gets a backslash before each '"', '$', '`' and '\', so that
// the second pass leaves it as it is. The second pass then expands the
// result as the body of a here-document: parameters, command substitutions
// and arithmetic, with no field splitting and no filename expansion
// (expand.Prompt). With promptvars off, there is no second pass.

import (
	"errors"
	"io/fs"
	"os"
	"os/user"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xo/hail/expand"
)

// promptStart and promptEnd stand for \[ and \] in an expanded prompt.
// readline, and rline after it, give no width to the bytes between them.
const (
	promptStart = '\x01'
	promptEnd   = '\x02'
)

// Prompt returns the value of the prompt variable name, such as PS1, PS2,
// PS0 or PS4, expanded as bash expands a prompt. \[ and \] become the bytes
// 1 and 2, which mark text that takes no width on the screen. It returns ""
// when the variable is not set. An error of the expansion is printed, and
// the prompt then shows its text after the first pass, as in bash.
func (s *Shell) Prompt(name string) string {
	v, ok := s.getVar(name)
	if !ok {
		return ""
	}
	defer s.keepStatus()()
	out, _ := s.expandPrompt(v)
	return out
}

// expandPrompt expands text as a prompt, in both passes. An error of the
// second pass is printed, and the result is then the text after the first
// pass. The error that expandPrompt returns is a change of the flow, such
// as the exit of a command substitution, which the caller passes on.
func (s *Shell) expandPrompt(text string) (string, error) {
	vars := s.opts.shopt["promptvars"] || s.opts.on("posix")
	decoded := s.decodePrompt(text, vars)
	if !vars {
		return decoded, nil
	}
	cfg := s.expandConfig()
	// The second pass is not fatal, as bash runs it with no long jump on
	// a fatal error: set -u and ${x:?} print their error, and the shell
	// goes on.
	saved := s.inPrompt
	s.inPrompt = true
	out, err := expand.Prompt(cfg, decoded)
	s.inPrompt = saved
	if err == nil {
		return out, nil
	}
	if _, ok := statusOf(err); ok {
		return decoded, err
	}
	var unclosed *expand.UnclosedSubstError
	if errors.As(err, &unclosed) && s.substSyntax(unclosed.Command) {
		// bash expands the text before the $( that does not close.
		before := unclosed.Text[:len(unclosed.Text)-len(unclosed.Command)-len("$(")]
		out, err := expand.Prompt(cfg, before)
		if err != nil {
			return "", nil
		}
		return out, nil
	}
	s.errorf("%s", err.Error())
	return decoded, nil
}

// lineEditing reports whether the shell edits its lines, which decides
// what \n and \[ give in a prompt. This is no_line_editing of bash turned
// over. An interactive shell edits its lines unless --noediting turned the
// option emacs off. set -o emacs and set -o vi turn line editing on, even
// in a shell that is not interactive, and set +o turns it off again.
func (s *Shell) lineEditing() bool {
	return s.opts.on("emacs") || s.opts.on("vi")
}

// decodePrompt is the first pass of the expansion of a prompt: it replaces
// the escapes of text with their text. vars is true when the second pass
// follows, and the text of an escape that the user chooses must be quoted
// for it.
func (s *Shell) decodePrompt(text string, vars bool) string {
	quote := func(t string) string {
		if vars {
			return quoteForDoubleQuotes(t)
		}
		return t
	}
	var b strings.Builder
	posix := s.opts.on("posix")
	var now time.Time
	clock := func() time.Time {
		if now.IsZero() {
			now = time.Now()
			now = now.In(s.location(now))
		}
		return now
	}
	for i := 0; i < len(text); i++ {
		c := text[i]
		if posix && c == '!' {
			// POSIX mode gives the number of the history for !, and !
			// for !!.
			if i+1 < len(text) && text[i+1] == '!' {
				b.WriteByte('!')
				i++
			} else {
				b.WriteString(strconv.Itoa(s.historyNumber()))
			}
			continue
		}
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		if i+1 >= len(text) {
			// A backslash at the end stays.
			b.WriteByte('\\')
			continue
		}
		i++
		c = text[i]
		switch c {
		case '0', '1', '2', '3', '4', '5', '6', '7':
			n, width := 0, 0
			for width < 3 && i+width < len(text) && text[i+width] >= '0' && text[i+width] <= '7' {
				n = n*8 + int(text[i+width]-'0')
				width++
			}
			// read_octal of bash reads up to three digits, and the byte
			// 0 ends the text of the escape, so it gives nothing.
			if n&0xff != 0 {
				b.WriteByte(byte(n))
			}
			i += width - 1
		case 'd', 't', 'T', '@', 'A':
			layout := map[byte]string{'d': "%a %b %d", 't': "%H:%M:%S", 'T': "%I:%M:%S", '@': "%I:%M %p", 'A': "%H:%M"}[c]
			b.WriteString(strftime(layout, clock()))
		case 'D':
			if i+1 >= len(text) || text[i+1] != '{' {
				b.WriteString("\\D")
				continue
			}
			end := strings.IndexByte(text[i+2:], '}')
			var layout string
			if end < 0 {
				layout = text[i+2:]
				i = len(text)
			} else {
				layout = text[i+2 : i+2+end]
				i += 2 + end
			}
			if layout == "" {
				layout = "%X"
			}
			b.WriteString(quote(strftime(layout, clock())))
		case 'n':
			if s.lineEditing() {
				b.WriteString("\r\n")
			} else {
				b.WriteByte('\n')
			}
		case 's':
			// bash gives the name that it started under, and not $0.
			name := s.shellName
			if name == "" {
				name = s.name
			}
			name = baseName(name)
			if s.fam.win {
				// On Windows, $0 can be a path such as C:\hail\hail.exe.
				name = lastElem(name)
			}
			b.WriteString(quote(s.visible(name)))
		case 'v':
			b.WriteString(bashRelease)
		case 'V':
			b.WriteString(bashRelease + ".0")
		case 'w', 'W':
			b.WriteString(quote(s.visible(s.promptDir(c == 'W'))))
		case 'u':
			b.WriteString(s.promptUser())
		case 'h', 'H':
			host := s.hostName()
			if c == 'h' {
				host, _, _ = strings.Cut(host, ".")
			}
			b.WriteString(quote(host))
		case '#':
			b.WriteString(strconv.Itoa(s.cmdNumber))
		case '!':
			b.WriteString(strconv.Itoa(s.historyNumber()))
		case '$':
			if ids, ok := s.ids(); ok && ids.EUID == 0 {
				b.WriteByte('#')
			} else {
				if vars {
					b.WriteByte('\\')
				}
				b.WriteByte('$')
			}
		case 'j':
			b.WriteString(strconv.Itoa(s.jobCount()))
		case 'l':
			b.WriteString(s.ttyName())
		case '[', ']':
			if !s.lineEditing() {
				continue
			}
			if c == '[' {
				b.WriteByte(promptStart)
			} else {
				b.WriteByte(promptEnd)
			}
		case '\\':
			b.WriteByte('\\')
		case 'a':
			b.WriteByte('\a')
		case 'e':
			b.WriteByte(0x1b)
		case 'r':
			b.WriteByte('\r')
		default:
			b.WriteByte('\\')
			b.WriteByte(c)
		}
	}
	return b.String()
}

// bashRelease is the release of bash that \v gives, from BashVersion.
const bashRelease = "5.3"

// quoteForDoubleQuotes puts a backslash before each character that a
// backslash escapes in double quotes, but a new line, as
// sh_backslash_quote_for_double_quotes of bash does.
func quoteForDoubleQuotes(t string) string {
	if !strings.ContainsAny(t, "\"$`\\") {
		return t
	}
	var b strings.Builder
	for i := 0; i < len(t); i++ {
		if strings.IndexByte("\"$`\\", t[i]) >= 0 {
			b.WriteByte('\\')
		}
		b.WriteByte(t[i])
	}
	return b.String()
}

// visible returns t with its control characters made visible, as sh_strvis
// of bash does: a control character as ^ and a letter, and DEL as ^?. Out
// of a UTF-8 locale, a byte above 0x7f becomes M- and the byte without its
// high bit.
func (s *Shell) visible(t string) string {
	utf := s.utf8Locale()
	var b strings.Builder
	for i := 0; i < len(t); i++ {
		c := t[i]
		switch {
		case c < 0x20:
			b.WriteByte('^')
			b.WriteByte(c | 0x40)
		case c == 0x7f:
			b.WriteString("^?")
		case c >= 0x80 && utf:
			r, n := utf8.DecodeRuneInString(t[i:])
			if r == utf8.RuneError && n <= 1 {
				b.WriteByte(c)
				continue
			}
			b.WriteString(t[i : i+n])
			i += n - 1
		case c >= 0x80:
			b.WriteString("M-")
			b.WriteByte(c & 0x7f)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// baseName returns the last element of the path p, as base_pathname of
// bash does: the whole path when it ends with a slash.
func baseName(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 && i+1 < len(p) {
		return p[i+1:]
	}
	return p
}

// promptDir returns the working directory for \w, or for \W when base is
// true, as bash gives it: from $PWD, with $HOME as ~, and cut to the last
// directories that PROMPT_DIRTRIM keeps.
func (s *Shell) promptDir(base bool) string {
	dir, ok := s.getVar("PWD")
	if !ok {
		dir = s.dir
	}
	home, homeSet := s.getVar("HOME")
	if base && (!homeSet || home != dir) {
		// A root, such as / or C:\ on Windows, stays.
		if _, rest, ok := splitRoot(dir); dir != "//" && (!ok || rest != "") {
			if i := lastSep(dir); i >= 0 {
				dir = dir[i+1:]
			}
		}
	} else {
		dir = politeDir(dir, home)
	}
	return s.trimDir(dir)
}

// lastSep returns the index of the last separator of the path p, or -1.
func lastSep(p string) int {
	for i := len(p) - 1; i >= 0; i-- {
		if isPathSep(p[i]) {
			return i
		}
	}
	return -1
}

// politeDir returns dir with home at its start as ~, as
// polite_directory_format of bash does. A home of "/" stays. On Windows,
// "\" separates the elements too.
func politeDir(dir, home string) string {
	if len(home) > 1 && strings.HasPrefix(dir, home) && (len(dir) == len(home) || isPathSep(dir[len(home)])) {
		return "~" + dir[len(home):]
	}
	return dir
}

// trimDir keeps the last directories of dir that PROMPT_DIRTRIM names, and
// puts "..." for the ones before them, as trim_pathname of bash does.
// On Windows, "\" separates the elements too.
func (s *Shell) trimDir(dir string) string {
	v, ok := s.getVar("PROMPT_DIRTRIM")
	if !ok || v == "" {
		return dir
	}
	keep, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil || keep <= 0 {
		return dir
	}
	start := 0
	if strings.HasPrefix(dir, "~") {
		i := strings.IndexFunc(dir, func(c rune) bool { return c < 0x80 && isPathSep(byte(c)) })
		if i < 0 {
			return dir
		}
		start = i + 1
	}
	if start >= len(dir) {
		return dir
	}
	seps := 0
	for i := start; i < len(dir); i++ {
		if isPathSep(dir[i]) {
			seps++
		}
	}
	if int64(seps) < keep {
		return dir
	}
	tail := len(dir) - 1
	for ; tail > start; tail-- {
		if isPathSep(dir[tail]) {
			keep--
		}
		if keep == 0 {
			break
		}
	}
	if tail == start || tail-start <= 3 {
		return dir
	}
	return dir[:start] + "..." + dir[tail:]
}

// promptUser returns the name of the user for \u, from the password
// database, as get_current_user_info of bash reads it the first time that
// a prompt needs it.
func (s *Shell) promptUser() string {
	ids, _ := s.ids()
	uid := strconv.Itoa(ids.UID)
	name, _ := s.passwdField("", uid, 0)
	if name == "" {
		// macOS keeps most users outside /etc/passwd. os/user asks the C
		// library of macOS for them, as getpwuid of bash does, with no cgo.
		if u, err := user.LookupId(uid); err == nil {
			name = u.Username
		}
	}
	if name == "" {
		name, _ = s.getVar("USER")
	}
	return name
}

// jobCount returns the number of jobs of the shell that run or stopped,
// for \j, as count_all_jobs of bash counts them. A job that ended does
// not count, even before the shell reports it. A subshell counts the jobs
// of its parent, as jobs lists them.
func (s *Shell) jobCount() int {
	n := 0
	for _, j := range s.visibleJobs() {
		if !j.ended() {
			n++
		}
	}
	return n
}

// ttyName returns the base name of the terminal of the standard input, for
// \l, or "tty" when it is not a terminal. On Linux the name comes from the
// link of the descriptor in /proc. Elsewhere it comes from devName, as
// ttyname(3) finds it.
func (s *Shell) ttyName() string {
	in := s.files.get(0)
	if in == nil || in.f == nil || !isTerminal(in.f) {
		return "tty"
	}
	rc, err := in.f.SyscallConn()
	if err != nil {
		return "tty"
	}
	fd := -1
	_ = rc.Control(func(d uintptr) { fd = int(d) })
	if fsys, name, err := s.ns.Resolve("/proc/self/fd/" + strconv.Itoa(fd)); err == nil {
		if target, err := fs.ReadLink(fsys, name); err == nil {
			return baseName(target)
		}
	}
	if name := s.devName(in.f, "/dev/pts", "/dev"); name != "" {
		return baseName(name)
	}
	return "tty"
}

// devName returns the path of the device in the directories dirs that is
// the device of the file f, as ttyname(3) finds a terminal: by the number of
// the device, which the entry of a device file in a directory holds. It
// returns "" when it finds none, or when the system gives no number.
func (s *Shell) devName(f *os.File, dirs ...string) string {
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	want, ok := deviceNumber(info)
	if !ok {
		return ""
	}
	for _, dir := range dirs {
		fsys, name, err := s.ns.Resolve(dir)
		if err != nil {
			continue
		}
		entries, err := fs.ReadDir(fsys, name)
		if err != nil {
			continue
		}
		for _, e := range entries {
			// A link, such as /dev/stdin, names the device of another
			// file.
			if e.Type()&fs.ModeCharDevice == 0 {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			if n, ok := deviceNumber(info); ok && n == want {
				return dir + "/" + e.Name()
			}
		}
	}
	return ""
}
