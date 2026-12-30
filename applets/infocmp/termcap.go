package infocmp

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/xo/terminfo"
)

// maxTermcap is the longest entry that old programs of termcap can read.
const maxTermcap = 1023

// bsdNames holds the names in terminfo of the capabilities that the termcap of
// 4.4BSD has, by kind. They are the ones with a "Y" in include/Caps of ncurses.
var bsdNames = [...]string{
	boolean: `bw am xsb xhp xenl eo gn hc km hs in da db mir msgr os eslok xt hz ul xon OTbs OTns OTnc OTNL OTpt
		OTxr`,
	number: `cols it lines lm xmc pb vt wsl ma OTug OTdC OTdN OTdB OTdT`,
	text: `cbt bel cr csr tbc clear el ed cmdch cup cud1 home civis cub1 mrcup cnorm cuf1 ll cuu1 cvvis dch1 dl1
		dsl hd smacs blink bold smcup smdc dim smir rev smso smul ech rmacs sgr0 rmcup rmdc rmir rmso rmul flash ff
		fsl is1 is2 is3 if ich1 il1 ip kbs kdch1 kcud1 kf0 kf1 kf2 kf3 kf4 kf5 kf6 kf7 kf8 kf9 khome kich1 kcub1
		kll knp kpp kcuf1 kcuu1 rmkx smkx rmm smm nel pad dch dl cud ich indn il cub cuf rin cuu rep rc sc ind ri
		sgr hts ht tsl uc hu ka1 ka3 kb2 kc1 kc3 OTi2 OTrs OTnl OTbc OTma`,
}

// bsdCaps returns the indexes of the capabilities of bsdNames, by kind.
var bsdCaps = sync.OnceValue(func() [len(bsdNames)][]bool {
	var list [len(bsdNames)][]bool
	for k, names := range bsdNames {
		words := strings.Fields(names)
		for i := range standard(kind(k)) {
			list[k] = append(list[k], slices.Contains(words, (*entry)(nil).name(kind(k), i, terminfoNames)))
		}
	}
	return list
})

// inTermcap reports whether the termcap of 4.4BSD has the capability i of the
// kind k.
func inTermcap(k kind, i int) bool {
	list := bsdCaps()[k]
	return i < len(list) && list[i]
}

// setObsolete sets the capabilities of e that only termcap has from those of
// terminfo, as include/capdefaults.c of ncurses does.
func (e *entry) setObsolete() {
	// delay returns the number after the first "*" of the string i, or 0.
	delay := func(i int) int {
		_, after, _ := strings.Cut(e.strs[i].s, "*")
		n, _ := strconv.Atoi(after[:len(after)-len(strings.TrimLeft(after, "0123456789"))])
		return n
	}
	for _, d := range [...]struct{ from, to int }{
		{terminfo.CarriageReturn, terminfo.CarriageReturnDelay},
		{terminfo.Newline, terminfo.NewLineDelay},
		{terminfo.CursorLeft, terminfo.BackspaceDelay},
		{terminfo.Tab, terminfo.HorizontalTabDelay},
	} {
		if n := delay(d.from); e.strs[d.from].ok() && n != 0 {
			e.nums[d.to] = n
		}
	}
	has := func(i int) bool { return e.strs[i].ok() }
	move := func(from, to int) { e.strs[to], e.strs[from] = e.strs[from], str{state: absent} }
	if !has(terminfo.TermcapInit2) && has(terminfo.Init3string) {
		move(terminfo.Init3string, terminfo.TermcapInit2)
	}
	if !has(terminfo.TermcapReset) && has(terminfo.Reset2string) && !has(terminfo.Reset1string) && !has(terminfo.Reset3string) {
		move(terminfo.Reset2string, terminfo.TermcapReset)
	}
	if e.nums[terminfo.MagicCookieGlitchUl] == absent && has(terminfo.EnterUnderlineMode) {
		e.nums[terminfo.MagicCookieGlitchUl] = e.nums[terminfo.MagicCookieGlitch]
	}
	e.bools[terminfo.LinefeedIsNewline] = 0
	if s := e.strs[terminfo.Newline]; s.ok() && s.s == "\n" {
		e.bools[terminfo.LinefeedIsNewline] = 1
	}
}

// dropResets drops the strings that say the same as the reset of termcap.
func (e *entry) dropResets() {
	reset := e.strs[terminfo.TermcapReset]
	for _, i := range [...]int{terminfo.Init3string, terminfo.Reset2string} {
		if reset.ok() && e.strs[i] == reset {
			e.strs[i] = str{state: absent}
		}
	}
}

// addTermcap adds the string i of e, whose name is name, in the form of termcap.
// It reports false when it adds nothing.
func (b *builder) addTermcap(e *entry, i int, name string, pred predicate, noComments bool) bool {
	// Programs of termcap cannot read a longer name.
	if len(name) > 2 {
		return false
	}
	s := e.strs[i]
	insert := e.strs[terminfo.InsertCharacter].ok() || e.strs[terminfo.ParmIch].ok()
	switch {
	case insert && s.state == absent && (i == terminfo.EnterInsertMode || i == terminfo.ExitInsertMode):
		// Some old versions of vi insert only with these two.
		b.add(name + "=")
		return true
	case i == terminfo.ExitAttributeMode && s.ok():
		s.s = e.termcapReset()
	}
	if show, _ := pred(text, i); !show {
		return false
	}
	if !s.ok() {
		b.add(name + "@")
		return true
	}
	index := i
	if i >= terminfo.CapCountString {
		index = terminfo.ExtCap
	}
	v, err := terminfo.TermcapString(index, []byte(s.s))
	if err == nil && b.strict {
		v, err = strictForm(v, strings.Contains(s.s, "%p"))
	}
	if err == nil {
		b.addPart(name, len(name)+1+len(v), firstPart)
		b.addPart("=", 1+len(v), 0)
		b.addPart(v, len(v), lastPart)
		return true
	}
	if noComments {
		return false
	}
	// A name that starts with a dot is a comment.
	v = commentForm(expand(s.s, true, b.numbers))
	need := 3 + len(name) + len(v)
	b.addPart("..", need, firstPart|commentPart)
	b.addPart(name, need-2, commentPart)
	b.addPart("=", need-2-len(name), commentPart)
	b.addPart(v, need-3-len(name), lastPart|commentPart)
	return true
}

// commentForm returns the string s of terminfo for a comment in termcap, in
// which a colon must not end the capability.
func commentForm(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == ':':
			b.WriteByte('\\')
		case s[i] == '\\' && i+1 < len(s):
			b.WriteByte('\\')
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// strictForm returns the string s of termcap in the form that 4.4BSD reads. It
// has fewer escapes, and no "%s". params is true for a string with parameters.
func strictForm(s string, params bool) (string, error) {
	params = params && !strings.Contains(s, "%p")
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		pair := s[i:min(i+2, len(s))]
		switch {
		case pair == `\s`:
			pair = `\040`
		case pair == `\0` && (i+2 == len(s) || s[i+2] < '0' || s[i+2] > '7'):
			pair = `\200`
		case pair == "%s" && params:
			return "", fmt.Errorf("%s: %w", pair, terminfo.ErrNoTermcap)
		case pair[0] != '\\' && pair[0] != '%':
			b.WriteByte(s[i])
			continue
		}
		b.WriteString(pair)
		i++
	}
	return b.String(), nil
}

// shorten builds the text of e again and again, each time with less in it, until
// the text is short enough for termcap. notes gets a comment for each part that
// it leaves out. warning is not "" for a text that is still too long.
func (f *format) shorten(e *entry, pred predicate, notes *strings.Builder) (b *builder, warning string) {
	note := func(format string, args ...any) {
		fmt.Fprintf(notes, "# ("+format+" to fit entry within %d bytes)\n", append(args, maxTermcap)...)
	}
	fits := func(f *format) bool {
		b = f.build(e, pred, true)
		return len(b.b) <= maxTermcap
	}
	if !f.noComments {
		note("untranslatable capabilities removed")
	}
	if fits(f) {
		return b, ""
	}
	sgr := &e.strs[terminfo.SetAttributes]
	e.savedSgr = *sgr
	defer func() { *sgr, e.savedSgr = e.savedSgr, str{} }()
	changed := false
	for i, name := range e.extStrs {
		if !e.strs[terminfo.CapCountString+i].ok() {
			continue
		}
		if len(name) <= 2 {
			note("%s removed", name)
		}
		// ncurses drops sgr here also, and not the capability that it names. So
		// only the first one makes a difference.
		if !changed {
			sgr.state, changed = absent, true
			if fits(f) {
				break
			}
		}
	}
	if sgr.ok() {
		sgr.state, changed = absent, true
		note("sgr removed")
	}
	if (!changed || !fits(f)) && e.dropLines(notes) {
		e.strs[terminfo.AcsChars] = str{state: absent}
		note("acsc removed")
		changed = true
	}
	if changed && fits(f) {
		return b, ""
	}
	old := *f
	old.version = bsd
	note("terminfo-only capabilities suppressed")
	if fits(&old) {
		return b, ""
	}
	if e.dropKeys(&old, "lf", 0, 10, len(b.b)-maxTermcap) {
		note("some labels capabilities suppressed")
		fits(&old)
	}
	if len(b.b) > maxTermcap && e.dropKeys(&old, "kf", 60, 0, len(b.b)-maxTermcap) {
		note("some function-key capabilities suppressed")
		fits(&old)
	}
	if n := len(b.b); n > maxTermcap {
		name, _, _ := strings.Cut(e.names, "|")
		warning = fmt.Sprintf("%s entry is %d bytes long", name, n)
		fmt.Fprintf(notes, "# WARNING: this entry, %d bytes long, may core-dump older termcap libraries!\n", n)
	}
	return b, warning
}

// dropKeys drops the strings with the names from prefix and the number first to
// prefix and the number last, until they save size bytes. It reports false when
// e has none of them.
func (e *entry) dropKeys(f *format, prefix string, first, last, size int) bool {
	step, dropped := 1, false
	if first > last {
		step = -1
	}
	for n := first; n != last+step && size >= 0; n += step {
		for i := range terminfo.CapCountString {
			if terminfo.StringCapNameShort(i) == prefix+strconv.Itoa(n) && f.version.keep(text, i) && e.strs[i].ok() {
				size -= len(e.strs[i].s) + 5
				e.strs[i].state, dropped = absent, true
			}
		}
	}
	return dropped
}

// termcapReset returns the string sgr0 of e for termcap, as _nc_trim_sgr0 in
// ncurses/tinfo/trim_sgr0.c does. A program of termcap has no sgr. For it, sgr0
// must not end the mode of the characters for lines.
func (e *entry) termcapReset() string {
	reset := e.strs[terminfo.ExitAttributeMode].s
	sgr := e.strs[terminfo.SetAttributes]
	if e.savedSgr.s != "" {
		sgr = e.savedSgr
	}
	if !sgr.ok() {
		return reset
	}
	lines := func(on int) string {
		return stripPads(terminfo.Printf([]byte(sgr.s), 0, 0, 0, 0, 0, 0, 0, 0, on))
	}
	leave := ""
	if s := e.strs[terminfo.ExitAltCharsetMode]; s.ok() {
		leave = s.s
	}
	enter := ""
	if s := e.strs[terminfo.EnterAltCharsetMode]; s.ok() {
		enter = s.s
	}
	on, off, end := toEnd(lines(1), enter), toEnd(lines(0), leave), toEnd(reset, leave)
	if !similar(off, end) || similar(off, on) {
		return reset
	}
	if leave != "" && len(off) > len(leave) {
		for i := range len(off) - len(leave) + 1 {
			if n := matchPart(leave, off[i:]); n > 0 {
				return off[:i] + off[i+n:]
			}
		}
	}
	// The parameter 10 selects the main font.
	if n := introducer(off); n > 0 && strings.HasSuffix(off, "m") {
		at := len(off) - len(skipZero(off[n:]))
		if off[at] == '1' {
			if rest := skipZero(off[at+1:]); len(rest) < len(off)-at-1 {
				if off[at-1] == ';' {
					at--
				}
				return off[:at] + rest
			}
		}
	}
	if off != "" && end != off {
		if before, after, ok := strings.Cut(end, off); ok {
			return before + after
		}
	}
	return off
}

// toEnd returns s with prefix moved from its start to its end.
func toEnd(s, prefix string) string {
	if rest, ok := strings.CutPrefix(s, prefix); ok && rest != "" {
		return rest + prefix
	}
	return s
}

// introducer returns the length of the start of the control sequence s, or 0.
func introducer(s string) int {
	switch {
	case strings.HasPrefix(s, "\x9b"):
		return 1
	case strings.HasPrefix(s, "\x1b["):
		return 2
	}
	return 0
}

// skipZero returns s without the parameter 0 at its start.
func skipZero(s string) string {
	if len(s) > 1 && s[0] == '0' {
		if s[1] == ';' {
			return s[2:]
		}
		if c := s[1] | 0x20; c >= 'a' && c <= 'z' {
			return s[1:]
		}
	}
	return s
}

// similar reports whether one of the control sequences a and b starts with the
// other one.
func similar(a, b string) bool {
	if n := introducer(a); n > 0 && n == introducer(b) {
		a, b = a[n:], b[n:]
		if a == "" || b == "" {
			return false
		}
		if a[0] != b[0] {
			a, b = skipZero(a), skipZero(b)
		}
	}
	return a != "" && b != "" && (strings.HasPrefix(a, b) || strings.HasPrefix(b, a))
}

// matchPart returns the number of the bytes of full that part matches, or 0.
// The two can have different padding. Padding at the end stays.
func matchPart(part, full string) int {
	used, delay := 0, 0
	for part != "" {
		if full == "" || part[0] != full[0] {
			return 0
		}
		used, delay = used+delay, 0
		if a, b := skipDelay(part), skipDelay(full); len(a) < len(part) && len(b) < len(full) {
			delay = len(full) - len(b)
			part, full = a, b
			continue
		}
		used++
		part, full = part[1:], full[1:]
	}
	return used
}

// skipDelay returns s without the padding at its start.
func skipDelay(s string) string {
	if rest, ok := strings.CutPrefix(s, "$<"); ok {
		return strings.TrimPrefix(strings.TrimLeft(rest, "0123456789/"), ">")
	}
	return s
}
