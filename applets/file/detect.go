package file

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"runtime"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/magic"
)

// This file names the kind of a file before it reads the file, as
// file_fsmagic and file_or_fd of libmagic 5.48 do. magic v0.10.0 gives the
// same in magic.DetectFS, on a file system that the applet gives it, and
// then this file shrinks to that file system.

// form is the form of the answer that the flags ask for.
type form int

// The forms of an answer.
const (
	formText     form = iota // the text, by default
	formMIME                 // -i: the MIME type and the encoding
	formMIMEType             // --mime-type
	formEncoding             // --mime-encoding
	formApple                // --apple
	formExt                  // --extension
)

// mime reports whether f is a form of MIME.
func (f form) mime() bool {
	return f == formMIME || f == formMIMEType || f == formEncoding
}

// silent reports whether f is a form that names no kind of file, as the
// flags MAGIC_APPLE and MAGIC_EXTENSION of libmagic are.
func (f form) silent() bool {
	return f == formApple || f == formExt
}

// answer is what file prints for one file. err is true when file prints
// it after "ERROR: ". An empty text that is not an error is the NULL of
// libmagic, which file prints as "ERROR: (null)".
type answer struct {
	text string
	err  bool
}

// failf returns an answer that file prints as an error.
func failf(format string, args ...any) answer {
	return answer{text: fmt.Sprintf(format, args...), err: true}
}

// defaultLimit is the number of bytes that libmagic reads by default.
const defaultLimit = 7 << 20

// detector finds the answer for each file.
type detector struct {
	inv  *applet.Invocation
	form form
	// follow follows a symbolic link (-L), devices reads a device as a
	// regular file (-s), and errors makes a failure an error (-E).
	follow, devices, errors bool
	// limit is the number of bytes to read (-P bytes).
	limit int
	// opts holds the options of magic for the flags.
	opts []magic.Option
}

// kind returns the answer of the kind of a file that is not read, in the
// form of d, as handle_mime of libmagic writes it for the MIME forms.
func (d *detector) kind(sub, text string) answer {
	switch d.form {
	case formMIME:
		return answer{text: "inode/" + sub + "; charset=binary"}
	case formMIMEType:
		return answer{text: "inode/" + sub}
	case formEncoding:
		return answer{text: "binary"}
	}
	return answer{text: text}
}

// stdin returns the answer for the standard input.
func (d *detector) stdin(ctx context.Context) (answer, error) {
	data, err := readUpTo(d.inv.Stdin, d.limit, false)
	if err != nil {
		return failf("cannot read `/dev/stdin' (%s)", applet.ErrorText(err)), nil
	}
	r, err := magic.Detect(ctx, data, d.opts...)
	if err != nil {
		return answer{}, err
	}
	return d.result(r, ""), nil
}

// file returns the answer for the file at the path name.
func (d *detector) file(ctx context.Context, name string) (answer, error) {
	var fi fs.FileInfo
	var err error
	if d.follow {
		fi, err = d.inv.Stat(name)
	} else {
		fi, err = d.inv.Lstat(name)
	}
	if err != nil {
		if d.errors {
			return failf("cannot stat `%s' (%s)", name, errorText(err)), nil
		}
		return answer{text: fmt.Sprintf("cannot open `%s' (%s)", name, errorText(err))}, nil
	}
	m := fi.Mode()
	var prefix []string
	if d.form == formText {
		for _, b := range []struct {
			mode fs.FileMode
			name string
		}{{fs.ModeSetuid, "setuid"}, {fs.ModeSetgid, "setgid"}, {fs.ModeSticky, "sticky"}} {
			if m&b.mode != 0 {
				prefix = append(prefix, b.name)
			}
		}
	}
	// named returns the answer of a kind that is not read.
	named := func(sub, text string) (answer, error) {
		if d.form.silent() {
			return d.read(ctx, name, "")
		}
		return d.kind(sub, strings.Join(append(prefix, text), ", ")), nil
	}
	switch {
	case m.IsDir():
		return named("directory", "directory")
	case m&fs.ModeCharDevice != 0 && !d.devices:
		return named("chardevice", "character special"+devNumbers(fi))
	case m&fs.ModeDevice != 0 && m&fs.ModeCharDevice == 0 && !d.devices:
		return named("blockdevice", "block special"+devNumbers(fi))
	case m&fs.ModeNamedPipe != 0 && d.devices:
		return answer{}, nil
	case m&fs.ModeNamedPipe != 0:
		return named("fifo", "fifo (named pipe)")
	case m&fs.ModeSymlink != 0:
		return d.link(ctx, name, prefix)
	case m&fs.ModeSocket != 0:
		return named("socket", "socket")
	case m.IsRegular() && fi.Size() == 0 && !d.devices:
		return named("x-empty", "empty")
	}
	return d.read(ctx, name, strings.Join(prefix, ", "))
}

// link returns the answer for the symbolic link at the path name, which
// file does not follow.
func (d *detector) link(ctx context.Context, name string, prefix []string) (answer, error) {
	target, err := d.readLink(name)
	if err != nil || target == "" {
		if d.errors {
			return failf("unreadable symlink `%s' (%s)", name, errorText(err)), nil
		}
		if d.form.silent() {
			return d.read(ctx, name, "")
		}
		return d.kind("symlink", strings.Join(append(prefix, fmt.Sprintf("unreadable symlink `%s' (%s)", name, errorText(err))), ", ")), nil
	}
	if _, err := d.inv.Stat(name); err != nil {
		// bad_link of libmagic.
		switch {
		case d.form == formMIME || d.form == formMIMEType:
			return answer{text: "inode/symlink"}, nil
		case d.form == formEncoding:
			return answer{}, nil
		case d.errors:
			return failf("broken symbolic link to %s (%s)", target, errorText(err)), nil
		}
		return answer{text: "broken symbolic link to " + target}, nil
	}
	if d.form.silent() {
		return d.read(ctx, name, "")
	}
	return d.kind("symlink", strings.Join(append(prefix, "symbolic link to "+target), ", ")), nil
}

// readLink returns the target of the symbolic link at the path name.
func (d *detector) readLink(name string) (string, error) {
	fsys, rel, err := d.inv.Resolve(name)
	if err != nil {
		return "", err
	}
	return fs.ReadLink(fsys, rel)
}

// read opens the file at the path name and identifies what it holds. The
// text of the answer starts with prefix, the bits of its mode, when prefix
// is not "".
func (d *detector) read(ctx context.Context, name, prefix string) (answer, error) {
	f, err := d.inv.OpenFile(name, vfs.O_RDONLY|vfs.O_NONBLOCK, 0)
	if err != nil {
		fi, serr := d.inv.Stat(name)
		if serr != nil {
			return answer{}, nil
		}
		return d.unreadable(name, fi), nil
	}
	// The file is only read, so an error of Close changes nothing.
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return failf("cannot read `%s' (%s)", name, errorText(err)), nil
	}
	var r magic.Result
	switch ra, ok := f.(io.ReaderAt); {
	case fi.IsDir():
		return failf("cannot read `%s' (%s)", name, applet.ErrorText(syscall.EISDIR)), nil
	case fi.Mode().IsRegular() && ok && d.limit > 0:
		r, err = magic.DetectReaderAt(ctx, ra, fi.Size(), d.opts...)
	default:
		pipe := fi.Mode()&fs.ModeNamedPipe != 0
		data, rerr := readUpTo(f, d.limit, pipe)
		if rerr != nil {
			return failf("cannot read `%s' (%s)", name, errorText(rerr)), nil
		}
		if pipe && len(data) == 0 {
			return d.unreadable(name, fi), nil
		}
		r, err = magic.Detect(ctx, data, d.opts...)
	}
	if err != nil {
		return answer{}, err
	}
	return d.result(r, prefix), nil
}

// unreadable returns the answer for a file that file can stat and cannot
// open, as unreadable_info of libmagic writes it.
func (d *detector) unreadable(name string, fi fs.FileInfo) answer {
	var b strings.Builder
	fsys, rel, err := d.inv.Resolve(name)
	if err == nil {
		if vfs.Access(fsys, rel, vfs.AccessWrite) == nil {
			b.WriteString("writable, ")
		}
		if vfs.Access(fsys, rel, vfs.AccessExec) == nil {
			b.WriteString("executable, ")
		}
	}
	if fi.Mode().IsRegular() {
		b.WriteString("regular file, ")
	}
	b.WriteString("no read permission")
	return answer{text: b.String()}
}

// result returns the answer of magic in the form of d. prefix comes before
// the text, as libmagic writes the bits of the mode before it.
func (d *detector) result(r magic.Result, prefix string) answer {
	switch d.form {
	case formMIME:
		return answer{text: r.ContentType()}
	case formMIMEType:
		return answer{text: r.MIME}
	case formEncoding:
		return answer{text: r.Charset}
	case formApple:
		if r.Apple == "" {
			return answer{text: "UNKNUNKN"}
		}
		return answer{text: r.Apple}
	case formExt:
		if len(r.Extensions) == 0 {
			return answer{text: "???"}
		}
		return answer{text: strings.Join(r.Extensions, "/")}
	}
	if prefix != "" {
		return answer{text: prefix + " " + r.Description}
	}
	return answer{text: r.Description}
}

// readUpTo reads at most limit bytes from r. A pipe is read until a read
// gives less than the size of an atomic write of a pipe, as libmagic does.
func readUpTo(r io.Reader, limit int, pipe bool) ([]byte, error) {
	if limit <= 0 {
		return nil, nil
	}
	var data []byte
	buf := make([]byte, min(limit, 64<<10))
	for len(data) < limit {
		n, err := r.Read(buf[:min(len(buf), limit-len(data))])
		data = append(data, buf[:n]...)
		switch {
		case errors.Is(err, io.EOF):
			return data, nil
		case errors.Is(err, syscall.EAGAIN):
			return data, nil
		case err != nil:
			return data, err
		case n == 0, pipe && n < 4096:
			return data, nil
		}
	}
	return data, nil
}

// errorText returns the text of strerror of glibc for the error err, which
// can be wrapped in a *fs.PathError.
func errorText(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return applet.ErrorText(err)
}

// devNumbers returns the major and the minor number of the device that fi
// names, as " (8/1)", split as the C library of the system splits them.
func devNumbers(fi fs.FileInfo) string {
	st, ok := vfs.StatOf(fi)
	if !ok {
		return ""
	}
	dev := st.Rdev
	var major, minor uint64
	switch runtime.GOOS {
	case "darwin":
		major, minor = dev>>24&0xff, dev&0xffffff
	case "freebsd":
		major = dev>>32&0xffffff00 | dev>>8&0xff
		minor = dev>>24&0xff00 | dev&0xffff00ff
	case "netbsd":
		major = dev & 0x000fff00 >> 8
		minor = dev&0xff | dev&0xfff00000>>12
	default:
		major = dev>>8&0xfff | dev>>32&0xfffff000
		minor = dev&0xff | dev>>12&0xffffff00
	}
	return fmt.Sprintf(" (%d/%d)", major, minor)
}
