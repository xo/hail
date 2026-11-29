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

	"github.com/xo/hail/expand"
	"github.com/xo/hail/syntax"
	"github.com/xo/hail/vfs"
)

// redirectError is the error of a redirection that failed. msg is the text
// that the shell prints after its prefix.
type redirectError struct {
	msg string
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
		return s.redirectFile(r)
	case *syntax.IoRedirectOutputAndError:
		name, err := s.redirectTarget(r.Target.Value)
		if err != nil {
			return err
		}
		flag := vfs.O_WRONLY | vfs.O_CREATE | vfs.O_TRUNC
		if r.Append {
			flag = vfs.O_WRONLY | vfs.O_CREATE | vfs.O_APPEND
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
				// An error in the body of a here-document fails the command,
				// and does not end the shell, as in bash.
				return &redirectError{msg: err.Error()}
			}
		}
		s.files.set(fdOr(r.Fd, 0), stringFile(body))
		return nil
	case *syntax.IoRedirectHereString:
		body, err := expand.Literal(s.expandConfig(), r.Word.Value)
		if err != nil {
			return err
		}
		s.files.set(fdOr(r.Fd, 0), stringFile(body+"\n"))
		return nil
	}
	return &redirectError{msg: "unknown redirection"}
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
	return newOpenFile(strings.NewReader(s), nil, nil, nil)
}

// redirectFile applies a redirection to or from a file or a descriptor.
func (s *Shell) redirectFile(r *syntax.IoRedirectFile) error {
	var fd int
	switch r.Kind {
	case syntax.IoFileRedirectKindRead, syntax.IoFileRedirectKindReadAndWrite, syntax.IoFileRedirectKindDuplicateInput:
		fd = fdOr(r.Fd, 0)
	default:
		fd = fdOr(r.Fd, 1)
	}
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
		f, err := s.open(name, flag, clobber)
		if err != nil {
			return err
		}
		s.files.set(fd, f)
		return nil
	case *syntax.IoFileRedirectTargetFd:
		return s.duplicate(fd, strconv.Itoa(int(target.Fd)), r)
	case *syntax.IoFileRedirectTargetDuplicate:
		// As for a file, the word must give one field. bash then names the
		// word as written, such as $fd.
		word, err := s.redirectTarget(target.Word.Value)
		if err != nil {
			return err
		}
		return s.duplicate(fd, word, r)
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

// duplicate applies fd>&word or fd<&word, after the expansion of word: "-"
// closes fd, a number duplicates it, and a number and "-" moves it. A word
// that is no number, with >& and no descriptor, sends standard output and
// standard error to the file that it names.
func (s *Shell) duplicate(fd int, word string, r *syntax.IoRedirectFile) error {
	if word == "-" {
		s.files.close(fd)
		return nil
	}
	num, move := strings.CutSuffix(word, "-")
	n, err := strconv.Atoi(num)
	if err != nil || n < 0 || num == "" || num[0] == '+' {
		if r.Kind == syntax.IoFileRedirectKindDuplicateOutput && r.Fd == nil {
			f, err := s.open(word, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, true)
			if err != nil {
				return err
			}
			s.files.set(1, f)
			s.files.set(2, f.hold())
			return nil
		}
		return &redirectError{msg: word + ": ambiguous redirect"}
	}
	if err := s.files.dup(fd, n); err != nil {
		return &redirectError{msg: num + ": Bad file descriptor"}
	}
	if move && n != fd {
		s.files.close(n)
	}
	return nil
}

// redirectTarget expands the word of the target of a redirection. It must
// give one field.
func (s *Shell) redirectTarget(word string) (string, error) {
	fields, err := expand.Fields(s.expandConfig(), word)
	if err != nil {
		return "", err
	}
	if len(fields) != 1 {
		return "", &redirectError{msg: word + ": ambiguous redirect"}
	}
	return fields[0], nil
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
	f, err := vfs.OpenFile(fsys, n, flag, 0o666&^s.umask)
	if err != nil {
		return nil, &redirectError{msg: name + ": " + errText(openError(err))}
	}
	read := flag&(vfs.O_WRONLY|vfs.O_RDWR) != vfs.O_WRONLY
	write := flag&(vfs.O_WRONLY|vfs.O_RDWR) != 0
	if osf, ok := f.(*os.File); ok {
		return fileOf(osf, read, write), nil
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
