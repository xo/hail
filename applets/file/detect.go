package file

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/magic"
)

// This file finds the answer for each file with magic.DetectFS, on the
// files of the invocation. DetectFS names the kind of a file before it
// reads it, as file_fsmagic and file_or_fd of libmagic 5.48 do. The applet
// reads the standard input itself, and the files that DetectFS names by
// their kind in the forms --apple and --extension.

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
func failf(text string) answer {
	return answer{text: text, err: true}
}

// defaultLimit is the number of bytes that libmagic reads by default.
const defaultLimit = 7 << 20

// detector finds the answer for each file.
type detector struct {
	inv  *applet.Invocation
	fsys files
	form form
	// follow follows a symbolic link (-L), and errors makes a failure an
	// error (-E).
	follow, errors bool
	// limit is the number of bytes to read (-P bytes).
	limit int
	// opts holds the options of magic for the flags.
	opts []magic.Option
}

// stdin returns the answer for the standard input.
func (d *detector) stdin(ctx context.Context) (answer, error) {
	data, err := readUpTo(d.inv.Stdin, d.limit, false)
	if err != nil {
		return failf("cannot read `/dev/stdin' (" + applet.ErrorText(err) + ")"), nil
	}
	r, err := magic.Detect(ctx, data, d.opts...)
	if err != nil {
		return answer{}, err
	}
	return d.result(r), nil
}

// file returns the answer for the file at the path name.
func (d *detector) file(ctx context.Context, name string) (answer, error) {
	opts := d.opts
	if d.withErrors(name) {
		opts = append(opts[:len(opts):len(opts)], magic.WithErrors())
	}
	r, err := magic.DetectFS(ctx, d.fsys, name, opts...)
	switch {
	case errors.Is(err, magic.ErrStopped):
		return answer{}, err
	case err != nil:
		// The error of libmagic for -E, or of a read. A form that did not
		// fail keeps its answer (magic's D71).
		if a := d.result(r); !d.form.silent() && a.text != "" {
			return a, nil
		}
		return failf(strings.TrimPrefix(err.Error(), "magic: ")), nil
	case d.form.silent():
		return d.silent(ctx, name, r)
	}
	return d.result(r), nil
}

// withErrors reports whether DetectFS gets magic.WithErrors for the file
// at the path name. It is true for -E, but for two kinds of file that file
// 5.48 names with -E as it does without it:
//
//   - A symbolic link to nothing, in the form --mime-encoding. file prints
//     the NULL of libmagic for it. With the option, DetectFS fails for the
//     text, and its Result gives "" both for a form that failed and for a
//     NULL, so the applet cannot tell the two apart.
//   - A file that file can stat and cannot open. magic follows file at
//     commit b693eed3, after 5.48, which makes such a file an error
//     (magic's D48).
func (d *detector) withErrors(name string) bool {
	if !d.errors {
		return false
	}
	fi, err := d.stat(name)
	switch {
	case err != nil:
		return true
	case fi.Mode&fs.ModeSymlink != 0:
		if d.form != formEncoding {
			return true
		}
		if target, err := d.fsys.ReadLink(name); err != nil || target == "" {
			return true
		}
		_, err := d.fsys.Stat(name)
		return err == nil
	case !fi.Mode.IsRegular():
		// The applet opens no other kind of file only to ask.
		return true
	}
	return d.opens(name)
}

// stat returns what DetectFS reads of the file at the path name. It
// follows a symbolic link for -L.
func (d *detector) stat(name string) (magic.FileInfo, error) {
	if d.follow {
		return d.fsys.Stat(name)
	}
	return d.fsys.Lstat(name)
}

// opens reports whether the file at the path name opens to read.
func (d *detector) opens(name string) bool {
	f, err := d.fsys.Open(name)
	if err != nil {
		return false
	}
	// The file is only opened, so an error of Close changes nothing.
	_ = f.Close()
	return true
}

// silent returns the answer for the file at the path name in the forms
// --apple and --extension, for which libmagic reads every file that it can
// stat, a directory or a device too. DetectFS gives the Apple code and the
// extensions only of a regular file that it can open, as file does since
// its commit 5eff9dd8 (magic's D71). The applet follows file 5.48, so it
// reads the other files itself.
func (d *detector) silent(ctx context.Context, name string, r magic.Result) (answer, error) {
	fi, err := d.stat(name)
	switch {
	case err != nil:
		// The text of a file that file cannot stat.
		return answer{text: r.Description}, nil
	case fi.Mode&fs.ModeSymlink != 0:
		if _, err := d.fsys.Stat(name); err != nil {
			// The text of a broken link.
			return answer{text: r.Description}, nil
		}
	case fi.Mode.IsRegular() && d.opens(name):
		return d.result(r), nil
	}
	return d.read(ctx, name)
}

// read opens the file at the path name and identifies what it holds, as
// libmagic does in the forms --apple and --extension.
func (d *detector) read(ctx context.Context, name string) (answer, error) {
	f, err := d.inv.OpenFile(name, vfs.O_RDONLY|vfs.O_NONBLOCK, 0)
	if err != nil {
		if _, err := d.fsys.Stat(name); err != nil {
			return answer{}, nil
		}
		return d.unreadable(name), nil
	}
	// The file is only read, so an error of Close changes nothing.
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return failf("cannot read `" + name + "' (" + applet.ErrorText(err) + ")"), nil
	}
	var r magic.Result
	switch ra, ok := f.(io.ReaderAt); {
	case fi.IsDir():
		return failf("cannot read `" + name + "' (" + applet.ErrorText(syscall.EISDIR) + ")"), nil
	case fi.Mode().IsRegular() && ok && d.limit > 0:
		r, err = magic.DetectReaderAt(ctx, ra, fi.Size(), d.opts...)
	default:
		pipe := fi.Mode()&fs.ModeNamedPipe != 0
		data, rerr := readUpTo(f, d.limit, pipe)
		if rerr != nil {
			return failf("cannot read `" + name + "' (" + applet.ErrorText(rerr) + ")"), nil
		}
		if pipe && len(data) == 0 {
			return d.unreadable(name), nil
		}
		r, err = magic.Detect(ctx, data, d.opts...)
	}
	if err != nil {
		return answer{}, err
	}
	return d.result(r), nil
}

// unreadable returns the answer for a file that file can stat and cannot
// read, as unreadable_info of libmagic writes it.
func (d *detector) unreadable(name string) answer {
	var b strings.Builder
	if d.fsys.Access(name, magic.AccessWrite) == nil {
		b.WriteString("writable, ")
	}
	if d.fsys.Access(name, magic.AccessExecute) == nil {
		b.WriteString("executable, ")
	}
	if fi, err := d.fsys.Stat(name); err == nil && fi.Mode.IsRegular() {
		b.WriteString("regular file, ")
	}
	b.WriteString("no read permission")
	return answer{text: b.String()}
}

// result returns the answer of magic in the form of d.
func (d *detector) result(r magic.Result) answer {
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
