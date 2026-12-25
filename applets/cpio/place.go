package cpio

import (
	"errors"
	"io/fs"
	"path"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mode"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/vfs"
)

// This file holds what the modes -i and -p share: they put files in a folder.

// makeRoom removes the file in the place name, so that a file with the time
// mtime can take the place. ok is false, after a message, when the old file
// stays. exists is true when the new file and the old one are folders.
func (c *copier) makeRoom(name string, mtime int64, dir bool) (exists, ok bool) {
	fi, err := c.files.Lstat(name)
	if err != nil {
		return false, true
	}
	if dir && fi.IsDir() {
		return true, true
	}
	if !c.o.replace && fi.ModTime().Unix() >= mtime {
		quotestyle.Errorf(c.inv, "%s not created: newer or same age version exists", name)
		return false, false
	}
	err = syscall.EINVAL
	if clean := path.Clean(name); clean != "." && clean != "/" {
		err = c.at(name, vfs.Remove)
	}
	if err != nil {
		quotestyle.Errorf(c.inv, "cannot remove current %s: %s", name, applet.ErrorText(err))
		return false, false
	}
	return false, true
}

// at runs do on the place name.
func (c *copier) at(name string, do func(fsys fs.FS, rel string) error) error {
	fsys, rel, err := c.files.Resolve(name)
	if err != nil {
		return err
	}
	return do(fsys, rel)
}

// retry runs do on the place name. When do fails and -d is given, it makes the
// folders above name, and runs do again.
func (c *copier) retry(name string, do func(fsys fs.FS, rel string) error) error {
	err := c.at(name, do)
	if err == nil || !c.o.makeDirs || errors.Is(err, syscall.EISDIR) {
		return err
	}
	c.parents(name)
	return c.at(name, do)
}

// parents makes the folders above the file name that are missing.
func (c *copier) parents(name string) {
	for i := 1; i < len(name); i++ {
		if name[i] != '/' || name[i-1] == '/' {
			continue
		}
		dir := name[:i]
		fi, err := c.files.Stat(dir)
		if err == nil {
			if !fi.IsDir() {
				c.warn("`%s' exists but is not a directory", dir)
				return
			}
			continue
		}
		err = c.at(dir, func(fsys fs.FS, rel string) error {
			return vfs.Mkdir(fsys, rel, 0o777&^c.inv.Umask)
		})
		if err != nil && !errors.Is(err, fs.ErrExist) {
			c.warn("cannot make directory `%s': %s", dir, applet.ErrorText(err))
			return
		}
	}
}

// createFile makes the new file name, with a mode that lets only its owner
// read it until the data is there.
func (c *copier) createFile(name string) (vfs.File, bool) {
	var f vfs.File
	err := c.retry(name, func(fsys fs.FS, rel string) error {
		if strings.HasSuffix(name, "/") {
			return syscall.EISDIR
		}
		var err error
		f, err = vfs.OpenFile(fsys, rel, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0o600)
		return err
	})
	if err != nil {
		c.warn("%s: Cannot open: %s", name, applet.ErrorText(err))
		return nil, false
	}
	return f, true
}

// folder makes the folder h, or gives an old one the mode of h. A folder that
// its owner cannot write in gets its mode at the end.
func (c *copier) folder(h *header, exists bool) {
	if h.name == "." {
		return
	}
	const write = 0o200
	if !exists {
		err := c.retry(h.name, func(fsys fs.FS, rel string) error {
			return vfs.Mkdir(fsys, rel, mode.ToFileMode((h.mode|write)&mode.All))
		})
		if err != nil {
			c.warn("%s: Cannot mkdir: %s", h.name, applet.ErrorText(err))
			return
		}
	}
	if h.mode&write == 0 {
		open := *h
		open.mode |= write
		c.setAttributes(&open)
		if id, ok := c.fileID(h.name); ok {
			c.dirs = append(c.dirs, delayedDir{h, id})
			return
		}
	}
	c.setAttributes(h)
}

// finishDirs sets the modes and the times of the folders that wait, the
// deepest ones first.
func (c *copier) finishDirs() {
	for i := len(c.dirs) - 1; i >= 0; i-- {
		if id, ok := c.fileID(c.dirs[i].h.name); ok && id == c.dirs[i].id {
			c.setAttributes(c.dirs[i].h)
		}
	}
	c.dirs = nil
}

// device makes the named pipe, the socket or the device h. It returns false,
// after a message, when that is not possible.
func (c *copier) device(h *header) bool {
	if h.nlink > 1 && c.linkTo(h) {
		return true
	}
	perm := mode.ToFileMode(h.mode & mode.All)
	err := c.retry(h.name, func(fsys fs.FS, rel string) error {
		switch h.kind() {
		case typeFifo:
			return vfs.Mkfifo(fsys, rel, perm)
		case typeSocket:
			return vfs.Mknod(fsys, rel, perm|fs.ModeSocket, 0)
		case typeChar:
			perm |= fs.ModeCharDevice
		}
		return vfs.Mknod(fsys, rel, perm|fs.ModeDevice, makedev(h.rdevMajor, h.rdevMinor))
	})
	if err != nil {
		c.warn("%s: Cannot mknod: %s", h.name, applet.ErrorText(err))
		return false
	}
	c.setAttributes(h)
	return true
}

// makedev returns the number of the device with the two parts, as Linux
// packs them.
func makedev(major, minor uint32) uint64 {
	return uint64(minor&0xff) | uint64(major&0xfff)<<8 | uint64(minor&^0xff)<<12 | uint64(major&^0xfff)<<32
}

// devParts returns the parts of the number dev of a device.
func devParts(dev uint64) (major, minor uint32) {
	return uint32(dev>>8)&0xfff | uint32(dev>>32)&^0xfff, uint32(dev)&0xff | uint32(dev>>12)&^0xff
}

// hardLink makes name a hard link to the file old. It returns false, with the
// error in linkErr, when that is not possible.
func (c *copier) hardLink(old, name string) bool {
	err := c.retry(name, func(fsys fs.FS, rel string) error {
		return c.at(old, func(oldFS fs.FS, oldRel string) error {
			if oldFS != fsys {
				return syscall.EXDEV
			}
			return vfs.Link(fsys, oldRel, rel)
		})
	})
	if err != nil {
		c.linkErr = err
		return false
	}
	if c.o.verbose {
		quotestyle.Errorf(c.inv, "%s linked to %s", old, name)
	}
	c.newName(name)
	return true
}

// setAttributes sets the owner, the mode and the times of the new file h.
func (c *copier) setAttributes(h *header) {
	fsys, rel, err := c.files.Resolve(h.name)
	if err != nil {
		return
	}
	if c.chown {
		uid, gid := int(h.uid), int(h.gid)
		if c.o.uid != -1 {
			uid = c.o.uid
		}
		if c.o.gid != -1 {
			gid = c.o.gid
		}
		err := vfs.Lchown(fsys, rel, uid, gid)
		if err != nil && !errors.Is(err, fs.ErrPermission) && !errors.Is(err, errors.ErrUnsupported) {
			c.warn("%s: Cannot change ownership to uid %d, gid %d: %s", h.name, uid, gid, applet.ErrorText(err))
		}
	}
	if h.kind() != typeLink {
		if err := vfs.Chmod(fsys, rel, mode.ToFileMode(h.mode&mode.All)); err != nil && !errors.Is(err, errors.ErrUnsupported) {
			c.warn("%s: Cannot change mode to %s: %s", h.name, mode.String(h.mode&mode.All), applet.ErrorText(err))
		}
	}
	if c.o.keepTime {
		c.setTime(h)
	}
}

// setTime gives the new file h its time.
func (c *copier) setTime(h *header) {
	t := time.Unix(h.mtime, 0)
	err := c.at(h.name, func(fsys fs.FS, rel string) error { return vfs.Chtimes(fsys, rel, t, t, false) })
	if err != nil && !errors.Is(err, errors.ErrUnsupported) {
		quotestyle.Errorf(c.inv, "%s: Cannot change time: %s", h.name, applet.ErrorText(err))
	}
}

// trimName returns name without each "./" at its start, as cpio stores it. The
// name "./" alone stays.
func trimName(name string) string {
	if name == "./" {
		return name
	}
	for strings.HasPrefix(name, "./") {
		name = strings.TrimLeft(name[2:], "/")
	}
	return name
}
