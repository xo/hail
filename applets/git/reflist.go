//go:build !tinygo && !js && !wasip1

package git

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/go-git/go-git/v6/plumbing"
	"github.com/xo/ox"
)

// refQuery holds the options that for-each-ref, branch and tag share. They
// choose references, sort them and write each one in a format.
type refQuery struct {
	format, limit                                          string
	sorted                                                 []string
	points, merged, notMerged, contains, notContains, omit []string

	parts  []formatPart
	fields []field
	keys   []field
	count  int
	shell  bool
}

// add adds the options that every command has.
func (q *refQuery) add(flags *ox.FlagSet, what string) *ox.FlagSet {
	return flags.
		Array("sort", "sort by the field KEY, and with -KEY the other way around", ox.Spec("KEY"), ox.Bind(&q.sorted)).
		Array("points-at", "list only the "+what+" of OBJECT", ox.Spec("OBJECT"), ox.Bind(&q.points)).
		Array("merged", "list only the "+what+" that COMMIT, or HEAD, contains", ox.Spec("COMMIT"), ox.Bind(&q.merged)).
		Array("no-merged", "list only the "+what+" that COMMIT, or HEAD, does not contain", ox.Spec("COMMIT"), ox.Bind(&q.notMerged)).
		Array("contains", "list only the "+what+" that contain COMMIT, or HEAD", ox.Spec("COMMIT"), ox.Bind(&q.contains)).
		Array("no-contains", "list only the "+what+" that do not contain COMMIT, or HEAD", ox.Spec("COMMIT"), ox.Bind(&q.notContains))
}

// chooses reports whether an option leaves references out. Such an option
// makes tag and branch list.
func (q *refQuery) chooses() bool {
	return len(q.points)+len(q.merged)+len(q.notMerged)+len(q.contains)+len(q.notContains) > 0
}

// parse reads the format, the keys and the count.
func (q *refQuery) parse(g *git) error {
	var err error
	if q.limit != "" {
		if q.count, err = strconv.Atoi(q.limit); err != nil || q.count < 0 {
			return usagef("invalid --count argument: '%s'", q.limit)
		}
	}
	q.parts, err = splitFormat(q.format, func(s string) (string, int) {
		if s[0] == '%' {
			return "%", 1
		}
		if len(s) > 1 {
			if n, err := strconv.ParseUint(s[:2], 16, 8); err == nil {
				return string([]byte{byte(n)}), 2
			}
		}
		return "%", 0
	})
	if err != nil {
		return err
	}
	q.fields = make([]field, len(q.parts))
	for i, p := range q.parts {
		if p.field == "" {
			continue
		}
		if q.fields[i], err = g.parseField(p.field); err != nil {
			return err
		}
	}
	q.keys = make([]field, len(q.sorted))
	for i, s := range q.sorted {
		s, reverse := strings.CutPrefix(s, "-")
		name, version := strings.CutPrefix(s, "version:")
		if !version {
			name, version = strings.CutPrefix(s, "v:")
		}
		if q.keys[i], err = g.parseField(name); err != nil {
			return err
		}
		q.keys[i].reverse, q.keys[i].version = reverse, version
	}
	return nil
}

// choose returns the rows that the options leave, in their order.
func (q *refQuery) choose(l *refLister, rows []*refRow) ([]*refRow, error) {
	rows, err := l.pointingAt(rows, q.points)
	if err != nil {
		return nil, err
	}
	if rows, err = l.related(rows, q.merged, q.notMerged, q.contains, q.notContains); err != nil {
		return nil, err
	}
	if err := l.sort(rows, q.keys); err != nil {
		return nil, err
	}
	if q.count > 0 {
		rows = rows[:min(q.count, len(rows))]
	}
	return rows, nil
}

// text returns the row in the format.
func (q *refQuery) text(l *refLister, row *refRow) (string, error) {
	var b strings.Builder
	for i, p := range q.parts {
		if p.field == "" {
			b.WriteString(p.text)
			continue
		}
		text, _, err := l.value(row, q.fields[i])
		if err != nil {
			return "", err
		}
		if q.shell {
			text = "'" + strings.NewReplacer("'", `'\''`, "!", `'\!'`).Replace(text) + "'"
		}
		b.WriteString(text)
	}
	return b.String(), nil
}

// newLister starts a list of the references of r.
func (g *git) newLister(r *repo) (*refLister, error) {
	l := &refLister{g: g, r: r, digits: g.abbrev(r), cut: map[plumbing.Hash]bool{}, suffixes: g.suffixes(r)}
	return l, l.start()
}

// suffixes returns the values of the setting versionsort.suffix.
func (g *git) suffixes(r *repo) (list []string) {
	for _, s := range g.all(r) {
		if s.name() == "versionsort.suffix" {
			list = append(list, s.value)
		}
	}
	return list
}

// sortSetting returns the keys of the setting name, such as tag.sort, when
// the command line has no key.
func (q *refQuery) sortSetting(r *repo, name string) {
	if len(q.sorted) > 0 {
		return
	}
	for _, s := range r.g.all(r) {
		if s.name() == name {
			q.sorted = append(q.sorted, s.value)
		}
	}
}

// listNames returns the rows below the folder that match one of the
// patterns. A pattern is for the name after the folder.
func (l *refLister) listNames(folder string, patterns []string) ([]*refRow, error) {
	rows, err := l.rows([]string{folder}, nil)
	if err != nil || len(patterns) == 0 {
		return rows, err
	}
	return slices.DeleteFunc(rows, func(row *refRow) bool {
		short := strings.TrimPrefix(row.name, folder)
		return !slices.ContainsFunc(patterns, func(p string) bool { return glob(p, short) })
	}), nil
}

// listTags is tag without a name. lines is how many lines of each message it
// writes, and less than 1 is for no message.
func (g *git) listTags(r *repo, q *refQuery, patterns []string, lines int) error {
	l, err := g.newLister(r)
	if err != nil {
		return err
	}
	rows, err := l.listNames("refs/tags/", patterns)
	if err != nil {
		return err
	}
	if rows, err = q.choose(l, rows); err != nil {
		return err
	}
	for _, row := range rows {
		if err := g.ctx.Err(); err != nil {
			return err
		}
		if q.format != "" {
			text, err := q.text(l, row)
			if err != nil {
				return err
			}
			g.out.WriteString(text + "\n")
			continue
		}
		short := strings.TrimPrefix(row.name, "refs/tags/")
		if lines < 1 {
			g.out.WriteString(short + "\n")
			continue
		}
		msg, _, err := l.value(row, field{name: "contents"})
		if err != nil {
			return err
		}
		text, _ := cutSignature(msg)
		list := strings.Split(strings.TrimRight(text, "\n"), "\n")
		fmt.Fprintf(g.out, "%-15s %s\n", short, strings.Join(list[:min(lines, len(list))], "\n    "))
	}
	return nil
}

// listBranches is branch without a name. verbose is how often -v is there,
// and digits how long the name of a commit is: 0 for the whole name, and -1
// for what core.abbrev says.
func (g *git) listBranches(r *repo, q *refQuery, head *plumbing.Reference, patterns []string, local, remote bool, verbose, digits int) error {
	l, err := g.newLister(r)
	if err != nil {
		return err
	}
	var rows []*refRow
	if local && head.Type() == plumbing.HashReference && len(patterns) == 0 {
		rows = append(rows, &refRow{hash: head.Hash(), label: "(HEAD detached at " + r.short(head.Hash(), g.abbrev(r)) + ")"})
	}
	for _, f := range []struct {
		folder string
		on     bool
	}{{"refs/heads/", local}, {"refs/remotes/", remote}} {
		if !f.on {
			continue
		}
		list, err := l.listNames(f.folder, patterns)
		if err != nil {
			return err
		}
		rows = append(rows, list...)
	}
	if rows, err = q.choose(l, rows); err != nil {
		return err
	}
	if q.format != "" {
		for _, row := range rows {
			text, err := q.text(l, row)
			if err != nil {
				return err
			}
			g.out.WriteString(text + "\n")
		}
		return nil
	}
	names := make([]string, len(rows))
	wide := 0
	for i, row := range rows {
		names[i] = row.label
		if short, ok := strings.CutPrefix(row.name, "refs/heads/"); ok {
			names[i] = short
		} else if short, ok := strings.CutPrefix(row.name, "refs/remotes/"); ok {
			if names[i] = short; local {
				names[i] = "remotes/" + short
			}
		}
		wide = max(wide, len([]rune(names[i])))
	}
	for i, row := range rows {
		mark := "  "
		if row.label != "" || row.name == l.branch {
			mark = "* "
		}
		switch {
		case row.target != "":
			line := names[i]
			if verbose > 0 {
				line = fmt.Sprintf("%-*s", wide, line)
			}
			fmt.Fprintf(g.out, "%s%s -> %s\n", mark, line, strings.TrimPrefix(row.target, "refs/remotes/"))
			continue
		case verbose == 0:
			fmt.Fprintf(g.out, "%s%s\n", mark, names[i])
			continue
		}
		c, err := r.peel(row.hash)
		if err != nil {
			return err
		}
		follows, err := l.follows(row, verbose > 1)
		if err != nil {
			return err
		}
		name := c.Hash.String()
		if digits != 0 {
			name = r.short(c.Hash, max(l.digits, digits))
		}
		fmt.Fprintf(g.out, "%s%-*s %s %s%s\n", mark, wide, names[i], name, follows, subject(c.Message))
	}
	return nil
}

// follows returns what branch -v writes about the branch that row follows,
// and with name its name too.
func (l *refLister) follows(row *refRow, name bool) (string, error) {
	track, err := l.upstream(row, "track,nobracket")
	if err != nil {
		return "", err
	}
	if name {
		up, err := l.upstream(row, "short")
		if err != nil || up == "" {
			return "", err
		}
		if track != "" {
			up += ": "
		}
		track = up + track
	}
	if track == "" {
		return "", nil
	}
	return "[" + track + "] ", nil
}
