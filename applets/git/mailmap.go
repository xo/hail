//go:build !tinygo && !js && !wasip1

package git

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"

	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/xo/ox"
)

// mailmap gives a person one name and one address. A file .mailmap holds it.
type mailmap struct {
	// exact has the entries for a name with an address, and byMail those for
	// an address alone. The keys are in small letters.
	exact, byMail map[string]who
}

// who is a name and an address. An empty one stays as it is.
type who struct{ name, mail string }

// mailmap reads the file .mailmap of the work tree, or of HEAD in a bare
// repository, and the one that mailmap.file names.
func (g *git) mailmap(r *repo) (*mailmap, error) {
	m := &mailmap{map[string]who{}, map[string]who{}}
	var text bytes.Buffer
	if r.work != nil {
		f, err := r.work.Open(".mailmap")
		if err == nil {
			_, err = io.Copy(&text, io.LimitReader(f, maxConfig))
			err = errors.Join(err, f.Close())
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	} else if c, err := r.commitOf("HEAD"); err == nil {
		t, err := c.Tree()
		if err != nil {
			return nil, err
		}
		if e, err := t.FindEntry(".mailmap"); err == nil && e.Mode.IsFile() {
			b, err := r.BlobObject(e.Hash)
			if err != nil {
				return nil, err
			}
			if b.Size <= maxConfig {
				if err := r.copyBlob(&text, e.Hash); err != nil {
					return nil, err
				}
			}
		}
	}
	m.parse(text.String())
	if p, ok := g.lookup(r, "mailmap.file"); ok {
		f, err := g.inv.Open(under(r.top, g.homePath(p)))
		if err != nil {
			// Git goes on without this file
			return m, nil
		}
		b, err := io.ReadAll(io.LimitReader(f, maxConfig))
		if err := errors.Join(err, f.Close()); err != nil {
			return nil, err
		}
		m.parse(string(b))
	}
	return m, nil
}

// parse reads the lines of a file.
func (m *mailmap) parse(text string) {
	for l := range strings.Lines(text) {
		if strings.HasPrefix(l, "#") {
			continue
		}
		name, mail, rest, ok := onePerson(l)
		if !ok {
			continue
		}
		oldName, oldMail, _, two := onePerson(rest)
		if !two {
			// "Name <address>" gives the address a name
			m.add(m.byMail, strings.ToLower(mail), who{name: name})
			continue
		}
		if oldName == "" {
			m.add(m.byMail, strings.ToLower(oldMail), who{name, mail})
			continue
		}
		m.add(m.exact, strings.ToLower(oldName+"\x00"+oldMail), who{name, mail})
	}
}

// add sets what an entry gives, and keeps the rest of an earlier one.
func (*mailmap) add(to map[string]who, key string, w who) {
	old := to[key]
	to[key] = who{cmp.Or(w.name, old.name), cmp.Or(w.mail, old.mail)}
}

// onePerson cuts a name and an address in < and > from the start of s.
func onePerson(s string) (name, mail, rest string, ok bool) {
	name, rest, ok = strings.Cut(s, "<")
	if ok {
		mail, rest, ok = strings.Cut(rest, ">")
	}
	return strings.TrimSpace(name), strings.TrimSpace(mail), rest, ok
}

// of returns the name and the address of a person.
func (m *mailmap) of(s object.Signature) who {
	w, ok := m.exact[strings.ToLower(s.Name+"\x00"+s.Email)]
	if !ok {
		w = m.byMail[strings.ToLower(s.Email)]
	}
	return who{cmp.Or(w.name, s.Name), cmp.Or(w.mail, s.Email)}
}

// shortlog is the command shortlog, which a release script uses to thank
// people.
func (g *git) shortlog(args []string) error {
	var wf walkFlags
	wf.noShort = true
	var number, summary, mail, committer bool
	ops, after, dashes, err := g.options("shortlog", "list the commits of each person", "REVISION... [-- FILE...]", walkArgs(args), wf.add(ox.Flags()).
		Bool("numbered", "list the person with the most commits first", ox.Bind(&number), ox.Short("n")).
		Bool("summary", "write only how many commits there are", ox.Short("s"), ox.Bind(&summary)).
		Bool("email", "write the address too", ox.Short("e"), ox.Bind(&mail)).
		Bool("committer", "use the person who made the commit, and not the author", ox.Short("c"), ox.Bind(&committer)))
	if err != nil {
		return err
	}
	if len(ops) == 0 && !wf.all && !wf.some() {
		return usagef("shortlog of git of hail reads no log from the standard input. It needs a revision, such as HEAD")
	}
	r, err := g.open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	m, err := g.mailmap(r)
	if err != nil {
		return err
	}
	list := map[string][]string{}
	if err := g.commits(r, &wf, ops, after, dashes, func(c *object.Commit) error {
		s := c.Author
		if committer {
			s = c.Committer
		}
		w := m.of(s)
		name := w.name
		if mail {
			name += " <" + w.mail + ">"
		}
		list[name] = append(list[name], subject(c.Message))
		return nil
	}); err != nil {
		return err
	}
	names := sortedKeys(list)
	if number {
		slices.SortStableFunc(names, func(a, b string) int { return cmp.Compare(len(list[b]), len(list[a])) })
	}
	for _, name := range names {
		if summary {
			fmt.Fprintf(g.out, "%6d\t%s\n", len(list[name]), name)
			continue
		}
		fmt.Fprintf(g.out, "%s (%d):\n", name, len(list[name]))
		for _, s := range slices.Backward(list[name]) {
			fmt.Fprintf(g.out, "      %s\n", s)
		}
		g.out.WriteString("\n")
	}
	return nil
}
