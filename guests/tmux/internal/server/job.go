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
	"io"
	"os"
	"slices"
	"syscall"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/environ"
	"github.com/xo/hail/guests/tmux/internal/pty"
)

// errNoShell is for a system without a shell that reads a command as sh does
// (D110).
var errNoShell = errors.New("no sh is on PATH to run the command")

type jobFlags uint8

const (
	// jobNoWait is for a job that does not keep the server alive.
	jobNoWait jobFlags = 1 << iota
	// jobKeepWrite keeps the input of the job open when all is written.
	jobKeepWrite
	// jobTerminal runs the job in a terminal.
	jobTerminal
	// jobDefaultShell uses the shell of the options.
	jobDefaultShell
	// jobStderr takes the standard error too.
	jobStderr
)

// jobConfig says what a job runs. It has a command line or arguments.
type jobConfig struct {
	command string
	args    []string
	environ *environ.Env
	// session can be nil.
	session *session
	cwd     string
	flags   jobFlags
	size    pty.Size

	// Each function can be nil. updated runs when the output grew, completed
	// at the end of the program and its output, and freed when the job ends in
	// any way.
	updated, completed, freed func(*job)
}

// job is a program that runs beside the server.
type job struct {
	jobConfig
	srv *server

	terminal *pty.Terminal // with jobTerminal
	process  *os.Process   // without it
	pid      int
	in, out  *os.File
	reader   *source
	writer   *stream

	// output is what the program wrote and nobody took.
	output []byte
	status pty.Status
	// dead is set when the program ended, and closed at the end of its output.
	dead, closed, freeing bool
}

// startJob starts a program.
func (s *server) startJob(c jobConfig) (*job, error) {
	j := &job{jobConfig: c, srv: s}
	env := s.environFor(c.session, !s.configured.done)
	if c.environ != nil {
		c.environ.CopyTo(env)
	}
	shell := s.systemShell()
	if c.flags&jobDefaultShell != 0 {
		o := s.sessionOptions
		if c.session != nil {
			o = c.session.options
		}
		shell = s.shell(o)
	}
	cwd := c.cwd
	if cwd != "" {
		cwd = s.usableDir(cwd)
		env.Set("PWD", 0, cwd)
	}
	p := pty.Command{Dir: cwd, Size: c.size}
	if len(c.args) == 0 {
		if shell = s.commandShell(shell); shell == "" {
			return nil, errNoShell
		}
		if c.flags&jobDefaultShell != 0 {
			env.Set("SHELL", 0, shell)
		}
		p.Path, p.Args = shell, append([]string{shellName(shell, false)}, shellArgs(c.command)...)
	} else {
		p.Path, p.Args = lookPath(c.args[0], cwd, env), slices.Clone(c.args)
		j.command = cmdlang.JoinVector(c.args)
	}
	p.Env = env.Environ()
	var err error
	if c.flags&jobTerminal != 0 {
		err = j.startTerminal(p, len(c.args) > 0)
	} else {
		err = j.start(p)
	}
	if err != nil {
		return nil, err
	}
	s.jobs = slices.Insert(s.jobs, 0, j)
	s.log.Printf("run job %d: %s", j.pid, j.command)
	return j, nil
}

func (j *job) startTerminal(p pty.Command, search bool) error {
	t, err := j.srv.startTerminal(p, search)
	if err != nil {
		return err
	}
	j.terminal, j.pid = t, t.PID()
	j.connect(t, t, t.Wait)
	return nil
}

// start starts the program with a pipe for its input and one for its output.
func (j *job) start(p pty.Command) error {
	in, childIn, err := reversedPipe()
	if err != nil {
		return err
	}
	defer func() { _ = childIn.Close() }()
	out, childOut, err := os.Pipe()
	if err != nil {
		_ = in.Close()
		return fmt.Errorf("making a pipe: %w", err)
	}
	defer func() { _ = childOut.Close() }()
	stderr := childOut
	if j.flags&jobStderr == 0 {
		null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
		if err != nil {
			_, _ = in.Close(), out.Close()
			return fmt.Errorf("opening a file: %w", err)
		}
		defer func() { _ = null.Close() }()
		stderr = null
	}
	attr := &os.ProcAttr{Dir: p.Dir, Env: p.Env, Files: []*os.File{childIn, childOut, stderr}, Sys: jobAttributes()}
	j.process, err = os.StartProcess(p.Path, p.Args, attr)
	if errors.Is(err, syscall.ENOEXEC) {
		// execvp runs a script without a first line that names its shell.
		sh := j.srv.systemShell()
		j.process, err = os.StartProcess(sh, append([]string{shellName(sh, false), p.Path}, p.Args[1:]...), attr)
	}
	if err != nil {
		// In C tmux the child ends with the status 1.
		j.srv.log.Printf("starting %s: %v", p.Path, err)
		sh := j.srv.systemShell()
		j.process, err = os.StartProcess(sh, append([]string{shellName(sh, false)}, shellArgs("exit 1")...), attr)
	}
	if err != nil {
		_, _ = in.Close(), out.Close()
		return fmt.Errorf("starting %s: %w", p.Path, err)
	}
	j.in, j.out, j.pid = in, out, j.process.Pid
	process := j.process
	j.connect(in, out, func() (pty.Status, error) { return pty.Wait(process) })
	return nil
}

func reversedPipe() (w, r *os.File, err error) {
	r, w, err = os.Pipe()
	if err != nil {
		return nil, nil, fmt.Errorf("making a pipe: %w", err)
	}
	return w, r, nil
}

// connect reads the output of the program and waits for its end.
func (j *job) connect(in io.Writer, out io.Reader, wait func() (pty.Status, error)) {
	s := j.srv
	j.writer = s.newStream(in, j.written, func(error) { j.outputEnded() })
	j.reader = s.newSource(out, func(b []byte) {
		j.output = append(j.output, b...)
		if j.updated != nil {
			j.updated(j)
		}
		j.reader.resume()
	}, func(error) { j.outputEnded() })
	// A caller that writes nothing does not need the input either.
	s.after(0, func() {
		if j.writer.pending() == 0 {
			j.written()
		}
	})
	go func() {
		status, err := wait()
		s.post(func() {
			if err != nil {
				s.log.Printf("waiting for a job: %v", err)
			}
			j.ended(status)
		})
	}()
}

// written closes the input after the last byte.
func (j *job) written() {
	if j.flags&(jobKeepWrite|jobTerminal) == 0 && j.in != nil {
		j.closeInput()
	}
}

func (j *job) closeInput() {
	j.writer.close()
	if j.in != nil {
		_ = j.in.Close()
		j.in = nil
	}
}

func (j *job) outputEnded() {
	if j.freeing || j.closed {
		return
	}
	if j.dead {
		j.complete()
		return
	}
	j.reader.close()
	j.closed = true
}

func (j *job) ended(status pty.Status) {
	j.dead, j.status = true, status
	if j.freeing {
		return
	}
	j.srv.log.Printf("job %d ended: %v", j.pid, status)
	if j.closed {
		j.complete()
	}
}

func (j *job) complete() {
	if j.completed != nil {
		j.completed(j)
	}
	j.free()
}

// takeOutput returns the output and forgets it.
func (j *job) takeOutput() []byte {
	b := j.output
	j.output = nil
	return b
}

// free ends the job. A program that runs gets SIGTERM.
func (j *job) free() {
	if j == nil || j.freeing {
		return
	}
	j.freeing = true
	s := j.srv
	s.jobs = slices.DeleteFunc(slices.Clone(s.jobs), func(o *job) bool { return o == j })
	if j.freed != nil {
		j.freed(j)
	}
	j.kill()
	j.reader.close()
	j.closeInput()
	if j.out != nil {
		_ = j.out.Close()
	}
	if j.terminal != nil {
		_ = j.terminal.Close()
	}
}

func (j *job) kill() {
	if !j.dead {
		terminate(j.pid)
	}
}

// jobsRun reports whether a job keeps the server alive.
func (s *server) jobsRun() bool {
	return slices.ContainsFunc(s.jobs, func(j *job) bool { return j.flags&jobNoWait == 0 && !j.dead && !j.closed })
}

// printJobs shows the jobs, the newest first, after an empty line when blank is
// set. The status is the number of wait. fd is always -1, because C tmux shows
// the number of a file there and a job here can have two files.
func (it *item) printJobs(blank bool) {
	for n, j := range it.srv.jobs {
		if blank {
			it.printf("%s", "")
			blank = false
		}
		it.printf("Job %d: %s [fd=-1, pid=%d, status=%d]", n, j.command, j.pid, int(j.status.Code)<<8|j.status.Signal)
	}
}
