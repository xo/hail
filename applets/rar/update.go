package rar

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/vfs"
	"github.com/xo/magic/compress/rar"
)

// step is one member of the new archive: a member of the old one, a file of
// the disk, or a member that goes away.
type step struct {
	old  *rar.File
	file *found
	// remove is true for a member that the new archive does not have.
	remove bool
	// update is true for a file that takes the place of an old member.
	update bool
	// name is the new name of an old member, or "".
	name string
	// version is the new number of an old copy of a file, or 0.
	version uint64
	// same is the name of an earlier member with the same data, and link
	// the kind of the link to it.
	same string
	link rar.LinkKind
}

// updater makes the new archive of a, u, f, m and d.
type updater struct {
	p    *program
	path string
	old  *archive
	// steps holds the members of the new archive, in their order.
	steps []step
	opts  *rar.WriterOptions
	// total is the size of the files to add, and done what is read.
	total, done int64
	// lines holds the messages of each member, for volumes.
	lines []string
	// unread holds the paths of the files that the update could not read.
	unread map[string]bool
	// volumes holds the paths of the volumes that the update wrote.
	volumes []string
}

// refuse writes the reason why the program cannot change an archive.
func (p *program) refuse(text string) error {
	p.complain("\n\nERROR: %s", text)
	p.setStatus(statusLocked)
	return errAbort
}

// checkChange returns an error when the archive a must not change.
func (p *program) checkChange(a *archive) error {
	switch {
	case a.r.Locked:
		return p.refuse("Locked archive")
	case a.vols[0].arc.Volume:
		return p.refuse("Cannot modify volume")
	case a.r.Format < rar.RAR15:
		return p.refuse("Cannot modify old format archive")
	}
	return nil
}

// openOld opens the archive name to change it.
func (p *program) openOld(name string) (*archive, error) {
	a, err := p.open(name, false)
	switch {
	case err == nil:
	case errors.Is(err, errNotArchive):
		p.complain("\nERROR: Bad archive %s\n", shown(name))
		p.setStatus(statusArchive)
		return nil, errAbort
	case errors.Is(err, errPassword):
		return nil, errAbort
	case notFound(err):
		p.setStatus(statusOpen)
		return nil, errAbort
	default:
		if p.status == 0 {
			p.setStatus(statusOpen)
		}
		return nil, errAbort
	}
	if a.damaged {
		// A new archive would lose the files whose headers are damaged.
		a.writeDamage()
		a.close()
		return nil, errAbort
	}
	if a.cut {
		a.writeDamage()
	}
	if err := p.showComment(a.r); err != nil {
		a.close()
		return nil, err
	}
	if err := p.checkChange(a); err != nil {
		a.close()
		return nil, err
	}
	return a, nil
}

// add runs the commands a, u, f and m.
func (p *program) add() error {
	o := p.o
	if o.command == "m" || o.command == "mf" {
		o.deleteFiles = true
	}
	if o.askPassword {
		pw, err := p.readPassword("")
		if err != nil {
			return err
		}
		p.complain("\n")
		o.password, o.hasPassword = pw, pw != ""
	}
	p.password, p.hasPassword = o.password, o.hasPassword
	u := &updater{p: p, path: p.archivePathFor(o.archive), unread: map[string]bool{}}
	if o.identical >= identicalList {
		files, err := u.scan()
		if err != nil {
			return err
		}
		return u.listIdentical(files)
	}
	if p.exists(u.path) {
		old, err := p.openOld(u.path)
		if err != nil {
			return err
		}
		defer old.close()
		u.old = old
	}
	files, err := u.scan()
	if err != nil {
		return err
	}
	if err := u.options(); err != nil {
		return err
	}
	p.adjust(o.recovery)
	verb, solid := "Creating", ""
	if u.old != nil {
		verb = "Updating"
	}
	if u.opts.Solid {
		solid = "solid "
	}
	if u.old == nil && len(files) > 0 {
		// RAR makes the file first, and says at once when it cannot.
		f, name, err := p.openTemp(u.path, p.newMode(""))
		if err != nil {
			p.fail(statusCreate, "Cannot create", u.path, err)
			return errAbort
		}
		_ = f.Close()
		_ = p.unlink(name)
	}
	if o.hasSFX {
		if u.opts.SFX, err = p.sfxModule(o.sfx); err != nil {
			return err
		}
	}
	p.say("\n%s %sarchive %s\n", verb, solid, shown(u.path))
	if err := u.comment(); err != nil {
		return err
	}
	u.plan(files)
	if !slices.ContainsFunc(u.steps, func(s step) bool { return s.file != nil || s.remove }) && (!o.hasComment || u.old == nil) {
		p.say("\nWARNING: No files")
		p.setStatus(statusNoFiles)
		return nil
	}
	if o.identical > 0 {
		if err := u.findIdentical(); err != nil {
			return err
		}
	}
	u.opts.Goroutines = p.goroutines(u.sizes(), u.opts)
	if err := u.write(); err != nil {
		return err
	}
	if n := len(u.unread); n > 0 {
		s := "s"
		if n == 1 {
			s = ""
		}
		p.say("\nWARNING: Cannot open %d file%s", n, s)
	}
	if u.old == nil && u.empty() {
		p.say("\nWARNING: No files")
		return nil
	}
	return u.finish()
}

// sizes returns the sizes of the files that the update packs.
func (u *updater) sizes() []int64 {
	var sizes []int64
	for _, s := range u.steps {
		if s.file != nil && s.link == rar.LinkNone && !s.remove && s.file.info != nil && s.file.info.Mode().IsRegular() {
			sizes = append(sizes, s.file.info.Size())
		}
	}
	return sizes
}

// archivePathFor returns the path of the archive that a changes or makes.
func (p *program) archivePathFor(name string) string {
	if p.o.hasDate {
		name = p.datedName(name)
	}
	name = newPath(name)
	if p.o.hasSFX && strings.EqualFold(path.Ext(name), ".rar") {
		name = name[:len(name)-4] + ".sfx"
	}
	return name
}

// scan returns the files to add.
func (u *updater) scan() ([]found, error) {
	p, o := u.p, u.p.o
	if o.hasStdin {
		return []found{{path: "", name: o.foldCase(join(storedName(o.inside), storedName(o.stdinName)))}}, nil
	}
	names := o.names
	if len(names) == 0 {
		if o.command == "f" && u.old != nil {
			for _, f := range u.old.r.Files {
				if p.exists(f.Name) && !f.Dir && f.Version == 0 {
					names = append(names, f.Name)
				}
			}
		} else {
			names = []string{"*"}
		}
	}
	return p.scan(names, u.path)
}

// newer reports whether the file f is newer than the member g.
func (u *updater) newer(f *found, g *rar.File) bool {
	if f.info == nil {
		return true
	}
	t, old := f.info.ModTime(), u.p.zone(g.Modified, u.old.r.Format)
	if u.old.r.Format < rar.RAR50 {
		// The older formats can hold only every second second.
		return t.Sub(old) >= 2*time.Second
	}
	return t.After(old)
}

// plan finds the members of the new archive.
func (u *updater) plan(files []found) {
	o := u.p.o
	fresh := o.command == "f" || o.fresh
	update := fresh || o.command == "u" || o.update
	byName := map[string]*found{}
	for i := range files {
		byName[files[i].name] = &files[i]
	}
	var steps []step
	versions := map[string][]int{}
	if u.old != nil {
		for _, f := range u.old.r.Files {
			name := strings.TrimSuffix(f.Name, "/")
			if f.Version > 0 {
				base := baseVersion(name)
				versions[base] = append(versions[base], len(steps))
				steps = append(steps, step{old: f, remove: o.sync && byName[base] == nil})
				continue
			}
			g := byName[name]
			switch {
			case g == nil:
				steps = append(steps, step{old: f, remove: o.sync})
				continue
			case update && !u.newer(g, f), o.overwrite == overwriteNever && !o.yes:
				steps = append(steps, step{old: f})
			case o.hasVersions && !f.Dir:
				versions[name] = append(versions[name], len(steps))
				steps = append(steps, step{old: f, version: 1})
				continue
			default:
				steps = append(steps, step{old: f, file: g, update: true})
			}
			delete(byName, name)
		}
	}
	if o.hasVersions {
		renumber(steps, versions, byName, o.versions)
	}
	// The new files go before the folders at the end, and each new folder
	// before the first one there that is not deeper.
	tail := len(steps)
	for tail > 0 && steps[tail-1].old.Dir {
		tail--
	}
	head, dirs := steps[:tail:tail], slices.Clone(steps[tail:])
	var added []step
	for i := range files {
		f := &files[i]
		if byName[f.name] != f || fresh && !(o.hasVersions && len(versions[f.name]) > 0) {
			continue
		}
		if f.info == nil || !f.info.IsDir() {
			added = append(added, step{file: f})
			continue
		}
		depth := strings.Count(f.name, "/")
		at := slices.IndexFunc(dirs, func(s step) bool {
			return s.old != nil && strings.Count(strings.TrimSuffix(s.old.Name, "/"), "/") <= depth
		})
		if at < 0 {
			at = len(dirs)
		}
		dirs = slices.Insert(dirs, at, step{file: f})
	}
	if u.opts.Solid && !o.noSort {
		slices.SortStableFunc(added, func(a, b step) int { return compareTypes(a.file.name, b.file.name) })
	}
	u.steps = slices.Concat(head, added, dirs)
	for i := range u.steps {
		if f := u.steps[i].file; f != nil && f.info != nil && !f.info.IsDir() {
			u.total += f.info.Size()
		}
	}
	u.total += u.p.skipped
	if o.hardLinks {
		u.findHardLinks()
	}
}

// renumber gives the old copies of each file new numbers, and removes the
// first ones when there are more than limit. The names of versions with a
// new file get one copy more.
func renumber(steps []step, versions map[string][]int, byName map[string]*found, limit int) {
	for name, list := range versions {
		if byName[name] == nil {
			continue
		}
		last := uint64(0)
		for _, i := range list {
			last = max(last, steps[i].old.Version)
		}
		slices.SortStableFunc(list, func(a, b int) int {
			return cmp.Compare(steps[a].old.Version-1, steps[b].old.Version-1)
		})
		drop := 0
		if limit > 0 {
			drop = max(len(list)-limit, 0)
		}
		for k, i := range list {
			s := &steps[i]
			switch {
			case k < drop:
				s.remove = true
			case drop > 0:
				s.version = uint64(k - drop + 1)
			case s.old.Version == 0:
				s.version = last + 1
			}
			if s.version > 0 {
				s.name = fmt.Sprintf("%s;%d", name, s.version)
			}
		}
	}
}

// compareTypes orders the names of a solid archive by their extensions, so
// that files with data of one kind are near each other.
func compareTypes(a, b string) int {
	rank := func(name string) (int, string) {
		ext := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
		switch {
		case ext == "txt":
			return 0, ext
		case ext == "":
			return 2, ext
		case slices.Contains(strings.Split(packedTypes, ";"), ext):
			return 3, ext
		}
		return 1, ext
	}
	ra, ea := rank(a)
	rb, eb := rank(b)
	return cmp.Or(cmp.Compare(ra, rb), cmp.Compare(ea, eb), cmp.Compare(strings.ToLower(path.Base(a)), strings.ToLower(path.Base(b))))
}

// findHardLinks makes links of the files that are hard links to an earlier
// file of the archive.
func (u *updater) findHardLinks() {
	first := map[[2]uint64]string{}
	for i := range u.steps {
		s := &u.steps[i]
		if s.file == nil || s.file.info == nil || !s.file.info.Mode().IsRegular() {
			continue
		}
		id, links, ok := vfs.FileID(s.file.info)
		if !ok || links < 2 {
			continue
		}
		if name, ok := first[id]; ok {
			s.same, s.link = name, rar.LinkHard
			continue
		}
		first[id] = s.file.name
	}
}

// options sets the options of the new archive: those of the old archive,
// and then those of the switches.
func (u *updater) options() error {
	opts, err := u.p.writerOptions(u.old, u.path)
	u.opts = opts
	return err
}

// writerOptions returns the options of the new archive name, which can take
// the place of the archive old.
func (p *program) writerOptions(old *archive, name string) (*rar.WriterOptions, error) {
	o := p.o
	opts := &rar.WriterOptions{}
	if old != nil {
		var err error
		if opts, err = old.r.WriterOptions(); err != nil {
			p.complain("\nThe archive comment is corrupt")
			return nil, p.abort(statusChecksum)
		}
		opts.Recovery = 0
		if !old.r.Encrypted {
			opts.Password = ""
		}
		if old.r.SFXSize > 0 {
			module := make([]byte, old.r.SFXSize)
			if _, err := old.vols[0].r.ReadAt(module, 0); err != nil {
				return nil, err
			}
			opts.SFX = module
		}
	} else {
		// As in RAR, an archive that packs nothing is not solid, and -sv
		// without volumes does nothing.
		opts.Solid = o.solid && o.level != 0 && (len(o.volumes) > 0 || !o.byVolume)
		opts.SolidByVolume = opts.Solid && o.byVolume && len(o.volumes) > 0
	}
	if o.hasPassword {
		opts.Password = o.password
		opts.EncryptHeaders = opts.EncryptHeaders || o.encryptHeaders
	}
	switch {
	case o.level == 0:
		opts.Store = true
	case o.level > 0:
		opts.Level = o.level
	}
	o.setCoding(opts)
	if o.dictionary > 0 {
		opts.Dictionary = o.dictionary
		if o.dictionary > 4<<30 {
			opts.Format = rar.RAR70
		}
	}
	modern := opts.Format == 0 || opts.Format >= rar.RAR50
	if modern {
		opts.QuickOpen, opts.QuickOpenAbove = !o.quickOff, 4096
		if o.quickAll {
			opts.QuickOpenAbove = 0
		}
		if o.blake {
			opts.BLAKE2sp, opts.NoCRC32 = true, true
		}
		if o.saveName {
			opts.Name, opts.Created = path.Base(name), p.inv.Now()
		}
	}
	opts.Lock = opts.Lock || o.lock
	if o.recovery >= 0 {
		opts.Recovery = recoverySize(o.recovery, modern)
	}
	opts.TempFile = p.spool(name)
	return opts, nil
}

// setCoding sets the filter and the coding that -mc asks for. The library has
// one choice of a filter for the whole archive, or its own choice for each
// part. So a filter that is off turns the other one off too, unless -mc names
// that one with "+".
func (o *options) setCoding(opts *rar.WriterOptions) {
	if opts.Store {
		return
	}
	if opts.Format == rar.RAR29 {
		switch o.text {
		case stateOff:
			opts.Coding = rar.CodingLZ
		case stateOn:
			opts.Coding = rar.CodingPPMd
		}
	}
	if opts.Format != 0 && opts.Format < rar.RAR29 {
		return
	}
	// A solid archive of RAR 5 chooses its own filters.
	named := !opts.Solid || opts.Format == rar.RAR29
	switch {
	case o.delta == stateOn && o.deltaChannels > 0 && named:
		opts.Filter = rar.Filter{Kind: rar.FilterDelta, Channels: o.deltaChannels}
	case o.x86 == stateOn && named:
		opts.Filter.Kind = rar.FilterE8E9
	case o.delta == stateOff || o.x86 == stateOff:
		opts.Filter.Kind = rar.FilterNone
	}
}

// adjust writes the message for a recovery record of n percent that is too
// large.
func (p *program) adjust(n int) {
	if n > 1000 {
		p.complain("\nAdjusting -rr%d value to 1000.", n)
	}
}

// recoverySize returns the size of the recovery record in percent for the
// number n of the user. RAR writes a record of 200% for a number over 1000.
func recoverySize(n int, modern bool) int {
	if n > 1000 {
		n = 200
	}
	if !modern {
		n = min(n, 100)
	}
	return n
}

// comment reads the comment of -z.
func (u *updater) comment() error {
	if !u.p.o.hasComment {
		return nil
	}
	// As in RAR, an error does not end the command.
	text, err := u.p.readComment(u.path)
	if err != nil {
		return u.p.ctx.Err()
	}
	u.opts.Comment = text
	u.p.say("\n")
	return nil
}

// readComment reads the comment that -z names, or the standard input.
func (p *program) readComment(name string) (string, error) {
	var r io.Reader = p.in
	from := p.o.comment
	if from == "" {
		p.say("\nReading comment from stdin\n")
	} else {
		p.say("\nReading comment from %s", shown(from))
		f, err := p.inv.Open(from)
		if err != nil {
			p.fail(statusOpen, "Cannot open", from, err)
			return "", errAbort
		}
		defer func() { _ = f.Close() }()
		r = f
	}
	b, err := io.ReadAll(io.LimitReader(r, maxComment))
	if err != nil {
		p.fail(statusRead, "Cannot read", from, err)
		return "", errAbort
	}
	text := decodeText(b, p.o.commentSet)
	if i := strings.IndexByte(text, 0); i >= 0 {
		text = text[:i]
	}
	if text == "" {
		p.say("\nDeleting a comment from %s", shown(name))
	} else {
		p.say("\nAdding a comment to %s", shown(name))
	}
	return text, nil
}

// message writes a part of the line of a member. For volumes it keeps the
// text, because the program knows only at the end where a volume ends.
func (u *updater) message(k int, format string, args ...any) {
	if len(u.p.o.volumes) == 0 {
		u.p.line(format, args...)
		return
	}
	u.lines[k] += fmt.Sprintf(format, args...)
}

// percent writes the percentage of the files that are read.
func (u *updater) percent(k int) {
	n := int64(0)
	if u.total > 0 {
		n = min(u.done*100/u.total, 100)
	}
	if u.p.o.noPercent {
		return
	}
	if len(u.p.o.volumes) == 0 {
		u.p.percent(n)
		return
	}
	u.lines[k] += fmt.Sprintf("\b\b\b\b%3d%%", n)
}

// deleted writes the message of the member s that goes away. As in RAR, only
// the command d writes its name to the files of -log.
func (u *updater) deleted(s *step) error {
	u.p.line("\nDeleting %s", shown(s.old.Name))
	if u.p.o.command != "d" {
		return nil
	}
	return u.p.logFile(s.old.Name)
}

// packer is what a new archive takes.
type packer interface {
	CreateHeader(h *rar.FileHeader) (io.Writer, error)
	Copy(f *rar.File) error
	CopyHeader(h *rar.FileHeader, f *rar.File) error
	Close() error
}

// fill gives the members to the new archive.
func (u *updater) fill(w packer) error {
	p := u.p
	u.lines = make([]string, len(u.steps))
	for k := range u.steps {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		s := &u.steps[k]
		var err error
		switch {
		case s.remove:
			err = u.deleted(s)
		case s.file != nil:
			err = u.pack(w, k, s)
		case s.name != "":
			h := s.old.FileHeader
			h.Name, h.Version = s.name, s.version
			err = w.CopyHeader(&h, s.old)
		default:
			err = w.Copy(s.old)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// pack adds the file of the step s.
func (u *updater) pack(w packer, k int, s *step) error {
	p, f := u.p, s.file
	if f.info == nil {
		return u.packStdin(w, k, s)
	}
	h, err := p.header(f, u.opts.Format)
	if err != nil {
		return err
	}
	if s.link != rar.LinkNone {
		h.Link, h.Linkname = s.link, s.same
	}
	var in vfs.File
	if h.Link == rar.LinkNone && !h.Dir {
		if in, err = p.inv.Open(f.path); err != nil {
			p.fail(statusOpen, "Cannot open", f.path, err)
			u.unread[f.path] = true
			if s.old != nil {
				return w.Copy(s.old)
			}
			return nil
		}
		defer func() { _ = in.Close() }()
	}
	out, err := w.CreateHeader(h)
	if err != nil {
		return err
	}
	if err := u.logAdded(f.path); err != nil {
		return err
	}
	verb := "Adding"
	if s.update {
		verb = "Updating"
	}
	u.message(k, "\n%-8s  %s     ", verb, pad(f.path, 58))
	if in == nil {
		if h.Link == rar.LinkSymlink && u.opts.Format != 0 && u.opts.Format < rar.RAR50 {
			if _, err := io.WriteString(out, h.Linkname); err != nil {
				return err
			}
		}
		u.endLine(k)
		return nil
	}
	b := make([]byte, 64<<10)
	step := int64(0)
	for {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		n, err := in.Read(b)
		if n > 0 {
			if _, err := out.Write(b[:n]); err != nil {
				return err
			}
			u.done += int64(n)
			if step += int64(n); step >= stepSize {
				step = 0
				u.percent(k)
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			u.message(k, "\n")
			p.fail(statusRead, "Read error in the file", f.path, err)
			u.unread[f.path] = true
			return errAbort
		}
	}
	if step > 0 || f.info.Size() == 0 {
		u.percent(k)
	}
	u.endLine(k)
	return nil
}

// logAdded writes the name of a file that the update adds to the files of
// -log. For volumes, volumeMessages does it.
func (u *updater) logAdded(name string) error {
	if len(u.p.o.volumes) > 0 {
		return nil
	}
	return u.p.logFile(name)
}

// endLine writes the end of the line of a member. For volumes, the place
// of the last volume of the file is in the line.
func (u *updater) endLine(k int) {
	if len(u.p.o.volumes) > 0 {
		u.lines[k] += "\n"
	}
	if u.p.o.noPercent {
		u.message(k, " OK ")
		return
	}
	u.message(k, "\b\b\b\b\b  OK ")
}

// packStdin adds the standard input, for -si.
func (u *updater) packStdin(w packer, k int, s *step) error {
	p := u.p
	now := p.inv.Now()
	h := &rar.FileHeader{Name: s.file.name, HostOS: rar.HostUnix, Attributes: uint64(0o100000 | 0o666&^p.inv.Umask), Modified: p.local(now, u.opts.Format)}
	out, err := w.CreateHeader(h)
	if err != nil {
		return err
	}
	if err := u.logAdded(s.file.name); err != nil {
		return err
	}
	verb := "Adding"
	if s.update {
		verb = "Updating"
	}
	u.message(k, "\n%-8s  %s     ", verb, pad(s.file.name, 58))
	count := func() {
		if !p.o.noPercent {
			u.message(k, "%s%25d", strings.Repeat("\b", 25), u.done)
		}
	}
	b := make([]byte, 64<<10)
	step := int64(0)
	for {
		n, err := p.in.Read(b)
		if n > 0 {
			if _, err := out.Write(b[:n]); err != nil {
				return err
			}
			u.done += int64(n)
			if step += int64(n); step >= stepSize {
				step = 0
				count()
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			if p.ctx.Err() != nil {
				return p.ctx.Err()
			}
			p.fail(statusRead, "Read error in the file", "stdin", err)
			return errAbort
		}
	}
	if step > 0 {
		count()
	}
	count()
	if len(p.o.volumes) > 0 {
		u.lines[k] += "\n"
	}
	u.message(k, " OK ")
	return nil
}

// header returns the header of the file f.
func (p *program) header(f *found, format rar.Format) (*rar.FileHeader, error) {
	o := p.o
	info := f.info
	h, err := rar.FileInfoHeader(info, f.target)
	if err != nil {
		return nil, err
	}
	h.Name = f.name
	if f.target != "" {
		h.UnpackedSize = 0
	}
	cut := func(t time.Time, precision int) time.Time {
		switch precision {
		case 0:
			return time.Time{}
		case 1:
			t = t.Truncate(time.Second)
		}
		return p.local(t, format)
	}
	h.Modified = cut(info.ModTime(), o.mtime)
	st, ok := vfs.StatOf(info)
	if ok {
		h.Created, h.Accessed = cut(st.Ctime, o.ctime), cut(st.Atime, o.atime)
	}
	if o.owners && ok {
		h.Owner = p.owner(st.UID, st.GID)
	}
	if ext := strings.ToLower(strings.TrimPrefix(path.Ext(f.name), ".")); ext != "" && slices.Contains(o.store, ext) {
		h.Store = true
	}
	return h, nil
}

// owner returns the owner with the numbers uid and gid, for -ow.
func (p *program) owner(uid, gid int) *rar.Owner {
	o := &rar.Owner{}
	if users := p.inv.Host.Users; users != nil {
		if u, err := users.LookupUser("", uid, true); err == nil {
			o.User = u.Name
		}
		if g, err := users.LookupGroup("", gid, true); err == nil {
			o.Group = g.Name
		}
	}
	if o.User == "" && uid >= 0 {
		o.UID, o.HasUID = uint64(uid), true
	}
	if o.Group == "" && gid >= 0 {
		o.GID, o.HasGID = uint64(gid), true
	}
	return o
}

// packError writes the error err of the library while it makes the archive
// name, and returns the error that ends the program.
func (p *program) packError(name string, err error) error {
	switch {
	case errors.Is(err, errAbort), p.ctx.Err() != nil:
		return err
	case errors.Is(err, rar.ErrOption):
		p.complain("\n\nERROR: %s", strings.TrimPrefix(err.Error(), "rar: "))
		return p.abort(statusUsage)
	case errors.Is(err, rar.ErrPassword), errors.Is(err, rar.ErrWrongPassword):
		p.complain("\nIncorrect password for %s", shown(name))
		return p.abort(statusPassword)
	case isFormat(err), errors.Is(err, rar.ErrUnsupported), errors.Is(err, rar.ErrLink):
		p.complain("\n%s: %s", shown(name), strings.TrimPrefix(err.Error(), "rar: "))
		return p.abort(statusChecksum)
	}
	p.fail(statusWrite, "Write error in the file", name, err)
	return errAbort
}

// write writes the archive to a temporary file and renames it at the end.
func (u *updater) write() error {
	p, o := u.p, u.p.o
	kept := slices.ContainsFunc(u.steps, func(s step) bool { return !s.remove })
	if !kept {
		for k := range u.steps {
			if err := u.deleted(&u.steps[k]); err != nil {
				return err
			}
		}
		p.say("\nErasing empty archive %s", shown(u.path))
		if err := p.unlink(u.path); err != nil {
			p.fail(statusWrite, "Cannot delete", u.path, err)
			return errAbort
		}
		return nil
	}
	if len(o.volumes) > 0 {
		if u.old != nil {
			return p.refuse("Cannot modify volume")
		}
		return u.writeVolumes()
	}
	old := ""
	if u.old != nil {
		old = u.path
	}
	f, tmp, err := p.openTemp(u.path, p.newMode(old))
	if err != nil {
		p.fail(statusCreate, "Cannot create", u.path, err)
		return errAbort
	}
	w, err := rar.NewWriter(f, u.opts)
	if err != nil {
		_ = f.Close()
		return p.packError(u.path, err)
	}
	if err = u.fill(w); err == nil {
		err = w.Close()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return p.packError(u.path, err)
	}
	if u.old == nil && u.empty() {
		u.volumes = nil
		return nil
	}
	p.writeRecord(tmp, u.opts)
	p.lockLine(u.opts)
	if err := p.install(tmp, u.path); err != nil || o.command == "d" {
		return err
	}
	return p.logArchive(u.path)
}

// empty reports whether the program could read none of the files to add.
func (u *updater) empty() bool {
	return !slices.ContainsFunc(u.steps, func(s step) bool {
		return s.file != nil && !u.unread[s.file.path]
	})
}

// install puts the new archive tmp in the place of the archive name.
func (p *program) install(tmp, name string) error {
	var old fs.FileInfo
	if p.o.keepTime {
		old, _ = p.inv.Stat(name)
	}
	if err := p.rename(tmp, name); err != nil {
		p.fail(statusWrite, "Cannot rename", tmp, err)
		return errAbort
	}
	if old != nil {
		if fsys, rel, err := p.inv.Resolve(name); err == nil {
			_ = vfs.Chtimes(fsys, rel, old.ModTime(), old.ModTime(), false)
		}
	}
	return nil
}

// lockLine writes the line of an archive that the program locks.
func (p *program) lockLine(opts *rar.WriterOptions) {
	if opts.Lock {
		p.say("\nLocking archive")
	}
}

// recordSteps is the most percentages that writeRecord writes.
const recordSteps = 200

// writeRecord writes the lines of the recovery record of the new archive
// name.
func (p *program) writeRecord(name string, opts *rar.WriterOptions) {
	if opts.Recovery == 0 {
		return
	}
	p.say("\nAdding the data recovery record     ")
	if opts.Format != 0 && opts.Format < rar.RAR50 {
		p.percent(0)
		p.say("\b\b\b\b    ")
		return
	}
	size := int64(0)
	if v, err := p.openVolume(name); err == nil {
		if r, err := rar.NewReader(v, v.size, &rar.ReaderOptions{Password: opts.Password}); err == nil {
			size = r.RecoveryOffset
		}
		_ = v.f.Close()
	}
	steps := min(recordSteps, (size+1023)/1024)
	for i := int64(1); i <= steps; i++ {
		p.percent(i * 100 / steps)
	}
}

// finish does the work after the archive is there: -tl, -t and -df.
func (u *updater) finish() error {
	p, o := u.p, u.p.o
	if len(u.volumes) == 0 {
		u.volumes = []string{u.path}
	}
	if o.recVolumes > 0 && len(u.volumes) > 1 {
		if err := p.recoveryVolumes(u.volumes, o.recVolumes, o.recPercent, cmp.Or(u.opts.Format, rar.RAR50)); err != nil {
			return err
		}
	}
	if o.latestTime {
		p.latestTime(u.volumes[0])
	}
	whole := true
	if o.testAfter {
		var err error
		if whole, err = u.test(); err != nil {
			return err
		}
	}
	if o.deleteFiles && whole {
		u.deleteFiles()
	}
	p.done("Done")
	return nil
}

// test tests the files of the new archive, for -t. whole is false after an
// error.
func (u *updater) test() (whole bool, err error) {
	p := u.p
	before := p.errors
	saved := *p.o
	defer func() { *p.o = saved }()
	p.o.command, p.o.names, p.o.include, p.o.exclude = "t", nil, nil, nil
	p.o.larger, p.o.smaller = -1, -1
	p.o.after, p.o.before = time.Time{}, time.Time{}
	x, err := p.extractArchive(u.volumes[0])
	if err != nil {
		return false, err
	}
	whole = x != nil && p.errors == before
	if x == nil || p.errors > 0 {
		p.say("\nTotal errors: %d", p.errors)
		return whole, nil
	}
	p.done("All OK")
	return whole, nil
}

// latestTime gives the archive the time of its newest file, for -tl.
func (p *program) latestTime(name string) {
	v, err := p.openVolume(name)
	if err != nil {
		return
	}
	r, err := rar.NewReader(v, v.size, p.readerOptions())
	_ = v.f.Close()
	if err != nil {
		return
	}
	var newest time.Time
	for _, f := range r.Files {
		if t := p.zone(f.Modified, r.Format); t.After(newest) {
			newest = t
		}
	}
	if newest.IsZero() {
		return
	}
	if fsys, rel, err := p.inv.Resolve(name); err == nil {
		_ = vfs.Chtimes(fsys, rel, newest, newest, false)
	}
}

// deleteFiles deletes the files that are in the archive now, for m, -df and
// -dw: from the last to the first, so that a folder comes after its files.
// It keeps a file that the update could not read, and a file that changed.
func (u *updater) deleteFiles() {
	p := u.p
	var files, dirs []*found
	for i := range u.steps {
		f := u.steps[i].file
		switch {
		case f == nil || f.info == nil || u.unread[f.path]:
		case !f.info.IsDir():
			files = append(files, f)
		default:
			dirs = append(dirs, f)
		}
	}
	total := int64(len(files) + len(dirs))
	if p.o.command == "mf" {
		dirs = nil
	}
	all := slices.Concat(files, dirs)
	slices.SortStableFunc(all, func(a, b *found) int { return b.order - a.order })
	for i, f := range all {
		fi, err := p.inv.Stat(f.path)
		if f.info.Mode()&fs.ModeSymlink != 0 {
			fi, err = p.lstat(f.path)
		}
		if err == nil && !f.info.IsDir() && (fi.Size() != f.info.Size() || !fi.ModTime().Equal(f.info.ModTime())) {
			// Its new data is not in the archive.
			p.complain("\nCannot delete %s\nThe file changed", shown(f.path))
			p.count(statusWarning)
			continue
		}
		p.deleteFile(f.path, f.info.IsDir(), int64(i+1)*100/total)
	}
}

// deleteFile deletes a file or a folder, and writes its line, with the
// percentage n when it is not negative.
func (p *program) deleteFile(name string, dir bool, n int64) {
	what := "Deleting"
	if dir {
		what = "Deleting directory"
	}
	p.line("\n%s %s    ", what, pad(name, 30))
	if p.o.wipeFiles && !dir {
		if err := p.wipe(name); err != nil {
			p.fail(statusWrite, "Write error in the file", name, err)
			return
		}
	}
	if err := p.unlink(name); err != nil {
		p.say("\n")
		p.fail(statusWarning, "Cannot delete", name, err)
		return
	}
	p.line("deleted")
	if n >= 0 && !p.o.noPercent {
		p.line(" %3d%%", n)
	}
}

// wipe writes zeros over the data of the file name, for -dw. It does not
// follow a link.
func (p *program) wipe(name string) error {
	fi, err := p.lstat(name)
	if err != nil || !fi.Mode().IsRegular() {
		return err
	}
	f, err := p.inv.OpenFile(name, vfs.O_WRONLY, 0)
	if err != nil {
		return err
	}
	b := make([]byte, 64<<10)
	for n := fi.Size(); n > 0 && err == nil; {
		if err = p.ctx.Err(); err != nil {
			break
		}
		k := 0
		k, err = f.Write(b[:min(n, int64(len(b)))])
		n -= int64(k)
	}
	if s, ok := f.(interface{ Sync() error }); ok && err == nil {
		if serr := s.Sync(); !errors.Is(serr, errors.ErrUnsupported) && !errors.Is(serr, syscall.EINVAL) {
			err = serr
		}
	}
	return errors.Join(err, f.Close())
}

// remove runs the command d.
func (p *program) remove() error {
	o := p.o
	p.password, p.hasPassword = o.password, o.hasPassword
	files := p.archiveNames()
	for _, name := range files {
		if err := p.removeFrom(name); err != nil {
			return err
		}
	}
	if p.status != statusNoFiles {
		p.done("Done")
	}
	return nil
}

// removeFrom deletes the files that the names take from the archive name.
func (p *program) removeFrom(name string) error {
	old, err := p.openOld(name)
	if err != nil {
		return err
	}
	defer old.close()
	p.say("\nDeleting from %s", shown(name))
	if err := p.logArchive(name); err != nil {
		return err
	}
	u := &updater{p: p, path: name, old: old}
	found := false
	for _, f := range old.r.Files {
		gone := (len(p.o.names) > 0 || len(p.o.include) > 0) && p.wants(f, old.r.Format)
		found = found || gone
		u.steps = append(u.steps, step{old: f, remove: gone})
	}
	if !found {
		p.say("\nNo files to delete")
		p.setStatus(statusNoFiles)
		return nil
	}
	if err := u.options(); err != nil {
		return err
	}
	return u.write()
}

// datedName returns the name with the date of -ag.
func (p *program) datedName(name string) string {
	format := cmp.Or(p.o.dateName, "YYYYMMDDHHMMSS")
	format, before := strings.CutPrefix(format, "+")
	dir, base := path.Split(name)
	ext := path.Ext(base)
	base = strings.TrimSuffix(base, ext)
	build := func(n int) string {
		date := dateText(format, p.inv.Now().In(p.inv.Zone()), n)
		if before {
			return dir + date + base + ext
		}
		return dir + base + date + ext
	}
	if !strings.ContainsAny(strings.ToUpper(format), "N") {
		return build(0)
	}
	last := 1
	for n := 1; n < 1<<20; n++ {
		if !p.exists(newPath(build(n))) {
			last = n
			break
		}
		last = n
	}
	return build(last)
}

// dateText returns the date t in the format of -ag.
func dateText(format string, t time.Time, number int) string {
	var b strings.Builder
	afterHour := false
	for i := 0; i < len(format); {
		c := format[i]
		if c == '{' {
			end := strings.IndexByte(format[i:], '}')
			if end < 0 {
				end = len(format) - i
			}
			b.WriteString(format[i+1 : i+end])
			i += min(end+1, len(format)-i)
			continue
		}
		up := c &^ 0x20
		n := 1
		for i+n < len(format) && format[i+n]&^0x20 == up {
			n++
		}
		i += n
		if n > 9 {
			n = 9
		}
		digits := func(v int) {
			s := fmt.Sprintf("%0*d", n, v)
			b.WriteString(s[len(s)-n:])
		}
		_, week := t.ISOWeek()
		switch {
		case c < 'A':
			b.WriteString(strings.Repeat(string(rune(c)), n))
		case up == 'Y':
			digits(t.Year())
		case up == 'M' && afterHour:
			digits(t.Minute())
			afterHour = false
		case up == 'M' && n >= 3:
			b.WriteString(t.Format("Jan"))
		case up == 'M':
			digits(int(t.Month()))
		case up == 'W':
			digits(week)
		case up == 'A':
			digits((int(t.Weekday())+6)%7 + 1)
		case up == 'D':
			digits(t.Day())
		case up == 'E':
			digits(t.YearDay())
		case up == 'H':
			digits(t.Hour())
			afterHour = true
		case up == 'I':
			afterHour = true
		case up == 'S':
			digits(t.Second())
		case up == 'N':
			b.WriteString(fmt.Sprintf("%0*d", n, number))
		default:
			b.WriteString(strings.Repeat(string(rune(c)), n))
		}
	}
	return strings.ReplaceAll(b.String(), "/", "_")
}
