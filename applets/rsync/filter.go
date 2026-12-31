package rsync

import (
	"errors"
	"path"
	"strings"
	"syscall"
)

// This file holds the filter rules: which files take part in the transfer,
// and which files a deletion spares.

// The sides that a rule is for.
const (
	sideSender = 1 << iota
	sideReceiver
)

// rule is one filter rule.
type rule struct {
	include, negate, perishable bool
	xattr                       bool
	// absolute compares the absolute path.
	absolute bool
	// sides holds the sides that the rule names, or 0.
	sides int
	// text is the pattern, or the name of a file of rules.
	text string

	// The pattern, taken apart.
	dirOnly, anchored bool
	// tail is true for a pattern that ends with "/***".
	tail bool
	// path is true when the pattern compares more than the last element.
	path  bool
	plain string
	wild  glob
	deep  bool
	// base is the directory in the transfer that an anchor means, and lift
	// the path from such a directory above the transfer down to its root.
	base, lift string

	// merge is set for a file of rules in each directory.
	merge *merge
	// cvs is true for the rule "-C", which stands for the list of CVS.
	cvs bool
	// own is true for a rule that an option gives, and not the user.
	own bool
}

// mergeMode says how a file of rules reads.
type mergeMode struct {
	// only is '-' or '+' when the file holds patterns only.
	only byte
	// words splits at blanks, and noInherit keeps the rules in their own
	// directory.
	words, noInherit, cvs bool
	// old reads the syntax of --exclude-from. Its value is the default sign.
	old byte
	// The modifiers that every rule of the file gets.
	defaults rule
}

// merge is a file of rules in each directory.
type merge struct {
	mode mergeMode
	name string
	// levels holds the rules of the directories down to the current one.
	levels []mergeLevel
}

// mergeLevel holds the rules of one directory.
type mergeLevel struct {
	dir   string
	rules []*rule
	// stop is true after "!", which drops the rules of the parents.
	stop bool
}

// filters is a list of rules, with its place in the tree.
type filters struct {
	rules []*rule
	// side is the side that the list works for.
	side int
	// delExcluded makes a rule without a side one for the sender.
	delExcluded bool
	// root is the absolute path of the root of the transfer.
	root string
	// open reads the file name of the directory dir of the transfer. It
	// returns false when there is none.
	open func(dir, name string) (string, bool, error)
	// read reads a file by its path, for a merge.
	read func(name string) (string, error)
	// cvsText returns the names of $HOME/.cvsignore and CVSIGNORE.
	cvsText func() string
	// dirs is the path of the current directory, one name each.
	current string
	entered bool
}

const cvsNames = "RCS SCCS CVS CVS.adm RCSLOG cvslog.* tags TAGS .make.state .nse_depinfo *~ #* .#* ,* _$* *$ *.old *.bak *.BAK *.orig *.rej .del-* *.a *.olb *.o *.obj *.so *.exe *.Z *.elc *.ln core .svn/ .git/ .hg/ .bzr/"

// ruleNames holds the long names of the rules.
var ruleNames = map[string]byte{
	"exclude": '-', "include": '+', "merge": '.', "dir-merge": ':', "hide": 'H', "show": 'S', "protect": 'P', "risk": 'R', "clear": '!',
}

// add parses the rules in text and adds them.
func (f *filters) add(text string, m mergeMode) error {
	rules, err := f.parse(text, m, false)
	if err != nil {
		return err
	}
	for _, r := range rules {
		if r == nil {
			f.rules = nil
			continue
		}
		f.rules = append(f.rules, r)
	}
	return nil
}

// addArgs adds the rules of the command line.
func (f *filters) addArgs(o *options) error {
	for _, a := range o.filters {
		var err error
		switch a.kind {
		case argFilter:
			err = f.add(a.value, mergeMode{})
		case argExclude:
			err = f.add(a.value, mergeMode{old: '-'})
		case argInclude:
			err = f.add(a.value, mergeMode{old: '+'})
		case argExcludeFrom, argIncludeFrom:
			sign := byte('-')
			if a.kind == argIncludeFrom {
				sign = '+'
			}
			var text string
			if text, err = f.read(a.value); err != nil {
				return rulesError(sign, a.value, err)
			}
			err = f.addFile(text, mergeMode{old: sign}, o.from0)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// rulesError is the error for the file name of rules, which hail cannot read.
func rulesError(sign byte, name string, err error) error {
	verb := "open " + pick(sign == '+', "include", "exclude")
	if errors.Is(err, syscall.EISDIR) {
		verb = "read filter"
	}
	return &exitError{code: exitFile, text: "failed to " + verb + " file " + name + ": " + reason(err), err: err}
}

// addFile adds the rules of the lines of text.
func (f *filters) addFile(text string, m mergeMode, from0 bool) error {
	for _, line := range splitRules(text, m, from0) {
		if err := f.add(line, m); err != nil {
			return err
		}
	}
	return nil
}

// splitRules returns the rules in the text of a file.
func splitRules(text string, m mergeMode, from0 bool) []string {
	if m.words {
		words := strings.Fields(text)
		if m.only != 0 {
			return words
		}
		// "- foo + bar" is two rules.
		var out []string
		for i := 0; i < len(words); i++ {
			w := words[i]
			head, _, _ := strings.Cut(w, ",")
			if _, long := ruleNames[head]; (long && head != "clear" || w != "!" && strings.IndexByte("-+.:HSPR", w[0]) >= 0 && strings.IndexByte(w, '_') < 0) && i+1 < len(words) {
				i++
				w += " " + words[i]
			}
			out = append(out, w)
		}
		return out
	}
	sep := "\n"
	if from0 {
		sep = "\x00"
	}
	var out []string
	for line := range strings.SplitSeq(text, sep) {
		if !from0 {
			line = strings.TrimSuffix(line, "\r")
		}
		if line == "" || line[0] == '#' || m.old != 0 && line[0] == ';' {
			continue
		}
		out = append(out, line)
	}
	return out
}

// parse reads one rule. It returns a nil rule for "!". perDir is true inside
// a file of rules of a directory.
func (f *filters) parse(text string, m mergeMode, perDir bool) ([]*rule, error) {
	r := m.defaults
	if m.old != 0 || m.only != 0 {
		sign := m.old | m.only
		switch {
		case text == "!" && (m.old != 0 || m.cvs):
			return []*rule{nil}, nil
		case m.old != 0 && (strings.HasPrefix(text, "- ") || strings.HasPrefix(text, "+ ")):
			sign, text = text[0], text[2:]
		}
		r.include = sign == '+'
		if text == "" {
			return nil, usageError("unexpected end of filter rule: %s", text)
		}
		return f.finish(&r, text)
	}
	sign, mods, rest, err := splitRule(text)
	if err != nil {
		return nil, err
	}
	bad := func(c rune) error {
		return usageError("invalid modifier '%c' at position %d in filter rule: %s", c, strings.IndexRune(text, c), text)
	}
	merges := sign == '.' || sign == ':'
	mm := mergeMode{}
	exclude := false
	switch sign {
	case '!':
		if rest != "" {
			return nil, usageError("unexpected end of filter rule: %s", text)
		}
		return []*rule{nil}, nil
	case '+':
		r.include = true
	case 'H', 'P':
		r.sides |= pickSide(sign == 'H')
	case 'S', 'R':
		r.include = true
		r.sides |= pickSide(sign == 'S')
	}
	if m.defaults.sides != 0 && r.sides != m.defaults.sides {
		return nil, usageError("specified-side merge file contains specified-side filter: %s", text)
	}
	for _, c := range mods {
		switch {
		case c == '/':
			r.absolute = true
		case c == '!' && !merges:
			r.negate = true
		case c == 'p':
			r.perishable = true
		case c == 'x':
			r.xattr = true
		case (c == 's' || c == 'r') && strings.IndexByte("HSPR", sign) < 0:
			if m.defaults.sides != 0 {
				return nil, usageError("specified-side merge file contains specified-side filter: %s", text)
			}
			r.sides |= pickSide(c == 's')
		case c == 'C' && (merges || sign == '-'):
			r.cvs = true
		case (c == '-' || c == '+') && merges && mm.only == 0:
			mm.only = byte(c)
		case c == 'e' && merges:
			exclude = true
		case c == 'n' && merges:
			mm.noInherit = true
		case c == 'w' && merges:
			mm.words = true
		default:
			return nil, bad(c)
		}
	}
	if !merges {
		if r.cvs {
			if rest != "" {
				return nil, usageError("invalid modifier 'C' in filter rule: %s", text)
			}
			return []*rule{&r}, nil
		}
		if rest == "" {
			return nil, usageError("unexpected end of filter rule: %s", text)
		}
		return f.finish(&r, rest)
	}
	if r.cvs {
		mm.only, mm.words, mm.noInherit, mm.cvs = '-', true, true, true
		if rest == "" {
			rest = ".cvsignore"
		}
	}
	if rest == "" {
		return nil, usageError("unexpected end of filter rule: %s", text)
	}
	r.cvs = false
	mm.defaults = r
	mm.defaults.include = false
	var out []*rule
	if exclude {
		self := rule{sides: r.sides}
		more, err := f.finish(&self, path.Base(rest))
		if err != nil {
			return nil, err
		}
		out = more
	}
	if sign == '.' {
		if perDir {
			return nil, usageError("a merge rule in a file of rules of a directory is not in hail: %s", text)
		}
		body, err := f.read(rest)
		if err != nil {
			return nil, rulesError('-', rest, err)
		}
		for _, line := range splitRules(body, mm, false) {
			more, err := f.parse(line, mm, false)
			if err != nil {
				return nil, err
			}
			out = append(out, more...)
		}
		return out, nil
	}
	if perDir {
		return nil, usageError("a dir-merge rule in a file of rules of a directory is not in hail: %s", text)
	}
	r.text, r.merge = rest, &merge{mode: mm, name: path.Base(rest)}
	return append(out, &r), nil
}

func pickSide(sender bool) int {
	if sender {
		return sideSender
	}
	return sideReceiver
}

// splitRule takes the rule text apart into its sign, its modifiers and its
// argument.
func splitRule(text string) (sign byte, mods, rest string, err error) {
	end := strings.IndexAny(text, " _")
	head := text
	if end >= 0 {
		head, rest = text[:end], text[end+1:]
	}
	name, long, comma := strings.Cut(head, ",")
	if s, ok := ruleNames[name]; ok {
		return s, long, rest, nil
	}
	if head == "" || strings.IndexByte("-+.:HSPR!", head[0]) < 0 {
		return 0, "", "", usageError("Unknown filter rule: `%s'", text)
	}
	if comma && len(name) == 1 {
		return head[0], long, rest, nil
	}
	return head[0], head[1:], rest, nil
}

// finish takes the pattern of the rule r apart.
func (f *filters) finish(r *rule, pattern string) ([]*rule, error) {
	r.text = pattern
	p := pattern
	if t, ok := strings.CutSuffix(p, "/***"); ok && t != "" {
		r.tail, p = true, t
	} else if len(p) > 1 && strings.HasSuffix(p, "/") {
		r.dirOnly, p = true, p[:len(p)-1]
	}
	if strings.HasPrefix(p, "/") {
		r.anchored, p = true, p[1:]
	}
	r.deep = strings.Contains(p, "**")
	r.path = r.anchored || r.deep || strings.Contains(p, "/")
	r.plain = p
	if hasWild(p) {
		r.wild = compile(p)
	}
	return []*rule{r}, nil
}

// one compares one name with the pattern.
func (r *rule) one(s string) bool {
	if r.wild != nil {
		return r.wild.match(s)
	}
	return s == r.plain
}

// hit compares name, without the sign of the rule.
func (r *rule) hit(name string, dir bool) bool {
	if r.dirOnly && !dir {
		return false
	}
	if !r.path && !r.tail {
		return r.one(name[strings.LastIndexByte(name, '/')+1:])
	}
	if r.span(name) && (dir || !r.tail) {
		return true
	}
	if !r.tail {
		return false
	}
	// "dir/***" also matches all that is in the directory.
	for i := len(name) - 1; i > 0; i-- {
		if name[i] == '/' && r.span(name[:i]) {
			return true
		}
	}
	return false
}

// span compares the path name, or the end of it when the pattern has no
// anchor.
func (r *rule) span(name string) bool {
	if r.anchored {
		return r.one(name)
	}
	if !r.deep {
		// The pattern has a fixed number of elements.
		i := len(name)
		for n := strings.Count(r.plain, "/"); n >= 0; n-- {
			if i = strings.LastIndexByte(name[:max(i, 0)], '/'); i < 0 && n > 0 {
				return false
			}
		}
		return r.one(name[i+1:])
	}
	for {
		if r.one(name) {
			return true
		}
		i := strings.IndexByte(name, '/')
		if i < 0 {
			return false
		}
		name = name[i+1:]
	}
}

// matches reports whether the rule r takes the file name.
func (f *filters) matches(r *rule, name string, dir bool) bool {
	full := name
	switch {
	case r.absolute:
		full = strings.TrimPrefix(path.Join(f.root, name), "/")
	case r.anchored && r.lift != "":
		full = r.lift + "/" + name
	case r.anchored && r.base != "":
		var ok bool
		if full, ok = strings.CutPrefix(name, r.base+"/"); !ok {
			return r.negate
		}
	}
	return r.hit(full, dir) != r.negate
}

// applies reports whether the rule r works on this side.
func (f *filters) applies(r *rule) bool {
	switch {
	case r.sides != 0:
		return r.sides&f.side != 0
	case f.delExcluded:
		return f.side == sideSender
	}
	return true
}

// check returns -1 when the rules exclude the file name, 1 when they include
// it, and 0 when no rule matches. gone is true in a directory that a
// deletion removes, where the rules that perish do not count.
func (f *filters) check(name string, dir, gone bool) int {
	name = inTree(name)
	for _, r := range f.rules {
		if r.merge == nil {
			if v := f.try(r, name, dir, gone); v != 0 {
				return v
			}
			continue
		}
		for i := len(r.merge.levels) - 1; i >= 0; i-- {
			l := &r.merge.levels[i]
			if r.merge.mode.noInherit && l.dir != f.current {
				break
			}
			for _, r := range l.rules {
				if v := f.try(r, name, dir, gone); v != 0 {
					return v
				}
			}
			if l.stop {
				break
			}
		}
	}
	return 0
}

func (f *filters) try(r *rule, name string, dir, gone bool) int {
	if r.xattr || r.cvs || r.perishable && gone || !f.applies(r) || !f.matches(r, name, dir) {
		return 0
	}
	if r.include {
		return 1
	}
	return -1
}

// excluded reports whether the rules exclude the file name.
func (f *filters) excluded(name string, dir bool) bool {
	return len(f.rules) > 0 && f.check(name, dir, false) < 0
}

// xattrRules reports whether a rule is about attributes.
func (f *filters) xattrRules() bool {
	for _, r := range f.rules {
		if r.xattr {
			return true
		}
	}
	return false
}

// xattrExcluded reports whether the rules exclude the attribute name.
func (f *filters) xattrExcluded(name string) bool {
	for _, r := range f.rules {
		if r.xattr && f.applies(r) && f.matches(r, name, false) {
			return !r.include
		}
	}
	return false
}

// hasMerge reports whether directories can have files of rules.
func (f *filters) hasMerge() bool {
	for _, r := range f.rules {
		if r.merge != nil {
			return true
		}
	}
	return false
}

// enter makes dir the current directory, and reads its files of rules and
// those of its parents that are not read yet. dir is "" for the root.
func (f *filters) enter(dir string) error {
	dir = inTree(dir)
	if f.entered && f.current == dir || !f.hasMerge() {
		f.current, f.entered = dir, true
		return nil
	}
	for _, r := range f.rules {
		m := r.merge
		if m == nil {
			continue
		}
		if !f.entered {
			if err := f.above(r); err != nil {
				return err
			}
		}
		// The levels that are no parents of dir go.
		n := len(m.levels)
		for n > 0 && !within(m.levels[n-1].dir, dir) {
			n--
		}
		m.levels = m.levels[:n]
		from := "."
		if n > 0 {
			from = m.levels[n-1].dir
		}
		for _, d := range between(from, dir) {
			body, ok, err := f.open(d, m.name)
			if err != nil {
				return err
			}
			l := mergeLevel{dir: d}
			if ok {
				if err := f.level(&l, m, body, d, ""); err != nil {
					return err
				}
			}
			m.levels = append(m.levels, l)
		}
	}
	f.current, f.entered = dir, true
	return nil
}

// aboveRoot is the directory of the rules from above the transfer. It is a
// parent of every directory.
const aboveRoot = "."

// within reports whether dir is parent or a directory in it.
func within(parent, dir string) bool {
	return parent == aboveRoot || parent == "" || parent == dir || strings.HasPrefix(dir, parent+"/")
}

// between returns the directories after from down to dir. from is "." when
// the root itself is missing.
func between(from, dir string) []string {
	var out []string
	if from == aboveRoot {
		out, from = append(out, ""), ""
	}
	if from == dir {
		return out
	}
	rest := dir
	if from != "" {
		rest = dir[len(from)+1:]
	}
	for i := 0; i <= len(rest); i++ {
		if i == len(rest) || rest[i] == '/' {
			out = append(out, dir[:len(dir)-len(rest)+i])
		}
	}
	return out
}

// level parses the rules of the file body of the directory dir.
func (f *filters) level(l *mergeLevel, m *merge, body, dir, lift string) error {
	for _, line := range splitRules(body, m.mode, false) {
		rules, err := f.parse(line, m.mode, true)
		if err != nil {
			return err
		}
		for _, r := range rules {
			if r == nil {
				l.rules, l.stop = nil, true
				continue
			}
			r.base, r.lift = dir, lift
			l.rules = append(l.rules, r)
		}
	}
	return nil
}

// above reads the files of rules of the directories from the one that the
// rule names down to the parent of the transfer.
func (f *filters) above(r *rule) error {
	i := strings.LastIndexByte(r.text, '/')
	if i < 0 {
		return nil
	}
	start := path.Clean(r.text[:i+1])
	if !path.IsAbs(start) {
		start = path.Join(f.root, start)
	}
	root := path.Clean(f.root)
	if start == root || start != "/" && !strings.HasPrefix(root, start+"/") {
		return nil
	}
	for d := start; ; {
		body, err := f.read(path.Join(d, r.merge.name))
		rest := strings.TrimPrefix(strings.TrimPrefix(root, d), "/")
		switch {
		case err == nil:
			l := mergeLevel{dir: aboveRoot}
			if err := f.level(&l, r.merge, body, "", rest); err != nil {
				return err
			}
			r.merge.levels = append(r.merge.levels, l)
		case !notExist(err):
			return err
		}
		next, _, more := strings.Cut(rest, "/")
		if !more {
			return nil
		}
		d = path.Join(d, next)
	}
}

// addCVS replaces the rules "-C" with the list of CVS, and adds it at the end
// when last is true.
func (f *filters) addCVS(last bool) error {
	expand := func() ([]*rule, error) {
		m := mergeMode{only: '-', words: true, cvs: true, defaults: rule{perishable: true}}
		var out []*rule
		for _, list := range []string{cvsNames, f.cvsText()} {
			for _, w := range strings.Fields(list) {
				rules, err := f.parse(w, m, false)
				if err != nil {
					return nil, err
				}
				for _, r := range rules {
					if r == nil {
						out = nil
						continue
					}
					r.own = true
					out = append(out, r)
				}
			}
			m.defaults.perishable = false
		}
		return out, nil
	}
	var out []*rule
	for _, r := range f.rules {
		if !r.cvs {
			out = append(out, r)
			continue
		}
		more, err := expand()
		if err != nil {
			return err
		}
		out = append(out, more...)
	}
	if last {
		more, err := expand()
		if err != nil {
			return err
		}
		out = append(out, more...)
	}
	f.rules = out
	return nil
}

// wire returns the text of the rule r for the other side, which works for the
// side side. It returns "" when the other side does not need it.
func (r *rule) wire(side int, delExcluded bool) string {
	if r.sides != 0 && r.sides&side == 0 {
		return ""
	}
	if r.sides == 0 && delExcluded && side == sideReceiver && (r.merge == nil || r.merge.mode.only != 0) {
		return ""
	}
	var b strings.Builder
	switch {
	case r.merge != nil:
		b.WriteByte(':')
	case r.include:
		b.WriteByte('+')
	default:
		b.WriteByte('-')
	}
	put := func(on bool, c byte) {
		if on {
			b.WriteByte(c)
		}
	}
	put(r.absolute, '/')
	put(r.negate, '!')
	if m := r.merge; m != nil {
		if m.mode.cvs {
			b.WriteByte('C')
		} else {
			put(m.mode.noInherit, 'n')
			put(m.mode.words, 'w')
			put(m.mode.only != 0, m.mode.only)
		}
	}
	put(r.cvs, 'C')
	put(r.xattr, 'x')
	put(r.sides&sideSender != 0, 's')
	put(r.sides&sideReceiver != 0, 'r')
	put(r.perishable, 'p')
	return b.String() + " " + r.text
}

// oldWire returns the text of the rule r for the side side before version 29.
// There, a rule has a sign and a pattern, and nothing more.
func (r *rule) oldWire(side int, delExcluded bool) (string, error) {
	// A receiver reads no rules with --delete-excluded.
	unread := delExcluded && side == sideReceiver
	switch {
	case r.sides != 0 && r.sides&side == 0, r.sides == 0 && unread && r.merge == nil:
		return "", nil
	case r.merge != nil && r.own:
		// The other side knows the files of -C, and the list of CVS follows.
		return "", nil
	case r.merge != nil, r.cvs, r.absolute, r.negate, r.xattr, r.perishable && !r.own, unread:
		return "", &exitError{code: exitProtocol, text: "filter rules are too modern for remote rsync: " + r.wire(side, false)}
	case r.include:
		return "+ " + r.text, nil
	}
	return "- " + r.text, nil
}
