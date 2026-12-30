package parallel

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// This file holds the replacement strings, such as {} and {/.}, and the
// templates that hold them, such as the command.

// change changes $_ of the scope, as the expression of a replacement string
// says.
type change func(c *scope) error

// definition is a replacement string.
type definition struct {
	// tag is the text of the replacement string. inside is the regular
	// expression of the text after its "{", for a tag with groups such as
	// {:(\d+)}, and whole that of the whole tag.
	tag           string
	inside, whole *regexp.Regexp
	// once is true when the arguments do not change the value, as for {#}.
	once bool
	// make returns the change, for the texts of the groups of the tag.
	make func(groups []string) (change, error)
	// usesTotal is true when the value depends on the number of jobs.
	usesTotal bool
}

// piece is a part of a template: a text, or a replacement string.
type piece struct {
	text string
	// change is nil for a text.
	change change
	once   bool
	// at is the number of the argument, from 1, from the end for a number
	// below 0, or 0 for every argument.
	at int
	// format is the format of printf, such as %04d, or "".
	format string
	// group is the group of --match, or 0. at is then the argument.
	group int
}

// every reports whether the piece stands for each argument in turn.
func (p *piece) every() bool {
	return p.change != nil && p.at == 0 && !p.once
}

// segment is a run of pieces. A segment that repeats stands once for each
// argument.
type segment struct {
	pieces []piece
	repeat bool
}

// word is a part of a template that parallel quotes as a whole for -q.
type word struct {
	segments []segment
	quote    bool
}

// template is a text with replacement strings, such as the command.
type template struct {
	words []word
	// plain is true when no value gets quotes.
	plain bool
	// found is true when the text holds a replacement string.
	found bool
}

// row is what the values of a template depend on.
type row struct {
	args      []string
	seq, slot int
	// bare is true for the command line without the words that repeat for
	// each argument.
	bare bool
}

// replacer finds and computes replacement strings.
type replacer struct {
	defs []*definition
	// open and close are the parentheses of an expression.
	open, close string
	// names holds the number of the argument of each name of --header, and
	// order the names from the longest to the shortest.
	names map[string]int
	order []string
	// match holds the regular expressions of --match, by source.
	match []*regexp.Regexp
	// warned holds the arguments that a warning named already.
	warned map[string]bool

	quoter  *quoter
	total   func() int
	maxJobs func() int
	now     func() time.Time
	zone    *time.Location
	perl    *perlHelper
	warn    func(format string, args ...any)
	// usesTotal is true after a template that depends on the number of
	// jobs.
	usesTotal bool
}

// errSkip is the error of a job that skip() leaves out.
var errSkip = errors.New("the job is left out")

// native returns the definition of a tag whose value hail computes with f.
func native(tag string, once bool, f func(c *scope)) *definition {
	return &definition{tag: tag, once: once, make: func([]string) (change, error) {
		return func(c *scope) error { f(c); return nil }, nil
	}}
}

// textual returns the function that changes the text of $_ with f.
func textual(f func(s string) string) func(c *scope) {
	return func(c *scope) { c.cur = str(f(c.cur.String())) }
}

// define fills the table of the replacement strings.
func (r *replacer) define(o *options) error {
	r.open, r.close = o.parens[:len(o.parens)/2], o.parens[len(o.parens)/2:]
	r.defs = []*definition{
		native(o.replaceStr, false, func(*scope) {}),
		native(o.seqStr, true, func(c *scope) { c.cur = number(float64(c.seq)) }),
		native(o.slotStr, true, func(c *scope) { c.cur = number(float64(c.slot)) }),
		native(o.extension, false, textual(func(s string) string { return cutExtensions(s, 1) })),
		native(o.basename, false, textual(basename)),
		native(o.dirname, false, textual(dirname)),
		native(o.basenameExt, false, textual(func(s string) string { return cutExtensions(basename(s), 1) })),
	}
	if o.plus {
		if err := r.definePlus(); err != nil {
			return err
		}
	}
	for _, d := range o.rpl {
		def, err := r.user(d.tag, d.expr)
		if err != nil {
			return err
		}
		// A later definition of the same tag wins.
		r.defs = append(r.defs, def)
	}
	slices.Reverse(r.defs)
	slices.SortStableFunc(r.defs, func(a, b *definition) int {
		if (a.inside == nil) != (b.inside == nil) {
			if a.inside == nil {
				return -1
			}
			return 1
		}
		if a.inside != nil {
			return 0
		}
		return len(b.tag) - len(a.tag)
	})
	return nil
}

// basename returns the part of s after its last "/".
func basename(s string) string {
	return s[strings.LastIndexByte(s, '/')+1:]
}

// dirname returns the folder of s, as dirname(1) does.
func dirname(s string) string {
	if s == "" {
		return "."
	}
	if s = strings.TrimRight(s, "/"); s == "" {
		return "/"
	}
	before, _, found := cutLast(s, '/')
	if !found {
		return "."
	}
	if before = strings.TrimRight(before, "/"); before == "" {
		return "/"
	}
	return before
}

// b2i returns 1 for true and 0 for false.
func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// extensionStart returns the start of the last n extensions of s, or -1 when
// s has fewer. An extension can be empty, and it has no "/".
func extensionStart(s string, n int) int {
	at := len(s)
	for range n {
		i := strings.LastIndexAny(s[:at], "./")
		if i < 0 || s[i] == '/' {
			return -1
		}
		at = i
	}
	return at
}

// cutExtensions returns s without its last n extensions. s stays as it is
// when it has fewer.
func cutExtensions(s string, n int) string {
	if i := extensionStart(s, n); i >= 0 {
		return s[:i]
	}
	return s
}

// extensions returns the last n extensions of s, without the first dot, or ""
// when s has fewer.
func extensions(s string, n int) string {
	if i := extensionStart(s, n); i >= 0 {
		return s[i+1:]
	}
	return ""
}

// definePlus adds the replacement strings of --plus.
func (r *replacer) definePlus() error {
	total := func(tag string, f func(c *scope)) *definition {
		d := native(tag, true, f)
		d.usesTotal = true
		return d
	}
	variable := func(tag, name string) *definition {
		return native(tag, true, func(c *scope) { c.cur, c.plain = str("${"+name+"}"), true })
	}
	r.defs = append(r.defs,
		native("{+/}", false, textual(func(s string) string {
			before, _, found := cutLast(s, '/')
			if !found {
				return ""
			}
			return before
		})),
		native("{+.}", false, textual(func(s string) string {
			_, after, found := cutLast(s, '.')
			if !found {
				return ""
			}
			return after
		})),
		native("{+..}", false, textual(func(s string) string { return extensions(s, 2) })),
		native("{+...}", false, textual(func(s string) string { return extensions(s, 3) })),
		native("{..}", false, textual(func(s string) string { return cutExtensions(s, 2) })),
		native("{...}", false, textual(func(s string) string { return cutExtensions(s, 3) })),
		native("{/..}", false, textual(func(s string) string { return cutExtensions(basename(s), 2) })),
		native("{/...}", false, textual(func(s string) string { return cutExtensions(basename(s), 3) })),
		native("{choose_k}", false, func(c *scope) {
			for i := 1; i < len(c.arg); i++ {
				c.skip = c.skip || c.arg[i-1] >= c.arg[i]
			}
		}),
		native("{uniq}", false, func(c *scope) {
			for i, a := range c.arg {
				c.skip = c.skip || slices.Contains(c.arg[:i], a)
			}
		}),
		total("{##}", func(c *scope) { c.cur = number(float64(c.total())) }),
		total("{0#}", func(c *scope) { c.cur = str(fmt.Sprintf("%0*d", digits(c.total()), c.seq)) }),
		native("{0%}", true, func(c *scope) { c.cur = str(fmt.Sprintf("%0*d", digits(c.maxJobs), c.slot)) }),
		native("{slot}", true, func(c *scope) { c.cur = str(strconv.Itoa(c.slot)) }),
		variable("{sshlogin}", "PARALLEL_SSHLOGIN"),
		variable("{host}", "PARALLEL_SSHHOST"),
		variable("{hgrp}", "PARALLEL_HOSTGROUPS"),
		variable("{agrp}", "PARALLEL_ARGHOSTGROUPS"),
	)
	// The tags with groups, in the words of hail. A name in <> is a group.
	for _, d := range []struct {
		tag  string
		make func(g []string) (change, error)
	}{
		{`{seq(|[-+*/%][^{}]*)}`, func(g []string) (change, error) { return r.program("$_=$job->seq()" + g[0]) }},
		{`{slot([-+*/%][^{}]*)}`, func(g []string) (change, error) { return r.program("$_=$job->slot()" + g[0]) }},
		{`{:-([^}]+)}`, func(g []string) (change, error) {
			return simply(func(c *scope) {
				if !c.cur.Bool() {
					c.cur = str(g[0])
				}
			}), nil
		}},
		{`{:(\d+)}`, func(g []string) (change, error) {
			return simply(textual(func(s string) string { return s[min(count(g[0]), len(s)):] })), nil
		}},
		{`{:(\d+):(\d+)}`, func(g []string) (change, error) {
			return simply(textual(func(s string) string {
				s = s[min(count(g[0]), len(s)):]
				return s[:min(count(g[1]), len(s))]
			})), nil
		}},
		{`{#([^#}][^}]*)}`, func(g []string) (change, error) { return cutMatch("(?U)^(?:"+g[0]+")", false) }},
		{`{##([^#}][^}]*)}`, func(g []string) (change, error) { return cutMatch("^(?:"+g[0]+")", false) }},
		{`{%([^%}][^}]*)}`, func(g []string) (change, error) { return cutMatch("(?U)(?:"+g[0]+")$", true) }},
		{`{%%([^}]+)}`, func(g []string) (change, error) { return cutMatch("(?:"+g[0]+")$", false) }},
		{`{/([^/}][^}]*?)/([^}]*)}`, func(g []string) (change, error) { return substitute(g[0], g[1], false) }},
		{`{//([^}]+?)/([^}]*)}`, func(g []string) (change, error) { return substitute(g[0], g[1], true) }},
		{`{^([^^}][^}]*)}`, func(g []string) (change, error) { return letterCase("^(?:"+g[0]+")", upper) }},
		{`{^^([^}]+)}`, func(g []string) (change, error) { return letterCase(g[0], upper) }},
		{`{,([^,}][^}]*)}`, func(g []string) (change, error) { return letterCase("^(?:"+g[0]+")", lower) }},
		{`{,,([^}]+)}`, func(g []string) (change, error) { return letterCase(g[0], lower) }},
	} {
		def, err := grouped(d.tag, d.make)
		if err != nil {
			return err
		}
		def.once = strings.HasPrefix(d.tag, "{seq") || strings.HasPrefix(d.tag, "{slot")
		r.defs = append(r.defs, def)
	}
	return nil
}

// cutLast cuts s around its last c.
func cutLast(s string, c byte) (before, after string, found bool) {
	i := strings.LastIndexByte(s, c)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+1:], true
}

// digits returns the number of digits of n.
func digits(n int) int {
	return len(strconv.Itoa(max(n, 1)))
}

// count returns the number s, which holds digits only.
func count(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return math.MaxInt
	}
	return n
}

// simply returns the change of a function that cannot fail.
func simply(f func(c *scope)) change {
	return func(c *scope) error { f(c); return nil }
}

// cutMatch returns the change that removes the match of the regular
// expression re. With last, it removes the match that starts last.
func cutMatch(re string, last bool) (change, error) {
	x, err := userRegexp(re)
	if err != nil {
		return nil, err
	}
	return simply(textual(func(s string) string {
		m := x.FindStringIndex(s)
		if m == nil {
			return s
		}
		if last {
			// The shortest match at the end starts as late as it can.
			for i := len(s); i > m[0]; i-- {
				if n := x.FindStringIndex(s[i:]); n != nil && n[0] == 0 {
					return s[:i]
				}
			}
		}
		return s[:m[0]] + s[m[1]:]
	})), nil
}

// substitute returns the change that replaces the match of the regular
// expression re with the text with, which can hold $1.
func substitute(re, with string, global bool) (change, error) {
	x, err := userRegexp(re)
	if err != nil {
		return nil, err
	}
	f, err := interpolate(backrefs(with))
	if err != nil {
		return nil, fmt.Errorf("the text %q of a replacement string is not one that hail reads", with)
	}
	return simply(func(c *scope) {
		s, _ := replace(c, x, c.cur.String(), f, global)
		c.cur = str(s)
	}), nil
}

// letterCase returns the change that gives f the matches of re.
func letterCase(re string, f func(s string) string) (change, error) {
	x, err := userRegexp(re)
	if err != nil {
		return nil, err
	}
	return simply(textual(func(s string) string { return x.ReplaceAllStringFunc(s, f) })), nil
}

// userRegexp compiles a regular expression of the command line.
func userRegexp(s string) (*regexp.Regexp, error) {
	re, err := regexp.Compile(s)
	if err != nil {
		return nil, fmt.Errorf("the regular expression %q is not one that hail reads: %w", s, err)
	}
	return re, nil
}

// grouped returns the definition of a tag that holds regular expressions in
// parentheses. The rest of the tag is a text.
func grouped(tag string, f func(groups []string) (change, error)) (*definition, error) {
	var b strings.Builder
	depth := 0
	start := 0
	for i := 0; i < len(tag); i++ {
		switch {
		case tag[i] == '\\' && depth > 0:
			i++
		case tag[i] == '(':
			if depth == 0 {
				b.WriteString(regexp.QuoteMeta(tag[start:i]))
				start = i
			}
			depth++
		case tag[i] == ')' && depth > 0:
			if depth--; depth == 0 {
				b.WriteString(tag[start : i+1])
				start = i + 1
			}
		}
	}
	if depth > 0 {
		return nil, fmt.Errorf("the replacement string %q has a parenthesis without its end", tag)
	}
	b.WriteString(regexp.QuoteMeta(tag[start:]))
	whole, err := userRegexp("^(?:" + b.String() + ")")
	if err != nil {
		return nil, err
	}
	d := &definition{tag: tag, whole: whole, inside: whole, make: f}
	if strings.HasPrefix(tag, "{") {
		if d.inside, err = userRegexp("^(?:" + strings.TrimPrefix(b.String(), `\{`) + ")"); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// user returns the definition of --rpl. "1 " before the expression says that
// the arguments do not change the value.
func (r *replacer) user(tag, code string) (*definition, error) {
	if tag == "" {
		return nil, errors.New("--rpl needs a replacement string and an expression")
	}
	code, once := strings.CutPrefix(strings.TrimLeft(code, " "), "1 ")
	mk := func(groups []string) (change, error) {
		text := code
		for i := len(groups); i > 0; i-- {
			text = strings.ReplaceAll(text, "$$"+strconv.Itoa(i), groups[i-1])
		}
		return r.program(text)
	}
	var d *definition
	if strings.Contains(tag, "(") {
		var err error
		if d, err = grouped(tag, mk); err != nil {
			return nil, err
		}
	} else {
		d = &definition{tag: tag, make: mk}
	}
	d.once = once
	d.usesTotal = strings.Contains(code, "total_jobs")
	return d, nil
}

// program returns the change of the Perl code. hail runs the code itself or
// gives it to perl.
func (r *replacer) program(code string) (change, error) {
	if strings.TrimSpace(code) == "" {
		return func(*scope) error { return nil }, nil
	}
	x, err := parseExpr(code)
	if err != nil {
		r.usesTotal = r.usesTotal || strings.Contains(code, "total_jobs")
		return r.perl.compile(code)
	}
	r.usesTotal = r.usesTotal || x.usesTotal
	return func(c *scope) error { x.run(c); return nil }, nil
}

// setNames gives the arguments the names of --header.
func (r *replacer) setNames(names []string) {
	r.names, r.order = map[string]int{}, nil
	for i, n := range names {
		if _, ok := r.names[n]; !ok && n != "" {
			r.order = append(r.order, n)
			r.names[n] = i + 1
		}
	}
	slices.SortStableFunc(r.order, func(a, b string) int { return len(b) - len(a) })
}

// pieces splits the text s at its replacement strings.
func (r *replacer) pieces(s string) ([]piece, error) {
	var out []piece
	start := 0
	for i := 0; i < len(s); {
		p, n, err := r.find(s[i:])
		if err != nil {
			return nil, err
		}
		if n == 0 {
			i++
			continue
		}
		if start < i {
			out = append(out, piece{text: s[start:i]})
		}
		out = append(out, *p)
		i += n
		start = i
	}
	if start < len(s) {
		out = append(out, piece{text: s[start:]})
	}
	return out, nil
}

// find returns the replacement string at the start of s, and its length, or
// 0 when there is none.
func (r *replacer) find(s string) (*piece, int, error) {
	if strings.HasPrefix(s, r.open) {
		if end := strings.Index(s[len(r.open):], r.close); end >= 0 {
			code := s[len(r.open) : len(r.open)+end]
			at, rest := r.position(code)
			if at != 0 && !strings.HasPrefix(rest, " ") && rest != "" {
				at, rest = 0, code
			}
			f, err := r.program(rest)
			return &piece{change: f, at: at}, len(r.open) + end + len(r.close), err
		}
	}
	for _, d := range r.defs {
		if p, n, err := d.at(s, false); n > 0 || err != nil {
			return r.found(d, p, n, err)
		}
	}
	if s == "" || s[0] != '{' {
		return nil, 0, nil
	}
	at, rest := r.position(s[1:])
	if at == 0 && !strings.HasPrefix(s, "{0") {
		return nil, 0, nil
	}
	used := len(s) - len(rest)
	group := 0
	if strings.HasPrefix(rest, ".") {
		n := 1
		for n < len(rest) && digit(rest[n]) {
			n++
		}
		if n > 1 {
			if len(r.match) == 0 {
				return nil, 0, fmt.Errorf("%s requires corresponding --match", s[:used+n]+"}")
			}
			group = count(rest[1:n])
			rest, used = rest[n:], used+n
		}
	}
	for _, d := range r.defs {
		p, n, err := d.at(rest, true)
		if n > 0 || err != nil {
			if p != nil {
				p.at, p.group, p.once = at, group, false
			}
			return r.found(d, p, n+used, err)
		}
	}
	return nil, 0, nil
}

// found returns the piece p of the definition d.
func (r *replacer) found(d *definition, p *piece, n int, err error) (*piece, int, error) {
	r.usesTotal = r.usesTotal || d.usesTotal
	return p, n, err
}

// position reads the number or the name of an argument at the start of s. It
// returns 0 when there is none, and also for the number 0, which stands for
// every argument.
func (r *replacer) position(s string) (at int, rest string) {
	for _, n := range r.order {
		if strings.HasPrefix(s, n) {
			rest := s[len(n):]
			if rest == "" || !letter(rest[0]) && !digit(rest[0]) {
				return r.names[n], rest
			}
		}
	}
	n := 0
	if strings.HasPrefix(s, "-") {
		n = 1
	}
	from := n
	for n < len(s) && digit(s[n]) && n < 9 {
		n++
	}
	if n == from {
		return 0, s
	}
	at, _ = strconv.Atoi(s[:n])
	return at, s[n:]
}

// at returns the piece of d at the start of s, and its length. With inside, s
// is what follows the number of an argument, and only a tag that starts with
// "{" can match.
func (d *definition) at(s string, inside bool) (*piece, int, error) {
	brace := strings.HasPrefix(d.tag, "{") && len(d.tag) > 1
	if inside && !brace {
		return nil, 0, nil
	}
	if d.inside != nil {
		re := d.whole
		if inside {
			re = d.inside
		}
		m := re.FindStringSubmatch(s)
		if m == nil || m[0] == "" {
			return nil, 0, nil
		}
		f, err := d.make(m[1:])
		return &piece{change: f, once: d.once}, len(m[0]), err
	}
	tag := d.tag
	if inside {
		tag = tag[1:]
	}
	if strings.HasPrefix(s, tag) {
		f, err := d.make(nil)
		return &piece{change: f, once: d.once}, len(tag), err
	}
	// {/:%6s} is {/} with a format.
	if !brace || !strings.HasSuffix(tag, "}") {
		return nil, 0, nil
	}
	head := tag[:len(tag)-1] + ":%"
	if !strings.HasPrefix(s, head) {
		return nil, 0, nil
	}
	end := strings.IndexByte(s, '}')
	if end < 0 {
		return nil, 0, nil
	}
	f, err := d.make(nil)
	return &piece{change: f, once: d.once, format: s[len(head)-1 : end]}, end + 1, err
}

// newTemplate reads the template of the text s. With context, a word with a
// replacement string stands once for each argument. With plain, no value gets
// quotes.
func (r *replacer) newTemplate(s string, context, plain bool) (*template, error) {
	t := &template{plain: plain}
	return t, r.add(t, s, context, false)
}

// add adds the text s to the template t.
func (r *replacer) add(t *template, s string, context, quote bool) error {
	pieces, err := r.pieces(s)
	if err != nil {
		return err
	}
	w := word{quote: quote}
	if !context {
		w.segments = []segment{{pieces: pieces}}
	} else {
		w.segments = contexts(pieces)
	}
	for _, p := range pieces {
		t.found = t.found || p.change != nil
	}
	t.words = append(t.words, w)
	return nil
}

// blanks holds the bytes that separate words.
const blanks = " \t\r\n\f\v"

// contexts splits pieces into words at blanks. A word with a replacement
// string for every argument repeats.
func contexts(pieces []piece) []segment {
	var out []segment
	var cur segment
	flush := func() {
		if len(cur.pieces) > 0 {
			out = append(out, cur)
		}
		cur = segment{}
	}
	for _, p := range pieces {
		if p.change != nil {
			cur.pieces = append(cur.pieces, p)
			cur.repeat = cur.repeat || p.every()
			continue
		}
		for s := p.text; s != ""; {
			n := strings.IndexAny(s, blanks)
			if n == 0 {
				flush()
				rest := strings.TrimLeft(s, blanks)
				out = append(out, segment{pieces: []piece{{text: s[:len(s)-len(rest)]}}})
				s = rest
				continue
			}
			if n < 0 {
				n = len(s)
			}
			cur.pieces = append(cur.pieces, piece{text: s[:n]})
			s = s[n:]
		}
	}
	flush()
	return out
}

// startsPlain reports whether the command s starts with a replacement string,
// after a text without a blank and without "=". The shell then reads each
// value as a part of the command.
func (r *replacer) startsPlain(s string) (bool, error) {
	pieces, err := r.pieces(s)
	if err != nil {
		return false, err
	}
	for _, p := range pieces {
		if p.change != nil {
			return true, nil
		}
		if strings.ContainsAny(p.text, blanks+"=") {
			return false, nil
		}
	}
	return false, nil
}

// render returns the text of the template t for the row w. It fails with
// errSkip when an expression leaves the job out.
func (r *replacer) render(t *template, w *row) (string, error) {
	var b strings.Builder
	for i := range t.words {
		if i > 0 {
			b.WriteByte(' ')
		}
		if !t.words[i].quote {
			if err := r.words(&b, t.words[i].segments, w, !t.plain); err != nil {
				return "", err
			}
			continue
		}
		var part strings.Builder
		if err := r.words(&part, t.words[i].segments, w, false); err != nil {
			return "", err
		}
		b.WriteString(r.quoter.quote(part.String()))
	}
	return b.String(), nil
}

// words writes the segments list for the row w.
func (r *replacer) words(b *strings.Builder, list []segment, w *row, quote bool) error {
	for i := range list {
		s := &list[i]
		times := 1
		if s.repeat {
			times = len(w.args)
			if times == 0 && !w.bare {
				times = 1 // the word stays, as with -N0
			}
		}
		for k := range times {
			if k > 0 {
				b.WriteByte(' ')
			}
			for j := range s.pieces {
				p := &s.pieces[j]
				if p.change == nil {
					b.WriteString(p.text)
					continue
				}
				from, to := k, k+1
				if !s.repeat && p.every() {
					from, to = 0, len(w.args)
				}
				if err := r.values(b, p, w, from, to, quote); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// values writes the value of p. from and to are the range of the arguments of
// a piece that stands for every argument.
func (r *replacer) values(b *strings.Builder, p *piece, w *row, from, to int, quote bool) error {
	arg := ""
	switch {
	case p.once:
		if len(w.args) > 0 {
			arg = w.args[0]
		}
	case p.at != 0:
		at := p.at
		if at < 0 {
			at += len(w.args) + 1
		}
		if at < 1 || at > len(w.args) {
			return nil // an argument that is not there leaves no text
		}
		arg = w.args[at-1]
		if p.group > 0 {
			arg = r.matched(at, p.group, arg)
		}
	default:
		for i := from; i < min(to, len(w.args)); i++ {
			if i > from {
				b.WriteByte(' ')
			}
			if err := r.one(b, p, w, w.args[i], quote); err != nil {
				return err
			}
		}
		return nil
	}
	return r.one(b, p, w, arg, quote)
}

// one writes the value of p for the argument arg.
func (r *replacer) one(b *strings.Builder, p *piece, w *row, arg string, quote bool) error {
	c := &scope{
		cur: str(arg), arg: w.args, seq: w.seq, slot: w.slot,
		total: r.total, maxJobs: r.maxJobs(), quoter: r.quoter, now: r.now, zone: r.zone,
	}
	if err := p.change(c); err != nil {
		return err
	}
	if c.skip {
		return errSkip
	}
	s := c.cur.String()
	if p.format != "" {
		s = sprintf(p.format, []scalar{c.cur})
	}
	if quote && !c.plain {
		s = r.quoter.quote(s)
	}
	b.WriteString(s)
	return nil
}

// matched returns the group of the regular expression of --match for the
// argument at, whose text is arg.
func (r *replacer) matched(at, group int, arg string) string {
	if at > len(r.match) || r.match[at-1] == nil {
		return ""
	}
	re := r.match[at-1]
	m := re.FindStringSubmatch(arg)
	if m == nil {
		key := strconv.Itoa(at) + " " + arg
		if !r.warned[key] && len(r.warned) < maxWarned {
			r.warned[key] = true
			r.warn("'%s' did not match '%s'", arg, re)
		}
		return ""
	}
	if group >= len(m) {
		return ""
	}
	return m[group]
}

// maxWarned is the most arguments that parallel warns about.
const maxWarned = 1000
