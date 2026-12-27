package rar

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/vfs"
	"github.com/xo/magic/compress/rar"
)

// The lines above and below the table of l and v.
const (
	listHead    = " Attributes       Size     Date    Time   Name"
	listRule    = "----------- ----------  ---------- -----  ----"
	verboseHead = " Attributes       Size     Packed Ratio    Date    Time   Checksum  Name"
	verboseRule = "----------- ---------- ---------- ----- ---------- -----  --------  ----"
)

// tally counts files.
type tally struct {
	files        int
	size, packed int64
}

// add adds the counts of t.
func (a *tally) add(t tally) {
	a.files += t.files
	a.size += t.size
	a.packed += t.packed
}

// archiveNames returns the archives that the first name takes, in the order
// of the folder.
func (p *program) archiveNames() []string {
	name := p.o.archive
	if !hasWildcard(name) {
		return []string{p.archivePath(name)}
	}
	dir, mask := path.Split(name)
	if !strings.Contains(mask, ".") && !strings.HasSuffix(mask, "*") {
		mask += ".rar"
	}
	names, err := p.readDir(dir)
	if err != nil {
		p.fail(statusOpen, "Cannot open", dir, err)
		return nil
	}
	var all []string
	for _, n := range names {
		if matchText(mask, n) {
			if fi, err := p.inv.Stat(dir + n); err == nil && !fi.IsDir() {
				all = append(all, dir+n)
			}
		}
	}
	return all
}

// readDir returns the names in the folder dir, as the system gives them.
func (p *program) readDir(dir string) ([]string, error) {
	if dir == "" {
		dir = "."
	}
	fsys, rel, err := p.inv.Resolve(dir)
	if err != nil {
		return nil, err
	}
	d, err := vfs.OpenDir(fsys, rel)
	if err != nil {
		return nil, err
	}
	defer func() { _ = d.Close() }()
	entries, err := d.ReadDir()
	if err != nil {
		return nil, err
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names, nil
}

// list runs the commands l, lt, lb, v, vt and vb.
func (p *program) list() error {
	files := p.archiveNames()
	var total tally
	shownArchives := 0
	for _, name := range files {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		for k := 0; name != ""; k++ {
			next, t, ok, err := p.listVolume(name)
			if err != nil {
				return err
			}
			if ok {
				shownArchives++
				total.add(t)
			}
			name = next
		}
	}
	if shownArchives > 1 && strings.HasSuffix(p.o.command, "t") {
		return nil
	}
	if shownArchives > 1 && !p.bare() {
		if strings.HasPrefix(p.o.command, "v") {
			p.say("%21d %9d %4s                              %d", total.size, total.packed, percentOf(total.packed, total.size), total.files)
		} else {
			p.say("%21d                    %d", total.size, total.files)
		}
	}
	return nil
}

// bare reports whether the command lists only names.
func (p *program) bare() bool { return strings.HasSuffix(p.o.command, "b") }

// listVolume lists the archive name. With -v, next is the volume after it.
// ok is false when the archive has no table.
func (p *program) listVolume(name string) (next string, t tally, ok bool, err error) {
	a, err := p.open(name, false)
	if err != nil {
		if err == errPassword && !p.bare() {
			p.say("\nArchive: %s\nDetails: RAR 5, encrypted headers\n  0 files\n", shown(name))
		}
		return "", t, false, p.openFailed(name, err, false)
	}
	defer a.close()
	v := a.vols[0]
	if err := p.logListed(a, name); err != nil {
		return "", t, false, err
	}
	if a.damaged {
		a.writeDamage()
	}
	if p.bare() {
		p.listNames(a)
	} else {
		if err := p.showComment(a.r); err != nil {
			return "", t, false, err
		}
		p.say("\nArchive: %s\nDetails: %s", shown(name), details(v.arc))
		if a.r.Name != "" {
			p.say("\nOriginal name: %s", shown(a.r.Name))
		}
		if !a.r.Created.IsZero() {
			layout := "2006-01-02 15:04"
			if p.technical() {
				layout = "2006-01-02 15:04:05,000000000"
			}
			p.say("\nOriginal time: %s", a.r.Created.In(p.inv.Zone()).Format(layout))
		}
		p.say("\n")
		if p.technical() {
			t.files = p.listTechnical(a)
		} else {
			t = p.listTable(a)
		}
		if t.files < 0 {
			t.files = 0
			p.say("  0 files\n")
		}
	}
	if a.cut {
		a.writeDamage()
	}
	if p.o.allVolumes && v.more() {
		next = volumePath(name, v.arc.Format, 1)
		if !p.exists(next) {
			p.say("     ")
			p.complain("\nCannot find volume %s", shown(next))
			p.count(statusOpen)
			next = ""
		}
	}
	return next, t, true, nil
}

// logListed writes the name of an archive and those of its files that the
// command lists to the files of -log.
func (p *program) logListed(a *archive, name string) error {
	if len(p.o.logs) == 0 {
		return nil
	}
	if err := p.logArchive(name); err != nil {
		return err
	}
	for _, f := range a.vols[0].arc.Files {
		if p.wants(f, a.vols[0].arc.Format) {
			if err := p.logMember(f.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

// openFailed sets the status after the error err of an archive. It returns
// the error that ends the program, or nil to go on. broken is true for a
// command that needs a whole archive.
func (p *program) openFailed(name string, err error, broken bool) error {
	switch err {
	case errAbort:
		return err
	case errPassword:
		return nil
	case errNotArchive:
		if broken && strings.EqualFold(path.Ext(name), ".rar") {
			p.complain("\nERROR: Bad archive %s\n", shown(name))
			p.setStatus(statusArchive)
			return nil
		}
		p.say("\n%s is not RAR archive", shown(name))
		return nil
	}
	if p.ctx.Err() != nil {
		return p.ctx.Err()
	}
	p.setStatus(statusNoFiles)
	return nil
}

// technical reports whether the command lists all facts.
func (p *program) technical() bool { return strings.HasSuffix(p.o.command, "t") }

// details returns the text of the format and the marks of an archive.
func details(r *rar.Reader) string {
	s := "RAR 5"
	switch {
	case r.Format < rar.RAR15:
		s = "RAR 1.4"
	case r.Format < rar.RAR50:
		s = "RAR 1.5"
	}
	if r.Solid {
		s += ", solid"
	}
	if r.SFXSize > 0 {
		s += ", SFX"
	}
	if r.Volume {
		if r.VolumeNumber >= 0 && r.Format >= rar.RAR50 {
			s += fmt.Sprintf(", volume %d", r.VolumeNumber+1)
		} else {
			s += ", volume"
		}
	}
	if r.RecoveryOffset > 0 {
		s += ", recovery record"
	}
	if r.Locked {
		s += ", lock"
	}
	if r.Encrypted {
		s += ", encrypted headers"
	}
	return s
}

// showComment writes the comment of an archive.
func (p *program) showComment(r *rar.Reader) error {
	if p.o.noComment || p.o.quiet {
		return p.ctx.Err()
	}
	c, err := r.ReadComment()
	if err != nil {
		p.complain("\nThe archive comment is corrupt")
		p.count(statusChecksum)
		return p.ctx.Err()
	}
	if c != "" {
		p.say("\nArchive comment:\n%s\n", shownText(c))
	}
	return p.ctx.Err()
}

// listNames writes the names of the files alone.
func (p *program) listNames(a *archive) {
	for _, f := range a.r.Files {
		if p.wants(f, a.r.Format) && !p.o.quiet {
			fmt.Fprintln(p.out, shown(f.Name))
		}
	}
}

// split says which parts of a file the volume v lacks: before is true when
// it starts in an earlier volume, and after when it goes on in the next.
func split(v *volume, i int) (before, after bool) {
	if !v.arc.Volume || !splits(v.arc.Files[i]) {
		return false, false
	}
	after = i == len(v.arc.Files)-1 && v.more()
	before = i == 0 && v.arc.VolumeNumber != 0
	if before && after && v.arc.VolumeNumber < 0 && oldNumber(v.path) == 0 {
		before = false
	}
	return before, after
}

// listTable writes the table of l or v. The count of files is -1 when no
// file matches.
func (p *program) listTable(a *archive) tally {
	var t tally
	verbose := strings.HasPrefix(p.o.command, "v")
	head, rule := listHead, listRule
	if verbose {
		head, rule = verboseHead, verboseRule
	}
	found := false
	v := a.vols[0]
	for i, f := range v.arc.Files {
		if !p.wants(f, v.arc.Format) {
			continue
		}
		if !found {
			p.say("\n%s\n%s", head, rule)
			found = true
		}
		before, after := split(v, i)
		size := max(f.UnpackedSize, 0)
		if !before {
			t.files++
			t.size += size
		}
		t.packed += f.PackedSize
		attributes := attributesText(&f.FileHeader)
		if f.Encrypted {
			attributes = "*" + fmt.Sprintf("%10s", attributes)
		}
		date := strings.Repeat(" ", 16)
		if !f.Modified.IsZero() {
			date = p.zone(f.Modified, v.arc.Format).Format("2006-01-02 15:04")
		}
		name := shown(f.Name)
		if !verbose {
			p.say("\n%11s %10d  %s  %s", attributes, size, date, name)
			continue
		}
		p.say("\n%11s %10d %10d %4s  %s  %8s  %s", attributes, size, f.PackedSize, ratioText(f, before, after), date, sumText(f, v.arc.Format), name)
	}
	if !found {
		t.files = -1
		return t
	}
	p.say("\n%s%s\n", rule, p.totals(t))
	return t
}

// totals returns the last line of a table.
func (p *program) totals(t tally) string {
	if !strings.HasPrefix(p.o.command, "v") {
		return fmt.Sprintf("\n%22d                    %d", t.size, t.files)
	}
	return fmt.Sprintf("\n%22d %10d %4s                              %d", t.size, t.packed, percentOf(t.packed, t.size), t.files)
}

// percentOf returns the ratio of the sizes.
func percentOf(packed, size int64) string {
	if size == 0 {
		return "0%"
	}
	if packed > 1<<56 {
		return fmt.Sprintf("%d%%", packed/(max(size/100, 1)))
	}
	return fmt.Sprintf("%d%%", packed*100/size)
}

// ratioText returns the ratio of a file, or the arrows of a file that is in
// more than one volume.
func ratioText(f *rar.File, before, after bool) string {
	switch {
	case before && after:
		return "<->"
	case before:
		return "<--"
	case after:
		return "-->"
	}
	return percentOf(f.PackedSize, f.UnpackedSize)
}

// sumText returns the checksum of a file for the table of v.
func sumText(f *rar.File, format rar.Format) string {
	switch {
	case format < rar.RAR15:
		// RAR 1.3 has its own checksum.
		return ""
	case f.Dir && format < rar.RAR50:
		return "00000000"
	case f.Dir:
		return ""
	case len(f.BLAKE2sp) > 0 && !f.HasCRC32:
		return fmt.Sprintf("%x..%x", f.BLAKE2sp[:2], f.BLAKE2sp[len(f.BLAKE2sp)-1:])
	case f.HasCRC32:
		return fmt.Sprintf("%08X", f.CRC32)
	}
	return "????????"
}

// attributesText returns the attributes of a file, as RAR shows them.
func attributesText(h *rar.FileHeader) string {
	if h.HostOS != rar.HostUnix {
		a := h.Attributes
		b := []byte(".......")
		for i, c := range []struct {
			bit  uint64
			char byte
		}{{0x2000, 'I'}, {0x800, 'C'}, {0x20, 'A'}, {0x10, 'D'}, {4, 'S'}, {2, 'H'}, {1, 'R'}} {
			if a&c.bit != 0 {
				b[i] = c.char
			}
		}
		return string(b)
	}
	b := []byte("-rwxrwxrwx")
	switch h.Attributes & 0o170000 {
	case 0o040000:
		b[0] = 'd'
	case 0o120000:
		b[0] = 'l'
	}
	for i := range 9 {
		if h.Attributes&(1<<(8-i)) == 0 {
			b[1+i] = '-'
		}
	}
	for _, s := range []struct {
		bit   uint64
		at    int
		x, no byte
	}{{0o4000, 3, 's', 'S'}, {0o2000, 6, 's', 'S'}, {0o1000, 9, 't', 'T'}} {
		if h.Attributes&s.bit == 0 {
			continue
		}
		if b[s.at] == 'x' {
			b[s.at] = s.x
		} else {
			b[s.at] = s.no
		}
	}
	return string(b)
}

// row writes a row of the command lt.
func (p *program) row(name, format string, args ...any) {
	p.say("\n%12s: %s", name, fmt.Sprintf(format, args...))
}

// listTechnical writes all facts of each file, and of each service block
// when the command names no file. It returns the number of files.
func (p *program) listTechnical(a *archive) int {
	v := a.vols[0]
	services, facts := v.services()
	if len(p.o.names) > 0 || len(p.o.include) > 0 || len(p.o.exclude) > 0 || a.damaged || a.cut {
		services = nil
	}
	n := 0
	for i := 0; i <= len(v.arc.Files); i++ {
		for len(services) > 0 && services[0].before <= i {
			p.serviceRows(&services[0], v.arc.Format)
			services = services[1:]
			n++
		}
		if i < len(v.arc.Files) && p.wants(v.arc.Files[i], v.arc.Format) {
			h := v.arc.Files[i].FileHeader
			version := coder(&h, v.arc.Format)
			if i < len(facts) {
				if h.Dictionary == 0 {
					h.Dictionary = facts[i].dictionary
				}
				if n := facts[i].version; n > 0 {
					version = strconv.Itoa(int(n))
				}
			}
			switch {
			case v.arc.Format < rar.RAR15:
				h.Dictionary = 64 << 10
			case h.Dictionary == 0 && v.arc.Encrypted && v.arc.Format >= rar.RAR50:
				// The usual one, because the header is not readable here.
				h.Dictionary = 128 << 10
			}
			p.fileRows(v, i, &h, version)
			n++
		}
	}
	return n
}

// serviceRows writes the facts of a service block.
func (p *program) serviceRows(s *service, format rar.Format) {
	p.row("Name", "%s", shown(s.Name))
	p.row("Type", "Service")
	p.row("Size", "%d", s.UnpackedSize)
	p.row("Packed size", "%d", s.PackedSize)
	p.row("Ratio", "%s", percentOf(s.PackedSize, s.UnpackedSize))
	if s.percent > 0 {
		p.row("RR%", "%d%%", s.percent)
	}
	if !s.Modified.IsZero() {
		t := s.Modified
		if format >= rar.RAR50 {
			t = t.In(p.inv.Zone())
		}
		p.row("mtime", "%s", timeText(t))
	}
	p.row("Attributes", ".B")
	if s.HasCRC32 {
		p.row("CRC32", "%08X", s.CRC32)
	}
	p.systemRow(&s.FileHeader, format)
	version := "50"
	if s.coder > 0 {
		version = strconv.Itoa(int(s.coder))
	}
	p.row("Compression", "%s", compression(&s.FileHeader, format, version))
	p.say("\n")
}

// timeText returns the time t to the nanosecond.
func timeText(t time.Time) string {
	return t.Format("2006-01-02 15:04:05") + fmt.Sprintf(",%09d", t.Nanosecond())
}

// systemRow writes the system that made a file.
func (p *program) systemRow(h *rar.FileHeader, format rar.Format) {
	if format < rar.RAR15 {
		return
	}
	system := "Unix"
	switch h.HostOS {
	case rar.HostUnix:
	case rar.HostWindows:
		system = "Windows"
	case rar.HostMSDOS:
		system = "DOS"
	case rar.HostOS2:
		system = "OS/2"
	case rar.HostMacOS:
		system = "Mac OS"
	case rar.HostBeOS:
		system = "BeOS"
	default:
		system = "Unknown"
	}
	p.row("Original OS", "%s", system)
}

// compression returns the text of the method of a file.
func compression(h *rar.FileHeader, format rar.Format, version string) string {
	name := "RAR 1.5"
	if format >= rar.RAR50 || format < rar.RAR15 {
		name = "RAR 5.0"
	}
	s := fmt.Sprintf("%s(v%s) -m%d", name, version, h.Method)
	if h.Dir || h.Dictionary <= 0 {
		return s
	}
	for _, u := range []struct {
		size int64
		name string
	}{{1 << 30, "g"}, {1 << 20, "m"}, {1 << 10, "k"}} {
		if h.Dictionary%u.size == 0 {
			return s + fmt.Sprintf(" -md=%d%s", h.Dictionary/u.size, u.name)
		}
	}
	return s + fmt.Sprintf(" -md=%dk", h.Dictionary>>10)
}

// coder returns the version of the coder of a file.
func coder(h *rar.FileHeader, format rar.Format) string {
	switch {
	case format >= rar.RAR50 && h.Dictionary > 4<<30:
		return "70"
	case format >= rar.RAR50:
		return "50"
	case format == rar.RAR29:
		return "29"
	case format == rar.RAR20:
		return "20"
	case format == rar.RAR15:
		return "15"
	}
	return "13"
}

// linkText returns the kind of the link h.
func linkText(k rar.LinkKind) string {
	switch k {
	case rar.LinkSymlink:
		return "Unix symbolic link"
	case rar.LinkWinSymlink:
		return "Windows symbolic link"
	case rar.LinkJunction:
		return "NTFS junction point"
	case rar.LinkHard:
		return "Hard link"
	case rar.LinkCopy:
		return "File reference"
	}
	return "File"
}

// fileRows writes the facts of the file i of a volume, whose header is h.
func (p *program) fileRows(v *volume, i int, h *rar.FileHeader, version string) {
	f := v.arc.Files[i]
	format := v.arc.Format
	before, after := split(v, i)
	p.row("Name", "%s", shown(f.Name))
	kind := linkText(f.Link)
	if f.Link == rar.LinkNone && f.Dir {
		kind = "Directory"
	}
	p.row("Type", "%s", kind)
	if f.Link != rar.LinkNone {
		target := f.Linkname
		if target == "" && !f.Encrypted {
			target, _ = readTarget(f)
		}
		p.row("Target", "%s", shown(target))
	}
	if !f.Dir {
		p.row("Size", "%d", max(f.UnpackedSize, 0))
		p.row("Packed size", "%d", f.PackedSize)
		p.row("Ratio", "%s", ratioText(f, before, after))
	}
	for _, t := range []struct {
		name string
		t    time.Time
	}{{"mtime", f.Modified}, {"ctime", f.Created}, {"atime", f.Accessed}} {
		if !t.t.IsZero() {
			p.row(t.name, "%s", timeText(p.zone(t.t, format)))
		}
	}
	p.row("Attributes", "%s", attributesText(&f.FileHeader))
	mac := ""
	if f.Encrypted && format >= rar.RAR50 && f.Link == rar.LinkNone {
		mac = " MAC"
	}
	if f.HasCRC32 && format >= rar.RAR15 && (!f.Dir || format < rar.RAR50) {
		if after {
			p.row("Pack-CRC32", "%08X", f.CRC32)
		} else {
			p.row("CRC32"+mac, "%08X", f.CRC32)
		}
	}
	if len(f.BLAKE2sp) > 0 {
		p.row("BLAKE2"+mac, "%x", f.BLAKE2sp)
	}
	p.systemRow(h, format)
	p.row("Compression", "%s", compression(h, format, version))
	var flags string
	if f.Encrypted {
		flags += "encrypted "
	}
	if f.Solid && format >= rar.RAR15 {
		flags += "solid "
	}
	if flags != "" {
		p.row("Flags", "%s", flags)
	}
	if f.Version > 0 {
		p.say("\nFile version: %d", f.Version)
	}
	if o := f.Owner; o != nil {
		p.row("Unix owner", "%s:%s", ownerText(o.User, o.UID, o.HasUID), ownerText(o.Group, o.GID, o.HasGID))
	}
	if c, err := f.ReadComment(); err == nil && c != "" {
		p.row("Comment", "%s", shownText(c))
	}
	names := make([]string, len(f.Streams))
	for i, s := range f.Streams {
		names[i] = s.Name
	}
	slices.Sort(names)
	for _, n := range names {
		p.row("Stream", "%s", shown(n))
	}
	p.say("\n")
}

// ownerText returns the name of a user or a group, or its number.
func ownerText(name string, id uint64, has bool) string {
	if name != "" || !has {
		return shown(name)
	}
	return fmt.Sprintf("#%d", id)
}
