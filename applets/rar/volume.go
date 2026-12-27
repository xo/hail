package rar

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/magic/compress/rar"
)

// hasVolumeName reports whether name is the name of a volume, such as
// a.part1.rar.
func hasVolumeName(name string) bool {
	start, _, ok := digits(name)
	return ok && strings.HasSuffix(strings.ToLower(name[:start]), ".part")
}

// partName returns the name of the volume i of the set name, where i starts
// at 0 and width is the number of digits.
func partName(name string, i, width int) string {
	if hasVolumeName(name) {
		return volumePath(name, rar.RAR50, i)
	}
	ext := path.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if i > 0 && !strings.EqualFold(ext, ".rar") {
		ext = ".rar"
	}
	return fmt.Sprintf("%s.part%0*d%s", base, width, i+1, ext)
}

// partWidth returns the number of digits in the names of the volumes. RAR
// takes it from the size of the files before it packs them.
func (u *updater) partWidth(count int) int {
	size := u.p.o.volumes[len(u.p.o.volumes)-1]
	n := max((u.total+u.total/10)/max(size, 1)+2, int64(count))
	return len(strconv.FormatInt(n, 10))
}

// part is a volume that the program writes.
type part struct {
	*diskFile
	path string
}

// writeVolumes writes the archive in volumes. The program names them at the
// end, when it knows whether there is more than one, and then writes the
// messages, which say where each volume ends.
func (u *updater) writeVolumes() error {
	p, o := u.p, u.p.o
	u.opts.VolumeSizes = o.volumes
	var parts []*part
	w, err := rar.NewVolumeWriter(func(int) (io.WriteCloser, error) {
		f, name, err := p.openTemp(u.path, p.newMode(""))
		if err != nil {
			return nil, err
		}
		parts = append(parts, &part{f, name})
		return parts[len(parts)-1], nil
	}, u.opts)
	if err != nil {
		return p.packError(u.path, err)
	}
	if err = u.fill(w); err == nil {
		err = w.Close()
	}
	if err != nil {
		for _, f := range parts {
			_ = f.Close()
		}
		return p.packError(u.path, err)
	}
	if u.empty() {
		return nil
	}
	names := []string{u.path}
	if len(parts) == 1 {
		if parts[0].path, err = u.single(parts[0].path); err != nil {
			return p.packError(u.path, err)
		}
	} else {
		width := u.partWidth(len(parts))
		for i := range parts {
			names = append(names[:i], partName(u.path, i, width))
		}
	}
	for i, f := range parts {
		if p.exists(names[i]) {
			if err := p.askOverwrite(names[i]); err != nil {
				return err
			}
		}
		if err := p.rename(f.path, names[i]); err != nil {
			p.fail(statusWrite, "Cannot rename", f.path, err)
			return errAbort
		}
	}
	u.volumes = names
	return u.volumeMessages()
}

// single writes the only volume tmp again as an archive that is no volume,
// and returns its path.
func (u *updater) single(tmp string) (string, error) {
	p := u.p
	v, err := p.openVolume(tmp)
	if err != nil {
		return "", err
	}
	defer func() { _ = v.f.Close() }()
	r, err := rar.NewReader(v, v.size, &rar.ReaderOptions{Password: u.opts.Password})
	if err != nil {
		return "", err
	}
	opts := *u.opts
	opts.VolumeSizes = nil
	f, name, err := p.openTemp(u.path, p.newMode(""))
	if err != nil {
		return "", err
	}
	w, err := rar.NewWriter(f, &opts)
	for i := 0; err == nil && i < len(r.Files); i++ {
		if err = p.ctx.Err(); err == nil {
			err = w.Copy(r.Files[i])
		}
	}
	if err == nil {
		err = w.Close()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return name, err
}

// askOverwrite asks whether the program can replace the file name. It
// returns an error when it cannot.
func (p *program) askOverwrite(name string) error {
	a := p.overwrite
	if a == overwriteAsk || a == overwriteRename {
		var err error
		if a, err = p.choose(fmt.Sprintf("\n\nOverwrite %s?%s", shown(name), question), "ynaerq"); err != nil {
			return err
		}
		if a == overwriteAll {
			p.overwrite = overwriteAll
		}
	}
	if a != overwriteAll && a != 'y' {
		if a == 'q' {
			p.setStatus(statusBreak)
		} else {
			p.setStatus(statusCreate)
		}
		return errAbort
	}
	return nil
}

// volumeMessages writes the messages of the members, with a message for
// each new volume, and the names of both to the files of -log.
func (u *updater) volumeMessages() error {
	p := u.p
	// lists holds the names of the files in each volume.
	lists := make([][]string, len(u.volumes))
	for i, name := range u.volumes {
		v, err := p.openVolume(name)
		if err != nil {
			continue
		}
		if r, err := rar.NewReader(v, v.size, &rar.ReaderOptions{Password: u.opts.Password}); err == nil {
			for _, f := range r.Files {
				lists[i] = append(lists[i], strings.TrimSuffix(f.Name, "/"))
			}
		}
		_ = v.f.Close()
	}
	at := 0
	var err error
	finish := func() {
		p.writeRecord(u.volumes[at], u.opts)
		p.lockLine(u.opts)
		if err == nil {
			err = p.logArchive(u.volumes[at])
		}
	}
	next := func() {
		finish()
		at++
		p.say("\n\nCreating archive %s\n", shown(u.volumes[at]))
	}
	for k := range u.steps {
		f := u.steps[k].file
		if f == nil {
			continue
		}
		line, end, _ := strings.Cut(u.lines[k][1:], "\n")
		for at+1 < len(u.volumes) && !slices.Contains(lists[at], f.name) {
			next()
		}
		if err == nil {
			err = p.logFile(cmp.Or(f.path, f.name))
		}
		p.line("\n%s", line)
		for at+1 < len(u.volumes) && slices.Contains(lists[at+1], f.name) {
			p.say("\b\b\b\b    ")
			next()
			p.line("\n%-8s  %s     ", "...", pad(f.path, 58))
		}
		p.line("%s", end)
	}
	for at+1 < len(u.volumes) {
		next()
	}
	finish()
	return err
}

// setOf holds the volumes and the recovery volumes of a set that are open. A
// volume that is missing is nil.
type setOf struct {
	names []string
	vols  []*volume
	revs  []*volume
}

// close closes the files of the set.
func (s *setOf) close() {
	for _, v := range slices.Concat(s.vols, s.revs) {
		if v != nil {
			_ = v.f.Close()
		}
	}
}

// openSet finds the volumes and the recovery volumes of the set of the
// volume name, by their names.
func (p *program) openSet(name string) (*setOf, error) {
	start, end, ok := digits(name)
	parted := ok && strings.HasSuffix(strings.ToLower(name[:start]), ".part")
	if !parted {
		return p.openOldSet(name)
	}
	dir, prefix := path.Split(name[:start])
	names, err := p.readDir(dir)
	if err != nil {
		return nil, err
	}
	s := &setOf{}
	width := end - start
	last := 0
	byNumber := map[int]*volume{}
	slices.Sort(names)
	for _, n := range names {
		rest, ok := strings.CutPrefix(n, prefix)
		ext := path.Ext(rest)
		number := strings.TrimSuffix(rest, ext)
		if !ok || !isDigits(number) {
			continue
		}
		k, err := strconv.Atoi(number)
		if err != nil || k < 1 || k > 65535 {
			continue
		}
		rev := strings.EqualFold(ext, ".rev")
		if !rev && !strings.EqualFold(ext, ".rar") && !strings.EqualFold(ext, ".sfx") {
			continue
		}
		v, err := p.openVolume(dir + n)
		if err != nil {
			continue
		}
		if rev {
			s.revs = append(s.revs, v)
			continue
		}
		byNumber[k] = v
		last = max(last, k)
	}
	for k := 1; k <= last; k++ {
		n := fmt.Sprintf("%s%0*d.rar", name[:start], width, k)
		if v := byNumber[k]; v != nil {
			n = v.path
		}
		s.names = append(s.names, n)
		s.vols = append(s.vols, byNumber[k])
	}
	return s, nil
}

// openOldSet finds the files of a set whose volumes are a.rar, a.r00 and so
// on.
func (p *program) openOldSet(name string) (*setOf, error) {
	base := strings.TrimSuffix(name, path.Ext(name))
	dir, prefix := path.Split(base)
	names, err := p.readDir(dir)
	if err != nil {
		return nil, err
	}
	s := &setOf{}
	slices.Sort(names)
	byNumber := map[int]*volume{}
	last := -1
	for _, n := range names {
		rest, ok := strings.CutPrefix(n, prefix)
		if !ok {
			continue
		}
		ext := strings.ToLower(path.Ext(n))
		if ext == ".rev" {
			if v, err := p.openVolume(dir + n); err == nil {
				s.revs = append(s.revs, v)
			}
			continue
		}
		k := oldNumber(n)
		if rest != path.Ext(n) || ext != ".rar" && k == 0 {
			continue
		}
		if v, err := p.openVolume(dir + n); err == nil {
			byNumber[k] = v
			last = max(last, k)
		}
	}
	for k := 0; k <= last; k++ {
		s.names = append(s.names, volumePath(base+".rar", rar.RAR15, k))
		s.vols = append(s.vols, byNumber[k])
	}
	return s, nil
}

// errDone ends a command without the line "Done".
var errDone = errors.New("done")

// notVolume writes that the file name is no volume.
func (p *program) notVolume(name string) error {
	p.complain("\n%s is not volume", shown(name))
	p.say("")
	return errDone
}

// makeRecovery runs the command rv.
func (p *program) makeRecovery(name string) error {
	a, err := p.open(name, true)
	if err != nil {
		return p.openFailed(name, err, true)
	}
	defer a.close()
	if !a.vols[0].arc.Volume {
		return p.notVolume(name)
	}
	if a.missing != "" {
		p.complain("\nCannot find volume %s", shown(a.missing))
		return p.abort(statusOpen)
	}
	names := make([]string, len(a.vols))
	for i, v := range a.vols {
		names[i] = v.path
	}
	count, percent := p.o.count, p.o.percent
	if count < 0 {
		count, percent = 10, true
	}
	return p.recoveryVolumes(names, count, percent, a.r.Format)
}

// recoveryVolumes makes count recovery volumes for the volumes names of the
// format format, or count percent of them.
func (p *program) recoveryVolumes(names []string, count int, percent bool, format rar.Format) error {
	if percent {
		count = rar.RecoveryVolumeCount(len(names), count)
	}
	count = min(count, 10*len(names))
	if count == 0 {
		return nil
	}
	vols := make([]rar.Volume, len(names))
	for i, n := range names {
		v, err := p.openVolume(n)
		if err != nil {
			p.fail(statusOpen, "Cannot open", n, err)
			return errAbort
		}
		defer func() { _ = v.f.Close() }()
		vols[i] = rar.Volume{R: v, Size: v.size}
	}
	dir, first := path.Split(names[0])
	var made []part
	err := rar.CreateRecoveryVolumes(func(name string) (io.WriteCloser, error) {
		if path.Base(name) != name {
			return nil, fs.ErrInvalid
		}
		f, tmp, err := p.openTemp(dir+name, p.newMode(""))
		if err != nil {
			return nil, err
		}
		made = append(made, part{f, tmp})
		return f, nil
	}, first, vols, count, &rar.RepairOptions{Password: p.password, TempFile: p.spool(names[0])})
	if err != nil {
		for _, f := range made {
			_ = f.Close()
		}
		return p.packError(names[0], err)
	}
	for i, f := range made {
		name := f.path[:strings.LastIndex(f.path, ".tmp")]
		if p.exists(name) {
			if err := p.askOverwrite(name); err != nil {
				return err
			}
		}
		p.say("\nCreating %s", shown(name))
		// RAR writes the recovery volumes at once, with one percentage.
		if i == len(made)-1 {
			p.say("     ")
			p.percent(0)
		}
		if err := p.rename(f.path, name); err != nil {
			p.fail(statusWrite, "Cannot rename", f.path, err)
			return errAbort
		}
	}
	p.percent(100)
	if start, _, ok := digits(names[0]); ok && format < rar.RAR50 && strings.HasSuffix(strings.ToLower(names[0][:start]), ".part") {
		p.say("\nCalculating checksums of all volumes.")
		for _, f := range made {
			p.say("\n%s", shown(f.path[:strings.LastIndex(f.path, ".tmp")]))
		}
	}
	return nil
}

// reconstruct runs the command rc.
func (p *program) reconstruct(name string) error {
	set, err := p.openSet(name)
	if err != nil {
		p.fail(statusOpen, "Cannot open", name, err)
		return nil
	}
	defer set.close()
	if len(set.vols)+len(set.revs) < 2 {
		return p.notVolume(name)
	}
	p.say("\n%d recovery volumes found", len(set.revs))
	if len(set.revs) == 0 {
		return errDone
	}
	p.say("\nCalculating checksums of all volumes.")
	vols := make([]rar.Volume, len(set.vols))
	missing := 0
	for i, v := range set.vols {
		if v == nil {
			missing++
			continue
		}
		vols[i] = rar.Volume{R: v, Size: v.size}
		p.say("\n%s", shown(v.path))
	}
	revs := make([]rar.RecoveryVolume, len(set.revs))
	for i, v := range set.revs {
		revs[i] = rar.RecoveryVolume{Name: path.Base(v.path), R: v, Size: v.size}
		p.say("\n%s", shown(v.path))
	}
	made := map[int]*part{}
	report, err := rar.RepairVolumes(func(k int) (io.WriteCloser, error) {
		f, tmp, err := p.openTemp(set.name(k), p.newMode(""))
		if err != nil {
			return nil, err
		}
		made[k] = &part{f, tmp}
		return f, nil
	}, vols, revs, &rar.RepairOptions{Password: p.password, TempFile: p.spool(name)})
	if err != nil {
		for _, f := range made {
			_ = f.Close()
		}
		if p.ctx.Err() != nil {
			return p.ctx.Err()
		}
		if errors.Is(err, rar.ErrRepair) || isFormat(err) || errors.Is(err, rar.ErrVolume) {
			missing = max(missing, dataVolumes(set.revs)-countVolumes(set.vols))
			p.say("\n%d volumes missing\nReconstruction impossible", missing)
			return errDone
		}
		p.complain("\n%s", applet.ErrorText(err))
		return p.abort(statusWrite)
	}
	missing = max(missing, len(report.Volumes)-countVolumes(set.vols))
	p.say("\n%d volumes missing", missing)
	if len(made) == 0 {
		p.say("\nNothing to reconstruct")
		return errDone
	}
	p.say("\nReconstructing...")
	for k := range len(report.Volumes) {
		f := made[k]
		if f == nil {
			continue
		}
		to := set.name(k)
		if k < len(set.vols) && set.vols[k] != nil {
			bad := to + ".bad"
			p.say("\nRenaming %s to %s", shown(to), shown(bad))
			if p.exists(bad) {
				bad = p.freeName(bad)
			}
			if err := p.rename(to, bad); err != nil {
				p.fail(statusWrite, "Cannot rename", to, err)
				return errAbort
			}
		}
		p.say("\nCreating %s     ", shown(to))
		p.percent(0)
		if err := p.rename(f.path, to); err != nil {
			p.fail(statusWrite, "Cannot rename", f.path, err)
			return errAbort
		}
		p.percent(100)
	}
	return nil
}

// dataVolumes returns the number of volumes that the recovery volumes of RAR 5
// say the set has, or 0.
func dataVolumes(revs []*volume) int {
	for _, v := range revs {
		// The mark, a checksum, the size of the header and its version
		// come before the number.
		if b := v.read(0, 19); string(b[:min(len(b), 7)]) == "Rar!\x1aRev"[:min(len(b), 7)] && len(b) == 19 {
			return int(binary.LittleEndian.Uint16(b[17:]))
		}
	}
	return 0
}

// countVolumes returns the number of volumes that are there.
func countVolumes(vols []*volume) int {
	n := 0
	for _, v := range vols {
		if v != nil {
			n++
		}
	}
	return n
}

// name returns the path of the volume k of the set, also after the last one
// that is there.
func (s *setOf) name(k int) string {
	if k < len(s.names) {
		return s.names[k]
	}
	if len(s.names) == 0 {
		// Only recovery volumes are there.
		return volumePath(s.revs[0].path[:len(s.revs[0].path)-4]+".rar", rar.RAR50, k-oldNumber(s.revs[0].path))
	}
	return volumePath(s.names[len(s.names)-1], rar.RAR15, k-len(s.names)+1)
}
