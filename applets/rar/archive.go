package rar

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/magic/compress/rar"
)

// maxDictionary is the largest dictionary that the program takes without
// -md or -mdx, as in RAR.
const maxDictionary = 4 << 30

// archive is an archive that is open.
type archive struct {
	p *program
	// path is the path of the first volume that is open.
	path string
	vols []*volume
	// r reads all volumes.
	r *rar.Reader
	// files holds the files of each volume, as indexes of r.Files.
	files [][]int
	// ends holds the end of the data of each file of a volume.
	ends [][]int64
	// total is the size of the archive for the percentages.
	total int64
	// missing is the name of the volume that is not there, or "".
	missing string
	// cut is true when the end of the archive is gone, and damaged when a
	// header is damaged. Then r reads what is left, and lost holds the
	// name of a file that the end cuts.
	cut, damaged bool
}

// close closes the files of the archive.
func (a *archive) close() {
	for _, v := range a.vols {
		_ = v.f.Close()
	}
}

// openVolume opens the file name, and does not read it.
func (p *program) openVolume(name string) (*volume, error) {
	// The new archive replaces this one while it is open, which Windows allows
	// only with this flag.
	f, err := p.inv.OpenFile(name, vfs.O_RDONLY|vfs.O_SHARE_DELETE, 0)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err == nil && fi.IsDir() {
		err = syscall.EISDIR
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	v := &volume{path: name, size: fi.Size(), f: f}
	if ra, ok := f.(io.ReaderAt); ok && fi.Mode().IsRegular() {
		v.r = ra
		return v, nil
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, memoryLimit+1))
	if err == nil && len(b) > memoryLimit {
		err = syscall.ENOMEM
	}
	if err != nil {
		return nil, err
	}
	v.r, v.size, v.f = strings.NewReader(string(b)), int64(len(b)), io.NopCloser(nil)
	return v, nil
}

// archivePath returns the path of the archive name: with .rar at its end,
// when no file has the name without it.
func (p *program) archivePath(name string) string {
	if fi, err := p.inv.Stat(name); err == nil && !fi.IsDir() {
		return name
	}
	if strings.Contains(path.Base(name), ".") && !p.exists(name+".rar") {
		return name
	}
	return name + ".rar"
}

// newPath returns the path of a new archive.
func newPath(name string) string {
	base := path.Base(name)
	if strings.HasSuffix(name, ".") {
		return strings.TrimSuffix(name, ".")
	}
	if strings.Contains(base, ".") {
		return name
	}
	return name + ".rar"
}

// errNotArchive is the error of a file that is not an archive.
var errNotArchive = errors.New("not RAR archive")

// open opens the archive in the file name, and with all the volumes after
// it when it is one of a set. It writes the errors, and returns nil after
// one.
func (p *program) open(name string, all bool) (*archive, error) {
	v, err := p.openVolume(name)
	if err != nil {
		p.complain("\nCannot open %s\n%s", shown(name), applet.ErrorText(applet.Unwrap(err)))
		return nil, err
	}
	a := &archive{p: p, path: name, vols: []*volume{v}}
	if err := a.readHeaders(v); err != nil {
		a.close()
		return nil, err
	}
	if all && v.arc.Volume {
		if err := a.addVolumes(); err != nil {
			a.close()
			return nil, err
		}
	}
	if err := a.join(); err != nil {
		a.close()
		return nil, err
	}
	return a, nil
}

// options returns the options to read an archive.
func (p *program) readerOptions() *rar.ReaderOptions {
	return &rar.ReaderOptions{Password: p.password, MaxDictionary: max(p.o.maxDictionary, maxDictionary)}
}

// isFormat reports whether err says that the file is not a whole archive.
func isFormat(err error) bool {
	return errors.Is(err, rar.ErrFormat) || errors.Is(err, rar.ErrCorrupt) || errors.Is(err, rar.ErrChecksum)
}

// readHeaders reads the headers of the volume v. It asks for the password
// when they are encrypted.
func (a *archive) readHeaders(v *volume) error {
	p := a.p
	for range 1000 {
		v.headers, v.scanned = nil, false
		r, err := rar.NewReader(v, v.size, p.readerOptions())
		if err == nil {
			v.arc = r
			a.cut = a.cut || r.Truncated && !a.wholeBlocks(v)
			return nil
		}
		if errors.Is(err, rar.ErrPassword) && !errors.Is(err, rar.ErrWrongPassword) || errors.Is(err, rar.ErrWrongPassword) && !p.o.hasPassword {
			if errors.Is(err, rar.ErrWrongPassword) {
				p.complain("\nThe specified password is incorrect.")
			}
			if p.o.noPassword {
				p.complain("\nIncorrect password for %s", shown(v.path))
				p.count(statusPassword)
				return errPassword
			}
			if p.password, err = p.readPassword(v.path); err != nil {
				return err
			}
			p.hasPassword = true
			continue
		}
		if errors.Is(err, rar.ErrWrongPassword) {
			if a.format(v) < rar.RAR50 {
				p.complain("\nChecksum error in the encrypted file %s. Corrupt file or wrong password.", shown(v.path))
				p.count(statusChecksum)
				return errPassword
			}
			p.complain("\nIncorrect password for %s", shown(v.path))
			p.count(statusPassword)
			return errPassword
		}
		if !isFormat(err) || a.format(v) == 0 {
			return errNotArchive
		}
		return a.salvage(v, err)
	}
	return errPassword
}

// errPassword is the error of an archive whose password is not known, after
// its message.
var errPassword = errors.New("wrong password")

// format returns the format that the first bytes of v name, or 0.
func (a *archive) format(v *volume) rar.Format {
	b := make([]byte, min(v.size, 1<<20))
	n, _ := v.r.ReadAt(b, 0)
	s := string(b[:n])
	switch {
	case strings.Contains(s, "Rar!\x1a\x07\x01\x00"):
		return rar.RAR50
	case strings.Contains(s, "Rar!\x1a\x07\x00"):
		return rar.RAR15
	}
	return 0
}

// salvage reads what is left of a damaged archive. It gives an archive that
// is cut an end. For another damage, the library makes a new archive from
// the headers that are good.
func (a *archive) salvage(v *volume, cause error) error {
	p := a.p
	if strings.Contains(cause.Error(), "cut short") && a.format(v) != 0 {
		if err := a.endCut(v); err == nil {
			a.cut = true
			return nil
		}
	}
	f, _, err := p.openTemp(p.tempBase(path.Join(p.scratch(v.path), "rar")), 0o600)
	if err != nil {
		return errNotArchive
	}
	_, err = rar.Repair(f, v, v.size, &rar.RepairOptions{Password: p.password, TempFile: p.spool(v.path)})
	size, serr := f.size()
	if err != nil || serr != nil {
		_ = f.Close()
		return errNotArchive
	}
	_ = v.f.Close()
	v.r, v.f, v.size, v.headers = f, f, size, nil
	r, err := rar.NewReader(v, size, p.readerOptions())
	if err != nil {
		return errNotArchive
	}
	v.arc = r
	a.damaged = true
	return nil
}

// wholeBlocks reports whether the volume v ends after a whole block. Then
// only the end block is not there, which RAR takes.
func (a *archive) wholeBlocks(v *volume) bool {
	c, err := cutReader(v, v.arc.Format)
	return err == nil && c.at == v.size
}

// endCut reads the volume v, which is cut, as if an end block came after
// what is there.
func (a *archive) endCut(v *volume) error {
	c, err := cutReader(v, a.format(v))
	if err != nil {
		return err
	}
	old, size := v.r, v.size
	v.r, v.size, v.headers = c, c.size(), nil
	r, err := rar.NewReader(v, v.size, a.p.readerOptions())
	if err != nil {
		v.r, v.size, v.headers = old, size, nil
		return err
	}
	v.arc = r
	return nil
}

// scratch returns a folder for a temporary file of a command that only
// reads: TMPDIR or /tmp when it is there, and else the folder of name.
func (p *program) scratch(name string) string {
	for _, d := range []string{p.inv.Env.Get("TMPDIR"), "/tmp"} {
		if d == "" {
			continue
		}
		if fi, err := p.inv.Stat(d); err == nil && fi.IsDir() {
			return d
		}
	}
	return path.Dir(name)
}

// addVolumes opens the other volumes of the set. It starts with the first
// one when it is there.
func (a *archive) addVolumes() error {
	p, v := a.p, a.vols[0]
	k := v.arc.VolumeNumber
	if k < 0 {
		k = oldNumber(v.path)
	}
	// The first volume that has all the volumes after it.
	first := v.path
	for i := 1; i <= k; i++ {
		name := volumePath(v.path, v.arc.Format, -i)
		if !p.exists(name) {
			break
		}
		first = name
	}
	if first != v.path {
		f, err := p.openVolume(first)
		if err != nil {
			return errNotArchive
		}
		a.vols[0] = f
		_ = v.f.Close()
		if err := a.readHeaders(f); err != nil {
			return err
		}
		v = f
	}
	for i := 1; v.more() || v.arc.Truncated && v.arc.Volume; i++ {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		name := volumePath(a.vols[0].path, v.arc.Format, i)
		next, err := p.openVolume(name)
		if err != nil {
			a.missing = name
			return nil
		}
		a.vols = append(a.vols, next)
		if err := a.readHeaders(next); err != nil {
			if !errors.Is(err, errNotArchive) {
				return err
			}
			_ = next.f.Close()
			a.vols = a.vols[:len(a.vols)-1]
			a.missing = name
			return nil
		}
		v = next
	}
	return nil
}

// oldNumber returns the number of a volume from its name, as RAR 1.5 to 2.x
// name them: 0 for a.rar, 1 for a.r00 and so on.
func oldNumber(name string) int {
	if start, end, ok := digits(name); ok && strings.HasSuffix(strings.ToLower(name[:start]), ".part") {
		n, err := strconv.Atoi(name[start:end])
		if err != nil {
			return 0
		}
		return n - 1
	}
	ext := strings.ToLower(path.Ext(name))
	if len(ext) == 4 && ext[1] >= 'r' && isDigits(ext[2:]) {
		n, _ := strconv.Atoi(ext[2:])
		return int(ext[1]-'r')*100 + n + 1
	}
	return 0
}

// isDigits reports whether s has only digits.
func isDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// digits returns the place of the last digits of the name of a volume,
// before its extension.
func digits(name string) (start, end int, ok bool) {
	end = len(name) - len(path.Ext(name))
	base := strings.LastIndexByte(name, '/') + 1
	for end > base && (name[end-1] < '0' || name[end-1] > '9') {
		end--
	}
	start = end
	for start > base && name[start-1] >= '0' && name[start-1] <= '9' {
		start--
	}
	return start, end, start < end
}

// volumePath returns the path of the volume that is step volumes after the
// volume name.
func volumePath(name string, format rar.Format, step int) string {
	start, end, ok := digits(name)
	parted := ok && strings.HasSuffix(strings.ToLower(name[:start]), ".part")
	if parted || ok && format >= rar.RAR50 {
		n, err := strconv.Atoi(name[start:end])
		if err != nil {
			return name
		}
		rest := name[end:]
		if step > 0 && strings.EqualFold(path.Ext(rest), ".sfx") {
			rest = rest[:len(rest)-4] + ".rar"
		}
		return name[:start] + fmt.Sprintf("%0*d", end-start, max(n+step, 0)) + rest
	}
	base := strings.TrimSuffix(name, path.Ext(name))
	n := oldNumber(name) + step
	if n <= 0 {
		return base + ".rar"
	}
	return fmt.Sprintf("%s.%c%02d", base, 'r'+(n-1)/100, (n-1)%100)
}

// startSize is what RAR leaves out of the size of a volume for the
// percentages: about the size of the headers before the first file.
const startSize = 23

// join makes the reader of all volumes.
func (a *archive) join() error {
	a.total, a.files, a.ends = 0, nil, nil
	for _, v := range a.vols {
		ends := v.layout()
		a.total += v.size
		if at := v.arc.RecoveryOffset; at > 0 && v.arc.Format >= rar.RAR50 && len(a.vols) == 1 {
			// The recovery record does not count.
			a.total = at + startSize
		}
		a.ends = append(a.ends, ends)
	}
	a.r = a.vols[0].arc
	a.total -= startSize
	if len(a.vols) > 1 {
		vols := make([]rar.Volume, len(a.vols))
		for i, v := range a.vols {
			vols[i] = rar.Volume{R: v, Size: v.size}
		}
		r, err := rar.NewVolumeReader(vols, a.p.readerOptions())
		if err != nil {
			return errNotArchive
		}
		a.r = r
	}
	// A file that goes on in the next volume is the first file there.
	k := 0
	for i, v := range a.vols {
		list := make([]int, len(v.arc.Files))
		for j := range v.arc.Files {
			if j == 0 && i > 0 && a.goesOn(i-1) {
				k--
			}
			list[j] = min(k, len(a.r.Files)-1)
			k++
		}
		a.files = append(a.files, list)
	}
	if k != len(a.r.Files) {
		// The reader left a part out. Match the names instead.
		a.matchNames()
	}
	return nil
}

// goesOn reports whether the last file of the volume i goes on in the
// volume after it.
func (a *archive) goesOn(i int) bool {
	files, next := a.vols[i].arc.Files, a.vols[i+1].arc.Files
	if len(files) == 0 || len(next) == 0 {
		return false
	}
	f, g := files[len(files)-1], next[0]
	return f.Name == g.Name && f.UnpackedSize == g.UnpackedSize && f.Modified.Equal(g.Modified) && splits(f)
}

// splits reports whether a volume holds only a part of f.
func splits(f *rar.File) bool {
	rc, err := f.Open()
	if err != nil {
		return errors.Is(err, rar.ErrVolume)
	}
	_ = rc.Close()
	return false
}

// matchNames finds the files of each volume by their names.
func (a *archive) matchNames() {
	for i, v := range a.vols {
		for j, f := range v.arc.Files {
			a.files[i][j] = -1
			for k, g := range a.r.Files {
				if g.Name == f.Name {
					a.files[i][j] = k
				}
			}
		}
	}
}

// reopen reads the archive again with the password of p.
func (a *archive) reopen() error {
	for _, v := range a.vols {
		r, err := rar.NewReader(v, v.size, a.p.readerOptions())
		if err != nil {
			return err
		}
		v.arc = r
	}
	first, ends, total := a.files, a.ends, a.total
	if err := a.join(); err != nil {
		return err
	}
	a.files, a.ends, a.total = first, ends, total
	return nil
}

// percentAt returns the percentage of the place at in the volume i.
func (a *archive) percentAt(i int, at int64) int64 {
	for _, v := range a.vols[:i] {
		at += v.size
	}
	if a.total <= 0 {
		return 100
	}
	return min(at*100/a.total, 100)
}

// writeDamage writes the error of an archive that is damaged.
func (a *archive) writeDamage() {
	switch {
	case a.cut:
		a.p.complain("\nUnexpected end of archive")
		a.p.count(statusWarning)
	case a.damaged:
		a.p.complain("\nCorrupt header is found")
		a.p.count(statusChecksum)
	}
}

// zone returns the time t of a file in the time zone of the invocation. The
// formats before RAR 5 hold the local time, which the library reads in the
// zone of the process.
func (p *program) zone(t time.Time, format rar.Format) time.Time {
	if t.IsZero() {
		return t
	}
	if format < rar.RAR50 {
		y, m, d := t.Date()
		h, mi, s := t.Clock()
		return time.Date(y, m, d, h, mi, s, t.Nanosecond(), p.inv.Zone())
	}
	return t.In(p.inv.Zone())
}

// local returns a time whose clock in the zone of the process shows what t
// shows in the zone of the invocation, for an archive of a format before
// RAR 5.
func (p *program) local(t time.Time, format rar.Format) time.Time {
	if t.IsZero() || format == 0 || format >= rar.RAR50 {
		return t
	}
	w := t.In(p.inv.Zone())
	y, m, d := w.Date()
	h, mi, s := w.Clock()
	utc := time.Date(y, m, d, h, mi, s, w.Nanosecond(), time.UTC)
	l := utc
	for range 2 {
		_, off := l.Local().Zone()
		l = utc.Add(-time.Duration(off) * time.Second)
	}
	return l
}

// notFound reports whether err says that a file does not exist.
func notFound(err error) bool { return errors.Is(err, fs.ErrNotExist) }
