package rsync

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xo/hail/applets/internal/mode"
)

// This file holds what the client prints: messages, names, changes, the
// progress and the numbers at the end.

// The flags of --info.
type infoFlag int

const (
	infoBackup infoFlag = iota
	infoCopy
	infoDel
	infoFlist
	infoMisc
	infoMount
	infoName
	infoNonreg
	infoProgress
	infoRemove
	infoSkip
	infoStats
	infoSymsafe
	infoCount
)

// infoNames holds the names of the flags, their help, the largest level, and
// the level that each number of -v gives.
var infoNames = [infoCount]struct {
	name, help string
	most       int
	verbose    [3]int
}{
	{"BACKUP", "the files that are backed up", 1, [3]int{0, 0, 1}},
	{"COPY", "the files that are copied on the receiver", 1, [3]int{0, 1, 1}},
	{"DEL", "the files that are deleted on the receiver", 1, [3]int{0, 1, 1}},
	{"FLIST", "the list of files (levels 1 and 2)", 2, [3]int{0, 1, 1}},
	{"MISC", "other messages (levels 1 and 2)", 2, [3]int{0, 1, 2}},
	{"MOUNT", "the mounts that are left out", 1, [3]int{0, 0, 1}},
	{"NAME", "1) the names that change, 2) also the others", 2, [3]int{0, 1, 2}},
	{"NONREG", "the special files that are left out (1 without -v, 0 turns it off)", 1, [3]int{1, 1, 1}},
	{"PROGRESS", "1) the progress of each file, 2) that of the whole run", 2, [3]int{}},
	{"REMOVE", "the files that are removed on the sender", 1, [3]int{0, 0, 1}},
	{"SKIP", "the files that an option leaves out (levels 1 and 2)", 2, [3]int{0, 0, 1}},
	{"STATS", "the numbers at the end (levels 1 to 3)", 3, [3]int{0, 1, 1}},
	{"SYMSAFE", "the symbolic links that are not safe", 1, [3]int{0, 1, 1}},
}

// infoLevels holds the levels that --info sets. A value is one more than the
// level, and 0 when the command line does not say.
type infoLevels struct {
	set  [infoCount]int
	help bool
}

func (l *infoLevels) parse(text string) error {
	for word := range strings.SplitSeq(text, ",") {
		if word == "" {
			continue
		}
		name := strings.TrimRight(word, "0123456789")
		level := 1
		if name != word {
			n, err := strconv.Atoi(word[len(name):])
			if err != nil {
				n = math.MaxInt32
			}
			level = n
		}
		name = strings.ToUpper(name)
		switch name {
		case "HELP":
			l.help = true
			continue
		case "NONE":
			name, level = "ALL", 0
		}
		found := false
		for i := range infoNames {
			if name == "ALL" || infoNames[i].name == name {
				l.set[i], found = min(level, infoNames[i].most)+1, true
			}
		}
		if !found {
			return usageError("Unknown --info item: \"%s\"", word)
		}
	}
	return nil
}

func infoHelp() string {
	var b strings.Builder
	b.WriteString("NAME or NAME1 prints the first level, NAME2 the second one, and NAME0 nothing.\n\n")
	for i := range infoNames {
		fmt.Fprintf(&b, "%-10s %s\n", infoNames[i].name, infoNames[i].help)
	}
	b.WriteString("\nALL        every flag, as in all2\nNONE       the same as all0\nHELP       this help\n")
	return b.String()
}

// level returns the level of the flag f.
func (o *options) level(f infoFlag) int {
	if v := o.info.set[f]; v > 0 {
		return v - 1
	}
	v := infoNames[f].verbose[min(o.verbose, 2)]
	switch f {
	case infoName:
		if (o.hasFormat || o.progress) && v < 1 && !(o.server && o.format == "X") {
			v = 1
		}
	case infoFlist:
		if o.progress {
			v = 2
		}
	case infoProgress:
		if o.progress {
			v = 1
		}
	case infoStats:
		if o.stats {
			v = 2
			if o.verbose > 1 {
				v = 3
			}
		}
	}
	return v
}

// reporter prints for the client. Every goroutine can use it.
type reporter struct {
	mu       sync.Mutex
	out, err io.Writer
	o        *options
	utf      bool
	now      func() time.Time
	zone     *time.Location
	pid      int
	log      io.Writer
	// remote sends a message to the client. It returns false when it
	// cannot.
	remote func(tag int, text string) bool
	// open is true while a line of progress has no end.
	open bool
	// failed is the first error of a write, and broken takes it.
	failed error
	broken func(err error)
}

// write writes text to w. After an error, the run ends.
func (r *reporter) write(w io.Writer, text string) {
	if _, err := io.WriteString(w, text); err != nil && r.failed == nil {
		if r.failed = err; r.broken != nil {
			r.broken(err)
		}
	}
}

// line writes text and a newline to the standard output, or to the standard
// error when all messages go there.
func (r *reporter) line(text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.put(text + "\n")
	if text != "" {
		r.toLog(text)
	}
}

// show does the same without the log.
func (r *reporter) show(text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.put(text + "\n")
}

func (r *reporter) put(text string) {
	if r.open {
		text = "\n" + text
		r.open = false
	}
	w := r.out
	if r.o.errors == "all" {
		w = r.err
	}
	r.write(w, text)
}

// problem writes text and a newline to the standard error and to the log. A
// server sends it to the client.
func (r *reporter) problem(text string) {
	if r.remote == nil || !r.remote(msgErrorXfer, text) {
		r.print(text)
	} else {
		r.logged(text)
	}
}

// warning does the same for a message that is no error.
func (r *reporter) warning(text string) {
	if r.remote == nil || !r.remote(msgWarning, text) {
		r.print(text)
	} else {
		r.logged(text)
	}
}

func (r *reporter) print(text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.open {
		_, _ = io.WriteString(r.out, "\n")
		r.open = false
	}
	_, _ = io.WriteString(r.err, text+"\n")
	r.toLog(text)
}

// logged writes text to the log only.
func (r *reporter) logged(text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.toLog(text)
}

func (r *reporter) toLog(text string) {
	if r.log != nil {
		_, _ = fmt.Fprintf(r.log, "%s [%d] %s\n", r.now().In(r.zone).Format("2006/01/02 15:04:05"), r.pid, text)
	}
}

// The changes of an item on the wire.
const (
	itemAtime    = 1 << 0
	itemChange   = 1 << 1
	itemSize     = 1 << 2
	itemTime     = 1 << 3
	itemPerms    = 1 << 4
	itemOwner    = 1 << 5
	itemGroup    = 1 << 6
	itemACL      = 1 << 7
	itemXattr    = 1 << 8
	itemBirth    = 1 << 10
	itemBasis    = 1 << 11
	itemName     = 1 << 12
	itemNew      = 1 << 13
	itemLocal    = 1 << 14
	itemTransfer = 1 << 15

	itemSignificant = 0xffff &^ (itemBasis | itemName | itemLocal)
)

// itemized returns the eleven letters of -i.
func (s *session) itemized(e *entry, item int) string {
	c := []byte("...........")
	switch {
	case item&itemTransfer != 0:
		c[0] = '>'
		if s.sender && !s.local {
			c[0] = '<'
		}
	case item&itemLocal != 0:
		c[0] = 'c'
		if item&itemName != 0 {
			c[0] = 'h'
		}
	}
	switch {
	case e.isDir():
		c[1] = 'd'
	case e.isLink():
		c[1] = 'L'
	case e.isDevice():
		c[1] = 'D'
	case e.isSpecial():
		c[1] = 'S'
	default:
		c[1] = 'f'
	}
	if item&itemTransfer != 0 && s.version < versionItems {
		// The other side does not tell what changes.
		return string(c[:2]) + "?????????"
	}
	if item&itemNew != 0 {
		return string(c[:2]) + "+++++++++"
	}
	timeLetter := byte('t')
	if !s.keepsTime(e) {
		timeLetter = 'T'
	}
	for i, l := range []struct {
		bit int
		c   byte
	}{
		{itemChange, 'c'}, {itemSize, 's'}, {itemTime, timeLetter}, {itemPerms, 'p'}, {itemOwner, 'o'}, {itemGroup, 'g'},
		{itemAtime, 'u'}, {itemACL, 'a'}, {itemXattr, 'x'},
	} {
		if item&l.bit != 0 && !(l.bit == itemSize && !e.isFile()) {
			c[2+i] = l.c
		}
	}
	if c[0] != '>' && c[0] != '<' && string(c[2:]) == "........." {
		return string(c[:2]) + "         "
	}
	return string(c)
}

// moved holds what one transfer of data sent and received.
type moved struct {
	bytes, sums int64
	sum         []byte
}

// format returns the text of the format f for the file e.
func (s *session) format(f string, e *entry, item int, target, op string, m *moved) string {
	var b strings.Builder
	for i := 0; i < len(f); i++ {
		if f[i] != '%' || i+1 == len(f) {
			b.WriteByte(f[i])
			continue
		}
		j := i + 1
		level := 0
		for j < len(f) && f[j] == '\'' {
			level++
			j++
		}
		k := j
		if k < len(f) && f[k] == '-' {
			k++
		}
		for k < len(f) && k-j < 9 && f[k] >= '0' && f[k] <= '9' {
			k++
		}
		width := f[j:k]
		if k == len(f) {
			b.WriteString(f[i:])
			break
		}
		v, num, ok := s.escape(f[k], e, item, target, op, m)
		if !ok {
			b.WriteString(f[i : k+1])
			i = k
			continue
		}
		if num != nil {
			v = s.o.signs().number(*num, level)
		}
		b.WriteString(padded(v, width))
		i = k
	}
	return b.String()
}

// padded gives v the width of a printf conversion. A width above 1000 counts
// as 1000.
func padded(v, width string) string {
	left := strings.HasPrefix(width, "-")
	w := strings.TrimPrefix(width, "-")
	n, _ := strconv.Atoi(w)
	n = min(n, 1000)
	if len(v) >= n {
		return v
	}
	if left {
		return v + strings.Repeat(" ", n-len(v))
	}
	if strings.HasPrefix(w, "0") && v != "" && digit(v[len(v)-1]) {
		return strings.Repeat("0", n-len(v)) + v
	}
	return strings.Repeat(" ", n-len(v)) + v
}

// escape returns the text or the number of the escape c.
func (s *session) escape(c byte, e *entry, item int, target, op string, m *moved) (v string, num *int64, ok bool) {
	n := func(x int64) (string, *int64, bool) { return "", &x, true }
	switch c {
	case '%':
		return "%", nil, true
	case 'h', 'a', 'm', 'P', 'u':
		if s.daemon != nil {
			return s.daemon.escape(c), nil, true
		}
		return "", nil, true
	case 'b':
		return n(m.bytes)
	case 'c':
		return n(m.sums)
	case 'B':
		return mode.String(e.mode & modeBits), nil, true
	case 'C':
		if s.seedData {
			// The seed is in the checksum, so it says nothing about the
			// file alone.
			return strings.Repeat(" ", 2*s.fileSum.size), nil, true
		}
		// With -c, the list has a checksum, perhaps of another kind.
		if e.sum != "" {
			return s.fileSum.text([]byte(e.sum)), nil, true
		}
		if len(m.sum) > 0 {
			return s.transferSum.text(m.sum), nil, true
		}
		return strings.Repeat(" ", 2*s.fileSum.size), nil, true
	case 'f':
		name := s.pathOf(e)
		if s.sender && e.src != nil {
			name = e.src.shown(e)
			if e.path() == "." && e.src.name != "" {
				name = strings.TrimRight(name, "/") + "/."
			}
			name = strings.TrimPrefix(name, "/")
		}
		return s.show(name), nil, true
	case 'G':
		if !s.o.group {
			return "DEFAULT", nil, true
		}
		return n(int64(e.gid))
	case 'i':
		if op == "del." {
			return "*deleting  ", nil, true
		}
		return s.itemized(e, item), nil, true
	case 'l':
		return n(e.size)
	case 'L':
		switch {
		case item&itemName != 0 && target != "":
			return " => " + s.show(target), nil, true
		case e.isLink() && e.link != "":
			return " -> " + s.show(e.link), nil, true
		}
		return "", nil, true
	case 'M':
		return time.Unix(e.mtime.sec, 0).In(s.rep.zone).Format("2006/01/02-15:04:05"), nil, true
	case 'n':
		name := s.show(s.pathOf(e))
		if e.isDir() {
			name += "/"
		}
		return name, nil, true
	case 'o':
		return op, nil, true
	case 'p':
		return strconv.Itoa(s.inv.PID()), nil, true
	case 't':
		return s.inv.Now().In(s.rep.zone).Format("2006/01/02 15:04:05"), nil, true
	case 'U':
		return n(int64(e.uid))
	}
	return "", nil, false
}

// late reports whether the format f needs what only the end of a transfer
// knows.
func late(f string) bool {
	for i := 0; i+1 < len(f); i++ {
		if f[i] != '%' {
			continue
		}
		i++
		for i < len(f) && (f[i] == '\'' || f[i] == '-' || digit(f[i])) {
			i++
		}
		if i < len(f) && strings.IndexByte("bcC", f[i]) >= 0 {
			return true
		}
	}
	return false
}

// logItem writes the item e to the log file.
func (s *session) logItem(e *entry, item int, target string, m *moved, done bool) {
	o := s.o
	transfer := item&itemTransfer != 0
	if s.rep.log != nil && (done || !transfer) && !o.dryRun {
		f := s.o.logFormat
		if !s.o.hasLogFormat {
			f = "%i %n%L"
		}
		if transfer || item&itemSignificant != 0 && strings.Contains(f, "%i") || item&(itemLocal|itemNew) != 0 {
			if m == nil {
				m = &moved{}
			}
			if f != "" {
				s.rep.logged(s.format(f, e, item, target, pick(s.sender, "send", "recv"), m))
			}
		}
	}
}

// item prints the item e when the options ask for it. m is nil for an item
// without data. done is true after the data.
func (s *session) item(e *entry, item int, target string, m *moved, done bool) {
	s.logItem(e, item, target, m, done)
	o := s.o
	op := pick(s.sender, "send", "recv")
	transfer := item&itemTransfer != 0
	if s.server || o.quiet || o.level(infoName) == 0 {
		return
	}
	f := o.format
	if !o.hasFormat {
		f = "%n%L"
	}
	itemizes := strings.Contains(f, "%i")
	if transfer {
		if late(f) != done {
			if !done && o.level(infoProgress) == 1 {
				s.rep.show(s.format("%n%L", e, item, target, op, &moved{}))
			}
			return
		}
	} else {
		significant := item&itemSignificant != 0
		switch {
		case itemizes && (significant || o.itemize > 1 || o.level(infoName) > 1):
		case item&itemLocal != 0, e.isDir() && significant:
		default:
			return
		}
	}
	if m == nil {
		m = &moved{}
	}
	if f != "" {
		s.rep.show(s.format(f, e, item, target, op, m))
	}
}

// ownItem prints an item that the generator does not send, before version 29. A
// server sends it to the client as text. Without "%i" in the format, only the
// names of what changes print, and the format counts for transfers alone.
func (r *receiver) ownItem(e *entry, item int, target string) {
	s, o := r.s, r.s.o
	if !s.server && strings.Contains(o.format, "%i") {
		s.item(e, item, target, nil, true)
		return
	}
	s.logItem(e, item, target, nil, true)
	level := o.verbose
	if o.info.set[infoName] > 0 {
		level = o.info.set[infoName] - 1
	} else if o.progress {
		level = max(level, 1)
	}
	changed := item&itemLocal != 0
	if e.isDir() {
		// A new directory counts only when its time or its mode changes after
		// that.
		changed = item&itemSignificant&^itemNew != 0 ||
			item&itemNew != 0 && (s.keepsTime(e) || o.perms && e.mode&modeBits != e.mode&0o777&^r.umask|0o700)
	}
	if o.quiet || level == 0 || !changed {
		return
	}
	text := s.format("%n%L", e, item, target, "recv", &moved{})
	if s.server {
		s.tell(msgInfo, text)
		return
	}
	s.rep.show(text)
}

// deleted prints that the receiver deleted name, which ends with "/" for a
// directory. Before version 29, a server sends the line as text.
func (s *session) deleted(name string) {
	e := &entry{mode: typeFile}
	if n, ok := strings.CutSuffix(name, "/"); ok {
		name, e.mode = n, typeDir
	}
	e.dir, e.name = split(name)
	hidden := s.o.quiet || s.o.level(infoDel)+s.o.level(infoName) == 0 && !s.o.hasFormat
	if s.rep.log != nil && !s.o.dryRun && !(s.o.hasLogFormat && s.o.logFormat == "") && (!hidden || !s.sender) {
		s.rep.logged(s.format("*deleting   %n", e, 0, "", "del.", &moved{}))
	}
	show := s.rep.show
	if s.server {
		show = func(text string) { s.tell(msgInfo, text) }
	}
	switch {
	case s.server && s.version >= versionItems, hidden:
	case s.o.hasFormat && strings.Contains(s.o.format, "%i"):
		show("*deleting   " + s.format("%n", e, 0, "", "del.", &moved{}))
	case s.o.hasFormat && strings.Contains(s.o.format, "%o"):
		show(s.format(s.o.format, e, 0, "", "del.", &moved{}))
	default:
		show("deleting " + s.format("%n", e, 0, "", "del.", &moved{}))
	}
}

// progress prints how far a transfer is.
type progress struct {
	s     *session
	level int
	// start is the time when the file or the run began, and last the time
	// of the last line.
	start, last time.Time
	// done is the size of the files that arrived, for level 2.
	done int64
	// sample holds the size at the last line, for the rate.
	sample     int64
	sampleTime time.Time
}

func newProgress(s *session) *progress {
	p := &progress{s: s}
	if !s.server && !s.o.dryRun {
		p.level = s.o.level(infoProgress)
	}
	p.start = s.inv.Now()
	p.last, p.sampleTime = p.start, p.start
	return p
}

// begin starts a file.
func (p *progress) begin() {
	if p.level == 1 {
		p.start = p.s.inv.Now()
		p.last, p.sampleTime, p.sample = p.start, p.start, 0
	}
}

// at notes that n of size bytes of a file are there.
func (p *progress) at(n, size int64) {
	if p.level == 0 {
		return
	}
	now := p.s.inv.Now()
	if now.Sub(p.last) < time.Second {
		return
	}
	p.last = now
	if p.level == 2 {
		n, size = p.done+n, p.s.listSize()
	}
	p.show(n, size, now, "", false)
}

// end notes the end of a file.
func (p *progress) end(size int64) {
	if p.level == 0 {
		return
	}
	now := p.s.inv.Now()
	n, all := size, size
	if p.level == 2 {
		p.done += size
		n, all = p.done, p.s.listSize()
	} else {
		p.show(n, all, now, "", false)
	}
	p.show(n, all, now, p.s.checked(), p.level == 1)
}

// finish prints the last line of the progress of the whole run.
func (p *progress) finish() {
	if p.level != 2 {
		return
	}
	size := p.done
	p.show(size, size, p.s.inv.Now(), p.s.checked(), true)
}

// show prints a line. elapsed is true to print the time since the start and
// not what is left.
func (p *progress) show(n, size int64, now time.Time, tail string, elapsed bool) {
	h := p.s.o.human
	spent := now.Sub(p.start).Seconds()
	rate := 0.0
	if spent > 0 {
		rate = float64(n) / spent
		if d := now.Sub(p.sampleTime).Seconds(); d >= 1 && !elapsed {
			rate = float64(n-p.sample) / d
			p.sample, p.sampleTime = n, now
		}
	}
	level := h
	if h == 1 {
		level = 2
	}
	speed := ""
	if h == 0 {
		speed = strconv.FormatFloat(rate, 'f', 0, 64) + "B/s"
	} else if u, ok := p.s.o.signs().units(rate, level); ok {
		speed = u + "B/s"
	} else {
		speed = strconv.FormatFloat(rate, 'f', 0, 64) + "B/s"
	}
	left := spent
	if !elapsed {
		left = 0
		if size > n {
			left = math.Inf(1)
			if rate > 0 {
				left = float64(size-n) / rate
			}
		}
	}
	clock := "??:??:??"
	if left >= 0 && left < 9999*3600 {
		t := int64(left)
		clock = fmt.Sprintf("%d:%02d:%02d", t/3600, t/60%60, t%60)
	}
	percent := int64(100)
	if size > 0 {
		percent = int64(float64(n) * 100 / float64(size))
	}
	line := fmt.Sprintf("\r%sB %3d%% %s %10s ", padLeft(p.s.o.signs().number(n, h), 15), percent, padLeft(speed, 10), clock)
	r := p.s.rep
	r.mu.Lock()
	defer r.mu.Unlock()
	if p.s.o.quiet {
		return
	}
	switch {
	case tail == "":
		line += " "
	default:
		line += tail
	}
	if elapsed {
		line += "\n"
	}
	r.open = !elapsed
	r.write(r.out, line)
}

// pathOf returns the path of e for the user. Only the sender shows the "/" of
// an absolute source.
func (s *session) pathOf(e *entry) string {
	if s.sender {
		return e.path()
	}
	return inTree(e.path())
}

// kindCount counts files by their kind.
type kindCount struct {
	reg, dir, link, dev, special int64
}

func (k *kindCount) add(e *entry) {
	switch {
	case e.isDir():
		k.dir++
	case e.isLink():
		k.link++
	case e.isDevice():
		k.dev++
	case e.isSpecial():
		k.special++
	default:
		k.reg++
	}
}

func (k *kindCount) total() int64 { return k.reg + k.dir + k.link + k.dev + k.special }

func (k *kindCount) text(g signs, level int) string {
	var b bytes.Buffer
	level = min(level, 1)
	b.WriteString(g.number(k.total(), level))
	sep := " ("
	for _, v := range []struct {
		name string
		n    int64
	}{{"reg", k.reg}, {"dir", k.dir}, {"link", k.link}, {"dev", k.dev}, {"special", k.special}} {
		if v.n > 0 {
			fmt.Fprintf(&b, "%s%s: %s", sep, v.name, g.number(v.n, level))
			sep = ", "
		}
	}
	if k.total() > 0 {
		b.WriteString(")")
	}
	return b.String()
}

// stats holds the numbers of a run.
type stats struct {
	files, created, deleted kindCount
	transferred             int64
	totalSize, sentSize     int64
	literal, matched        int64
	listSize                int64
	listBuild, listSend     int64
	sent, received          int64
	hashHits, falseAlarms   int64
	matches                 int64
}

// summary prints the numbers at the end.
func (s *session) summary(start time.Time) {
	o, st := s.o, &s.stats
	level := o.level(infoStats)
	if o.quiet || level == 0 || s.server || o.listOnly && o.verbose == 0 && !o.stats {
		s.rep.logged(fmt.Sprintf("sent %d bytes  received %d bytes  total size %d", st.sent, st.received, st.totalSize))
		return
	}
	var b strings.Builder
	h, g := o.human, o.signs()
	bytesOf := func(n int64) string { return g.number(n, h) + " bytes" }
	if level >= 2 {
		// A blank line sets the numbers apart.
		fmt.Fprintf(&b, "\nNumber of files: %s\n", st.files.text(g, h))
		if s.version >= versionItems {
			fmt.Fprintf(&b, "Number of created files: %s\n", st.created.text(g, h))
		}
		if s.version >= 31 {
			fmt.Fprintf(&b, "Number of deleted files: %s\n", st.deleted.text(g, h))
		}
		fmt.Fprintf(&b, "Number of regular files transferred: %s\n", g.number(st.transferred, min(h, 1)))
		fmt.Fprintf(&b, "Total file size: %s\n", bytesOf(st.totalSize))
		fmt.Fprintf(&b, "Total transferred file size: %s\n", bytesOf(st.sentSize))
		fmt.Fprintf(&b, "Literal data: %s\n", bytesOf(st.literal))
		fmt.Fprintf(&b, "Matched data: %s\n", bytesOf(st.matched))
		fmt.Fprintf(&b, "File list size: %s\n", g.number(st.listSize, h))
		if st.listBuild > 0 {
			fmt.Fprintf(&b, "File list generation time: %s seconds\n", g.fixed(float64(st.listBuild)/1000, 3))
			fmt.Fprintf(&b, "File list transfer time: %s seconds\n", g.fixed(float64(st.listSend)/1000, 3))
		}
		fmt.Fprintf(&b, "Total bytes sent: %s\n", g.number(st.sent, h))
		fmt.Fprintf(&b, "Total bytes received: %s\n", g.number(st.received, h))
	}
	spent := float64(s.inv.Now().Unix()-start.Unix()) + 0.5
	all := float64(st.sent + st.received)
	fmt.Fprintf(&b, "\nsent %s  received %s  %s bytes/sec\n", bytesOf(st.sent), bytesOf(st.received), g.decimal(all/spent, h))
	speed := 0.0
	if all > 0 {
		speed = float64(st.totalSize) / all
	}
	fmt.Fprintf(&b, "total size is %s  speedup is %s%s\n", g.number(st.totalSize, h), g.decimal(speed, min(h, 1)), pick(o.dryRun, " (DRY RUN)", ""))
	for line := range strings.SplitSeq(strings.TrimSuffix(b.String(), "\n"), "\n") {
		s.rep.line(line)
	}
}

// listed prints the entry e for --list-only.
func (s *session) listed(e *entry) {
	if e.kind() == 0 {
		s.info("%s", fmt.Sprintf("%-10s %14s %19s %s", "*missing", "", "", s.show(s.pathOf(e))))
		return
	}
	width := 14
	if s.o.human == 0 {
		width = 11
	}
	kind := "-"
	switch e.kind() {
	case typeDir:
		kind = "d"
	case typeLink:
		kind = "l"
	case typeChar:
		kind = "c"
	case typeBlock:
		kind = "b"
	case typeFifo:
		kind = "p"
	case typeSocket:
		kind = "s"
	}
	text := fmt.Sprintf("%s%s %s %s %s", kind, mode.String(e.mode&modeBits), padLeft(s.o.signs().number(e.size, s.o.human), width),
		time.Unix(e.mtime.sec, 0).In(s.rep.zone).Format("2006/01/02 15:04:05"), s.show(s.pathOf(e)))
	if e.isLink() && s.o.links {
		text += " -> " + s.show(e.link)
	}
	s.info("%s", text)
}
