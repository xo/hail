//go:build unix && !wasip2

package interp

import (
	"errors"
	"io/fs"
	"strconv"
	"syscall"
	"time"

	"github.com/xo/hail/syntax"
	"github.com/xo/hail/vfs"
)

// procSubstFifo starts a process substitution that is a word of a simple
// command through a named pipe in the temporary directory, as bash does
// where /dev/fd names only the standard descriptors. It returns the path of
// the pipe, such as /tmp/sh-np.123456.
//
// The job opens the pipe itself, and waits there until the command opens
// the other end. A descriptor of fds holds the pipe until the command
// ends. Then fifoEnd lets a job that still waits go on, and removes the
// pipe. The job becomes $!, as in bash.
func (s *Shell) procSubstFifo(item *syntax.CommandPrefixOrSuffixItemProcessSubstitution, fds *[]procFd) (string, error) {
	s.reapCoprocs()
	fd, err := s.procSubstFd(*fds)
	if err != nil {
		return "", err
	}
	path, err := s.makeFifo()
	if err != nil {
		s.errorf("cannot make FIFO for process substitution: %s", errText(err))
		s.status = 1
		return "", &discardError{status: 1}
	}
	read := item.Kind == syntax.ProcessSubstitutionKindRead
	sub := s.subshell()
	// A process substitution resets the traps of signals that it inherits,
	// as in procSubst.
	for n, t := range sub.traps {
		if n > trapExit && n < trapDebug && t.inherited && t.action != "" {
			delete(sub.traps, n)
		}
	}
	sub.loopDepth = s.loopDepth
	end := &fifoEnd{sh: s, path: path, read: read, opened: make(chan struct{})}
	run := func() error {
		// <(command) writes the pipe, and >(command) reads it.
		flag, std := vfs.O_WRONLY, 1
		if !read {
			flag, std = vfs.O_RDONLY, 0
		}
		f, err := sub.open(path, flag, false)
		close(end.opened)
		if err != nil {
			return sub.redirectFailed(err)
		}
		sub.files.set(std, f)
		return sub.runList(&item.Command.List)
	}
	j := newJob(jobProcSubst, "")
	if err := s.startJob(sub, j, false, run); err != nil {
		close(end.opened)
		_ = end.Close()
		return "", err
	}
	s.bgPid = j.pid
	*fds = append(*fds, procFd{fd: fd, end: newOpenFile(nil, nil, nil, end)})
	return path, nil
}

// makeFifo makes a named pipe in the temporary directory that only the
// user can open, and returns its path.
func (s *Shell) makeFifo() (string, error) {
	dir := s.tempDir()
	var last error
	for try := range 100 {
		name := s.joinDir(dir, "sh-np") + "." + strconv.Itoa(s.pid) + strconv.FormatInt(time.Now().UnixNano()%1000000+int64(try), 10)
		fsys, n, err := s.resolve(name)
		if err != nil {
			return "", err
		}
		if err = vfs.Mkfifo(fsys, n, 0o600); err == nil {
			return name, nil
		}
		last = err
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	return "", last
}

// fifoEnd is the named pipe of a process substitution, which a descriptor
// of the command holds until the command ends.
type fifoEnd struct {
	sh   *Shell
	path string
	// read is true for <(command), whose job writes the pipe.
	read bool
	// opened is closed when the open of the job returns.
	opened chan struct{}
}

// Close lets the job go on when it still waits in its open of the pipe,
// because the command never opened it, and removes the pipe. It opens the
// other end of the pipe without waiting, and closes it at once, until the
// open of the job returns. A job that writes then gets SIGPIPE, as no
// process reads, and a job that reads gets the end of the data. This
// gives up after a second.
func (e *fifoEnd) Close() error {
	flag := vfs.O_RDONLY
	if !e.read {
		flag = vfs.O_WRONLY
	}
	fsys, n, err := e.sh.resolve(e.path)
	if err == nil {
		stop := time.After(time.Second)
	wait:
		for {
			if f, err := vfs.OpenFile(fsys, n, flag|syscall.O_NONBLOCK, 0); err == nil {
				_ = f.Close()
			}
			select {
			case <-e.opened:
				break wait
			case <-stop:
				break wait
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	e.sh.removeFile(e.path)
	return nil
}
