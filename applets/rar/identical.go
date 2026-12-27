package rar

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"io"
	"slices"

	"github.com/xo/hail/vfs"
	"github.com/xo/magic/compress/rar"
)

// twin is a file that can have the same data as another one.
type twin struct {
	f *found
	// step is the place of the file in the new archive.
	step int
	// sum is the hash of the start and the end of the file, and then that of
	// all its data.
	sum [sha256.Size]byte
	bad bool
}

// findIdentical makes references of the files whose data an earlier file
// of the archive has, for -oi1 and -oi2.
func (u *updater) findIdentical() error {
	var list []*twin
	for i := range u.steps {
		s := &u.steps[i]
		if s.file != nil && s.link == rar.LinkNone && u.p.isTwin(s.file) && s.file.info.Size() > 0 {
			list = append(list, &twin{f: s.file, step: i})
		}
	}
	groups, err := u.p.identical(list)
	if err != nil {
		return err
	}
	for _, g := range groups {
		first := slices.MinFunc(g, func(a, b *twin) int { return a.step - b.step })
		for _, t := range g {
			if t != first {
				s := &u.steps[t.step]
				s.same, s.link = first.f.name, rar.LinkCopy
				u.total -= t.f.info.Size()
			}
		}
	}
	return nil
}

// listIdentical runs a, u, f and m with -oi3 or -oi4: it lists the files with
// the same data, and makes no archive.
func (u *updater) listIdentical(files []found) error {
	var list []*twin
	for i := range files {
		if u.p.isTwin(&files[i]) {
			list = append(list, &twin{f: &files[i]})
		}
	}
	_, err := u.p.identical(list)
	return err
}

// isTwin reports whether -oi takes the file f.
func (p *program) isTwin(f *found) bool {
	return f.info != nil && f.info.Mode().IsRegular() && f.info.Size() >= p.o.identicalMin
}

// identical returns the groups of files in list with the same data, and writes
// the messages of -oi. The groups are in the order of their sizes, and the
// files of a group in that of their names.
func (p *program) identical(list []*twin) ([][]*twin, error) {
	mode := p.o.identical
	names := mode == identicalNames
	if !names {
		p.say("\nSearching for identical files")
	}
	if len(list) == 0 {
		if !names {
			p.say("\n")
		}
		return nil, nil
	}
	last := int64(-1)
	percent := func(n int64) {
		if n == last || names || p.o.noPercent {
			return
		}
		if last < 0 {
			p.say("      ")
		}
		last = n
		p.percent(n)
	}
	size := func(t *twin) int64 { return t.f.info.Size() }
	order := func(a, b *twin) int {
		return cmp.Or(cmp.Compare(size(a), size(b)), slices.Compare(a.sum[:], b.sum[:]), cmp.Compare(a.f.path, b.f.path))
	}
	// The first half reads only the start and the end of the files that have
	// the size of another one, and the second half all of the files that still
	// look the same.
	slices.SortFunc(list, order)
	var same []*twin
	total := int64(0)
	for i, t := range list {
		if (i == 0 || size(list[i-1]) != size(t)) && (i == len(list)-1 || size(list[i+1]) != size(t)) {
			continue
		}
		percent(int64(i) * 50 / int64(len(list)))
		if err := p.hashFile(t, true); err != nil {
			return nil, err
		}
		if !t.bad {
			same = append(same, t)
		}
	}
	for _, g := range groupsOf(same, order) {
		total += int64(len(g)) * size(g[0])
	}
	var groups [][]*twin
	done := int64(0)
	for _, g := range groupsOf(same, order) {
		if done == 0 {
			percent(50)
		}
		for _, t := range g {
			if err := p.hashFile(t, false); err != nil {
				return nil, err
			}
			done += size(t)
			percent(50 + done*50/max(total, 1))
		}
		groups = append(groups, groupsOf(slices.DeleteFunc(g, func(t *twin) bool { return t.bad }), order)...)
	}
	percent(100)
	slices.SortFunc(groups, func(a, b []*twin) int {
		return cmp.Or(cmp.Compare(size(a[0]), size(b[0])), cmp.Compare(a[0].f.path, b[0].f.path))
	})
	p.writeIdentical(groups)
	return groups, nil
}

// writeIdentical writes the lists of -oi2, -oi3 and -oi4, and the number of
// the copies.
func (p *program) writeIdentical(groups [][]*twin) {
	count := 0
	for _, g := range groups {
		count += len(g) - 1
		switch p.o.identical {
		case identicalShow, identicalList:
			p.say("\n")
			for _, t := range g {
				p.say("\n%12d  %s", t.f.info.Size(), shown(t.f.path))
			}
		case identicalNames:
			for _, t := range g[1:] {
				if !p.o.quiet {
					fmt.Fprintln(p.out, shown(t.f.path))
				}
			}
		}
	}
	switch p.o.identical {
	case identicalNames:
	case identicalList:
		p.say("\n\n%d found.\n", count)
	default:
		p.say("   %d found.\n", count)
	}
}

// groupsOf sorts list, and returns the runs of more than one file with the
// same size and hash.
func groupsOf(list []*twin, order func(a, b *twin) int) [][]*twin {
	slices.SortFunc(list, order)
	var groups [][]*twin
	for i := 0; i < len(list); {
		k := i + 1
		for k < len(list) && list[k].f.info.Size() == list[i].f.info.Size() && list[k].sum == list[i].sum {
			k++
		}
		if k-i > 1 {
			groups = append(groups, slices.Clone(list[i:k]))
		}
		i = k
	}
	return groups
}

// endSize is how much of the start and of the end of a file the first look
// reads.
const endSize = 4 << 10

// hashFile sets the hash of the data of t, or with ends only that of its start
// and its end. It marks a file that it cannot read, and returns an error only
// when the program must end.
func (p *program) hashFile(t *twin, ends bool) error {
	f, err := p.inv.Open(t.f.path)
	if err != nil {
		t.bad = true
		return p.ctx.Err()
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if n := t.f.info.Size(); ends && n > 2*endSize {
		_, err = io.CopyN(h, f, endSize)
		if err == nil {
			_, err = copyEnd(h, f, n-endSize)
		}
	} else {
		_, err = io.Copy(h, &contextReader{p, f})
	}
	t.bad = err != nil
	t.sum = [sha256.Size]byte(h.Sum(nil))
	return p.ctx.Err()
}

// copyEnd copies the end of f from the offset off to w. A file that cannot
// read at an offset adds nothing.
func copyEnd(w io.Writer, f vfs.File, off int64) (int64, error) {
	r, ok := f.(io.ReaderAt)
	if !ok {
		return 0, nil
	}
	return io.Copy(w, io.NewSectionReader(r, off, endSize))
}
