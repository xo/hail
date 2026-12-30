package interp

// This file follows setup_redirect of src/interp.rs of brush-core: how the
// shell applies a redirection to its table of descriptors (D7).

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/expand"
	"github.com/xo/hail/syntax"
	"github.com/xo/hail/vfs"
)

// redirectError is the error of a redirection that failed. msg is the text
// that the shell prints after its prefix.
type redirectError struct {
	msg string
	// discard, when it is not nil, abandons the complete command, and the
	// shell prints nothing more.
	discard *discardError
}

// Error returns the text of the error.
func (e *redirectError) Error() string {
	return e.msg
}

// redirect applies one redirection to the table of descriptors of s. An
// error of expansion is returned as it is. Any other error is a
// *redirectError.
func (s *Shell) redirect(r syntax.IoRedirect) error {
	switch r := r.(type) {
	case *syntax.IoRedirectFile:
		if r.FdVar != "" {
			return s.redirectFdVar(r)
		}
		return s.redirectFile(r, fdOfFile(r))
	case *syntax.IoRedirectOutputAndError:
		name, err := s.redirectTarget(r.Target.Value)
		if err != nil {
			return err
		}
		flag := vfs.O_WRONLY | vfs.O_CREATE | vfs.O_TRUNC
		if r.Append {
			flag = vfs.O_WRONLY | vfs.O_CREATE | vfs.O_APPEND
		}
		if err := s.restrictedRedirect(name, flag); err != nil {
			return err
		}
		if err := s.openLimit(name, 2); err != nil {
			return err
		}
		f, err := s.open(name, flag, !r.Append)
		if err != nil {
			return err
		}
		s.files.set(1, f)
		s.files.set(2, f.hold())
		return nil
	case *syntax.IoRedirectHereDocument:
		body := r.Doc.Doc.Value
		if r.Doc.RequiresExpansion {
			var err error
			if body, err = expand.Heredoc(s.expandConfig(), body); err != nil {
				return s.heredocFailed(err)
			}
		}
		return s.setFdOrVar(r.Fd, r.FdVar, stringFile(body))
	case *syntax.IoRedirectHereString:
		body, err := expand.Literal(s.expandConfig(), r.Word.Value)
		if err != nil {
			return err
		}
		return s.setFdOrVar(r.Fd, r.FdVar, stringFile(body+"\n"))
	}
	return &redirectError{msg: "unknown redirection"}
}

// heredocFailed returns the error of the expansion of the body of a
// here-document. An error in it fails the command, and does not end the
// shell, as in bash. A syntax error in a command substitution in it
// abandons the complete command, as bash does when it parses that command.
func (s *Shell) heredocFailed(err error) error {
	var unclosed *expand.UnclosedSubstError
	if errors.As(err, &unclosed) {
		if !s.substSyntax(unclosed.Command) {
			return &redirectError{msg: err.Error()}
		}
		s.status = 1
		err = &discardError{status: 1}
	}
	var discard *discardError
	if errors.As(err, &discard) {
		return &redirectError{discard: discard}
	}
	return &redirectError{msg: err.Error()}
}

// fdOr returns the descriptor fd, or def when fd is nil.
func fdOr(fd *syntax.IoFd, def int) int {
	if fd == nil {
		return def
	}
	return int(*fd)
}

// stringFile returns an open file that reads s.
func stringFile(s string) *openFile {
	d := &docFile{r: strings.NewReader(s)}
	return newOpenFile(d, nil, nil, d)
}

// fdOfFile returns the descriptor that the redirection r changes.
func fdOfFile(r *syntax.IoRedirectFile) int {
	switch r.Kind {
	case syntax.IoFileRedirectKindRead, syntax.IoFileRedirectKindReadAndWrite, syntax.IoFileRedirectKindDuplicateInput:
		return fdOr(r.Fd, 0)
	}
	return fdOr(r.Fd, 1)
}

// fdVarBase is the lowest descriptor that a redirection with {name} gets,
// SHELL_FD_BASE of bash.
const fdVarBase = 10

// setFdOrVar makes the descriptor fd refer to f, or, with a name, a new
// descriptor that it then sets the variable name to.
func (s *Shell) setFdOrVar(fd *syntax.IoFd, name string, f *openFile) error {
	if name == "" {
		s.files.set(fdOr(fd, 0), f)
		return nil
	}
	n := s.files.lowFree(fdVarBase)
	if err := s.fdVarLimit(n, nil); err != nil {
		f.release()
		return err
	}
	s.files.set(n, f)
	return s.bindFdVar(name, n)
}

// fdVarValue returns the value of the variable of {name}, which can be an
// element of an array, as redir_varvalue of bash does.
func (s *Shell) fdVarValue(name string) (string, bool) {
	if base, index, ok := splitSubscript(name); ok {
		return s.element(base, index)
	}
	return s.Param(name)
}

// dupFdError prints the error of a duplication of a descriptor that
// failed with err, as bash prints it, with no line.
func (s *Shell) dupFdError(err error) {
	name := s.name
	if s.source != "" && !s.opts.interactive {
		name = s.source
	}
	_, _ = io.WriteString(s.files.writer(2), name+": redirection error: cannot duplicate fd: "+errText(err)+"\n")
}

// fdVarLimit fails as fcntl F_DUPFD of bash fails, when the new descriptor
// fd of a redirection with {name} is past the limit of open files that
// ulimit -n set. bash then prints two errors: the error of the duplication,
// with no line, and the error of the redirection, which names the target
// of r, or nothing for a here-document.
func (s *Shell) fdVarLimit(fd int, r *syntax.IoRedirectFile) error {
	l, ok := s.limits['n']
	if !ok || l.soft == infinity || uint64(fd) < l.soft {
		return nil
	}
	s.dupFdError(syscall.EINVAL)
	target := ""
	if r != nil {
		switch t := r.Target.(type) {
		case *syntax.IoFileRedirectTargetFilename:
			target = t.Word.Value
			if fields, err := expand.Fields(s.expandConfig(), t.Word.Value); err == nil && len(fields) == 1 {
				target = fields[0]
			}
		case *syntax.IoFileRedirectTargetDuplicate:
			target = t.Word.Value
		}
	}
	return &redirectError{msg: target + ": " + errText(syscall.EINVAL)}
}

// redirectFdVar applies a redirection with {name}, as do_redirection_internal
// of bash does with REDIR_VARASSIGN. {name}>&- and {name}<&- close the
// descriptor whose number the variable holds. Any other redirection goes to
// the lowest descriptor from 10 up that is not open, and sets the variable
// to its number.
func (s *Shell) redirectFdVar(r *syntax.IoRedirectFile) error {
	dup := r.Kind == syntax.IoFileRedirectKindDuplicateInput || r.Kind == syntax.IoFileRedirectKindDuplicateOutput
	if t, ok := r.Target.(*syntax.IoFileRedirectTargetDuplicate); ok && dup && t.Word.Value == "-" {
		v, ok := s.fdVarValue(r.FdVar)
		fd, err := strconv.Atoi(strings.TrimSpace(v))
		if !ok || err != nil || fd < 0 {
			return &redirectError{msg: r.FdVar + ": ambiguous redirect"}
		}
		s.files.close(fd)
		s.coprocFdClosed(fd)
		return nil
	}
	n := s.files.lowFree(fdVarBase)
	if err := s.fdVarLimit(n, r); err != nil {
		return err
	}
	if err := s.redirectFile(r, n); err != nil {
		return err
	}
	if s.files.get(n) == nil {
		// The redirection closed the descriptor, as {name}>&- does with a
		// word that expands to "-".
		return nil
	}
	return s.bindFdVar(r.FdVar, n)
}

// bindFdVar sets the variable name to fd, the new descriptor of a
// redirection with {name}. The descriptor stays open after the command,
// unless shopt varredir_close is on. When the variable cannot be set, the
// descriptor closes.
func (s *Shell) bindFdVar(name string, fd int) error {
	if err := s.assignVar(name, strconv.Itoa(fd), false); err != nil {
		s.files.close(fd)
		var ro *errReadonly
		var inv *errInvalidRef
		switch {
		case errors.As(err, &ro):
			s.errorf("%s", err.Error())
		case errors.As(err, &inv):
			s.errorf("%s%s", s.cmdPrefix(), err.Error())
		}
		return &redirectError{msg: name + ": cannot assign fd to variable"}
	}
	if !s.opts.shopt["varredir_close"] {
		s.keepFds = append(s.keepFds, fd)
	}
	return nil
}

// keepFdVars gives the table saved, which a command goes back to when it
// ends, each descriptor that a redirection with {name} of the command
// opened, so that it stays open after the command, as in bash.
func (s *Shell) keepFdVars(saved *fdTable) {
	for _, fd := range s.keepFds {
		if f := s.files.get(fd); f != nil && saved != s.files {
			saved.set(fd, f.hold())
		}
	}
	s.keepFds = nil
}

// redirectFile applies a redirection to or from a file or a descriptor, to
// the descriptor fd.
func (s *Shell) redirectFile(r *syntax.IoRedirectFile, fd int) error {
	switch target := r.Target.(type) {
	case *syntax.IoFileRedirectTargetFilename:
		name, err := s.redirectTarget(target.Word.Value)
		if err != nil {
			return err
		}
		var flag int
		clobber := false
		switch r.Kind {
		case syntax.IoFileRedirectKindRead:
			flag = vfs.O_RDONLY
		case syntax.IoFileRedirectKindWrite:
			flag, clobber = vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, true
		case syntax.IoFileRedirectKindClobber:
			flag = vfs.O_WRONLY | vfs.O_CREATE | vfs.O_TRUNC
		case syntax.IoFileRedirectKindAppend:
			flag = vfs.O_WRONLY | vfs.O_CREATE | vfs.O_APPEND
		case syntax.IoFileRedirectKindReadAndWrite:
			flag = vfs.O_RDWR | vfs.O_CREATE
		default:
			return &redirectError{msg: name + ": ambiguous redirect"}
		}
		if err := s.restrictedRedirect(name, flag); err != nil {
			return err
		}
		if err := s.openLimit(name, fd); err != nil {
			return err
		}
		f, err := s.open(name, flag, clobber)
		if err != nil {
			return err
		}
		s.files.set(fd, f)
		return nil
	case *syntax.IoFileRedirectTargetFd:
		return s.duplicate(fd, strconv.Itoa(int(target.Fd)), strconv.Itoa(int(target.Fd)), r)
	case *syntax.IoFileRedirectTargetDuplicate:
		// As for a file, the word must give one field. bash then names the
		// word as written, such as $fd.
		word, err := s.redirectTarget(target.Word.Value)
		if err != nil {
			return err
		}
		return s.duplicate(fd, word, target.Word.Value, r)
	case *syntax.IoFileRedirectTargetProcessSubstitution:
		// bash opens /dev/fd/N of the substitution, which is the end of its
		// pipe.
		end, err := s.procSubst(target.Kind, &target.Command)
		if err != nil {
			return err
		}
		s.files.set(fd, end)
		return nil
	}
	return &redirectError{msg: "unknown redirection"}
}

// openLimit returns the error of a redirection of fd that opens the file
// name, when ulimit -n of the shell leaves no descriptor for it, and nil
// otherwise. The shell keeps the limit as a field, and not in its process
// (D6), so it checks what the kernel checks for bash: open gives the
// lowest descriptor that is free, which must be below the limit, and the
// duplication to fd needs fd below it too.
func (s *Shell) openLimit(name string, fd int) error {
	l, ok := s.limits['n']
	if !ok || l.soft == infinity {
		return nil
	}
	if uint64(s.files.lowFree(0)) >= l.soft {
		return &redirectError{msg: name + ": Too many open files"}
	}
	if uint64(fd) >= l.soft {
		return &redirectError{msg: strconv.Itoa(fd) + ": Bad file descriptor"}
	}
	return nil
}

// duplicate applies fd>&word or fd<&word, after the expansion of word: "-"
// closes fd, a number duplicates it, and a number and "-" moves it. A word
// that is no number, with >& and no descriptor or descriptor 1, sends
// standard output and standard error to the file that it names, as in
// bash.
func (s *Shell) duplicate(fd int, word, raw string, r *syntax.IoRedirectFile) error {
	if word == "-" {
		s.files.close(fd)
		s.coprocFdClosed(fd)
		return nil
	}
	num, move := strings.CutSuffix(word, "-")
	n, err := strconv.Atoi(num)
	if err != nil && allDigits(num) {
		// bash takes a word of digits as a descriptor, one too large for
		// an int too, which then is not valid.
		return s.badDup(fd, num, raw, r, move)
	}
	if err != nil || n < 0 || num == "" || num[0] == '+' {
		if r.Kind == syntax.IoFileRedirectKindDuplicateOutput && (r.Fd == nil || int(*r.Fd) == 1) && r.FdVar == "" {
			if err := s.restrictedRedirect(word, vfs.O_WRONLY); err != nil {
				return err
			}
			f, err := s.open(word, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, true)
			if err != nil {
				return err
			}
			s.files.set(1, f)
			s.files.set(2, f.hold())
			return nil
		}
		if r.FdVar != "" {
			// bash names the variable of {name}.
			word = r.FdVar
		}
		return &redirectError{msg: word + ": ambiguous redirect"}
	}
	if err := s.files.dup(fd, n); err != nil {
		return s.badDup(fd, num, raw, r, move)
	}
	if move && n != fd {
		s.files.close(n)
		s.coprocFdClosed(n)
	}
	return nil
}

// badDup returns the error of a duplication of a descriptor that is not
// open. A move first prints the error of the duplication, as in bash.
func (s *Shell) badDup(fd int, num, raw string, r *syntax.IoRedirectFile, move bool) error {
	if move {
		s.dupFdError(syscall.EBADF)
	}
	return &redirectError{msg: badDupName(fd, num, raw, r) + ": Bad file descriptor"}
}

// redirectTarget expands the word of the target of a redirection. It must
// give one field. A shell in the POSIX mode that is not interactive
// expands no pattern in it, as bash does.
func (s *Shell) redirectTarget(word string) (string, error) {
	cfg := s.expandConfig()
	if s.opts.on("posix") && !s.opts.interactive {
		cfg.NoGlob = true
	}
	fields, err := expand.Fields(cfg, word)
	if err != nil {
		return "", err
	}
	if len(fields) != 1 {
		return "", &redirectError{msg: word + ": ambiguous redirect"}
	}
	return fields[0], nil
}

// createFile opens the named file in fsys with flag, as vfs.OpenFile does,
// and gives a file that it creates the mode perm. The kernel also clears the
// bits of the umask of the process of hail in a new file. The umask of the
// shell can keep a bit that the umask of the process clears, as after umask
// 0002 in a process with the umask 0022. Then createFile opens the file with
// O_EXCL first, to learn whether it creates the file, and sets the mode of a
// new file to perm.
func (s *Shell) createFile(fsys fs.FS, name string, flag int, perm fs.FileMode) (vfs.File, error) {
	if flag&vfs.O_CREATE == 0 || perm&s.procUmask == 0 {
		return vfs.OpenFile(fsys, name, flag, perm)
	}
	f, err := vfs.OpenFile(fsys, name, flag|vfs.O_EXCL, perm)
	if err == nil {
		if c, ok := f.(interface{ Chmod(fs.FileMode) error }); ok {
			// A file system that keeps no mode, such as vfat, refuses the
			// change, and the file keeps the mode that the kernel gave it.
			_ = c.Chmod(perm)
		}
		return f, nil
	}
	if flag&vfs.O_EXCL != 0 || !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	return vfs.OpenFile(fsys, name, flag, perm)
}

// open opens the file name for a redirection, with the flags of vfs. A new
// file gets the mode 0666 without the bits of the umask of the shell (D7).
// With clobber and noclobber on, open fails on a regular file that exists.
//
// The names /dev/stdin, /dev/stdout, /dev/stderr and /dev/fd/N name the
// descriptors of the shell, as in bash, and not those of hail.
func (s *Shell) open(name string, flag int, clobber bool) (*openFile, error) {
	if fd, ok := devFd(name); ok {
		f := s.files.get(fd)
		if f == nil {
			return nil, &redirectError{msg: name + ": Bad file descriptor"}
		}
		return f.hold(), nil
	}
	fsys, n, err := s.resolve(name)
	if err != nil {
		return nil, &redirectError{msg: name + ": " + errText(err)}
	}
	if clobber && s.opts.on("noclobber") {
		if info, err := fs.Stat(fsys, n); err == nil && info.Mode().IsRegular() {
			return nil, &redirectError{msg: name + ": cannot overwrite existing file"}
		}
	}
	f, err := s.createFile(fsys, n, flag, 0o666&^s.umask)
	if err != nil {
		return nil, &redirectError{msg: name + ": " + errText(openError(err))}
	}
	read := flag&(vfs.O_WRONLY|vfs.O_RDWR) != vfs.O_WRONLY
	write := flag&(vfs.O_WRONLY|vfs.O_RDWR) != 0
	switch f := f.(type) {
	case *os.File:
		return fileOf(f, read, write), nil
	case *vfs.TTY:
		return ttyFile(f), nil
	}
	of := newOpenFile(nil, nil, nil, f)
	if read {
		of.r = f
	}
	if write {
		of.w = io.Writer(f)
	}
	return of, nil
}

// openError returns the error of an open, as the C library names it. A
// directory opened to write fails with EISDIR.
func openError(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// devFd returns the descriptor that the special name of a file names, such
// as 1 for /dev/stdout.
func devFd(name string) (int, bool) {
	switch name {
	case "/dev/stdin":
		return 0, true
	case "/dev/stdout":
		return 1, true
	case "/dev/stderr":
		return 2, true
	}
	if rest, ok := strings.CutPrefix(name, "/dev/fd/"); ok {
		if n, err := strconv.Atoi(rest); err == nil && n >= 0 {
			return n, true
		}
	}
	return 0, false
}

// allDigits reports whether s is one or more digits, as all_digits of bash
// decides.
func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
