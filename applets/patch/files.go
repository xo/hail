package patch

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/backup"
	"github.com/xo/hail/vfs"
)

// read returns the content of the file name.
func (p *patcher) read(name string) ([]byte, error) {
	f, err := p.inv.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var b bytes.Buffer
	if _, err := b.ReadFrom(f); err != nil {
		return nil, &fs.PathError{Op: "read", Path: name, Err: applet.Unwrap(err)}
	}
	return b.Bytes(), nil
}

// openOutput opens the file of -o, or takes the standard output for "-".
func (p *patcher) openOutput() error {
	if p.o.output == "-" {
		p.out = p.inv.Stdout
		return nil
	}
	if err := p.beneath(p.o.output); err != nil {
		return err
	}
	f, err := p.inv.OpenFile(p.o.output, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	p.out = f
	return nil
}

// close closes the files of -o and -r. It returns the first error.
func (p *patcher) close() error {
	var err error
	if f, ok := p.out.(vfs.File); ok && p.o.output != "-" {
		err = f.Close()
	}
	if p.rej != nil {
		err = errors.Join(err, p.rej.Close())
	}
	return err
}

// backupName returns the name of the backup of the file name. -B, -Y and -z
// ask for the simple method, whatever -V says.
func (p *patcher) backupName(name string) (string, error) {
	o := p.o
	dir, base := path.Split(name)
	named := o.prefix != "" || o.basePrefix != ""
	switch {
	case named || o.suffix != "":
		return o.prefix + dir + o.basePrefix + base + o.suffix, nil
	case o.control == backup.Simple:
		return name + p.simpleSuffix(), nil
	}
	mode := o.control
	if mode == backup.None {
		// GNU patch makes a numbered backup for "none".
		mode = backup.Numbered
	}
	// The method reads the directory, which a new file does not always have.
	if err := p.mkdirs(path.Dir(name)); err != nil {
		return "", err
	}
	fsys, rname, err := p.inv.Resolve(name)
	if err != nil {
		return "", err
	}
	bak, err := backup.Name(fsys, rname, mode, p.simpleSuffix())
	return dir + strings.TrimPrefix(bak, strings.TrimSuffix(rname, path.Base(rname))), err
}

// simpleSuffix returns the suffix of a simple backup without -B, -Y and -z.
func (p *patcher) simpleSuffix() string {
	if s, ok := p.inv.Env.Lookup("SIMPLE_BACKUP_SUFFIX"); ok && s != "" {
		return s
	}
	return ".orig"
}

// moveBackup makes the backup bak of the target t, which the run is about to
// replace or remove. For a new file it makes an empty backup. It does nothing
// when bak is "", and returns the text of a fatal error.
func (p *patcher) moveBackup(t *target, bak string) string {
	if bak == "" {
		return ""
	}
	if t.fi == nil {
		return p.copyBackup(t, bak)
	}
	err := p.allowed(bak)
	if errors.Is(err, syscall.EXDEV) {
		return p.cannotCreate(bak, err)
	}
	if err == nil {
		err = p.backupDirs(t.name, bak)
	}
	if err == nil {
		err = p.rename(t.name, bak)
	}
	if errors.Is(err, syscall.EXDEV) {
		// The backup goes to another file system.
		return p.copyBackup(t, bak)
	}
	if err != nil {
		return "Can't rename file " + p.inv.QuoteFile(t.name) + " to " + p.inv.QuoteFile(bak) + " : " + errText(err)
	}
	return ""
}

// backupDirs makes the directories of the backup bak of the file name, when -B
// or -Y names a directory. A "/" in the suffix of -z alone makes none, as in
// GNU patch.
func (p *patcher) backupDirs(name, bak string) error {
	dir, _ := path.Split(name)
	if p.o.prefix != "" && strings.Contains(p.o.prefix+dir, "/") || strings.Contains(p.o.basePrefix, "/") {
		return p.mkdirs(path.Dir(bak))
	}
	return nil
}

// rename renames the file name to the name to.
func (p *patcher) rename(name, to string) error {
	fsys, from, err := p.inv.Resolve(name)
	if err != nil {
		return err
	}
	tofs, rto, err := p.inv.Resolve(to)
	if err != nil {
		return err
	}
	if fsys != tofs {
		return syscall.EXDEV
	}
	return vfs.Rename(fsys, from, rto)
}

// copyBackup copies the target t to the backup bak, with its mode and its
// times. For a file that does not exist it makes an empty backup. It does
// nothing when bak is "", and returns the text of a fatal error.
func (p *patcher) copyBackup(t *target, bak string) string {
	if bak == "" {
		return ""
	}
	err := p.allowed(bak)
	if err == nil {
		err = p.backupDirs(t.name, bak)
	}
	if err != nil {
		return p.cannotCreate(bak, err)
	}
	fsys, rname, err := p.inv.Resolve(bak)
	if err != nil {
		return p.cannotCreate(bak, err)
	}
	flag, perm := vfs.O_TRUNC|vfs.O_NONBLOCK, fs.FileMode(0o600)
	if t.fi == nil {
		if fi, err := fs.Lstat(fsys, rname); err == nil && !fi.IsDir() {
			_ = vfs.Remove(fsys, rname)
		}
		flag, perm = vfs.O_EXCL, 0o666
	}
	// A link in the place of the backup can lead anywhere, so the applet
	// does not follow it.
	f, err := p.inv.OpenFile(bak, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_NOFOLLOW|flag, perm)
	if err != nil {
		return p.cannotCreate(bak, err)
	}
	_, err = f.Write(t.data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && t.fi != nil {
		if err = vfs.Chmod(fsys, rname, t.fi.Mode().Perm()); err == nil {
			err = vfs.Chtimes(fsys, rname, t.fi.ModTime(), t.fi.ModTime(), false)
		}
	}
	if err != nil {
		return "Can't write file " + p.inv.QuoteFile(bak) + " : " + errText(err)
	}
	return ""
}

// cannotCreate returns the text of a fatal error for the new file name.
func (p *patcher) cannotCreate(name string, err error) string {
	return "Can't create file " + p.inv.QuoteFile(name) + " : " + errText(err)
}

// rejectName returns the file of the rejects of the file name: the file of
// -r, or the name of the output with ".rej".
func (p *patcher) rejectName(name string) string {
	switch {
	case p.o.rejectSet:
		return p.o.reject
	case p.o.outputSet:
		return p.o.output + ".rej"
	}
	return name + ".rej"
}

// writeRejects writes the hunks hs of the header h, each moved by its offset
// in offsets, to the file rej, or adds them to the file rej of this run. It
// returns the text of a fatal error.
func (p *patcher) writeRejects(rej string, h *header, hs []*hunk, offsets []int) string {
	f := h.format
	if p.o.rejectFormat != anyFormat {
		f = p.o.rejectFormat
	}
	var b bytes.Buffer
	if h.index != "" && (p.named || h.old.name == "" && h.new.name == "") {
		b.WriteString("Index: " + h.index + "\n")
	}
	marks := [2]string{"*** ", "--- "}
	if f == unified {
		marks = [2]string{"--- ", "+++ "}
	}
	b.WriteString(marks[0] + h.old.line() + marks[1] + h.new.line())
	for i, k := range hs {
		off := 0
		if offsets != nil {
			off = offsets[i]
		}
		if f == unified {
			k.writeUnified(&b, off)
		} else {
			k.writeContext(&b, off)
		}
	}
	if p.o.rejectSet {
		return p.writeRejectFile(rej, b.Bytes())
	}
	var err error
	if p.rejected[rej] {
		err = p.appendFile(rej, b.Bytes())
	} else if err = p.allowed(rej); err == nil {
		err = p.write(rej, b.Bytes(), 0o666&^p.inv.Umask, nil)
	}
	p.rejected[rej] = true
	if err != nil {
		return p.cannotCreate(rej, err)
	}
	return ""
}

// writeRejectFile writes data to the file rej of -r, which stays open for the
// rejects of the next file. It does not follow a link.
func (p *patcher) writeRejectFile(rej string, data []byte) string {
	if p.rej == nil {
		err := p.allowed(rej)
		if err == nil {
			p.rej, err = p.inv.OpenFile(rej, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC|vfs.O_NOFOLLOW, 0o666)
		}
		if err != nil {
			p.rej = nil
			return p.cannotCreate(rej, err)
		}
	}
	if _, err := p.rej.Write(data); err != nil {
		return "write error : " + errText(err)
	}
	return ""
}

// writeText writes the text of a line, and the line that says that it has no
// newline. GNU patch 2.8.1 leaves out that line, and the next line of its
// rejects then follows on the same line.
func writeText(b *bytes.Buffer, text []byte) {
	b.Write(text)
	if !bytes.HasSuffix(text, []byte("\n")) {
		b.WriteString("\n\\ No newline at end of file\n")
	}
}

// writeUnified writes the hunk h, moved by off lines, as a unified diff. In
// each change, the lines that go come first.
func (h *hunk) writeUnified(b *bytes.Buffer, off int) {
	span := func(start, count int) string {
		if count == 1 {
			return fmt.Sprint(start + off)
		}
		return fmt.Sprintf("%d,%d", start+off, count)
	}
	fmt.Fprintf(b, "@@ -%s +%s @@%s", span(h.oldStart, h.oldCount), span(h.newStart, h.newCount), h.rest)
	i, j := 0, 0
	for i < len(h.old) || j < len(h.new) {
		switch {
		case i < len(h.old) && h.old[i].kind != ' ':
			b.WriteByte('-')
			writeText(b, h.old[i].text)
			i++
		case j < len(h.new) && h.new[j].kind != ' ':
			b.WriteByte('+')
			writeText(b, h.new[j].text)
			j++
		default:
			if i < len(h.old) {
				b.WriteByte(' ')
				writeText(b, h.old[i].text)
			}
			i++
			j++
		}
	}
}

// writeContext writes the hunk h, moved by off lines, as a context diff. For
// a normal diff and for a context diff of the old style, the headers have the
// form that GNU patch gives them, with no stars and with five dashes.
func (h *hunk) writeContext(b *bytes.Buffer, off int) {
	span := func(start, count int) string {
		switch count {
		case 0:
			return "0"
		case 1:
			return fmt.Sprint(start + off)
		}
		return fmt.Sprintf("%d,%d", start+off, start+off+count-1)
	}
	side := func(ls []line, wrong, right byte) {
		for _, l := range ls {
			if l.kind == wrong {
				l.kind = right
			}
			b.WriteByte(l.kind)
			b.WriteByte(' ')
			writeText(b, l.text)
		}
	}
	stars, dashes := "", " -----"
	if h.ends {
		stars, dashes = " ****", " ----"
	}
	fmt.Fprintf(b, "***************%s*** %s%s\n", h.rest, span(h.oldStart, h.oldCount), stars)
	side(h.old, '+', '-')
	fmt.Fprintf(b, "--- %s%s\n", span(h.newStart, h.newCount), dashes)
	side(h.new, '-', '+')
}

// appendFile adds data to the end of the file name.
func (p *patcher) appendFile(name string, data []byte) error {
	f, err := p.inv.OpenFile(name, vfs.O_WRONLY|vfs.O_APPEND|vfs.O_CREATE|vfs.O_NOFOLLOW, 0o666)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// write writes data to the file name with the mode perm. It writes a new
// file beside it and renames that over it, so that a file that is read only
// takes the patch. It makes the directories that the name needs. Before the
// rename it calls ready, unless ready is nil, and stops when ready returns
// false.
func (p *patcher) write(name string, data []byte, perm fs.FileMode, ready func() bool) error {
	if err := p.mkdirs(path.Dir(name)); err != nil {
		return err
	}
	fsys, rname, err := p.inv.Resolve(name)
	if err != nil {
		return err
	}
	tmp := path.Join(path.Dir(rname), "."+path.Base(rname)+".patch")
	var f vfs.File
	var done func()
	for i := 0; ; i++ {
		f, done, err = p.inv.OpenUnfinishedIn(fsys, tmp, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, perm)
		if !errors.Is(err, fs.ErrExist) || i == 100 {
			break
		}
		tmp = path.Join(path.Dir(rname), fmt.Sprintf(".%s.patch%d", path.Base(rname), i))
	}
	if err != nil {
		return err
	}
	defer done()
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = vfs.Chmod(fsys, tmp, perm)
	}
	if err == nil && ready != nil && !ready() {
		_ = vfs.Remove(fsys, tmp)
		return nil
	}
	if err == nil {
		err = vfs.Rename(fsys, tmp, rname)
	}
	if err != nil {
		_ = vfs.Remove(fsys, tmp)
	}
	return err
}

// mkdirs makes the directory dir and the directories above it.
func (p *patcher) mkdirs(dir string) error {
	if dir == "." || dir == "/" || dir == "" {
		return nil
	}
	if fi, err := p.inv.Stat(dir); err == nil {
		if fi.IsDir() {
			return nil
		}
		return &fs.PathError{Op: "mkdir", Path: dir, Err: syscall.ENOTDIR}
	}
	if err := p.mkdirs(path.Dir(dir)); err != nil {
		return err
	}
	fsys, name, err := p.inv.Resolve(dir)
	if err != nil {
		return err
	}
	if err := vfs.Mkdir(fsys, name, 0o777&^p.inv.Umask); err != nil && !errors.Is(err, fs.ErrExist) {
		return &fs.PathError{Op: "mkdir", Path: dir, Err: applet.Unwrap(err)}
	}
	return nil
}

// remove removes the file name, unless its backup took it away, and then
// each directory above it that is empty. It returns the text of a fatal
// error.
func (p *patcher) remove(name string) string {
	fsys, rname, err := p.inv.Resolve(name)
	if err == nil {
		err = vfs.Remove(fsys, rname)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "Can't remove file " + p.inv.QuoteFile(name) + " : " + errText(err)
	}
	for dir := path.Dir(name); dir != "." && dir != "/" && !strings.HasSuffix(dir, ".."); dir = path.Dir(dir) {
		fsys, rname, err := p.inv.Resolve(dir)
		if err != nil {
			return ""
		}
		ents, err := fs.ReadDir(fsys, rname)
		if err != nil || len(ents) > 0 || vfs.Remove(fsys, rname) != nil {
			return ""
		}
	}
	return ""
}
