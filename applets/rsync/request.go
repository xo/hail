package rsync

import (
	"slices"
	"strings"
)

// request is what a client asks a sender for. The client compares each name of
// the lists with it, because the sender can be hostile (CVE-2022-29154).
type request struct {
	// any is true when the client cannot tell the names, as for "host:dir/".
	any bool
	// tops holds the patterns of the names at the top of the transfer.
	tops []namePattern
	// paths holds those of whole paths, for -R.
	paths [][]namePattern
	deep  bool
	rules *filters
}

// namePattern is a name that the user asks for, which can be a pattern.
type namePattern struct {
	text string
	glob glob
}

func newNamePattern(text string) namePattern { return namePattern{text, compile(text)} }

func (p namePattern) match(name string) bool { return name == p.text || p.glob.match(name) }

// newRequest returns the request for the sources args, or nil when the user
// trusts the sender.
func newRequest(o *options, args []string, rules *filters) *request {
	if o.trustSender || o.oldArgs > 0 {
		return nil
	}
	q := &request{deep: o.recursive > 0 || o.dirs > 0, rules: rules}
	if o.filesFrom != "" {
		// The names are in a file, which can be on the other side.
		q.any = true
	}
	for _, a := range args {
		if o.relative > 0 {
			_, p, ok := cutDot(a)
			if !ok {
				p = a
			}
			var elems []namePattern
			for elem := range strings.SplitSeq(p, "/") {
				if elem != "" && elem != "." {
					elems = append(elems, newNamePattern(elem))
				}
			}
			if len(elems) == 0 {
				q.any = true
			}
			q.paths = append(q.paths, elems)
			continue
		}
		_, base := splitArg(a)
		if base == "." {
			q.any = true
		}
		q.tops = append(q.tops, newNamePattern(base))
	}
	if rules != nil && (len(rules.rules) == 0 || rules.hasMerge()) {
		// The files of rules in the directories are on the other side.
		q.rules = nil
	}
	return q
}

// look ends the run when nobody asked for e.
func (q *request) look(s *session, e *entry) {
	if q == nil {
		return
	}
	p := e.path()
	if !q.any && !q.asked(e, p) {
		failf(exitUnsupported, "ERROR: rejecting unrequested file-list name: %s", s.show(p))
	}
	if q.rules != nil && p != "." && q.excluded(p, e.isDir()) {
		failf(exitUnsupported, "ERROR: rejecting excluded file-list name: %s", s.show(p))
	}
}

func (q *request) excluded(p string, dir bool) bool {
	return q.rules.check(p, dir, false) < 0
}

func (q *request) asked(e *entry, p string) bool {
	elems := strings.Split(inTree(p), "/")
	if p == "." {
		return q.deep
	}
	if len(q.paths) == 0 {
		return (len(elems) == 1 || q.deep) && slices.ContainsFunc(q.tops, func(g namePattern) bool { return g.match(elems[0]) })
	}
	for _, want := range q.paths {
		n := min(len(want), len(elems))
		// A shorter path is a parent, which has to be a directory.
		if len(elems) < len(want) && !e.isDir() || len(elems) > len(want) && !q.deep {
			continue
		}
		ok := true
		for i := range n {
			ok = ok && want[i].match(elems[i])
		}
		if ok {
			return true
		}
	}
	return false
}
