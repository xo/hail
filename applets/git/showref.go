//go:build !tinygo && !js && !wasip1

package git

import (
	"errors"
	"fmt"
	"strings"

	"github.com/go-git/go-git/v6/plumbing"
	"github.com/xo/ox"
)

// showRef is the command show-ref. The programs of cmake ask with it if a
// name is a tag.
func (g *git) showRef(args []string) error {
	var heads, tags, head, deref, verify, exists, quiet, onlyHash bool
	var digits, abbrev string
	ops, after, _, err := g.options("show-ref", "list the references of the repository", "[PATTERN]...", args, ox.Flags().
		Bool("branches", "list the branches", ox.Aliases("heads"), ox.Bind(&heads)).
		Bool("tags", "list the tags", ox.Bind(&tags)).
		Bool("head", "list HEAD too", ox.Bind(&head)).
		Bool("dereference", "show the commit of a tag too", ox.Short("d"), ox.Bind(&deref)).
		String("hash", "print only the object, with N digits", ox.Spec("N"), ox.Short("s"), ox.NoArg(true, ""), ox.OptionalValue("N"), ox.BindSet(&digits, &onlyHash)).
		String("abbrev", "print N digits of the object", ox.Spec("N"), ox.NoArg(true, "-1"), ox.OptionalValue("N"), ox.Bind(&abbrev)).
		Bool("verify", "PATTERN is the whole name of a reference", ox.Bind(&verify)).
		Bool("exists", "end with the status 2 when the reference is not there", ox.Bind(&exists)).
		Bool("quiet", "write nothing", ox.Short("q"), ox.Bind(&quiet)))
	if err != nil {
		return err
	}
	ops = append(ops, after...)
	r, err := g.open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	n := 0
	if onlyHash && digits != "" {
		abbrev = digits
	}
	switch abbrev {
	case "":
	case "-1":
		n = g.abbrev(r)
	default:
		if n, err = count(abbrev, "--abbrev", 0); err != nil {
			return err
		}
		if n > 0 {
			n = max(4, n)
		}
	}
	show := func(name string, h plumbing.Hash) error {
		if quiet {
			return nil
		}
		line := func(h plumbing.Hash, name string) {
			text := h.String()
			if n > 0 {
				text = r.short(h, n)
			}
			if !onlyHash {
				text += " " + name
			}
			fmt.Fprintln(g.out, text)
		}
		line(h, name)
		if !deref {
			return nil
		}
		if _, err := r.TagObject(h); err != nil {
			return nil
		}
		to, err := r.follow(h, "", name)
		if err != nil {
			return err
		}
		line(to, name+"^{}")
		return nil
	}
	if exists {
		if len(ops) != 1 {
			return fatalf("--exists requires exactly one reference")
		}
		_, err := r.Reference(plumbing.ReferenceName(ops[0]), false)
		if errors.Is(err, plumbing.ErrReferenceNotFound) {
			return &stop{2, "error: reference does not exist"}
		}
		return err
	}
	if verify {
		if len(ops) == 0 {
			return fatalf("--verify requires a reference")
		}
		for _, name := range ops {
			ref, err := r.Reference(plumbing.ReferenceName(name), true)
			if err != nil || name != "HEAD" && !strings.HasPrefix(name, "refs/") {
				if quiet {
					return &stop{status: 1}
				}
				return fatalf("'%s' - not a valid ref", name)
			}
			if err := show(name, ref.Hash()); err != nil {
				return err
			}
		}
		return nil
	}
	found := false
	if head {
		if ref, err := r.Head(); err == nil {
			found = true
			if err := show("HEAD", ref.Hash()); err != nil {
				return err
			}
		}
	}
	l, err := g.newLister(r)
	if err != nil {
		return err
	}
	rows, err := l.rows(nil, nil)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if (heads || tags) && !(heads && strings.HasPrefix(row.name, "refs/heads/") || tags && strings.HasPrefix(row.name, "refs/tags/")) {
			continue
		}
		in := len(ops) == 0
		for _, p := range ops {
			in = in || row.name == p || strings.HasSuffix(row.name, "/"+p)
		}
		if !in {
			continue
		}
		found = true
		if err := show(row.name, row.hash); err != nil {
			return err
		}
	}
	if !found {
		return &stop{status: 1}
	}
	return nil
}

// updateRef is the command update-ref.
func (g *git) updateRef(args []string) error {
	var del, noDeref, stdin, nul, reflog bool
	var why string
	ops, after, _, err := g.options("update-ref", "set or remove a reference", "REF COMMIT [OLD]", args, ox.Flags().
		Bool("delete", "remove the reference", ox.Short("d"), ox.ShortOnly(), ox.Bind(&del)).
		Bool("no-deref", "change HEAD itself, and not the branch that it names", ox.Bind(&noDeref)).
		String("reason", "accepted: the applet writes no log of the references", ox.Spec("REASON"), ox.Short("m"), ox.ShortOnly(), ox.Bind(&why)).
		Bool("create-reflog", "accepted: the applet writes no log of the references", ox.Bind(&reflog)).
		Bool("null", "not supported", ox.Short("z"), ox.ShortOnly(), ox.Bind(&nul)).
		Bool("stdin", "not supported", ox.Bind(&stdin)))
	if err != nil {
		return err
	}
	ops = append(ops, after...)
	if stdin || nul {
		return fatalf("git of hail has no update-ref --stdin")
	}
	least := 2
	if del {
		least = 1
	}
	if len(ops) < least || len(ops) > least+1 {
		return usagef("wrong number of arguments")
	}
	r, err := g.open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	name := plumbing.ReferenceName(ops[0])
	if name != plumbing.HEAD && !(strings.HasPrefix(ops[0], "refs/") && validName(ops[0])) && !strings.HasSuffix(ops[0], "_HEAD") {
		return fatalf("update_ref failed for ref '%s': refusing to update ref with bad name '%s'", name, name)
	}
	if !noDeref {
		for range 8 {
			ref, err := r.Reference(name, false)
			if err != nil || ref.Type() != plumbing.SymbolicReference {
				break
			}
			name = ref.Target()
		}
	}
	now := plumbing.ZeroHash
	if ref, err := r.Reference(name, true); err == nil {
		now = ref.Hash()
	} else if !errors.Is(err, plumbing.ErrReferenceNotFound) {
		return err
	}
	if len(ops) > least {
		old := plumbing.ZeroHash
		if text := ops[least]; text != "" && strings.Trim(text, "0") != "" {
			if old, err = r.objectOf(text); err != nil {
				return fatalf("%s: not a valid old SHA1", text)
			}
		}
		if old != now {
			if now.IsZero() {
				return fatalf("update_ref failed for ref '%s': cannot lock ref '%s': unable to resolve reference '%s'", ops[0], ops[0], name)
			}
			return fatalf("update_ref failed for ref '%s': cannot lock ref '%s': is at %s but expected %s", ops[0], ops[0], now, old)
		}
	}
	if del {
		if now.IsZero() {
			return nil
		}
		return r.Storer.RemoveReference(name)
	}
	h, err := r.objectOf(ops[1])
	if err != nil {
		return fatalf("%s: not a valid SHA1", ops[1])
	}
	if name.IsBranch() || name == plumbing.HEAD {
		if _, err := r.CommitObject(h); err != nil {
			return fatalf("update_ref failed for ref '%s': trying to write non-commit object %s to branch '%s'", ops[0], h, name)
		}
	}
	if err := r.freeName(name); err != nil {
		return err
	}
	return r.Storer.SetReference(plumbing.NewHashReference(name, h))
}
