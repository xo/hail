package patch

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// patcher applies a patch to the files it names.
type patcher struct {
	ctx context.Context
	inv *applet.Invocation
	o   *options
	w   *bufio.Writer
	// orig is the file of the operand ORIGFILE, which takes every hunk, or
	// "".
	orig string
	// backedUp and rejected hold the files that have a FILE.orig and a
	// FILE.rej from this run, which the run keeps and adds to.
	backedUp, rejected map[string]bool
	status             int
}

// say writes a message to the standard output.
func (p *patcher) say(format string, args ...any) {
	fmt.Fprintf(p.w, format, args...)
}

// note writes a message to the standard output unless -s.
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
		h, fatal := in.nextHeader(func() {
			p.say("(Stripping trailing CRs from patch; use --binary to disable.)\n")
		})
		if fatal != "" {
			return p.die(fatal)
		}
		if h == nil {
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
	hunks := []*hunk{in.parseHunk()}
	for hunks[len(hunks)-1].fatal == "" {
		k := in.parseHunk()
		if k == nil {
			break
		}
		hunks = append(hunks, k)
	}
	oldName, newName := h.oldName, h.newName
	oldRest, newRest := h.oldRest, h.newRest
	oldNull, newNull := h.oldNull, h.newNull
	if o.reverse {
		oldName, newName, oldRest, newRest, oldNull, newNull = newName, oldName, newRest, oldRest, newNull, oldNull
	}
	first := hunks[0]
	oldEmpty, newEmpty := first.oldStart == 0 && first.oldCount == 0, first.newStart == 0 && first.newCount == 0
	if o.reverse {
		oldEmpty, newEmpty = newEmpty, oldEmpty
	}
	oldShown, newShown := p.shown(oldName), p.shown(newName)
	// ignore skips every hunk of the file, and writes them to FILE.rej
	// when rej is not "".
	ignore := func(rej string) string {
		for _, k := range hunks {
			if f := p.notes(k); f != "" {
				return f
			}
		}
		p.status = 1
		n := len(hunks)
		switch {
		case rej == "" || o.dryRun:
			p.say("%d out of %d %s ignored\n", n, n, plural(n))
		default:
			p.say("%d out of %d %s ignored -- saving rejects to file %s\n", n, n, plural(n), p.inv.QuoteFile(rej+".rej"))
			hs := hunks
			if o.reverse {
				hs = make([]*hunk, len(hunks))
				for i, k := range hunks {
					hs[i] = k.reverse()
				}
			}
			p.writeRej(rej, "--- "+oldShown+oldRest+"+++ "+newShown+newRest, hs, nil)
		}
		return ""
	}

	name := p.orig
	if name == "" {
		name = p.choose(oldName, newName, oldNull, newNull, oldEmpty, newEmpty)
	}
	if name == "" {
		p.cannotFind(h)
		if o.force {
			p.note("No file to patch.  Skipping patch.\n")
		} else {
			p.say("File to patch: \nSkip this patch? [y] \n")
			p.note("Skipping patch.\n")
		}
		return ignore("")
	}
	if p.orig == "" && !p.inside(name) {
		p.say("Invalid file name %s -- skipping patch\n", p.inv.QuoteFile(name))
		for _, k := range hunks {
			if f := p.notes(k); f != "" {
				return f
			}
		}
		p.status = 1
		return ""
	}
	t := &target{name: name}
	if fi, err := p.inv.Lstat(name); err == nil {
		t.fi = fi
	}
	if t.fi != nil && !t.fi.Mode().IsRegular() {
		p.say("File %s is not a regular file -- refusing to patch\n", p.inv.QuoteFile(name))
		return ignore(name)
	}
	// question asks what GNU patch asks for a creation or a deletion that
	// does not fit the file, and answers it as GNU patch answers without
	// a terminal.
	question := func(what string) (string, bool) {
		p.say("The next patch would %s,\n", what)
		switch {
		case o.force:
			p.note("which %s!  Applying it anyway.\n", map[bool]string{true: "already exists", false: "does not exist"}[t.fi != nil])
			return "", false
		case o.forward:
			p.note("which %s!  Skipping patch.\n", map[bool]string{true: "already exists", false: "does not exist"}[t.fi != nil])
		default:
			p.say("which %s!  Assume -R? [n] \nApply anyway? [n] \n", map[bool]string{true: "already exists", false: "does not exist"}[t.fi != nil])
			p.note("Skipping patch.\n")
		}
		return ignore(""), true
	}
	switch {
	case oldNull && oldEmpty && t.fi != nil && t.fi.Size() > 0:
		if f, stop := question("create the file " + p.inv.QuoteFile(name)); stop {
			return f
		}
	case newEmpty && t.fi == nil && p.orig == "":
		if f, stop := question("delete the file " + p.inv.QuoteFile(name)); stop {
			return f
		}
	}
	if t.fi != nil && t.fi.Mode().Perm()&0o200 == 0 {
		p.say("File %s is read-only; trying to patch anyway\n", p.inv.QuoteFile(name))
	}
	if o.dryRun {
		p.note("checking file %s\n", p.inv.QuoteFile(name))
	} else {
		p.note("patching file %s\n", p.inv.QuoteFile(name))
	}
	if t.fi != nil {
		data, err := p.read(name)
		if err != nil {
			p.inv.Error(err)
			p.status = max(p.status, 1)
			return ignore("")
		}
		t.data = data
		t.lines = newInput(data).lines
	}
	return p.apply(t, hunks, ignore, oldShown+oldRest, newShown+newRest, oldNull && oldEmpty, newNull, h.mode)
}

// apply applies the hunks to the target t, and writes the files of the
// result. create is true for a patch that creates the file, which applies
// only to an empty file.
func (p *patcher) apply(t *target, hunks []*hunk, ignore func(string) string, oldHead, newHead string, create, newNull bool, mode uint32) string {
	o := p.o
	var out [][]byte
	bare := map[int]bool{}
	var failed []*hunk
	var offsets []int
	frozen, inOffset, outOffset := 0, 0, 0
	mismatch, applied := false, false
	for i, k := range hunks {
		if f := p.notes(k); f != "" {
			return f
		}
		if p.ctx.Err() != nil {
			return "interrupted"
		}
		if o.reverse {
			k = k.reverse()
		}
		where, fuzz, reversed := p.locate(t.lines, k, inOffset, frozen, i == 0)
		if create && len(t.data) > 0 {
			where, reversed = 0, false
		}
		if reversed {
			p.status = 1
			switch {
			case o.forward:
				p.note("%s patch detected!  Skipping patch.\n", reversedText(o.reverse))
			default:
				p.say("%s patch detected!  %s? [n] \nApply anyway? [n] \n", reversedText(o.reverse), map[bool]string{false: "Assume -R", true: "Ignore -R"}[o.reverse])
				p.note("Skipping patch.\n")
			}
			return ignore(t.name)
		}
		prefix, suffix := k.context()
		old, new := k.old(), k.new()
		if where > 0 && where+prefix-1 < frozen {
			p.say("misordered hunks! output would be garbled\n")
			where = 0
		}
		if where == 0 {
			ending := ""
			if p.crMatch(t.lines, k, k.first()+inOffset) {
				ending = " (different line endings)"
			}
			p.note("Hunk #%d FAILED at %d%s.\n", i+1, k.first()+outOffset, ending)
			failed = append(failed, k)
			offsets = append(offsets, outOffset)
			mismatch = true
			continue
		}
		// GNU patch names the offset from the line that the hunk
		// names, which holds the offsets of the hunks before it.
		offset := where - k.first()
		inOffset = offset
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
		// Copy the lines before the changes, then the changes, with the
		// lines of context from the file.
		start := where + prefix - 1
		out = append(out, t.lines[frozen:start]...)
		// GNU patch leaves the last line of a file without its newline
		// when the context of the hunk runs past the end of the file.
		past := where+len(old)-1 > len(t.lines)
		if past && start == len(t.lines) && start > frozen {
			bare[len(out)-1] = true
		}
		pos := start
		for _, l := range k.lines[prefix : len(k.lines)-suffix] {
			switch l.kind {
			case ' ':
				out = append(out, t.lines[pos])
				pos++
				if past && pos == len(t.lines) {
					bare[len(out)-1] = true
				}
			case '-':
				pos++
			case '+':
				out = append(out, l.text)
			}
		}
		frozen = where + len(old) - suffix - 1
		outOffset += len(new) - len(old)
	}
	if frozen < len(t.lines) {
		out = append(out, t.lines[frozen:]...)
	}
	if mismatch && o.backup && !o.dryRun && !p.backedUp[t.name] {
		if t.fi == nil {
			p.say("Cannot stat file %s, skipping backup\n", p.inv.QuoteFile(t.name))
		} else if err := p.write(t.name+".orig", t.data, t.fi.Mode().Perm(), true); err != nil {
			p.inv.Error(err)
			p.status = 2
		}
		p.backedUp[t.name] = true
	}
	if len(failed) > 0 {
		p.status = max(p.status, 1)
		n, m := len(failed), len(hunks)
		if o.dryRun {
			p.say("%d out of %d %s FAILED\n", n, m, plural(m))
		} else {
			p.say("%d out of %d %s FAILED -- saving rejects to file %s\n", n, m, plural(m), p.inv.QuoteFile(t.name+".rej"))
			p.writeRej(t.name, "--- "+oldHead+"+++ "+newHead, failed, offsets)
		}
	}
	if o.dryRun || !applied {
		return ""
	}
	// A line without a newline that is no longer the last line takes one.
	var buf bytes.Buffer
	for i, l := range out {
		buf.Write(l)
		if i < len(out)-1 && !bare[i] && !bytes.HasSuffix(l, []byte("\n")) {
			buf.WriteByte('\n')
		}
	}
	data := buf.Bytes()
	switch {
	case len(data) == 0 && (newNull || o.removeEmpty):
		p.remove(t.name)
		return ""
	case newNull:
		p.say("Not deleting file %s as content differs from patch\n", p.inv.QuoteFile(t.name))
		p.status = max(p.status, 1)
	}
	perm := fs.FileMode(0o666) &^ p.inv.Umask
	if mode != 0 {
		perm = fs.FileMode(mode) & fs.ModePerm
	}
	if t.fi != nil {
		perm = t.fi.Mode().Perm()
	}
	if err := p.write(t.name, data, perm, t.fi != nil || mode != 0); err != nil {
		p.inv.Error(err)
		p.status = 2
	}
	return ""
}

// notes writes the messages of reading the hunk k, and returns its fatal
// error.
func (p *patcher) notes(k *hunk) string {
	for _, n := range k.notes {
		p.say("%s", n)
	}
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

// locate finds where the hunk k applies in the lines of a file, with the
// least fuzz, and returns the number of its first line, or 0, and the fuzz.
// For the first hunk of a file, without -f, it also looks for k in
// reverse at each fuzz, and reports a patch that seems reversed.
func (p *patcher) locate(lines [][]byte, k *hunk, inOffset, frozen int, first bool) (where, fuzz int, reversed bool) {
	var rev *hunk
	if first && !p.o.force {
		rev = k.reverse()
	}
	for fuzz = 0; fuzz <= p.o.fuzz; fuzz++ {
		if p.ctx.Err() != nil {
			return 0, 0, false
		}
		if where = p.find(lines, k, k.old(), k.first()+inOffset, frozen, fuzz); where > 0 {
			return where, fuzz, false
		}
		if rev != nil && p.find(lines, rev, rev.old(), rev.first()+inOffset, frozen, fuzz) > 0 {
			return 0, 0, true
		}
	}
	return 0, 0, false
}

// find returns the number of the line nearest to guess where the lines pat
// of the hunk k match the lines of a file with the fuzz fuzz, or 0. A hunk
// with less context at its start than at its end matches only at the start
// of the file, and one with less at its end only at the end. Before guess,
// it looks no further back than the line after frozen, the last line that
// the hunks before took.
func (p *patcher) find(lines [][]byte, k *hunk, pat [][]byte, guess, frozen, fuzz int) int {
	prefix, suffix := k.context()
	ctx := max(prefix, suffix)
	pf, sf := fuzz+prefix-ctx, fuzz+suffix-ctx
	pf, sf = min(pf, prefix), min(sf, suffix)
	n := len(lines)
	// A place before guess must come after the line frozen.
	allowed := func(where int) bool {
		return where >= 1 && (where >= guess || where > frozen)
	}
	if pf < 0 && k.first() <= 1 {
		if sf < 0 && len(pat) != n {
			return 0
		}
		if allowed(1) && p.match(lines, pat, 1, 0, max(sf, 0)) {
			return 1
		}
		return 0
	}
	pf = max(pf, 0)
	if sf < 0 {
		where := n - len(pat) + 1
		if allowed(where) && p.match(lines, pat, where, pf, 0) {
			return where
		}
		return 0
	}
	maxWhere := n - (len(pat) - sf) + 1
	if maxWhere < 1 {
		return 0
	}
	// A patch can name any line, so the search starts at the first place
	// inside the file.
	for off := max(0, guess-maxWhere, 1-guess); ; off++ {
		up, down := guess+off, guess-off
		inUp := off <= maxWhere-guess
		if !inUp && !allowed(down) {
			return 0
		}
		if inUp && p.match(lines, pat, up, pf, sf) {
			return up
		}
		if off > 0 && allowed(down) && down <= maxWhere && p.match(lines, pat, down, pf, sf) {
			return down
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

// crMatch reports whether the hunk k would match at the line where without
// fuzz if the CR before each LF did not count.
func (p *patcher) crMatch(lines [][]byte, k *hunk, where int) bool {
	pat := k.old()
	if where < 1 || where-1+len(pat) > len(lines) {
		return false
	}
	differ := false
	for i, l := range pat {
		a, b := lines[where-1+i], l
		if !bytes.Equal(a, b) {
			differ = true
		}
		if !bytes.Equal(trimCR(a), trimCR(b)) {
			return false
		}
	}
	return differ
}

// trimCR returns l without the CR before its LF.
func trimCR(l []byte) []byte {
	if bytes.HasSuffix(l, []byte("\r\n")) {
		return append(l[:len(l)-2:len(l)-2], '\n')
	}
	return l
}

// cannotFind writes the message for a file that the patch names and that
// does not exist.
func (p *patcher) cannotFind(h *header) {
	p.note("can't find file to patch at input line %d\n", h.hunkLine)
	if p.o.strip >= 0 {
		p.note("Perhaps you used the wrong -p or --strip option?\n")
	} else {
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

// strip returns the name name without the parts that -p removes, or ""
// when it has fewer parts.
func (p *patcher) strip(name string) string {
	if p.o.strip < 0 {
		return name[strings.LastIndexByte(name, '/')+1:]
	}
	for range p.o.strip {
		i := strings.IndexByte(name, '/')
		if i < 0 {
			return ""
		}
		name = strings.TrimLeft(name[i+1:], "/")
	}
	return name
}

// shown returns the name of a header in FILE.rej: the name without the
// parts that -p removes.
func (p *patcher) shown(name string) string {
	if name == "/dev/null" {
		return name
	}
	if s := p.strip(name); s != "" {
		return s
	}
	return name
}

// dangerous reports whether the name name is absolute or holds "..", which
// GNU patch refuses.
func dangerous(name string) bool {
	if strings.HasPrefix(name, "/") {
		return true
	}
	return hasDotDot(name)
}

// hasDotDot reports whether a part of the name name is "..".
func hasDotDot(name string) bool {
	for part := range strings.SplitSeq(name, "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

// exists reports whether the file name exists, with each directory before
// a part "..".
func (p *patcher) exists(name string) bool {
	parts := strings.Split(name, "/")
	for i, part := range parts {
		if part == ".." && i > 0 {
			fi, err := p.inv.Stat(strings.Join(parts[:i], "/"))
			if err != nil || !fi.IsDir() {
				return false
			}
		}
	}
	_, err := p.inv.Lstat(name)
	return err == nil && p.inside(name)
}

// inside reports whether the directory of the file name is in the working
// directory after every symbolic link in it. GNU patch follows no link of a
// patch that leads out.
func (p *patcher) inside(name string) bool {
	root, err := p.inv.PhysicalPath(".", true)
	if err != nil {
		return false
	}
	dir := path.Dir(name)
	for dir != "." && dir != "/" {
		if _, err := p.inv.Lstat(dir); err == nil {
			break
		}
		dir = path.Dir(dir)
	}
	real, err := p.inv.PhysicalPath(dir, true)
	return err == nil && (real == root || strings.HasPrefix(real, strings.TrimSuffix(root, "/")+"/"))
}

// choose returns the name of the file to patch from the names of the
// header, or "" when none fits. Among the files that exist it takes the
// best name. For a patch that creates a file, it takes the name that needs
// the fewest new directories, and for one that deletes a file, the best
// name, so that the applet can say that the file is missing.
func (p *patcher) choose(oldName, newName string, oldNull, newNull, oldEmpty, newEmpty bool) string {
	var old, new string
	if !oldNull {
		old = p.strip(oldName)
	}
	if !newNull {
		new = p.strip(newName)
	}
	oldDanger, newDanger := old != "" && dangerous(old), new != "" && dangerous(new)
	// GNU patch warns about a dangerous old name only when the file
	// exists or the patch deletes it.
	if oldDanger && (p.exists(old) || newNull) {
		p.say("Ignoring potentially dangerous file name %s\n", p.inv.QuoteFile(old))
		if new == old {
			newDanger, new = false, ""
		}
	}
	if newDanger {
		p.say("Ignoring potentially dangerous file name %s\n", p.inv.QuoteFile(new))
		new = ""
	}
	if oldDanger {
		old = ""
	}
	var cands, existing []string
	for _, n := range []string{old, new} {
		if n == "" {
			continue
		}
		cands = append(cands, n)
		if p.exists(n) {
			existing = append(existing, n)
		}
	}
	switch {
	case len(existing) > 0:
		return best(existing, nil)
	case len(cands) == 0:
		return ""
	case oldEmpty:
		return best(cands, p.missingDirs)
	case newEmpty:
		return best(cands, nil)
	}
	return ""
}

// missingDirs returns the number of directories that the file name needs
// and that do not exist.
func (p *patcher) missingDirs(name string) int {
	n := 0
	for dir := path.Dir(name); dir != "." && dir != "/"; dir = path.Dir(dir) {
		if fi, err := p.inv.Stat(dir); err != nil || !fi.IsDir() {
			n++
		}
	}
	return n
}

// best returns the best of the names: the fewest new directories when cost
// is not nil, then the fewest parts, then the shortest base name, then the
// shortest name, then the first.
func best(names []string, cost func(string) int) string {
	key := func(n string) [4]int {
		c := 0
		if cost != nil {
			c = cost(n)
		}
		return [4]int{c, strings.Count(n, "/"), len(n) - strings.LastIndexByte(n, '/') - 1, len(n)}
	}
	b := names[0]
	for _, n := range names[1:] {
		kb, kn := key(b), key(n)
		for i := range kb {
			if kn[i] != kb[i] {
				if kn[i] < kb[i] {
					b = n
				}
				break
			}
		}
	}
	return b
}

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

// writeRej writes the hunks hs, each moved by its offset in offsets, to
// FILE.rej after the header head, or adds them to the FILE.rej of this
// run.
func (p *patcher) writeRej(name, head string, hs []*hunk, offsets []int) {
	var b bytes.Buffer
	b.WriteString(head)
	for i, k := range hs {
		off := 0
		if offsets != nil {
			off = offsets[i]
		}
		fmt.Fprintf(&b, "@@ -%s +%s @@%s", rng(k.oldStart+off, k.oldCount), rng(k.newStart+off, k.newCount), k.rest)
		for _, l := range k.lines {
			b.WriteByte(l.kind)
			b.Write(l.text)
			if !bytes.HasSuffix(l.text, []byte("\n")) {
				b.WriteString("\n\\ No newline at end of file\n")
			}
		}
	}
	rej := name + ".rej"
	if p.rejected[name] {
		if err := p.appendFile(rej, b.Bytes()); err != nil {
			p.inv.Error(err)
			p.status = 2
		}
		return
	}
	p.rejected[name] = true
	if err := p.write(rej, b.Bytes(), 0o666&^p.inv.Umask, true); err != nil {
		p.inv.Error(err)
		p.status = 2
	}
}

// rng returns a range of a unified diff: "4", or "4,3".
func rng(start, count int) string {
	if count == 1 {
		return fmt.Sprint(start)
	}
	return fmt.Sprintf("%d,%d", start, count)
}

// appendFile adds data to the end of the file name.
func (p *patcher) appendFile(name string, data []byte) error {
	f, err := p.inv.OpenFile(name, vfs.O_WRONLY|vfs.O_APPEND|vfs.O_CREATE, 0o666)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return &fs.PathError{Op: "write", Path: name, Err: applet.Unwrap(err)}
	}
	return f.Close()
}

// write writes data to the file name with the mode perm. With replace, it
// writes a new file beside it and renames that over it, so that a file
// that is read only takes the patch. Without it, it makes the directories
// that the name needs.
func (p *patcher) write(name string, data []byte, perm fs.FileMode, replace bool) error {
	if !replace {
		if err := p.mkdirs(path.Dir(name)); err != nil {
			return err
		}
	}
	fsys, rname, err := p.inv.Resolve(name)
	if err != nil {
		return err
	}
	tmp := path.Join(path.Dir(rname), "."+path.Base(rname)+".patch")
	for i := 0; ; i++ {
		f, err := vfs.OpenFile(fsys, tmp, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, perm)
		if errors.Is(err, fs.ErrExist) && i < 100 {
			tmp = path.Join(path.Dir(rname), fmt.Sprintf(".%s.patch%d", path.Base(rname), i))
			continue
		}
		if err != nil {
			return &fs.PathError{Op: "open", Path: name, Err: applet.Unwrap(err)}
		}
		_, werr := f.Write(data)
		cerr := f.Close()
		if werr == nil {
			werr = cerr
		}
		if werr == nil {
			werr = vfs.Chmod(fsys, tmp, perm)
		}
		if werr == nil {
			werr = vfs.Rename(fsys, tmp, rname)
		}
		if werr != nil {
			_ = vfs.Remove(fsys, tmp)
			return &fs.PathError{Op: "write", Path: name, Err: applet.Unwrap(werr)}
		}
		return nil
	}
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

// remove removes the file name, and then each directory above it that is
// empty.
func (p *patcher) remove(name string) {
	fsys, rname, err := p.inv.Resolve(name)
	if err == nil {
		err = vfs.Remove(fsys, rname)
	}
	if err != nil {
		p.inv.Error(&fs.PathError{Op: "remove", Path: name, Err: applet.Unwrap(err)})
		p.status = 2
		return
	}
	for dir := path.Dir(name); dir != "." && dir != "/" && !strings.HasSuffix(dir, ".."); dir = path.Dir(dir) {
		fsys, rname, err := p.inv.Resolve(dir)
		if err != nil {
			return
		}
		ents, err := fs.ReadDir(fsys, rname)
		if err != nil || len(ents) > 0 || vfs.Remove(fsys, rname) != nil {
			return
		}
	}
}
