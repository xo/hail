// Package shred is the applet shred, which follows shred of GNU coreutils
// (D47, D51). It writes over each file with random data and with patterns.
// The order of the patterns and the random data differ from those of GNU
// shred, which no one can foresee either.
package shred

import (
	"context"
	crand "crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"path"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/argmatch"
	"github.com/xo/hail/applets/internal/num"
	"github.com/xo/hail/applets/internal/walk"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Shred is the applet shred.
var Shred = &applet.Command{Name: "shred", Run: run}

// How --remove removes a file.
const (
	removeNone = iota
	removeUnlink
	removeWipe
	removeWipeSync
)

// patterns are the patterns of three bytes that a pass can write.
var patterns = []uint32{
	0x000000, 0xffffff, 0x555555, 0xaaaaaa,
	0x249249, 0x492492, 0x924924, 0x6db6db, 0xb6db6d, 0xdb6db6,
	0x111111, 0x222222, 0x333333, 0x444444, 0x666666, 0x777777,
	0x888888, 0x999999, 0xbbbbbb, 0xcccccc, 0xdddddd, 0xeeeeee,
}

// random marks a pass of random data.
const random = 1 << 31

// nameChars are the characters of the names that a wipe gives a file, in
// the order that it tries them.
const nameChars = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz_."

// shredder holds the options of one run of shred.
type shredder struct {
	inv     *applet.Invocation
	passes  uint64
	force   bool
	exact   bool
	zero    bool
	verbose bool
	remove  int
	size    int64
	rnd     io.Reader
}

// run runs shred.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	s := &shredder{inv: inv, size: -1}
	var passesText, sizeText, source string
	var sizeSet bool
	passesText = "3"
	words := []string{"unlink", "wipe", "wipesync"}
	setRemove := func(_ *ox.Context, v string) error {
		if v == "" && !argmatch.HasValue(inv.Args[1:], "remove") {
			s.remove = removeWipeSync
			return nil
		}
		i := argmatch.Match(v, words, nil)
		if i < 0 {
			return argmatch.Fail(inv, 1, "--remove", v, i, words, nil)
		}
		s.remove = removeUnlink + i
		return nil
	}
	files, res, ok := inv.Parse(applet.Spec{
		Usage:    "write over each FILE, to make its data hard to get back, and remove it with -u",
		Operands: "FILE...",
		Flags: ox.Flags().
			Bool("force", "change the permissions to allow the writes", ox.Short("f"), ox.Bind(&s.force)).
			String("iterations", "write over each file N times", ox.Short("n"), ox.Spec("N"), ox.Bind(&passesText)).
			String("random-source", "take the random bytes from FILE", ox.Spec("FILE"), ox.Bind(&source)).
			String("size", "write over SIZE bytes, with a suffix such as K, M or G", ox.Short("s"), ox.Spec("SIZE"), ox.BindSet(&sizeText, &sizeSet)).
			Hook("u", "remove each file after the writes, as --remove=wipesync", func(*ox.Context) { s.remove = removeWipeSync }, ox.Short("u"), ox.ShortOnly()).
			Var("remove", "remove each file after the writes, as HOW says: unlink, wipe or wipesync", ox.HookT, ox.Default(setRemove), ox.OptionalValue("HOW")).
			Bool("verbose", "report each pass", ox.Short("v"), ox.Bind(&s.verbose)).
			Bool("exact", "do not round the size up to a whole block", ox.Short("x"), ox.Bind(&s.exact)).
			Bool("zero", "end with a pass of zeros, to hide the shred", ox.Short("z"), ox.Bind(&s.zero)),
	})
	if !ok {
		return res
	}
	n, err := num.Parse(passesText, "")
	if err != nil || strings.HasPrefix(passesText, "-") {
		inv.Errorf("invalid number of passes: %s", inv.Quote(passesText))
		return applet.Exit(1)
	}
	s.passes = n
	if sizeSet {
		v, err := num.ParseC(sizeText, "bcEGkKMPTwYZ0")
		if err != nil || v > 1<<63-1 || strings.HasPrefix(sizeText, "-") {
			inv.Errorf("invalid file size: %s", inv.Quote(sizeText))
			return applet.Exit(1)
		}
		s.size = int64(v)
	}
	if len(files) == 0 {
		return inv.Usage(1, "missing file operand")
	}
	s.rnd = crand.Reader
	if source != "" {
		f, err := inv.Open(source)
		if err != nil {
			inv.Errorf("%s: %s", inv.QuoteFile(source), applet.ErrorText(err))
			return applet.Exit(1)
		}
		defer f.Close()
		s.rnd = f
	}
	status := 0
	for _, p := range files {
		if ctx.Err() != nil {
			break
		}
		if !s.shred(ctx, p) {
			status = 1
		}
	}
	return applet.Exit(status)
}

// note writes a message of -v about the file p.
func (s *shredder) note(p, format string, args ...any) {
	if s.verbose {
		s.inv.Errorf("%s: %s", s.inv.QuoteFile(p), fmt.Sprintf(format, args...))
	}
}

// fail writes the error err about the file p.
func (s *shredder) fail(p, what string, err error) {
	s.inv.Errorf("%s: %s: %s", s.inv.QuoteFile(p), what, applet.ErrorText(err))
}

// plan returns the passes: a pattern, or random.
func (s *shredder) plan() []uint32 {
	n := int(s.passes)
	var list []uint32
	if n <= 3 {
		for range n {
			list = append(list, random)
		}
	} else {
		order := rand.Perm(len(patterns))
		k := 0
		for i := range n {
			if i == 0 || i == n-1 || i%10 == 0 {
				list = append(list, random)
				continue
			}
			list = append(list, patterns[order[k%len(order)]])
			k++
		}
	}
	if s.zero {
		list = append(list, 0)
	}
	return list
}

// shred writes over the file p, and removes it with --remove. It reports
// whether it passed.
func (s *shredder) shred(ctx context.Context, p string) bool {
	inv := s.inv
	if p == "-" {
		s.fail(p, "failed to open for writing", errors.ErrUnsupported)
		return false
	}
	d, base, err := s.parent(p)
	if err != nil {
		s.fail(p, "failed to open for writing", applet.Unwrap(err))
		return false
	}
	defer d.Close()
	if info, err := inv.Stat(p); err == nil && info.Mode()&fs.ModeNamedPipe != 0 {
		// An open of a pipe that no program reads waits without end.
		s.inv.Errorf("%s: invalid file type", inv.QuoteFile(p))
		return false
	}
	f, err := inv.OpenFile(p, vfs.O_WRONLY, 0)
	if err != nil && s.force && errors.Is(err, fs.ErrPermission) {
		if s.unlock(d, p, base) {
			f, err = inv.OpenFile(p, vfs.O_WRONLY, 0)
		}
	}
	if err != nil {
		s.fail(p, "failed to open for writing", applet.Unwrap(err))
		return false
	}
	if !entryIs(d, base, f) {
		_ = f.Close()
		s.fail(p, "failed to open for writing", syscall.ENOENT)
		return false
	}
	ok := s.passesOn(ctx, p, f)
	if cerr := f.Close(); cerr != nil && ok {
		s.fail(p, "failed to close", cerr)
		ok = false
	}
	if ok && s.remove != removeNone {
		ok = s.wipe(d, p, base)
	}
	return ok
}

// parent opens the directory of the file p, and returns it with the name of
// the file in it. The renames and the removal go through this directory, so
// that a link that replaces a part of p while shred writes leads to no other
// file (D56).
func (s *shredder) parent(p string) (dir, string, error) {
	fsys, name, err := walk.ParentName(s.inv, p)
	if err != nil {
		return nil, "", err
	}
	base := path.Base(p)
	d, err := vfs.OpenDir(fsys, name)
	if errors.Is(err, errors.ErrUnsupported) {
		return pathDir{fsys, name}, base, nil
	}
	return d, base, err
}

// unlock makes the file p, the entry base of d, writable. It reports whether
// it passed.
func (s *shredder) unlock(d dir, p, base string) bool {
	err := d.Chmod(base, 0o200)
	if errors.Is(err, syscall.ELOOP) {
		fsys, name, rerr := s.inv.Resolve(p)
		return rerr == nil && vfs.Chmod(fsys, name, 0o200) == nil
	}
	return err == nil
}

// entryIs reports whether the open file f is the entry base of d. An entry
// that is a symbolic link passes, because shred writes to its target.
func entryIs(d dir, base string, f vfs.File) bool {
	entry, err := d.Lstat(base)
	if err != nil {
		return false
	}
	info, err := f.Stat()
	return err == nil && (entry.Mode()&fs.ModeSymlink != 0 || vfs.SameFile(entry, info))
}

// dir holds the operations of [vfs.Dir] that shred needs.
type dir interface {
	Lstat(name string) (fs.FileInfo, error)
	Rename(oldname, newname string) error
	Remove(name string, dir bool) error
	Chmod(name string, mode fs.FileMode) error
	Close() error
}

// pathDir is the directory name of fsys by its path, for a system that opens
// no directories.
type pathDir struct {
	fsys fs.FS
	name string
}

// Lstat returns the information of the entry name.
func (d pathDir) Lstat(name string) (fs.FileInfo, error) {
	return fs.Lstat(d.fsys, path.Join(d.name, name))
}

// Rename gives the entry oldname the name newname.
func (d pathDir) Rename(oldname, newname string) error {
	return vfs.Rename(d.fsys, path.Join(d.name, oldname), path.Join(d.name, newname))
}

// Remove removes the entry name.
func (d pathDir) Remove(name string, _ bool) error {
	return vfs.Remove(d.fsys, path.Join(d.name, name))
}

// Chmod sets the mode of the entry name.
func (d pathDir) Chmod(name string, mode fs.FileMode) error {
	return vfs.Chmod(d.fsys, path.Join(d.name, name), mode)
}

// Close does nothing.
func (pathDir) Close() error {
	return nil
}

// passesOn writes the passes on the open file f of p.
func (s *shredder) passesOn(ctx context.Context, p string, f vfs.File) bool {
	info, err := f.Stat()
	if err != nil {
		s.fail(p, "fstat failed", err)
		return false
	}
	size := info.Size()
	if s.size >= 0 {
		size = s.size
	} else if !s.exact && info.Mode().IsRegular() {
		block := int64(512)
		if st, ok := vfs.StatOf(info); ok && st.Blksize > 0 {
			block = st.Blksize
		}
		if size%block != 0 {
			size += block - size%block
		}
	}
	seeker, ok := f.(io.Seeker)
	if !ok {
		s.fail(p, "cannot seek", errors.ErrUnsupported)
		return false
	}
	list := s.plan()
	buf := make([]byte, 64*1024)
	for i, pat := range list {
		if ctx.Err() != nil {
			return false
		}
		name := "random"
		if pat != random {
			name = fmt.Sprintf("%06x", pat)
		}
		s.note(p, "pass %d/%d (%s)...", i+1, len(list), name)
		if pat != random {
			for j := range buf {
				buf[j] = byte(pat >> (16 - 8*(j%3)))
			}
		}
		if _, err := seeker.Seek(0, io.SeekStart); err != nil {
			s.fail(p, "cannot rewind", err)
			return false
		}
		for off := int64(0); off < size; {
			n := int64(len(buf))
			if size-off < n {
				n = size - off
			}
			chunk := buf[:n]
			if pat == random {
				if _, err := io.ReadFull(s.rnd, chunk); err != nil {
					s.fail(p, "failed to read the random source", err)
					return false
				}
			} else if r := off % 3; r != 0 {
				// Keep the pattern in phase with the offset.
				for j := range chunk {
					chunk[j] = byte(pat >> (16 - 8*((int(off)+j)%3)))
				}
			}
			if _, err := f.Write(chunk); err != nil {
				s.inv.Errorf("%s: error writing at offset %d: %s", s.inv.QuoteFile(p), off, applet.ErrorText(applet.Unwrap(err)))
				return false
			}
			off += n
		}
		if syncer, ok := f.(interface{ Sync() error }); ok {
			_ = syncer.Sync()
		}
	}
	return true
}

// wipe removes the file p, the entry base of d, as --remove says. With wipe and wipesync, it
// first gives the file shorter and shorter names.
func (s *shredder) wipe(d dir, p, base string) bool {
	s.note(p, "removing")
	cur, curPath := base, p
	if s.remove != removeUnlink {
		pdir, _ := path.Split(p)
		for l := len(base); l > 0; l-- {
			next, ok := freeName(d, l)
			if !ok {
				continue
			}
			if err := d.Rename(cur, next); err != nil {
				continue
			}
			if s.remove == removeWipeSync {
				if fsys, _, err := s.inv.Resolve(p); err == nil {
					_ = vfs.Sync(fsys)
				}
			}
			s.note(curPath, "renamed to %s", pdir+next)
			cur, curPath = next, pdir+next
		}
	}
	if err := d.Remove(cur, false); err != nil {
		s.fail(p, "failed to remove", applet.Unwrap(err))
		return false
	}
	s.note(p, "removed")
	return true
}

// freeName returns the first name of l characters of nameChars that no
// file in d has.
func freeName(d dir, l int) (string, bool) {
	idx := make([]int, l)
	for range 1 << 16 {
		b := make([]byte, l)
		for i, v := range idx {
			b[i] = nameChars[v]
		}
		name := string(b)
		if _, err := d.Lstat(name); errors.Is(err, fs.ErrNotExist) {
			return name, true
		}
		// The next name, as an odometer turns.
		i := l - 1
		for i >= 0 {
			idx[i]++
			if idx[i] < len(nameChars) {
				break
			}
			idx[i] = 0
			i--
		}
		if i < 0 {
			return "", false
		}
	}
	return "", false
}
