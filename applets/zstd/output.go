package zstd

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// This file holds the output of zstd.

// output is one output. It counts the bytes, and remembers an error of a
// write.
type output struct {
	name string
	f    io.WriteCloser
	w    *bufio.Writer
	n    int64
	err  error
	// regular is true when the output is a regular file that zstd made.
	regular bool
	// done is that of [applet.Invocation.OpenUnfinished].
	done func()
}

func (o *output) Write(b []byte) (int, error) {
	n, err := o.w.Write(b)
	o.n += int64(n)
	if err != nil {
		o.err = err
	}
	return n, err
}

// close writes the last data and closes the file.
func (o *output) close() error {
	err := o.w.Flush()
	if cerr := o.f.Close(); err == nil {
		err = cerr
	}
	return err
}

// nopCloser gives a writer a Close that does nothing.
type nopCloser struct {
	io.Writer
}

func (nopCloser) Close() error { return nil }

// newOutput returns an output of the name name to f.
func newOutput(name string, f io.WriteCloser) *output {
	return &output{name: name, f: f, w: bufio.NewWriterSize(f, 64<<10), done: func() {}}
}

// openOutput makes the file name to write. in is the information of the
// input, or nil. ok is false after a message.
func (p *prog) openOutput(name string, in fs.FileInfo) (o *output, ok bool) {
	if p.o.op == opTest {
		return newOutput(name, nopCloser{io.Discard}), true
	}
	if name == stdoutName {
		return newOutput(name, nopCloser{p.inv.Stdout}), true
	}
	now, err := p.inv.Stat(name)
	exists := err == nil
	if exists && in != nil && vfs.SameFile(in, now) {
		p.log(showErrors, "zstd: Refusing to open an output file which will overwrite the input file \n")
		return nil, false
	}
	dangling := false
	if !exists {
		// A write through such a link makes the file that it names.
		l, err := p.inv.Lstat(name)
		dangling = err == nil && l.Mode()&fs.ModeSymlink != 0
	}
	if exists && now.Mode().IsRegular() || dangling {
		if !p.o.force {
			if p.show <= showErrors {
				p.log(showErrors, "zstd: %s already exists; not overwritten  \n", name)
				return nil, false
			}
			fmt.Fprintf(p.inv.Stderr, "zstd: %s already exists; ", name)
			if !p.confirm("overwrite (y/n) ? ", "Not overwritten  \n") {
				return nil, false
			}
		}
		// The new file is not a link, and takes no mode of the old one.
		if err := p.removeInput(name); err == nil {
			exists = false
		}
	}
	flag := vfs.O_WRONLY | vfs.O_CREATE | vfs.O_EXCL
	switch {
	case exists && !now.Mode().IsRegular():
		flag = vfs.O_WRONLY
	case exists:
		flag = vfs.O_WRONLY | vfs.O_TRUNC
	}
	// Nobody else reads the output before it has the mode of the input.
	perm := fs.FileMode(0o666)
	if in != nil && in.Mode().IsRegular() {
		perm = 0o600
	}
	// zstd removes the output after SIGINT, and leaves it after SIGTERM and
	// SIGHUP.
	f, done, err := p.inv.OpenUnfinished(name, flag, perm, syscall.SIGINT)
	if err != nil {
		p.log(showErrors, "zstd: %s: %s\n", name, applet.ErrorText(err))
		return nil, false
	}
	o = newOutput(name, f)
	o.done = done
	if info, err := f.Stat(); err == nil {
		o.regular = info.Mode().IsRegular()
	}
	return o, true
}

// broken returns the error err of a write when the applet must end by it,
// as SIGPIPE and the end of the context do, or nil.
func (p *prog) broken(err error) error {
	if cerr := p.ctx.Err(); cerr != nil {
		return cerr
	}
	if applet.IsPipe(err) && !p.inv.PipeIgnored {
		return err
	}
	return nil
}

// finish closes the output o of the input with the information in, or nil,
// and gives it the mode, the owner and the times of the input. It removes
// the output when ok is false or err is not nil. It returns the new values
// of both.
func (p *prog) finish(o *output, in fs.FileInfo, ok bool, err error) (bool, error) {
	defer o.done()
	if cerr := o.close(); cerr != nil && err == nil {
		if err = p.broken(cerr); err == nil {
			p.log(showErrors, "zstd: %s: %s \n", o.name, applet.ErrorText(cerr))
		}
		ok = false
	}
	if !o.regular {
		return ok, err
	}
	if !ok || err != nil {
		_ = p.removeInput(o.name)
		return ok, err
	}
	if in != nil && in.Mode().IsRegular() {
		p.setMeta(o.name, in)
	}
	return ok, err
}

// setMeta copies the group, the mode, the owner and the times of info to the
// file name, in that order. zstd does not report a failure.
func (p *prog) setMeta(name string, info fs.FileInfo) {
	fsys, rel, err := p.inv.Resolve(name)
	if err != nil {
		return
	}
	st, ok := vfs.StatOf(info)
	if ok {
		_ = vfs.Chown(fsys, rel, -1, st.GID)
	}
	_ = vfs.Chmod(fsys, rel, info.Mode().Perm())
	atime := info.ModTime()
	if ok {
		_ = vfs.Chown(fsys, rel, st.UID, -1)
		if !st.Atime.IsZero() {
			atime = st.Atime
		}
	}
	_ = vfs.Chtimes(fsys, rel, atime, info.ModTime(), true)
}

// writeError reports the error of a write of a block.
func (p *prog) writeError(err error) error {
	if berr := p.broken(err); berr != nil {
		return berr
	}
	return p.fail(70, "Write error : cannot write block : %s", applet.ErrorText(err))
}

// readError reports the error of a read of an input.
func (p *prog) readError() error {
	if cerr := p.ctx.Err(); cerr != nil {
		return cerr
	}
	return p.fail(37, "Read error")
}

// isEnd reports whether err says that the input ended too early.
func isEnd(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}
