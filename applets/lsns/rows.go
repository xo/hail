package lsns

import (
	"slices"

	"github.com/xo/hail/applets/internal/smartcols"
)

// row returns the line of n and p with the columns cols, or nil when the
// filter does not take it. After an error, which row keeps in o.filterErr, the
// filter takes nothing.
func (o *options) row(s *system, n *namespace, p *process, cols []int) *smartcols.Row {
	if o.filter != nil {
		if o.filterErr != nil {
			return nil
		}
		ok, err := o.filter.Match(func(id int) string { return o.value(s, n, p, id) })
		if !ok || err != nil {
			o.filterErr = err
			return nil
		}
	}
	r := &smartcols.Row{}
	for _, id := range cols {
		r.Cells = append(r.Cells, o.value(s, n, p, id))
	}
	return r
}

// branch makes the column id show the tree, when cols has it.
func branch(list []smartcols.Column, cols []int, id int) bool {
	for i := range list {
		if cols[i] == id {
			list[i].Branch = true
		}
	}
	return slices.Contains(cols, id)
}

// alignTree puts the column NS at the left, where its tree starts.
func alignTree(list []smartcols.Column, cols []int) {
	for i := range list {
		list[i].Right = list[i].Right && cols[i] != colNS
	}
}

// processRows returns the lines of the processes in n: a tree, or a list with
// -l.
func (o *options) processRows(s *system, n *namespace, list []smartcols.Column, cols []int) []*smartcols.Row {
	inTree := o.tree == processTree && branch(list, cols, colCommand)
	if o.tree != processTree && o.tree != noTree {
		alignTree(list, cols)
	}
	byPID := make(map[int]*process)
	for _, p := range n.procs {
		byPID[p.pid] = p
	}
	var rows []*smartcols.Row
	done := make(map[*process]*smartcols.Row)
	var add func(p *process) *smartcols.Row
	add = func(p *process) *smartcols.Row {
		if r, ok := done[p]; ok {
			return r
		}
		r := o.row(s, n, p, cols)
		done[p] = r
		if up := byPID[p.ppid]; up != nil && up != p && o.tree == processTree {
			if to := add(up); inTree && r != nil && to != nil && !below(r, to) {
				to.Kids = append(to.Kids, r)
				return r
			}
		}
		if r != nil {
			rows = append(rows, r)
		}
		return r
	}
	for _, p := range n.procs {
		add(p)
	}
	return rows
}

// namespaceRows returns the lines of the namespaces that o chooses. In a tree
// by owner or by parent, the namespaces above those are there too. In a tree by
// process, a line is below the last line before it that shows the parent of its
// process.
func (o *options) namespaceRows(s *system, list []smartcols.Column, cols []int) []*smartcols.Row {
	trees := o.tree == parentTree || o.tree == ownerTree
	inTree := trees && branch(list, cols, colNS)
	if inTree {
		alignTree(list, cols)
	}
	byProcess := o.tree == processTree && branch(list, cols, colCommand)
	last := make(map[int]*smartcols.Row)
	var rows []*smartcols.Row
	done := make(map[*namespace]*smartcols.Row)
	var add func(n *namespace) *smartcols.Row
	add = func(n *namespace) *smartcols.Row {
		if r, ok := done[n]; ok {
			return r
		}
		var p *process
		if len(n.procs) > 0 {
			p = n.procs[0]
		}
		r := o.row(s, n, p, cols)
		done[n] = r
		if byProcess && p != nil && r != nil {
			to := last[p.ppid]
			last[p.pid] = r
			if to != nil {
				to.Kids = append(to.Kids, r)
				return r
			}
		}
		if trees {
			up, parent := s.byID[n.owner], s.byID[n.parent]
			if o.tree == parentTree && parent != nil {
				up = parent
			}
			if up != nil && o.chosen(up.kind) {
				to := add(up)
				if inTree && r != nil && to != nil && (o.tree == ownerTree || up == parent) && !below(r, to) {
					to.Kids = append(to.Kids, r)
					return r
				}
			}
		}
		if r != nil {
			rows = append(rows, r)
		}
		return r
	}
	for _, n := range s.list {
		if o.shown(n) {
			add(n)
		}
	}
	return rows
}

// below reports whether the row r is to or is above it. The kernel makes no
// such loop.
func below(to, r *smartcols.Row) bool {
	if to == r {
		return true
	}
	return slices.ContainsFunc(to.Kids, func(k *smartcols.Row) bool { return below(k, r) })
}

// shown reports whether -P and -p choose the namespace n.
func (o *options) shown(n *namespace) bool {
	switch {
	case !o.chosen(n.kind):
		return false
	case o.persistent:
		return len(n.procs) == 0
	case o.pid != 0:
		return slices.ContainsFunc(n.procs, func(p *process) bool { return p.pid == o.pid })
	}
	return true
}
