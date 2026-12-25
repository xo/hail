package diff

import (
	"io/fs"
	"path"
	"slices"
	"strings"
)

// dirs compares the directories x and y by the names in them. A missing
// directory, whose fi is nil, is empty. top is true for the operands.
func (d *differ) dirs(x, y *file, top bool) int {
	na, err := d.list(x)
	if err != nil {
		d.inv.Error(err)
		return 2
	}
	nb, err := d.list(y)
	if err != nil {
		d.inv.Error(err)
		return 2
	}
	cmpNames := strings.Compare
	if d.o.ignoreFileCase {
		cmpNames = func(a, b string) int {
			return strings.Compare(strings.ToLower(a), strings.ToLower(b))
		}
	}
	slices.SortFunc(na, cmpNames)
	slices.SortFunc(nb, cmpNames)
	status := 0
	i, j := 0, 0
	for i < len(na) || j < len(nb) {
		if d.ctx.Err() != nil || d.werr != nil || d.fatal {
			return 2
		}
		var a, b string
		switch {
		case j == len(nb) || (i < len(na) && cmpNames(na[i], nb[j]) < 0):
			a = na[i]
			i++
		case i == len(na) || cmpNames(na[i], nb[j]) > 0:
			b = nb[j]
			j++
		default:
			a, b = na[i], nb[j]
			i++
			j++
		}
		name := a
		if name == "" {
			name = b
		}
		if top && d.o.startingFile != "" && cmpNames(name, d.o.startingFile) < 0 {
			continue
		}
		if d.excluded(name) {
			continue
		}
		status = max(status, d.entry(x, y, a, b))
	}
	return status
}

// entry compares the entry a of the directory x with the entry b of the
// directory y. One of the names is "" when the other directory lacks it.
func (d *differ) entry(x, y *file, a, b string) int {
	o := d.o
	switch {
	case b == "" && !o.newFile:
		d.message("Only in %s: %s\n", x.path, a)
		return 1
	case a == "" && !o.newFile && !o.unidirectional:
		d.message("Only in %s: %s\n", y.path, b)
		return 1
	}
	if a == "" {
		a = b
	}
	if b == "" {
		b = a
	}
	fx := &file{name: d.label(0, join(x.name, a)), path: join(x.path, a)}
	fy := &file{name: d.label(1, join(y.name, b)), path: join(y.path, b)}
	status := 0
	for _, f := range []*file{fx, fy} {
		if (f == fx && x.fi == nil) || (f == fy && y.fi == nil) {
			continue
		}
		fi, err := d.stat(f.path, false)
		if err != nil {
			if notExist(err) && (o.newFile || (f == fx && o.unidirectional)) {
				continue
			}
			d.inv.Error(err)
			status = 2
			continue
		}
		f.fi = fi
	}
	if status != 0 {
		return status
	}
	return d.compare(fx, fy, false)
}

// list returns the names in the directory f, or none when it is missing.
func (d *differ) list(f *file) ([]string, error) {
	if f.fi == nil {
		return nil, nil
	}
	fsys, name, err := d.inv.Resolve(f.path)
	if err != nil {
		return nil, err
	}
	ents, err := fs.ReadDir(fsys, name)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: f.path, Err: unwrap(err)}
	}
	names := make([]string, len(ents))
	for i, e := range ents {
		names[i] = e.Name()
	}
	return names, nil
}

// excluded reports whether a pattern of -x or -X matches the name name.
func (d *differ) excluded(name string) bool {
	for _, p := range d.o.exclude {
		if ok, err := path.Match(p, name); err == nil && ok {
			return true
		}
	}
	return false
}
