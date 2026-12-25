package cpio

import (
	"io"
	"io/fs"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/vfs"
)

// passing holds the state of a run that copies files to a folder.
type passing struct {
	*copier
	dir string
	// n is the number of bytes of data that were copied.
	n int64
}

// pass copies the files that the standard input names to the folder dir.
func (c *copier) pass(dir string) applet.Result {
	if c.o.dirSet && !vfs.IsAbs(dir) {
		dir = c.inv.Dir + "/" + dir
	}
	if res, ok := c.changeDir(false); !ok {
		return res
	}
	c.links = map[fileKey]string{}
	p := &passing{copier: c, dir: dir}
	err := c.eachName(p.file)
	c.finishDirs()
	switch {
	case c.ctx.Err() != nil:
		return applet.Canceled(c.ctx)
	case err != nil:
		return c.fatal("%s: Cannot read: %s", "standard input", applet.ErrorText(err))
	}
	c.endDots()
	return c.end(p.n)
}

// file copies the file name.
func (p *passing) file(name string) error {
	fi, ok := p.stat(name)
	if !ok {
		return nil
	}
	target := strings.TrimLeft(name, "/")
	if fi.IsDir() {
		target = strings.TrimRight(target, "/")
	}
	if target == "." {
		// The reference leaves the folder DIR as it is.
		return nil
	}
	h := headerOf(p.dir+"/"+target, fi)
	if old, err := p.files.Lstat(h.name); err == nil && !fi.IsDir() && p.o.replace && vfs.SameFile(fi, old) {
		// The reference removes the file here, and then has nothing to
		// copy.
		p.warn("%s and %s are the same file", name, h.name)
		return nil
	}
	exists, ok := p.makeRoom(h.name, h.mtime, h.kind() == typeDir)
	if !ok {
		return nil
	}
	done := true
	switch h.kind() {
	case typeFile:
		done = p.regular(h, name, fi)
	case typeDir:
		p.folder(h, exists)
	case typeLink:
		done = p.symlink(h, name)
	case typeChar, typeBlock, typeFifo, typeSocket:
		if !p.o.link || !p.linkSource(name, h.name) {
			done = p.device(h)
		}
	default:
		quotestyle.Errorf(p.inv, "%s: unknown file type", name)
	}
	if done {
		p.named(h.name)
	}
	return nil
}

// linkSource makes target a hard link to the file name, for -l. It returns
// false when the file must be copied.
func (p *passing) linkSource(name, target string) bool {
	err := p.retry(target, func(fsys fs.FS, rel string) error {
		return p.at(name, func(oldFS fs.FS, oldRel string) error {
			if oldFS != fsys {
				return syscall.EXDEV
			}
			return vfs.Link(fsys, oldRel, rel)
		})
	})
	if err != nil {
		quotestyle.Errorf(p.inv, "cannot link %s to %s: %s", name, target, applet.ErrorText(err))
		return false
	}
	if p.o.verbose {
		quotestyle.Errorf(p.inv, "%s linked to %s", name, target)
	}
	return true
}

// regular copies the regular file name to h.
func (p *passing) regular(h *header, name string, fi fs.FileInfo) bool {
	if p.o.link && p.linkSource(name, h.name) {
		return true
	}
	if h.nlink > 1 && p.linkTo(h) {
		return true
	}
	in, err := p.files.Open(name)
	if err != nil {
		p.warn("%s: Cannot open: %s", name, applet.ErrorText(err))
		return false
	}
	defer in.Close()
	out, ok := p.createFile(h.name)
	if !ok {
		return false
	}
	var w io.Writer = out
	var holes *sparseWriter
	if s, ok := out.(seekTruncater); ok && p.o.sparse {
		holes = &sparseWriter{f: s, w: out}
		w = holes
	}
	n, err := io.Copy(w, &contextReader{p.copier, in, name})
	p.n += n
	if err == nil && holes != nil {
		err = holes.end()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		if p.ctx.Err() == nil {
			p.warn("%s: Cannot write: %s", h.name, applet.ErrorText(err))
		}
		return false
	}
	p.setAttributes(h)
	if p.o.resetAtime {
		// The reference gives the copy the time of the file too.
		p.setTime(h)
		p.resetTime(name, fi)
	}
	return true
}

// symlink copies the symbolic link name to h.
func (p *passing) symlink(h *header, name string) bool {
	err := p.at(name, func(fsys fs.FS, rel string) error {
		var err error
		h.link, err = fs.ReadLink(fsys, rel)
		return err
	})
	if err != nil {
		p.warn("%s: Cannot readlink: %s", name, applet.ErrorText(err))
		return false
	}
	err = p.retry(h.name, func(fsys fs.FS, rel string) error { return vfs.Symlink(fsys, h.link, rel) })
	if err != nil {
		p.warn("%s: Cannot create symlink to '%s': %s", h.name, h.link, applet.ErrorText(err))
		return false
	}
	p.setAttributes(h)
	return true
}
