package interp

// This file follows fc.rs of brush-builtins: fc, which lists the history,
// runs an entry again, or edits entries and runs the result. Where brush
// and bash differ, it follows fc.def of bash 5.3. The line of fc itself is
// in the history when fc runs, and fc leaves it out.

import (
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/syntax"
	"github.com/xo/hail/vfs"
)

// fcUsage is the usage of fc, as bash prints it.
const fcUsage = "fc [-e ename] [-lnr] [first] [last] or fc -s [pat=rep] [command]"

// builtinFc is fc.
func builtinFc(s *Shell, args []string) (int, error) {
	args = args[1:]
	var list, numbers, reverse, again bool
	editor := ""
	hasEditor := false
	for len(args) > 0 {
		a := args[0]
		if a == "--" {
			args = args[1:]
			break
		}
		if len(a) < 2 || a[0] != '-' || isDigit(a[1]) {
			break
		}
		args = args[1:]
		for i := 1; i < len(a); i++ {
			switch a[i] {
			case 'l':
				list = true
			case 'n':
				numbers = true
			case 'r':
				reverse = true
			case 's':
				again = true
			case 'e':
				hasEditor = true
				switch {
				case i+1 < len(a):
					editor = a[i+1:]
				case len(args) > 0:
					editor = args[0]
					args = args[1:]
				default:
					return s.optFailed("fc", &optError{opt: "-e", missing: true}, fcUsage), nil
				}
				i = len(a)
			default:
				return s.usageError("fc", "-"+string(a[i]), fcUsage), nil
			}
		}
	}
	if hasEditor && editor == "-" {
		again = true
	}
	if again {
		return s.fcAgain(args)
	}
	h := s.hist
	count := len(h.entries)
	last := count - 1
	if h.lastAdded {
		last--
	}
	if list {
		return s.fcList(args, last, numbers, reverse)
	}
	if count == 0 || last < 0 {
		// bash edits an empty file then.
		return s.fcEdit("", editor)
	}
	first, end := last, last
	var ok bool
	if len(args) > 0 {
		if first, ok = s.fcNumber(args[0], last, false, true); !ok {
			s.errorf("fc: no command found")
			return 1, nil
		}
		end = first
		if len(args) > 1 {
			if end, ok = s.fcNumber(args[1], last, false, false); !ok {
				s.errorf("fc: no command found")
				return 1, nil
			}
		}
	}
	if first == fcInvalid || end == fcInvalid {
		s.errorf("fc: history specification out of range")
		return 1, nil
	}
	first, end = clampFc(first, last), clampFc(end, last)
	if reverse != (first > end) {
		first, end = end, first
		reverse = true
	} else {
		reverse = false
	}
	var b strings.Builder
	for i := first; ; {
		b.WriteString(h.entries[i].line + "\n")
		if i == end {
			break
		}
		if reverse {
			i--
		} else {
			i++
		}
	}
	return s.fcEdit(b.String(), editor)
}

// clampFc keeps the index i within the entries before the line of fc.
func clampFc(i, last int) int {
	return max(0, min(i, last))
}

// fcInvalid is the index that fcNumber returns for -0 when fc does not
// list, which bash reports as out of range.
const fcInvalid = -1

// fcNumber reads a history specification of fc: a number of an entry, a
// negative offset from the end, or the start of an entry, searched from
// the newest. It returns the index of the entry. last is the index of the
// newest entry before the line of fc. -0 names the line of fc itself when
// fc lists, and is fcInvalid otherwise, as in fc_gethnum of bash. A number
// of an entry at last or past it, or before the first entry, is the first
// entry for the start of a range, and last otherwise, as bash has it.
func (s *Shell) fcNumber(spec string, last int, listing, start bool) (int, bool) {
	h := s.hist
	digits := strings.TrimPrefix(spec, "-")
	if digits != "" && isDigit(digits[0]) && strings.Trim(digits, "0123456789") == "" {
		// bash reads the number with atoi, which keeps 32 bits of it.
		n := int64(atoi32(digits))
		if strings.HasPrefix(spec, "-") {
			n = -n
		}
		switch {
		case n < 0:
			return max(0, int(n)+last+1), true
		case n == 0 && strings.HasPrefix(spec, "-"):
			if listing {
				return len(h.entries) - 1, true
			}
			return fcInvalid, true
		case n == 0:
			return last, true
		}
		idx := n - int64(h.base)
		if idx < 0 || idx >= int64(last) {
			if start {
				return 0, true
			}
			return last, true
		}
		return int(idx), true
	}
	for i := last; i >= 0; i-- {
		if strings.HasPrefix(h.entries[i].line, spec) {
			return i, true
		}
	}
	return 0, false
}

// atoi32 reads digits as atoi of the C library does on a system with a
// 64-bit long: a number past the range of a long saturates, and the result
// keeps the low 32 bits.
func atoi32(digits string) int32 {
	n, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		n = 1<<63 - 1
	}
	return int32(n)
}

// fcList lists the entries that args name, as fc -l does. With no range it
// lists the newest 16.
func (s *Shell) fcList(args []string, last int, numbers, reverse bool) (int, error) {
	h := s.hist
	if last < 0 {
		return 0, nil
	}
	first, end := max(0, last-15), last
	var ok bool
	if len(args) > 0 {
		if first, ok = s.fcNumber(args[0], last, true, true); !ok {
			s.errorf("fc: no command found")
			return 1, nil
		}
		switch {
		case len(args) > 1:
			if end, ok = s.fcNumber(args[1], last, true, false); !ok {
				s.errorf("fc: no command found")
				return 1, nil
			}
		case first == len(h.entries)-1:
			// -0 names the line of fc, and the range ends there.
			end = first
		}
	}
	first, end = max(first, 0), max(end, 0)
	if first > end {
		first, end = end, first
		reverse = true
	}
	var b strings.Builder
	write := func(i int) {
		if !numbers {
			b.WriteString(strconv.Itoa(i + h.base))
		}
		b.WriteString("\t " + h.entries[i].line + "\n")
	}
	if reverse {
		for i := end; i >= first; i-- {
			write(i)
		}
	} else {
		for i := first; i <= end; i++ {
			write(i)
		}
	}
	return s.writeOut("fc", b.String())
}

// fcAgain runs an entry again, as fc -s does: the newest entry before the
// line of fc, or the one that the last argument names, after each
// pat=rep of the arguments before it.
func (s *Shell) fcAgain(args []string) (int, error) {
	h := s.hist
	var subst [][2]string
	for len(args) > 0 {
		pat, rep, ok := strings.Cut(args[0], "=")
		if !ok {
			break
		}
		subst = append(subst, [2]string{pat, rep})
		args = args[1:]
	}
	last := len(h.entries) - 1
	if h.lastAdded {
		last--
	}
	if last < 0 {
		s.errorf("fc: no command found")
		return 1, nil
	}
	idx := last
	if len(args) > 0 {
		var ok bool
		if idx, ok = s.fcNumber(args[0], last, false, false); !ok || idx == fcInvalid {
			s.errorf("fc: no command found")
			return 1, nil
		}
	}
	command := h.entries[idx].line
	for _, sub := range subst {
		if sub[0] != "" {
			command = strings.ReplaceAll(command, sub[0], sub[1])
		}
	}
	// fc -s prints a new line after the command, even after one that ends
	// with a new line, as the body of a here-document does.
	return s.fcRun(command, s.hist.lastAdded, command+"\n")
}

// fcRun prints shown, or else command, on standard error, and runs
// command. With replace, the commands of the text take the place of the
// line of fc in the history, each as an entry of its own, as bash adds
// the lines of the file that fc runs. replace is false when the history
// left out the line of fc.
func (s *Shell) fcRun(command string, replace bool, shown string) (int, error) {
	text := command
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if shown == "" {
		shown = text
	}
	_, _ = io.WriteString(s.files.writer(2), shown)
	if replace && s.opts.on("history") {
		if s.hist.lastAdded {
			s.deleteLastEntry()
		}
		s.recordCommands(text)
	}
	return s.evalString(command)
}

// recordCommands adds the commands of text to the history, one entry for
// the lines of each complete command.
func (s *Shell) recordCommands(text string) {
	var group []string
	var b strings.Builder
	for _, line := range strings.SplitAfter(text, "\n") {
		if line == "" {
			continue
		}
		group = append(group, line)
		b.WriteString(line)
		_, err := syntax.NewParser(strings.NewReader(b.String()), s.parserOptions()).ParseProgram()
		if incomplete(b.String(), err, s.parserOptions()) {
			continue
		}
		s.recordLines(group)
		group = group[:0]
		b.Reset()
	}
	if len(group) > 0 {
		s.recordLines(group)
	}
}

// fcEdit writes text to a temporary file, runs the editor on it, and runs
// what the file holds then, as fc with no -l and no -s does. The editor is
// editor, or else $FCEDIT, or else $EDITOR, or else vi.
func (s *Shell) fcEdit(text, editor string) (int, error) {
	if editor == "" {
		for _, name := range []string{"FCEDIT", "EDITOR"} {
			if v, ok := s.vars.get(name); ok && v != "" {
				editor = v
				break
			}
		}
	}
	if editor == "" {
		editor = "vi"
	}
	// The line of fc leaves the history before the editor runs, so it is
	// gone even when the editor fails, as in bash.
	replace := s.hist.lastAdded
	if replace && s.opts.on("history") {
		s.deleteLastEntry()
		s.hist.lastAdded = false
	}
	name, err := s.tempFile("bash-fc", text)
	if err != nil {
		s.errorf("fc: cannot open temp file: %s", errText(err))
		return 1, nil
	}
	defer s.removeFile(name)
	status, err := s.evalString(editor + " " + singleQuote(name))
	if err != nil {
		return status, err
	}
	if status != 0 {
		return status, nil
	}
	data, err := s.readFile(name)
	if err != nil {
		s.errorf("fc: %s: %s", name, errText(err))
		return 1, nil
	}
	edited := string(data)
	if edited == "" {
		return 0, nil
	}
	return s.fcRun(edited, replace, "")
}

// tempFile makes a new file that holds text in the temporary directory, as
// sh_mktmpfd of bash does, and returns its path.
func (s *Shell) tempFile(prefix, text string) (string, error) {
	dir := s.tempDir()
	var last error
	for try := 0; try < 100; try++ {
		name := s.joinDir(dir, prefix) + "." + strconv.Itoa(s.pid) + strconv.FormatInt(time.Now().UnixNano()%1000000+int64(try), 10)
		fsys, n, err := s.resolve(name)
		if err != nil {
			return "", err
		}
		f, err := vfs.OpenFile(fsys, n, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0o600)
		if err != nil {
			last = err
			continue
		}
		_, err = io.WriteString(f, text)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return name, err
	}
	return "", last
}

// tempDir returns the temporary directory: TMPDIR when it is absolute, or
// else /tmp. On Windows, TEMP or TMP come after TMPDIR, and then the
// directory that Windows gives.
func (s *Shell) tempDir() string {
	names := []string{"TMPDIR"}
	if s.fam.win {
		names = append(names, "TEMP", "TMP")
	}
	for _, n := range names {
		if dir, ok := s.vars.get(n); ok && dir != "" && vfs.IsAbs(dir) {
			return dir
		}
	}
	if s.fam.win {
		return s.fam.msys.Shell(os.TempDir())
	}
	return "/tmp"
}

// removeFile removes the file at path, and ignores an error.
func (s *Shell) removeFile(path string) {
	fsys, n, err := s.resolve(path)
	if err != nil {
		return
	}
	_ = vfs.Remove(fsys, n)
}
