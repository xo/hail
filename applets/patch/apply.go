package patch

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// patcher applies a patch to the files it names.
type patcher struct {
	ctx context.Context
	inv *applet.Invocation
	o   *options
	// w takes the messages. They go to the standard error when -o - sends
	// the files to the standard output.
	w *bufio.Writer
	// orig is the file of the operand ORIGFILE, which takes every hunk, or
	// "". named is true when the operand is there.
	orig  string
	named bool
	// out takes the content of each file under -o, and is nil without it.
	out io.Writer
	// rej is the open file of -r, or nil.
	rej vfs.File
	// backedUp and rejected hold the files that have a backup and a file
	// of rejects from this run, which the run keeps and adds to.
	backedUp, rejected map[string]bool
	// removals are the files that the run removes at its end, and removed
	// finds one by its name. The run treats them as missing before that. As
	// in GNU patch, a fatal error then leaves them in place.
	removals []*removal
	removed  map[string]*removal
	status   int
}

// removal is a file that the run removes at its end. backup is true when it
// leaves a backup.
type removal struct {
	t      *target
	backup bool
}

// say writes a message.
func (p *patcher) say(format string, args ...any) {
	fmt.Fprintf(p.w, format, args...)
}

// note writes a message unless -s.
func (p *patcher) note(format string, args ...any) {
	if !p.o.silent {
		p.say(format, args...)
	}
}

// die writes the fatal error msg after what the run wrote, and returns the
// status 2.
func (p *patcher) die(msg string) applet.Result {
	_ = p.w.Flush()
	return die(p.inv, msg)
}

// readPatch reads the patch from -i, PATCHFILE or the standard input.
func (p *patcher) readPatch() ([]byte, error) {
	r := p.inv.Stdin
	if name := p.o.input; name != "" && name != "-" {
		f, err := p.inv.Open(name)
		if err != nil {
			return nil, &fatalError{"Can't open patch file " + p.inv.QuoteFile(name) + " : " + errText(err)}
		}
		defer f.Close()
		r = f
	}
	var b bytes.Buffer
	buf := make([]byte, 32*1024)
	for {
		if err := p.ctx.Err(); err != nil {
			return nil, err
		}
		n, err := r.Read(buf)
		b.Write(buf[:n])
		if err == io.EOF {
			return b.Bytes(), nil
		}
		if err != nil {
			return nil, &fatalError{"read error : " + errText(err)}
		}
	}
}

// run applies each file of the patch data.
func (p *patcher) run(data []byte) applet.Result {
	in := newInput(data)
	found := false
	for {
		if err := p.ctx.Err(); err != nil {
			return applet.Exit(2)
		}
		h, fatal := in.nextHeader(p.o.format, p.named, p.strip)
		if fatal != "" {
			return p.die(fatal)
		}
		if h == nil {
			p.say("%s", in.ends())
			break
		}
		found = true
		if fatal := p.file(in, h); fatal != "" {
			return p.die(fatal)
		}
		if err := p.w.Flush(); err != nil {
			return p.inv.WriteError(err)
		}
	}
	if fatal := p.removeAll(); fatal != "" {
		return p.die(fatal)
	}
	if len(data) == 0 && p.named && p.out != nil {
		if fatal := p.copyOrig(); fatal != "" {
			return p.die(fatal)
		}
	}
	if !found && len(data) > 0 {
		return p.die("Only garbage was found in the patch input.")
	}
	if err := p.w.Flush(); err != nil {
		return p.inv.WriteError(err)
	}
	return applet.Exit(p.status)
}

// target is the file that a patch changes.
type target struct {
	name string
	// fi is the information of the file, or nil when it does not exist.
	fi    fs.FileInfo
	data  []byte
	lines [][]byte
}

// file applies the hunks of the file whose header is h. It returns the
// text of a fatal error, or "".
func (p *patcher) file(in *input, h *header) string {
	o := p.o
	hunks := []*hunk{in.nextHunk(h.format)}
	for hunks[len(hunks)-1].fatal == "" {
		k := in.nextHunk(h.format)
		if k == nil {
			break
		}
		hunks = append(hunks, k)
	}
	end := in.ends()
	if h.format == contextual {
		// GNU patch reads the first hunk of a context diff twice.
		// It says twice that the patch ends in the middle of a line.
		notes := hunks[0].notes
		if f := p.notes(hunks[0]); f != "" {
			return f
		}
		hunks[0].notes = notes
	}
	first := hunks[0]
	// A normal diff has no line that says that a file is missing.
	oldEmpty := h.format != normal && first.oldStart == 0 && first.oldCount == 0
	newEmpty := h.format != normal && first.newStart == 0 && first.newCount == 0
	if o.reverse {
		h.old, h.new = h.new, h.old
		oldEmpty, newEmpty = newEmpty, oldEmpty
	}
	stripped := func() {
		if in.stripCR {
			p.note("(Stripping trailing CRs from patch; use --binary to disable.)\n")
		}
	}
	// ignore skips every hunk of the file, and writes them to the file of
	// rejects of the file name when save is true.
	ignore := func(name string, save bool) string {
		for _, k := range hunks {
			if f := p.notes(k); f != "" {
				return f
			}
		}
		p.say("%s", end)
		p.status = 1
		n := len(hunks)
		if !save || o.dryRun || o.reject == "-" {
			p.say("%d out of %d %s ignored\n", n, n, plural(n))
			return ""
		}
		rej := p.rejectName(name)
		p.say("%d out of %d %s ignored -- saving rejects to file %s\n", n, n, plural(n), p.inv.QuoteFile(rej))
		hs := hunks
		if o.reverse {
			hs = make([]*hunk, len(hunks))
			for i, k := range hunks {
				hs[i] = k.reverse()
			}
		}
		return p.writeRejects(rej, h, hs, nil)
	}

	name := p.orig
	if !p.named {
		name = p.choose(h, oldEmpty, newEmpty)
	}
	if name == "" && !p.named {
		stripped()
		p.cannotFind(h)
		if o.force {
			p.say("No file to patch.  Skipping patch.\n")
		} else {
			p.say("File to patch: \nSkip this patch? [y] \n")
			p.note("Skipping patch.\n")
		}
		return ignore("", false)
	}
	if !p.named && p.beneath(name) != nil {
		stripped()
		p.say("Invalid file name %s -- skipping patch\n", p.inv.QuoteFile(name))
		for _, k := range hunks {
			if f := p.notes(k); f != "" {
				return f
			}
		}
		p.say("%s", end)
		p.status = 1
		return ""
	}
	t := &target{name: name}
	if fi, err := p.lstat(name); err == nil {
		t.fi = fi
	}
	if name == "" || t.fi != nil && !t.fi.Mode().IsRegular() {
		stripped()
		p.say("File %s is not a regular file -- refusing to patch\n", p.inv.QuoteFile(name))
		return ignore(name, true)
	}
	switch {
	case h.old.null && oldEmpty && t.fi != nil && t.fi.Size() > 0:
		if !p.applyAnyway("create", "already exists", name) {
			return ignore("", false)
		}
	case newEmpty && t.fi == nil:
		if !p.applyAnyway("delete", "does not exist", name) {
			return ignore("", false)
		}
	case newEmpty && t.fi.Size() == 0:
		if !p.applyAnyway("empty out", "is already empty", name) {
			return ignore("", false)
		}
	}
	stripped()
	if p.out == nil && t.fi != nil && t.fi.Mode().Perm()&0o200 == 0 {
		p.say("File %s is read-only; trying to patch anyway\n", p.inv.QuoteFile(name))
	}
	if t.fi != nil {
		data, err := p.read(name)
		if err != nil {
			return "Can't open file " + p.inv.QuoteFile(name) + " : " + errText(err)
		}
		t.data = data
		t.lines = splitLines(data)
	}
	p.patching(name)
	create, remove := h.old.null && oldEmpty, h.new.null && newEmpty
	return p.apply(t, h, hunks, end, ignore, create, remove)
}

// patching names the file name, which takes the patch.
func (p *patcher) patching(name string) {
	action := "patching"
	if p.o.dryRun {
		action = "checking"
	}
	if p.out == nil || p.o.output == name {
		p.note("%s file %s\n", action, p.inv.QuoteFile(name))
		return
	}
	p.note("%s file %s (read from %s)\n", action, p.inv.QuoteFile(p.o.output), p.inv.QuoteFile(name))
}

// copyOrig writes the file of the operand to the file of -o, which is what an
// empty patch does.
func (p *patcher) copyOrig() string {
	p.patching(p.orig)
	if _, err := p.lstat(p.orig); err != nil {
		return ""
	}
	data, err := p.read(p.orig)
	if err != nil {
		return "Can't open file " + p.inv.QuoteFile(p.orig) + " : " + errText(err)
	}
	if _, err := p.out.Write(data); err != nil {
		return "write error : " + errText(err)
	}
	return ""
}

// applyAnyway writes what GNU patch says about a patch that would create a
// file that exists, or delete one that does not, and reports whether the
// patch applies. It answers the questions as GNU patch answers them without
// a terminal.
func (p *patcher) applyAnyway(what, state, name string) bool {
	reversed, answer := "", "Assume"
	if p.o.reverse {
		reversed, answer = ", when reversed,", "Ignore"
	}
	text := fmt.Sprintf("The next patch%s would %s the file %s,\nwhich %s!", reversed, what, p.inv.QuoteFile(name), state)
	switch {
	case p.o.forward:
		p.say("%s  Skipping patch.\n", text)
	case p.o.force:
		p.note("%s  Applying it anyway.\n", text)
		return true
	default:
		p.say("%s  %s -R? [n] \nApply anyway? [n] \n", text, answer)
		p.note("Skipping patch.\n")
	}
	return false
}

// apply applies the hunks to the target t, and writes the files of the
// result. create is true for a patch that creates the file, which applies
// only to an empty file, and remove for one that removes it. end is a message
// that follows those of the last hunk.
func (p *patcher) apply(t *target, h *header, hunks []*hunk, end string, ignore func(string, bool) string, create, remove bool) string {
	o := p.o
	m := &merger{lines: t.lines, bare: map[int]bool{}}
	var failed []*hunk
	var offsets []int
	inOffset, outOffset := 0, 0
	mismatch, applied := false, false
	// stop returns the fatal error f. With -o, it first writes the lines so
	// far, because GNU patch writes them as it applies the hunks.
	stop := func(f string) string {
		if p.out != nil {
			_, _ = p.out.Write(bytes.Join(m.out, nil))
		}
		return f
	}
	for i, k := range hunks {
		if f := p.notes(k); f != "" {
			return stop(f)
		}
		if p.ctx.Err() != nil {
			return "interrupted"
		}
		if o.reverse {
			k = k.reverse()
		}
		where, fuzz, reversed := p.locate(t.lines, k, &inOffset, m.frozen, i == 0)
		if create && len(t.data) > 0 {
			where, reversed = 0, false
		}
		if reversed {
			p.status = 1
			switch {
			case o.forward:
				p.say("%s patch detected!  Skipping patch.\n", reversedText(o.reverse))
			default:
				p.say("%s patch detected!  %s? [n] \nApply anyway? [n] \n", reversedText(o.reverse), map[bool]string{false: "Assume -R", true: "Ignore -R"}[o.reverse])
				p.note("Skipping patch.\n")
			}
			return ignore(t.name, true)
		}
		prefix, _ := k.context()
		at := k.first() + outOffset
		if where != 0 && where+prefix-1 < m.frozen {
			p.say("misordered hunks! output would be garbled\n")
			at, where = where+outOffset, 0
		}
		if where == 0 {
			ending := ""
			if otherEnding(t.lines, k, at) {
				ending = " (different line endings)"
			}
			p.note("Hunk #%d FAILED at %d%s.\n", i+1, at, ending)
			failed = append(failed, k)
			offsets = append(offsets, outOffset)
			mismatch = true
			continue
		}
		if f := m.merge(k, where); f != "" {
			return stop(f)
		}
		// GNU patch names the offset from the line that the hunk
		// names, which holds the offsets of the hunks before it.
		offset := where - k.first()
		switch {
		case fuzz > 0 && offset != 0:
			p.note("Hunk #%d succeeded at %d with fuzz %d (offset %d %s).\n", i+1, where+outOffset, fuzz, offset, lines(offset))
		case fuzz > 0:
			p.note("Hunk #%d succeeded at %d with fuzz %d.\n", i+1, where+outOffset, fuzz)
		case offset != 0:
			p.note("Hunk #%d succeeded at %d (offset %d %s).\n", i+1, where+outOffset, offset, lines(offset))
		}
		mismatch = mismatch || fuzz > 0 || offset != 0
		applied = true
		outOffset += len(k.new) - len(k.old)
	}
	p.say("%s", end)
	if f := p.commit(t, h, m.finish(), applied, mismatch, remove); f != "" {
		return f
	}
	if len(failed) == 0 {
		return ""
	}
	p.status = max(p.status, 1)
	n, of := len(failed), len(hunks)
	if o.dryRun || o.reject == "-" {
		p.say("%d out of %d %s FAILED\n", n, of, plural(of))
		return ""
	}
	rej := p.rejectName(t.name)
	p.say("%d out of %d %s FAILED -- saving rejects to file %s\n", n, of, plural(of), p.inv.QuoteFile(rej))
	return p.writeRejects(rej, h, failed, offsets)
}

// merger puts the lines of the hunks in the lines of a file.
type merger struct {
	lines [][]byte
	// frozen is the number of lines of the file that the result has, or
	// lost.
	frozen int
	out    [][]byte
	// bare holds the lines of the result that keep their end without a
	// newline.
	bare map[int]bool
}

// copy copies the lines of the file up to the line to. past is true for a
// hunk whose context runs past the end of the file. GNU patch then leaves the
// last line of the file without its newline.
func (m *merger) copy(to int, past bool) {
	if to <= m.frozen {
		return
	}
	m.out = append(m.out, m.lines[m.frozen:min(to, len(m.lines))]...)
	if past && to == len(m.lines) {
		m.bare[len(m.out)-1] = true
	}
	m.frozen = to
}

// merge applies the hunk k at the line where. The lines of context come from
// the file. It returns the text of a fatal error when a line "!" of a context
// diff has no line "!" on the other side.
func (m *merger) merge(k *hunk, where int) string {
	start := where - 1
	past := start+len(k.old) > len(m.lines)
	i, j := 0, 0
	drop := func() {
		m.copy(start+i, past)
		i++
		m.frozen = start + i
	}
	add := func() {
		m.copy(start+i, past)
		m.out = append(m.out, k.new[j].text)
		j++
	}
	for i < len(k.old) {
		switch {
		case k.old[i].kind == '-':
			drop()
			continue
		case j >= len(k.new):
			return ""
		case k.new[j].kind == '+':
			add()
			continue
		case k.old[i].kind != k.new[j].kind:
			return fmt.Sprintf("Out-of-sync patch, lines %d,%d -- mangled text or line numbers, maybe?", k.oldLine+i+1, k.newLine+j+1)
		case k.old[i].kind == ' ':
			i++
			j++
			continue
		}
		for i < len(k.old) && k.old[i].kind == '!' {
			drop()
		}
		for j < len(k.new) && k.new[j].kind == '!' {
			add()
		}
	}
	for j < len(k.new) && k.new[j].kind == '+' {
		add()
	}
	return ""
}

// finish returns the content of the result. A line without a newline that is
// no longer the last line takes one.
func (m *merger) finish() []byte {
	m.copy(len(m.lines), false)
	var b bytes.Buffer
	for i, l := range m.out {
		b.Write(l)
		if i < len(m.out)-1 && !m.bare[i] && !bytes.HasSuffix(l, []byte("\n")) {
			b.WriteByte('\n')
		}
	}
	return b.Bytes()
}

// commit writes data to the target t, with a backup under -b or when a hunk
// failed, or needed fuzz or an offset. remove is true for a patch that removes
// the file. commit returns the text of a fatal error.
func (p *patcher) commit(t *target, h *header, data []byte, applied, mismatch, remove bool) string {
	o := p.o
	if p.out != nil {
		if _, err := p.out.Write(data); err != nil {
			return "write error : " + errText(err)
		}
		return ""
	}
	if remove && len(data) > 0 {
		p.note("Not deleting file %s as content differs from patch\n", p.inv.QuoteFile(t.name))
		p.status = max(p.status, 1)
	}
	if o.dryRun {
		return ""
	}
	key, keep := path.Clean(t.name), o.backup || mismatch && o.backupMismatch
	old := p.removed[key]
	if len(data) == 0 && (remove || o.removeEmpty) {
		if old == nil {
			r := &removal{t: t, backup: keep}
			p.removals, p.removed[key] = append(p.removals, r), r
		}
		return ""
	}
	perm := fs.FileMode(0o666) &^ p.inv.Umask
	if h.mode != 0 {
		perm = fs.FileMode(h.mode) & fs.ModePerm
	}
	if t.fi != nil {
		perm = t.fi.Mode().Perm()
	}
	// A file that this run wrote or backed up before has no new backup.
	keep = keep && !p.backedUp[key]
	if old != nil {
		// The file is still there, with the content that a backup takes.
		t, keep = old.t, keep || old.backup
	}
	if keep && !applied && t.fi == nil {
		p.say("Cannot stat file %s, skipping backup\n", p.inv.QuoteFile(t.name))
		p.backedUp[key], keep = true, false
	}
	bak := ""
	if keep {
		p.backedUp[key] = true
		var err error
		if bak, err = p.backupName(t.name); err != nil {
			return p.cannotCreate(t.name, err)
		}
	}
	if !applied {
		return p.copyBackup(t, bak)
	}
	p.backedUp[key] = true
	fatal := ""
	err := p.write(t.name, data, perm, func() bool {
		fatal = p.moveBackup(t, bak)
		return fatal == ""
	})
	if fatal == "" && err != nil {
		return p.cannotCreate(t.name, err)
	}
	if fatal == "" && old != nil {
		delete(p.removed, key)
		p.removals = slices.DeleteFunc(p.removals, func(r *removal) bool { return r == old })
	}
	return fatal
}

// removeAll removes the files of p.removals, and makes their backups. It
// returns the text of a fatal error.
func (p *patcher) removeAll() string {
	for _, r := range p.removals {
		if r.backup {
			bak, err := p.backupName(r.t.name)
			if err != nil {
				return p.cannotCreate(r.t.name, err)
			}
			if f := p.moveBackup(r.t, bak); f != "" {
				return f
			}
		}
		if f := p.remove(r.t.name); f != "" {
			return f
		}
	}
	return ""
}

// notes writes the messages of reading the hunk k once, and returns its fatal
// error.
func (p *patcher) notes(k *hunk) string {
	for _, n := range k.notes {
		p.say("%s", n)
	}
	k.notes = nil
	return k.fatal
}

// reversedText returns the start of the message for a patch that seems
// reversed.
func reversedText(reverse bool) string {
	if reverse {
		return "Unreversed"
	}
	return "Reversed (or previously applied)"
}

// plural returns "hunk" or "hunks" for n hunks.
func plural(n int) string {
	if n == 1 {
		return "hunk"
	}
	return "hunks"
}

// lines returns "line" or "lines" for an offset of n lines.
func lines(n int) string {
	if n == 1 {
		return "line"
	}
	return "lines"
}

// texts returns the texts of the lines of side.
func texts(side []line) [][]byte {
	out := make([][]byte, len(side))
	for i, l := range side {
		out[i] = l.text
	}
	return out
}

// locate finds where the hunk k applies in the lines of a file, with the
// least fuzz, and returns the number of its first line, or 0, and the fuzz.
// inOffset is the offset of the hunk before, and locate sets it to the one of
// k. As in GNU patch, a place that the caller refuses, and the place 0, also
// set it. For the first hunk of a file, without -f, it also looks for k in
// reverse at each fuzz, and reports a patch that seems reversed.
func (p *patcher) locate(lines [][]byte, k *hunk, inOffset *int, frozen int, first bool) (where, fuzz int, reversed bool) {
	old := texts(k.old)
	var rev *hunk
	if first && !p.o.force {
		rev = k.reverse()
	}
	for fuzz = 0; fuzz <= min(p.o.fuzz, max(k.context())); fuzz++ {
		if p.ctx.Err() != nil {
			return 0, 0, false
		}
		if where, ok := p.find(lines, k, old, k.first()+*inOffset, frozen, fuzz); ok {
			*inOffset = where - k.first()
			if where != 0 {
				return where, fuzz, false
			}
		}
		if rev != nil {
			if where, _ := p.find(lines, rev, texts(rev.old), rev.first()+*inOffset, frozen, fuzz); where != 0 {
				return 0, 0, true
			}
		}
	}
	return 0, 0, false
}

// find returns the number of the line nearest to guess where the lines pat
// of the hunk k match the lines of a file with the fuzz fuzz, and whether
// there is one. A hunk
// with less context at its start than at its end matches only at the start
// of the file, and one with less at its end only at the end. Before guess,
// it looks no further back than the line after frozen, the last line that
// the hunks before took.
//
// When guess is not after frozen, the hunks are out of order. Then find
// follows the order in which GNU patch looks: first the place as far before
// guess as the line after frozen is after it, then the line after frozen, and
// then each line from the first of the two places on. When the hunk does not
// fit into the file at guess, it finds nothing. A place at or before
// frozen gives the message about misordered hunks. It can be before the start
// of the file, which only fuzz and an insertion allow, and the place 0 counts
// as no place.
func (p *patcher) find(lines [][]byte, k *hunk, pat [][]byte, guess, frozen, fuzz int) (int, bool) {
	prefix, suffix := k.context()
	ctx := max(prefix, suffix)
	pf, sf := fuzz+prefix-ctx, fuzz+suffix-ctx
	pf, sf = min(pf, prefix), min(sf, suffix)
	n := len(lines)
	if pf < 0 && k.first() <= 1 {
		if sf < 0 && len(pat) != n {
			return 0, false
		}
		if frozen < 1 && p.match(lines, pat, 1, 0, max(sf, 0)) {
			return 1, true
		}
		return 0, false
	}
	pf = max(pf, 0)
	if sf < 0 {
		where := n - len(pat) + 1
		if where > frozen && p.match(lines, pat, where, pf, 0) {
			return where, true
		}
		return 0, false
	}
	maxWhere := n - (len(pat) - sf) + 1
	if guess <= frozen {
		if guess > maxWhere {
			return 0, false
		}
		lowest := guess - (frozen + 1 - guess)
		for _, where := range []int{lowest, frozen + 1} {
			if where <= maxWhere && p.match(lines, pat, where, pf, sf) {
				return where, true
			}
		}
		for where := max(lowest+1, 1-pf); where <= maxWhere; where++ {
			if p.match(lines, pat, where, pf, sf) {
				return where, true
			}
		}
		return 0, false
	}
	if maxWhere < 1 {
		return 0, false
	}
	// A patch can name any line, so the search starts at the first place
	// inside the file.
	for off := max(0, guess-maxWhere); ; off++ {
		up, down := guess+off, guess-off
		inUp, inDown := off <= maxWhere-guess, down > frozen
		if !inUp && !inDown {
			return 0, false
		}
		if inUp && p.match(lines, pat, up, pf, sf) {
			return up, true
		}
		if off > 0 && inDown && p.match(lines, pat, down, pf, sf) {
			return down, true
		}
	}
}

// match reports whether the lines pat match the lines of a file from the
// line where on, without the first pf and the last sf lines of pat.
func (p *patcher) match(lines [][]byte, pat [][]byte, where, pf, sf int) bool {
	for i := pf; i < len(pat)-sf; i++ {
		j := where - 1 + i
		if j < 0 || j >= len(lines) || !p.same(lines[j], pat[i]) {
			return false
		}
	}
	return true
}

// same reports whether the line a of a file matches the line b of a hunk.
// Under -l, a run of blanks matches any run of blanks, and the blanks and
// the newline at the end do not count.
func (p *patcher) same(a, b []byte) bool {
	if !p.o.ignoreSpace {
		return bytes.Equal(a, b)
	}
	a = bytes.TrimRight(bytes.TrimSuffix(a, []byte("\n")), " \t")
	b = bytes.TrimRight(bytes.TrimSuffix(b, []byte("\n")), " \t")
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if blank(a[i]) || blank(b[j]) {
			if !blank(a[i]) || !blank(b[j]) {
				return false
			}
			for i < len(a) && blank(a[i]) {
				i++
			}
			for j < len(b) && blank(b[j]) {
				j++
			}
			continue
		}
		if a[i] != b[j] {
			return false
		}
		i++
		j++
	}
	return i == len(a) && j == len(b)
}

// blank reports whether c is a space or a tab.
func blank(c byte) bool { return c == ' ' || c == '\t' }

// otherEnding reports whether the line ends with CR LF on one side only, in the
// file or in the hunk k, as GNU patch tells it from one line: the line where of
// the file, or its last line, and the first line of the hunk.
func otherEnding(lines [][]byte, k *hunk, where int) bool {
	side := k.old
	if len(side) == 0 {
		side = k.new
	}
	if len(lines) == 0 || len(side) == 0 {
		return false
	}
	l := lines[max(1, min(where, len(lines)))-1]
	return bytes.HasSuffix(l, []byte("\r\n")) != bytes.HasSuffix(side[0].text, []byte("\r\n"))
}

// cannotFind writes the message for a file that the patch names and that
// does not exist.
func (p *patcher) cannotFind(h *header) {
	p.note("can't find file to patch at input line %d\n", h.hunkLine)
	switch {
	case h.format == normal:
	case p.o.strip >= 0:
		p.note("Perhaps you used the wrong -p or --strip option?\n")
	default:
		p.note("Perhaps you should have used the -p or --strip option?\n")
	}
	p.say("The text leading up to this was:\n--------------------------\n")
	for _, l := range h.lead {
		p.say("|%s", l)
		if !bytes.HasSuffix(l, []byte("\n")) {
			p.say("\n")
		}
	}
	p.say("--------------------------\n")
}
