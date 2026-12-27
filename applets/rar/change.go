package rar

import (
	"errors"
	"io"
	"path"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/magic/compress/rar"
)

// change runs c, ch, k, rr and rn on the archive name.
func (p *program) change(name string) error {
	o := p.o
	a, err := p.open(name, false)
	if err != nil {
		if errors.Is(err, errNotArchive) {
			p.complain("\nERROR: Bad archive %s\n", shown(name))
			p.setStatus(statusArchive)
			return nil
		}
		return p.openFailed(name, err, true)
	}
	defer a.close()
	p.say("\nProcessing archive %s", shown(name))
	if a.damaged {
		a.writeDamage()
		return nil
	}
	if a.cut {
		a.writeDamage()
	}
	switch v := a.vols[0].arc; {
	case v.Locked:
		_ = p.refuse("Locked archive")
		return nil
	case v.Volume && o.command == "k":
		return p.lockVolume(a)
	case v.Volume:
		_ = p.refuse("Cannot modify volume")
		return nil
	case v.Format < rar.RAR15:
		_ = p.refuse("Cannot modify old format archive")
		return nil
	}
	opts, err := p.writerOptions(a, name)
	if err != nil {
		return err
	}
	modern := opts.Format >= rar.RAR50
	names := make([]string, len(a.r.Files))
	for i, f := range a.r.Files {
		names[i] = f.Name
	}
	switch o.command {
	case "c":
		if opts.Comment, err = p.readComment(name); err != nil {
			return p.ctx.Err()
		}
		p.say("\n")
	case "k":
		opts.Lock = true
	case "rr":
		n := o.count
		if n < 0 {
			n = 3
		}
		p.adjust(n)
		opts.Recovery = recoverySize(n, modern)
	case "rn":
		if !p.renameAll(a.r.Files, names) {
			return nil
		}
	case "ch":
		if o.hasComment {
			if opts.Comment, err = p.readComment(name); err != nil {
				return p.ctx.Err()
			}
			p.say("\n")
		}
		for i := range names {
			if p.wants(a.r.Files[i], a.r.Format) {
				names[i] = o.foldCase(join(storedName(o.inside), names[i]))
			}
		}
	}
	return p.rewrite(a, name, opts, names)
}

// rewrite writes the archive a again with other options and names.
func (p *program) rewrite(a *archive, name string, opts *rar.WriterOptions, names []string) error {
	f, tmp, err := p.openTemp(name, p.newMode(name))
	if err != nil {
		p.fail(statusCreate, "Cannot create", name, err)
		return errAbort
	}
	w, err := rar.NewWriter(f, opts)
	if err != nil {
		_ = f.Close()
		return p.packError(name, err)
	}
	renamed := map[string]string{}
	for i, g := range a.r.Files {
		renamed[g.Name] = names[i]
	}
	for i, g := range a.r.Files {
		h := g.FileHeader
		h.Name = names[i]
		if to, ok := renamed[h.Linkname]; ok && (h.Link == rar.LinkHard || h.Link == rar.LinkCopy) {
			h.Linkname = to
		}
		if h.Name == g.Name && h.Linkname == g.Linkname {
			err = w.Copy(g)
		} else {
			err = w.CopyHeader(&h, g)
		}
		if err == nil {
			err = p.ctx.Err()
		}
		if err != nil {
			break
		}
	}
	if err == nil {
		err = w.Close()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return p.packError(name, err)
	}
	p.writeRecord(tmp, opts)
	p.lockLine(opts)
	if err := p.install(tmp, name); err != nil {
		return err
	}
	if p.o.latestTime {
		p.latestTime(name)
	}
	if p.o.command == "rn" {
		return nil
	}
	return p.logArchive(name)
}

// renameAll changes the names of the files as the pairs of the command rn
// say. It returns false when no name changes.
func (p *program) renameAll(files []*rar.File, names []string) bool {
	changed := false
	pairs := p.o.names
	for i, f := range files {
		name := strings.TrimSuffix(f.Name, "/")
		for k := 0; k+1 < len(pairs); k += 2 {
			from, to := storedName(pairs[k]), storedName(pairs[k+1])
			next, ok := renameOne(from, to, name)
			if !ok || next == "" || next == name {
				continue
			}
			old := name
			if !hasWildcard(from) {
				// RAR shows the name of the command line.
				old = from
			}
			p.say("\nRenaming %s to %s", shown(old), shown(next))
			names[i] = next
			changed = true
			break
		}
	}
	return changed
}

// renameOne returns the new name of name when the mask from takes it: from
// matches the name, or a folder above it. A "*" or a "?" in to takes the
// text that the same wildcard in from took. A wildcard takes no "/".
func renameOne(from, to, name string) (string, bool) {
	parts, masks := strings.Split(name, "/"), strings.Split(from, "/")
	if len(parts) < len(masks) || len(parts) > len(masks) && hasWildcard(from) {
		return "", false
	}
	var taken []string
	for i, m := range masks {
		t, ok := capture(m, parts[i])
		if !ok {
			return "", false
		}
		taken = append(taken, t...)
	}
	var b strings.Builder
	for _, r := range to {
		if (r == '*' || r == '?') && len(taken) > 0 {
			b.WriteString(taken[0])
			taken = taken[1:]
			continue
		}
		if r == '*' || r == '?' {
			return "", false
		}
		b.WriteRune(r)
	}
	return strings.Join(append([]string{b.String()}, parts[len(masks):]...), "/"), true
}

// capture matches the mask with s, and returns the text that each wildcard
// takes. A "*" takes as little as it can.
func capture(mask, s string) ([]string, bool) {
	i := strings.IndexAny(mask, "*?")
	if i < 0 {
		return nil, mask == s
	}
	if !strings.HasPrefix(s, mask[:i]) {
		return nil, false
	}
	rest, s := mask[i+1:], s[i:]
	if mask[i] == '?' {
		for k := range s {
			if k > 0 {
				t, ok := capture(rest, s[k:])
				return append([]string{s[:k]}, t...), ok
			}
		}
		t, ok := capture(rest, "")
		return append([]string{s}, t...), ok && s != ""
	}
	// Each "*" tries each place once for the text after it, up to the next
	// wildcard, so the work has a bound.
	lit := rest
	if j := strings.IndexAny(rest, "*?"); j >= 0 {
		lit = rest[:j]
	}
	if lit == rest {
		if !strings.HasSuffix(s, lit) {
			return nil, false
		}
		return []string{s[:len(s)-len(lit)]}, true
	}
	k := strings.Index(s, lit)
	if k < 0 {
		return nil, false
	}
	t, ok := capture(rest, s[k:])
	return append([]string{s[:k]}, t...), ok
}

// lockVolume locks one volume of a set. It copies the volume with the mark
// in its main header, because the library writes only whole sets.
func (p *program) lockVolume(a *archive) error {
	v := a.vols[0]
	b, at, err := lockedHeader(v)
	if err != nil {
		_ = p.refuse("Cannot modify volume")
		return nil
	}
	f, tmp, err := p.openTemp(v.path, p.newMode(v.path))
	if err != nil {
		p.fail(statusCreate, "Cannot create", v.path, err)
		return errAbort
	}
	if _, err = io.Copy(f, &contextReader{p, io.NewSectionReader(v.r, 0, v.size)}); err == nil {
		_, err = f.WriteAt(b, at)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return p.packError(v.path, err)
	}
	if v.arc.Format < rar.RAR50 {
		p.say("\nCalculating the checksum     ")
		if !p.o.noPercent {
			p.say("\b\b\b\b    ")
		}
	}
	p.say("\nLocking archive")
	if err := p.install(tmp, v.path); err != nil {
		return err
	}
	return p.logArchive(v.path)
}

// contextReader reads until the context of the program ends.
type contextReader struct {
	p *program
	r io.Reader
}

func (c *contextReader) Read(b []byte) (int, error) {
	if err := c.p.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(b)
}

// writeComment runs the command cw.
func (p *program) writeComment(name string) error {
	a, err := p.open(name, false)
	if err != nil {
		return p.openFailed(name, err, true)
	}
	defer a.close()
	c, err := a.r.ReadComment()
	if err != nil {
		p.complain("\nThe archive comment is corrupt")
		p.count(statusChecksum)
		return nil
	}
	if c == "" {
		p.say("\nComment is not present")
		return nil
	}
	if len(p.o.names) == 0 {
		if b := encodeText(c, p.o.commentSet); p.o.commentSet > charsetNative {
			// This is no text for a terminal.
			p.say("%s", b)
			return nil
		}
		p.say("%s", shownText(c))
		return nil
	}
	to := p.o.names[0]
	if p.exists(to) {
		if err := p.askOverwrite(to); err != nil {
			return err
		}
	}
	p.say("\nWrite comment to %s", shown(to))
	f, err := p.inv.OpenFile(to, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666&^p.inv.Umask)
	if err != nil {
		p.fail(statusCreate, "Cannot create", to, err)
		return errAbort
	}
	_, err = f.Write(encodeText(c, p.o.commentSet))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		p.fail(statusWrite, "Write error in the file", to, err)
		return errAbort
	}
	return nil
}

// encodeText returns the text of a comment in the character set set, with the
// mark of UTF-8 or of UTF-16 when -sc names one of them.
func encodeText(s string, set charset) []byte {
	switch set {
	case charsetUTF8:
		return []byte("\ufeff" + s)
	case charsetUTF16:
		return utf16LE("\ufeff" + s)
	}
	return []byte(s)
}

// maxModule is the size of the largest self-extracting module.
const maxModule = 8 << 20

// sfxModule reads the self-extracting module name. hail has none of its
// own, and without a name it takes default.sfx where RARLAB installs it.
func (p *program) sfxModule(name string) ([]byte, error) {
	list := []string{"/usr/lib/default.sfx", "/usr/local/lib/default.sfx"}
	if name != "" {
		if path.Ext(name) == "" {
			name += ".sfx"
		}
		list = []string{name}
		if !strings.Contains(name, "/") {
			list = append(list, "/usr/lib/"+name, "/usr/local/lib/"+name)
		}
	}
	for _, n := range list {
		f, err := p.inv.Open(n)
		if err != nil {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(f, maxModule+1))
		_ = f.Close()
		if err == nil && len(b) <= maxModule {
			return b, nil
		}
	}
	if name == "" {
		name = "default.sfx"
	}
	p.complain("\nCannot open %s\n%s", shown(name), "No such file or directory")
	return nil, p.abort(statusOpen)
}

// convert runs the command s: it adds the self-extracting module to an
// archive, or removes it.
func (p *program) convert(name string) error {
	o := p.o
	a, err := p.open(name, false)
	if err != nil {
		return p.openFailed(name, err, true)
	}
	defer a.close()
	v := a.vols[0]
	base := strings.TrimSuffix(name, path.Ext(name))
	to, skip := base+".sfx", int64(0)
	var module []byte
	if o.sfxOff {
		p.say("\nRemoving SFX module\nConverting %s", shown(name))
		if v.arc.SFXSize == 0 {
			p.say("\n%s is not SFX archive", shown(name))
			return nil
		}
		to, skip = base+".rar", v.arc.SFXSize
	} else {
		if v.arc.SFXSize > 0 {
			p.say("\n%s is already SFX archive", shown(name))
			return nil
		}
		if module, err = p.sfxModule(o.module); err != nil {
			return err
		}
	}
	if !o.sfxOff {
		p.say("\nConverting %s", shown(name))
	}
	if p.exists(to) {
		if err := p.askOverwrite(to); err != nil {
			return err
		}
	}
	mode := p.newMode(name)
	if !o.sfxOff {
		mode |= mode & 0o444 >> 2
	}
	f, tmp, err := p.openTemp(to, mode)
	if err != nil {
		p.fail(statusCreate, "Cannot create", to, err)
		return errAbort
	}
	if _, err = f.Write(module); err == nil {
		_, err = io.Copy(f, &contextReader{p, io.NewSectionReader(v.r, skip, v.size-skip)})
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return p.packError(to, err)
	}
	if err := p.rename(tmp, to); err != nil {
		p.fail(statusWrite, "Cannot rename", tmp, err)
		return errAbort
	}
	p.say(" OK")
	return nil
}

// repair runs the command r. It writes the repaired archive beside the old
// one, or into the folder of the command line.
func (p *program) repair(name string) error {
	v, err := p.openVolume(name)
	if err != nil {
		p.complain("\nCannot open %s\n%s", shown(name), applet.ErrorText(applet.Unwrap(err)))
		return p.openFailed(name, err, true)
	}
	defer func() { _ = v.f.Close() }()
	dir := p.o.dest
	base := path.Base(name)
	if dir != "" {
		if _, err := p.inv.Stat(strings.TrimSuffix(dir, "/")); err != nil {
			p.fail(statusCreate, "Cannot create", dir, err)
			return errAbort
		}
	}
	f, tmp, err := p.openTemp(dir+"rebuilt."+base, p.newMode(""))
	if err != nil {
		p.fail(statusCreate, "Cannot create", dir+"rebuilt."+base, err)
		return errAbort
	}
	opts := &rar.RepairOptions{Password: p.password, TempFile: p.spool(tmp)}
	report, err := rar.Repair(f, v, v.size, opts)
	if errors.Is(err, rar.ErrPassword) && !p.hasPassword && !p.o.noPassword {
		if p.password, err = p.readPassword(name); err != nil {
			_ = f.Close()
			return err
		}
		p.hasPassword = true
		opts.Password = p.password
		report, err = rar.Repair(f, v, v.size, opts)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		if p.ctx.Err() != nil {
			return p.ctx.Err()
		}
		if errors.Is(err, rar.ErrRepair) || isFormat(err) {
			p.say("\nNo files found")
			p.setStatus(statusNoFiles)
			return nil
		}
		return p.packError(name, err)
	}
	percent := func(n int64) {
		p.say(" ")
		p.percent(0)
		p.percent(n)
	}
	p.say("\nSearching for recovery record     ")
	percent(100)
	if !report.Rebuilt && report.RecordError == nil && report.Verified {
		to := dir + "fixed." + base
		p.say("\nData recovery record found\nAnalyzing file data     ")
		percent(100)
		p.say("\nBuilding %s     ", shown(to))
		percent(100)
		p.say("\n%d blocks are recovered, 0 blocks are relocated", report.Repaired)
		return p.keepRepaired(tmp, to)
	}
	to := dir + "rebuilt." + base
	p.say("\nData recovery record not found\nReconstructing %s\nBuilding %s      ", shown(name), shown(to))
	p.percent(0)
	if r, err := p.openVolume(tmp); err == nil {
		if arc, err := rar.NewReader(r, r.size, p.readerOptions()); err == nil {
			r.arc = arc
			ends := r.layout()
			for i, f := range arc.Files {
				p.say("\nFound  %s     ", shown(strings.TrimSuffix(f.Name, "/")))
				if i < len(ends) {
					p.percent(min(ends[i]*100/max(r.size, 1), 100))
				}
			}
		}
		_ = r.f.Close()
	}
	p.percent(100)
	return p.keepRepaired(tmp, to)
}

// keepRepaired gives the repaired archive its name.
func (p *program) keepRepaired(tmp, name string) error {
	if p.exists(name) {
		if err := p.askOverwrite(name); err != nil {
			return err
		}
	}
	if err := p.rename(tmp, name); err != nil {
		p.fail(statusWrite, "Cannot rename", tmp, err)
		return errAbort
	}
	return nil
}

// lockedHeader returns the main header of the volume v with the mark that
// locks it, and its place.
func lockedHeader(v *volume) ([]byte, int64, error) {
	if v.arc.Encrypted {
		return nil, 0, rar.ErrUnsupported
	}
	if v.arc.Format >= rar.RAR50 {
		return locked50(v, v.arc.SFXSize+8)
	}
	return locked15(v, v.arc.SFXSize+7)
}

// errHeader is the error of a main header that the program cannot lock.
var errHeader = errors.New("the main header is damaged")
