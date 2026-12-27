package lzop

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/lzo"
	"github.com/xo/hail/vfs"
)

// This file names, opens and finishes the files.

// packedSuffixes are the suffixes of compressed files. The applet removes one
// of them to name the data.
var packedSuffixes = []string{".lzo", ".lzop", ".tzo", ".nrv"}

// defaultSuffix is the suffix of a new compressed file.
const defaultSuffix = ".lzo"

// permBits holds the bits of a mode that the applet copies.
const permBits = fs.ModePerm

// split returns the directory of name with its slash, and the rest of name.
// windows says that a backslash is a slash too.
func split(name string, windows bool) (dir, base string) {
	slashes := "/"
	if windows {
		slashes = `/\`
	}
	i := strings.LastIndexAny(name, slashes) + 1
	return name[:i], name[i:]
}

// cutSuffix removes the suffix of a compressed file from name, whose case
// does not matter. A name that is only a suffix has none.
func (p *prog) cutSuffix(name string) (stem, suffix string, ok bool) {
	_, last := split(name, onWindows)
	for _, s := range append(slices.Clone(packedSuffixes), p.o.suffix) {
		if n := len(name) - len(s); s != "" && len(last) > len(s) && strings.EqualFold(name[n:], s) {
			return name[:n], s, true
		}
	}
	return name, "", false
}

// onWindows is true on Windows, whose paths have more than one form.
const onWindows = runtime.GOOS == "windows"

// inDir returns the directory of the output for the input in, with its
// slash.
func (p *prog) inDir(in string) string {
	switch {
	case p.o.path != "" && !strings.HasSuffix(p.o.path, "/"):
		return p.o.path + "/"
	case p.o.hasPath || in == stdinName:
		return p.o.path
	}
	dir, _ := split(in, onWindows)
	return dir
}

// packedName returns the name of the compressed file for the input in.
func (p *prog) packedName(in string) string {
	_, last := split(in, onWindows)
	suffix := defaultSuffix
	if p.o.hasSuffix {
		suffix = p.o.suffix
	}
	return p.inDir(in) + last + suffix
}

// plainName returns the name of the data of the input in, and false when
// the suffix of in is not that of a compressed file.
func (p *prog) plainName(in string) (string, bool) {
	stem, suffix, ok := p.cutSuffix(in)
	_, last := split(stem, onWindows)
	switch {
	case !ok:
		last += ".raw"
	case suffix == ".tzo":
		last += ".tar"
	}
	return p.inDir(in) + last, ok
}

// storedName returns the name in the header h that is safe to write to, or
// false. A name with a part . or .. has no such name. whole asks for the
// whole path, and otherwise it is the last part. The package vfs refuses the
// names of devices on Windows.
func storedName(h *lzo.Header, whole, windows bool) (string, bool) {
	name, _, _ := strings.Cut(h.Name, "\x00")
	parts := strings.FieldsFunc(name, func(r rune) bool { return r == '/' })
	if len(parts) == 0 {
		return "", false
	}
	for _, s := range parts {
		if s == "." || s == ".." || windows && strings.ContainsAny(s, `\:`) {
			return "", false
		}
	}
	if !whole {
		return parts[len(parts)-1], true
	}
	return strings.Join(parts, "/"), true
}

// storedPath returns the path of the input name for a header with -P: no
// leading slash or .., and no part that leads nowhere.
func storedPath(name string, windows bool) string {
	if windows {
		if len(name) > 1 && name[1] == ':' {
			name = name[2:]
		}
		name = strings.ReplaceAll(name, `\`, "/")
	}
	var parts []string
	for _, s := range strings.Split(name, "/") {
		switch s {
		case "", ".":
		case "..":
			parts = parts[:max(len(parts)-1, 0)]
		default:
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "/")
}

// source is one input. It stops when the context ends.
type source struct {
	ctx context.Context
	r   io.ReadCloser
	// info is nil when the standard input tells nothing about itself.
	info fs.FileInfo
}

func (s *source) Read(b []byte) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	return s.r.Read(b)
}

// regular reports whether the input is a regular file.
func (s *source) regular() bool {
	return s.info != nil && s.info.Mode().IsRegular()
}

// openInput opens the input name. It returns nil after a message.
func (p *prog) openInput(name string) *source {
	if name == stdinName {
		s := &source{ctx: p.ctx, r: io.NopCloser(p.inv.Stdin)}
		if f, ok := p.inv.Stdin.(interface{ Stat() (fs.FileInfo, error) }); ok {
			if fi, err := f.Stat(); err == nil {
				s.info = fi
			}
		}
		return s
	}
	fi, err := p.inv.Stat(name)
	switch {
	case err != nil:
		text := applet.ErrorText(err)
		if li, lerr := p.inv.Lstat(name); lerr == nil && li.Mode()&fs.ModeSymlink != 0 && errors.Is(err, fs.ErrNotExist) {
			text = "Dangling symlink"
		}
		p.fail(name, "can't open input file: %s", text)
		return nil
	case !fi.Mode().IsRegular():
		p.warn(name, "not a regular file -- skipped")
		return nil
	}
	f, err := p.inv.Open(name)
	if err != nil {
		p.fail(name, "can't open input file: %s", applet.ErrorText(err))
		return nil
	}
	return &source{ctx: p.ctx, r: f, info: fi}
}

// output is one output.
type output struct {
	name string
	// w is where the data goes, and f the file behind it, or nil for the
	// standard output.
	w *bufio.Writer
	f io.Closer
	// parts counts the members or the files in it.
	parts int
	meta  meta
	// first is the mode of the first input, for an output with several parts.
	first meta
}

// meta is what the applet gives to an output at its end.
type meta struct {
	mode    fs.FileMode
	hasMode bool
	atime   time.Time
	mtime   time.Time
}

// close writes the last data and closes the file.
func (o *output) close() error {
	err := o.w.Flush()
	if o.f != nil {
		if cerr := o.f.Close(); err == nil {
			err = cerr
		}
		o.f = nil
	}
	return err
}

// metaOf returns the mode and the times of the file info, or none.
func metaOf(info fs.FileInfo) meta {
	if info == nil || !info.Mode().IsRegular() {
		return meta{}
	}
	m := meta{mode: info.Mode() & permBits, hasMode: true, mtime: info.ModTime(), atime: info.ModTime()}
	if st, ok := vfs.StatOf(info); ok && !st.Atime.IsZero() {
		m.atime = st.Atime
	}
	return m
}

// openOutput opens the output name for the input in. It returns nil after a
// message. packing says what the applet does with the input.
func (p *prog) openOutput(in *source, name string, m meta) *output {
	packing := p.mode == modeCompress
	fi, err := p.inv.Stat(name)
	if err != nil {
		if li, lerr := p.inv.Lstat(name); lerr == nil {
			fi, err = li, nil
		}
	}
	if err == nil {
		if in.info != nil && in.regular() && vfs.SameFile(fi, in.info) {
			verb := "decompress"
			if packing {
				verb = "compress"
			}
			p.fail(name, "can't %s to same file", verb)
			return nil
		}
		if p.o.force == 0 {
			p.fail(name, "already exists; not overwritten")
			return nil
		}
	}
	// Nobody else reads the output before it has its mode.
	perm := fs.FileMode(0o600)
	if !m.hasMode {
		perm = 0o666
	}
	f, err := p.inv.OpenFile(name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, perm)
	if err != nil {
		p.fail(name, "can't open output file: %s", applet.ErrorText(err))
		return nil
	}
	return &output{name: name, w: bufio.NewWriterSize(f, 64<<10), f: f, meta: m}
}

// openShared returns the one output of -o, -c and the standard input, which
// it opens on the first call. It returns nil after a message.
func (p *prog) openShared(in *source, m meta) *output {
	switch {
	case p.shared != nil || p.badShared:
	case p.o.stdout:
		p.shared = &output{name: stdoutName, w: bufio.NewWriterSize(p.inv.Stdout, 64<<10)}
	default:
		p.shared = p.openOutput(in, p.o.output, m)
		p.badShared = p.shared == nil
		if p.shared != nil && m.hasMode {
			p.shared.first = metaOf(in.info)
		}
	}
	if p.shared != nil {
		p.shared.parts++
	}
	return p.shared
}

// single reports whether every file goes to one output.
func (p *prog) single() bool {
	return p.o.stdout || p.o.hasOutput
}

// finishShared ends the output of openShared.
func (p *prog) finishShared() error {
	o := p.shared
	p.shared = nil
	if o.parts > 1 || p.many {
		// The parts have no one time.
		o.meta = o.first
		o.meta.mtime = time.Time{}
	}
	return p.finish(o)
}

// finish closes the output o, and gives it its mode and its times.
func (p *prog) finish(o *output) error {
	file := o.f != nil
	if err := o.close(); err != nil {
		return p.writeError(err, o.name)
	}
	if !file || !o.meta.hasMode && o.meta.mtime.IsZero() {
		return nil
	}
	if fi, err := p.inv.Stat(o.name); err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	fsys, rel, err := p.inv.Resolve(o.name)
	if err != nil {
		return nil
	}
	if !o.meta.mtime.IsZero() {
		if err := vfs.Chtimes(fsys, rel, o.meta.atime, o.meta.mtime, true); err != nil && !errors.Is(err, errors.ErrUnsupported) {
			p.warn(o.name, "can't copy file time: %s", applet.ErrorText(err))
		}
	}
	if o.meta.hasMode {
		if err := vfs.Chmod(fsys, rel, o.meta.mode); err != nil && !errors.Is(err, errors.ErrUnsupported) {
			p.warn(o.name, "can't copy file mode: %s", applet.ErrorText(err))
		}
	}
	return nil
}

// remove removes the input name for -U.
func (p *prog) remove(name string) {
	if !p.o.remove || name == stdinName {
		return
	}
	fsys, rel, err := p.inv.Resolve(name)
	if err == nil {
		err = vfs.Remove(fsys, rel)
	}
	if err != nil {
		p.fail(name, "can't remove input file: %s", applet.ErrorText(err))
	}
}

// writeError reports the error err of a write to the output name, and ends
// the run.
func (p *prog) writeError(err error, name string) error {
	if cerr := p.ctx.Err(); cerr != nil {
		return cerr
	}
	if applet.IsPipe(err) && !p.inv.PipeIgnored {
		return err
	}
	return p.fatal(applet.ErrorText(err), name)
}

// readError reports the error err of a read of the input name, and ends the
// run.
func (p *prog) readError(err error, name string) error {
	if cerr := p.ctx.Err(); cerr != nil {
		return cerr
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return p.fatal("unexpected end of file", name)
	}
	return p.fatal(applet.ErrorText(err), name)
}

// makeDirs makes the directories of the file name that do not exist, below
// the directory dir.
func (p *prog) makeDirs(dir, name string) {
	for i := len(dir); i < len(name); i++ {
		if name[i] != '/' {
			continue
		}
		if _, err := p.inv.Stat(name[:i]); err == nil {
			continue
		}
		fsys, rel, err := p.inv.Resolve(name[:i])
		if err == nil {
			err = vfs.Mkdir(fsys, rel, 0o777&^p.inv.Umask)
		}
		if err != nil {
			// The open of the file reports it.
			return
		}
	}
}

// modeOf returns the mode of the file info as a header stores it.
func modeOf(info fs.FileInfo) uint32 {
	m := info.Mode()
	mode := uint32(0o100000) | uint32(m.Perm())
	for _, b := range []struct {
		bit  fs.FileMode
		unix uint32
	}{{fs.ModeSetuid, 0o4000}, {fs.ModeSetgid, 0o2000}, {fs.ModeSticky, 0o1000}} {
		if m&b.bit != 0 {
			mode |= b.unix
		}
	}
	return mode
}
