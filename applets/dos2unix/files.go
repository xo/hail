package dos2unix

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"path"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// oldFile converts the file name in place.
func (c *cmd) oldFile(name string) {
	fi, err := c.inv.Lstat(name)
	if err != nil {
		c.warn("%s: %s", name, applet.ErrorText(err))
		c.warn("Skipping %s, not a regular file.", name)
		c.fail(err)
		return
	}
	target := name
	if fi.Mode()&fs.ModeSymlink != 0 {
		if c.o.link == linkSkip {
			c.warn("Skipping symbolic link %s.", name)
			return
		}
		tfi, err := c.inv.Stat(name)
		if err != nil {
			c.warn("%s: %s", name, applet.ErrorText(err))
			c.warn("Skipping symbolic link %s, target is not a regular file.", name)
			c.fail(err)
			return
		}
		if !tfi.Mode().IsRegular() {
			c.warn("Skipping symbolic link %s, target is not a regular file.", name)
			return
		}
		if c.o.link == linkFollow {
			if target, err = c.resolve(name); err != nil {
				c.warn("problems resolving symbolic link '%s'", name)
				c.raw("          %s\n", applet.ErrorText(err))
				c.fail(err)
				return
			}
		}
		fi = tfi
	} else if !fi.Mode().IsRegular() {
		c.warn("Skipping %s, not a regular file.", name)
		return
	}
	c.rewrite(name, target, "", fi, true)
}

// newFile converts the file in into the file out.
func (c *cmd) newFile(in, out string) {
	fi, err := c.inv.Stat(in)
	if err != nil {
		c.warn("%s: %s", in, applet.ErrorText(err))
		c.warn("Skipping %s, not a regular file.", in)
		c.fail(err)
		return
	}
	if !fi.Mode().IsRegular() {
		c.warn("Skipping %s, not a regular file.", in)
		return
	}
	target := out
	if ofi, err := c.inv.Lstat(out); err == nil && ofi.Mode()&fs.ModeSymlink != 0 {
		switch c.o.link {
		case linkSkip:
			c.warn("Skipping %s, output file %s is a symbolic link.", in, out)
			return
		case linkFollow:
			if tfi, err := c.inv.Stat(out); err == nil && !tfi.Mode().IsRegular() {
				c.warn("Skipping %s, target of symbolic link %s is not a regular file.", in, out)
				return
			}
			if target, err = c.resolve(out); err != nil {
				c.warn("problems resolving symbolic link '%s'", out)
				c.raw("          %s\n", applet.ErrorText(err))
				c.fail(err)
				return
			}
		}
	}
	c.rewrite(in, target, out, fi, false)
}

// resolve returns the path of the file that the symbolic link name points
// to, after each link on the way.
func (c *cmd) resolve(name string) (string, error) {
	p := name
	for range 40 {
		fi, err := c.inv.Lstat(p)
		if err != nil {
			return "", err
		}
		if fi.Mode()&fs.ModeSymlink == 0 {
			return p, nil
		}
		fsys, rel, err := c.inv.Resolve(p)
		if err != nil {
			return "", err
		}
		link, err := fs.ReadLink(fsys, rel)
		if err != nil {
			return "", err
		}
		if !path.IsAbs(link) {
			link = path.Join(path.Dir(p), link)
		}
		p = link
	}
	return "", &fs.PathError{Op: "readlink", Path: name, Err: syscall.ELOOP}
}

// raw writes a line of a message that has no name before it, unless -q
// is given.
func (c *cmd) raw(format string, args ...any) {
	if !c.o.quiet {
		_, _ = fmt.Fprintf(c.inv.Stderr, format, args...)
	}
}

// problems writes the last line of the messages of a file that failed.
// out is the name of the output file in new-file mode, or "".
func (c *cmd) problems(in, out string) {
	if out != "" {
		c.warn("problems converting file %s to file %s", in, out)
	} else {
		c.warn("problems converting file %s", in)
	}
}

// rewrite converts the file in into the file target, through a temporary
// file in the folder of target. fi describes in. out is the name of the
// output file in new-file mode, as the user wrote it, or "". old is true
// in old-file mode, where the owner of the file is kept.
func (c *cmd) rewrite(in, target, out string, fi fs.FileInfo, old bool) {
	src, err := c.inv.Open(in)
	if err != nil {
		c.warn("%s: %s", in, applet.ErrorText(err))
		c.problems(in, out)
		c.fail(err)
		return
	}
	// src closes before the rename, which Windows refuses over a file
	// that is open.
	closed := false
	closeSrc := func() {
		if !closed {
			closed = true
			_ = src.Close()
		}
	}
	defer closeSrc()
	dir := path.Dir(target)
	tmp, f, done, err := c.createTemp(dir)
	if err != nil {
		c.warn("Failed to open temporary output file: %s", applet.ErrorText(err))
		c.problems(in, out)
		c.fail(err)
		return
	}
	defer done()
	removeTemp := func() {
		if fsys, rel, err := c.inv.Resolve(tmp); err == nil {
			_ = vfs.Remove(fsys, rel)
		}
	}
	w := bufio.NewWriterSize(f, 64*1024)
	enc, err := c.convert(c.ctx, bufio.NewReaderSize(src, 64*1024), w, in)
	closeSrc()
	if err == nil {
		err = w.Flush()
		if err != nil {
			err = &writeError{err}
		}
	}
	if cerr := f.Close(); err == nil && cerr != nil {
		err = &writeError{cerr}
	}
	if err != nil {
		removeTemp()
		c.convertError(err, in, out, tmp)
		return
	}
	if err := c.keepAttrs(tmp, in, fi, old); err != nil {
		removeTemp()
		c.problems(in, out)
		c.fail(err)
		return
	}
	fsys, rel, err := c.inv.Resolve(tmp)
	if err == nil {
		var tfs fs.FS
		var trel string
		if tfs, trel, err = c.inv.Resolve(target); err == nil {
			if tfs != fsys {
				err = syscall.EXDEV
			} else {
				err = vfs.Rename(fsys, rel, trel)
			}
		}
	}
	// After an error the output remains in the temporary file.
	done()
	if err != nil {
		c.warn("problems renaming '%s' to '%s': %s", tmp, target, applet.ErrorText(err))
		if target != in && out == "" {
			c.raw("          which is the target of symbolic link '%s'\n", in)
		}
		c.raw("          output file remains in '%s'\n", tmp)
		c.problems(in, out)
		c.fail(err)
		return
	}
	c.converting(enc, in, out)
}

// converting writes the message of a file that was converted.
func (c *cmd) converting(enc int, in, out string) {
	if enc != enc8bit {
		to := c.charset()
		if c.o.keepUTF16 {
			to = bomName(enc)
		}
		if out != "" {
			c.warn("converting %s file %s to %s file %s in %s format...", bomName(enc), in, to, out, c.format())
		} else {
			c.warn("converting %s file %s to %s %s format...", bomName(enc), in, to, c.format())
		}
		return
	}
	if out != "" {
		c.warn("converting file %s to file %s in %s format...", in, out, c.format())
	} else {
		c.warn("converting file %s to %s format...", in, c.format())
	}
}

// convertError writes the messages of the error err of the conversion of
// the file in, and records its status. tmp is the temporary file, or "".
func (c *cmd) convertError(err error, in, out, tmp string) {
	var be *binaryError
	var ue *utf16Error
	var we *writeError
	switch {
	case errors.As(err, &be):
		c.warn("%s", be.Error())
		c.warn("Skipping binary file %s", in)
		if c.o.errBinary {
			c.status = 1
		}
	case errors.As(err, &ue):
		c.warn("%s", ue.text)
		c.warn("Skipping UTF-16 file %s, an UTF-16 conversion error occurred on line %d.", in, ue.line)
		c.status = 1
	case errors.As(err, &we) && tmp != "":
		c.warn("Failed to write to temporary output file %s: %s", tmp, applet.ErrorText(we.err))
		c.problems(in, out)
		c.fail(we.err)
	case errors.As(err, &we):
		c.warn("cannot write to output file: %s", applet.ErrorText(we.err))
		c.fail(we.err)
	default:
		c.warn("cannot read from input file %s: %s", in, applet.ErrorText(err))
		c.problems(in, out)
		c.fail(err)
	}
}

// createTemp makes a temporary file in the folder dir, with a name as
// dos2unix gives it. done is that of [applet.Invocation.OpenUnfinished].
func (c *cmd) createTemp(dir string) (name string, f vfs.File, done func(), err error) {
	const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	for range 100 {
		b := make([]byte, 6)
		for i := range b {
			b[i] = letters[rand.IntN(len(letters))]
		}
		name = dir + "/d2utmp" + string(b)
		f, done, err = c.inv.OpenUnfinished(name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0o600)
		if err == nil {
			return name, f, done, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	return "", nil, nil, err
}

// keepAttrs gives the temporary file tmp the mode of the file in, which
// fi describes, its owner in old-file mode, and its time with -k.
func (c *cmd) keepAttrs(tmp, in string, fi fs.FileInfo, old bool) error {
	fsys, rel, err := c.inv.Resolve(tmp)
	if err != nil {
		return err
	}
	if err := vfs.Chmod(fsys, rel, fi.Mode()&(fs.ModePerm|fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky)); err != nil {
		c.warn("Failed to change the permissions of temporary output file %s: %s", tmp, applet.ErrorText(err))
		return err
	}
	if st, ok := vfs.StatOf(fi); ok && old {
		tfi, err := fs.Stat(fsys, rel)
		if err != nil {
			return err
		}
		if tst, ok := vfs.StatOf(tfi); ok && (tst.UID != st.UID || tst.GID != st.GID) {
			if err := vfs.Chown(fsys, rel, st.UID, st.GID); err != nil && !c.o.allowChown {
				c.warn("Failed to change the owner and group of temporary output file %s: %s", tmp, applet.ErrorText(err))
				c.warn("The user and/or group ownership of file %s is not preserved.", in)
				return err
			}
		}
	}
	if c.o.keepDate {
		atime := fi.ModTime()
		if st, ok := vfs.StatOf(fi); ok {
			atime = st.Atime
		}
		if err := vfs.Chtimes(fsys, rel, atime, fi.ModTime(), true); err != nil {
			return err
		}
	}
	return nil
}

// stdoutFile converts the file name to the standard output, for -O.
func (c *cmd) stdoutFile(name string) {
	src, err := c.inv.Open(name)
	if err != nil {
		c.warn("%s: %s", name, applet.ErrorText(err))
		c.warn("Skipping %s, not a regular file.", name)
		c.fail(err)
		return
	}
	defer src.Close()
	if fi, err := src.Stat(); err == nil && !fi.Mode().IsRegular() {
		c.warn("Skipping %s, not a regular file.", name)
		return
	}
	w := bufio.NewWriterSize(c.inv.Stdout, 64*1024)
	enc, err := c.convert(c.ctx, bufio.NewReaderSize(src, 64*1024), w, name)
	if ferr := w.Flush(); err == nil && ferr != nil {
		err = &writeError{ferr}
	}
	if err != nil {
		c.convertError(err, name, "", "")
		return
	}
	c.converting(enc, name, "")
}

// filter converts the standard input to the standard output.
func (c *cmd) filter() {
	w := bufio.NewWriterSize(c.inv.Stdout, 64*1024)
	_, err := c.convert(c.ctx, bufio.NewReaderSize(c.inv.Stdin, 64*1024), w, "stdin")
	if ferr := w.Flush(); err == nil && ferr != nil {
		err = &writeError{ferr}
	}
	var be *binaryError
	if errors.As(err, &be) {
		c.convertError(err, "stdin", "", "")
		c.status = 1
		return
	}
	if err != nil {
		c.convertError(err, "stdin", "", "")
	}
}
