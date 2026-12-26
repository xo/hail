//go:build unix && !wasip2

/*
 * Copyright (c) 2007 Nicholas Marriott <nicholas.marriott@gmail.com>
 *
 * Permission to use, copy, modify, and distribute this software for any
 * purpose with or without fee is hereby granted, provided that the above
 * copyright notice and this permission notice appear in all copies.
 *
 * THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
 * WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
 * MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
 * ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
 * WHATSOEVER RESULTING FROM LOSS OF MIND, USE, DATA OR PROFITS, WHETHER
 * IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING
 * OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
 */

package server

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/xo/hail/guests/tmux/internal/environ"
	"github.com/xo/hail/guests/tmux/internal/utempter"
)

const rootDir = "/"

// listenUnix makes the socket. A file that is there already goes away. The
// client holds a lock, so no other server uses it.
func listenUnix(path string, private bool) (*net.UnixListener, error) {
	_ = os.Remove(path)
	mask := unix.S_IXUSR | unix.S_IRWXG | unix.S_IRWXO
	if private {
		// Only the user can enter the folder of this socket.
		mask = unix.S_IXUSR | unix.S_IXGRP | unix.S_IRWXO
	}
	old := unix.Umask(mask)
	defer unix.Umask(old)
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("making the socket: %w", err)
	}
	// C tmux leaves the socket behind.
	l.SetUnlinkOnClose(false)
	return l, nil
}

func markSocket(path string, attached bool) {
	st, err := os.Stat(path)
	if err != nil {
		return
	}
	mode := st.Mode().Perm()
	if attached {
		mode |= mode & 0o444 >> 2
	} else {
		mode &^= 0o111
	}
	_ = os.Chmod(path, mode)
}

// catchSignals handles the signals of the server. It returns a function that
// ends this. A program that the server starts gets the default handlers, which
// is why the server ignores no signal in the usual way.
func (s *server) catchSignals() func() {
	ch := make(chan os.Signal, 16)
	signal.Notify(ch, unix.SIGINT, unix.SIGTERM, unix.SIGUSR1, unix.SIGUSR2, unix.SIGHUP, unix.SIGQUIT, unix.SIGCONT,
		unix.SIGWINCH, unix.SIGTSTP, unix.SIGTTIN, unix.SIGTTOU, unix.SIGPIPE)
	go func() {
		for sig := range ch {
			s.post(func() { s.signal(sig) })
		}
	}()
	return func() {
		signal.Stop(ch)
		close(ch)
	}
}

func (s *server) signal(sig os.Signal) {
	s.log.Printf("signal: %v", sig)
	switch sig {
	case unix.SIGINT, unix.SIGTERM:
		s.shutDown()
	case unix.SIGUSR1:
		s.recreateSocket()
	case unix.SIGUSR2:
		s.log.Toggle("server")
	}
}

func terminate(pid int) { _ = unix.Kill(pid, unix.SIGTERM) }

func (s *server) systemShell() string { return "/bin/sh" }

// commandShell returns the shell that runs a command line for a user whose
// shell this is.
func (s *server) commandShell(shell string) string { return shell }

// programName returns the name of a program without its folder.
func programName(path string) string { return filepath.Base(path) }

// jobAttributes returns how a job starts.
func jobAttributes() *syscall.SysProcAttr { return nil }

func ownUser() int { return os.Getuid() }

func canEnter(dir string) bool {
	st, err := os.Stat(dir)
	return err == nil && st.IsDir() && unix.Access(dir, unix.X_OK) == nil
}

func isExecutable(path string) bool { return unix.Access(path, unix.X_OK) == nil }

// lookPath returns the path of a program as execvp finds it. When there is none
// it returns the name.
func lookPath(name, dir string, env *environ.Env) string {
	if name == "" || strings.Contains(name, "/") {
		return name
	}
	path, _ := env.Find("PATH")
	for d := range strings.SplitSeq(path.Value, ":") {
		file := filepath.Join(d, name)
		if !filepath.IsAbs(file) {
			file = filepath.Join(dir, file)
		}
		if st, err := os.Stat(file); err == nil && !st.IsDir() && isExecutable(file) {
			return file
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			continue
		}
	}
	return filepath.Join(dir, name)
}

// addUtmp puts the pane in the list of the users who are logged in (D112).
func (p *pane) addUtmp() {
	s := p.srv()
	if p.terminal == nil || p.flags&(paneEmpty|paneExited|paneUtmp) != 0 || !s.options.Flag("utmp") {
		return
	}
	if err := utempter.Add(p.terminal.File(), fmt.Sprintf("tmux(%d).%%%d", os.Getpid(), p.id)); err != nil {
		if !errors.Is(err, utempter.ErrMissing) {
			p.logf("adding to utmp: %v", err)
		}
		return
	}
	p.flags |= paneUtmp
}

func (p *pane) removeUtmp() {
	if p.flags&paneUtmp == 0 {
		return
	}
	p.flags &^= paneUtmp
	if err := utempter.Remove(p.terminal.File()); err != nil {
		p.logf("removing from utmp: %v", err)
	}
}
