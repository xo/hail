package glob

// This file ports the sort of the matches of a pattern by the value of
// GLOBSORT, from sh_sortglob of pathexp.c of bash 5.3.

import (
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/internal/ptrsort"
)

// sortKey is the key of GLOBSORT.
type sortKey int

// The keys.
const (
	sortName sortKey = iota
	sortSize
	sortMtime
	sortAtime
	sortCtime
	sortBlocks
	sortNumeric
	sortNone
)

// sortKeys are the names of the keys.
var sortKeys = map[string]sortKey{
	"name":    sortName,
	"size":    sortSize,
	"mtime":   sortMtime,
	"atime":   sortAtime,
	"ctime":   sortCtime,
	"blocks":  sortBlocks,
	"numeric": sortNumeric,
	"nosort":  sortNone,
}

// parseSort reads the value of GLOBSORT, as setup_globsort of bash does.
// A leading "+" sorts up, and a leading "-" sorts down. An empty key is
// the name, and a key that bash does not know sorts up by name.
func parseSort(v string) (sortKey, bool) {
	v = strings.TrimLeft(v, " \t")
	if v == "" {
		return sortName, false
	}
	reverse := false
	switch v[0] {
	case '+':
		v = v[1:]
	case '-':
		reverse = true
		v = v[1:]
	}
	if v == "" {
		return sortName, reverse
	}
	k, ok := sortKeys[v]
	if !ok {
		return sortName, false
	}
	return k, reverse
}

// fileKeys are the facts of a file that GLOBSORT sorts on. A file that
// cannot be read has a size, times and blocks of -1, as in bash.
type fileKeys struct {
	name         string
	size, blocks int64
	mtime, atime time.Time
	ctime        time.Time
}

// sort sorts the matches as GLOBSORT says. bash compares names with
// strcoll, which is the order of bytes in the C locale and in C.UTF-8.
func (g *globber) sort(names []string) {
	key, reverse := parseSort(g.cfg.Sort)
	nameCmp := func(a, b string) int {
		if reverse {
			return strings.Compare(b, a)
		}
		return strings.Compare(a, b)
	}
	switch key {
	case sortNone:
		return
	case sortName:
		slices.SortFunc(names, nameCmp)
		return
	case sortNumeric:
		slices.SortFunc(names, func(a, b string) int {
			na, aok := allDigits(a)
			nb, bok := allDigits(b)
			switch {
			case aok && bok:
				if reverse {
					return cmpInt(nb, na)
				}
				return cmpInt(na, nb)
			case !aok && !bok:
				return nameCmp(a, b)
			case aok == !reverse:
				return -1
			}
			return 1
		})
		return
	}
	keys := make([]fileKeys, len(names))
	for i, name := range names {
		keys[i] = g.fileKeys(name)
	}
	ptrsort.Func(keys, func(a, b *fileKeys) int {
		var c int
		switch key {
		case sortSize:
			c = cmpInt(a.size, b.size)
		case sortBlocks:
			c = cmpInt(a.blocks, b.blocks)
		case sortMtime:
			c = a.mtime.Compare(b.mtime)
		case sortAtime:
			c = a.atime.Compare(b.atime)
		case sortCtime:
			c = a.ctime.Compare(b.ctime)
		}
		if reverse {
			c = -c
		}
		if c == 0 {
			return nameCmp(a.name, b.name)
		}
		return c
	})
	for i := range keys {
		names[i] = keys[i].name
	}
}

// fileKeys returns the facts of the file name, after symbolic links. The
// file system gives the time of the last change only, so it stands in
// for the time of the last access and of the change of the inode, and
// the size in blocks of 512 bytes stands in for the blocks.
func (g *globber) fileKeys(name string) fileKeys {
	k := fileKeys{name: name, size: -1, blocks: -1}
	fsys, rel, err := g.resolve(name)
	if err != nil {
		return k
	}
	info, err := fs.Stat(fsys, rel)
	if err != nil {
		return k
	}
	k.size = info.Size()
	k.blocks = (info.Size() + 511) / 512
	k.mtime = info.ModTime()
	k.atime, k.ctime = k.mtime, k.mtime
	return k
}

// allDigits returns the number that s holds when s is all digits, as
// all_digits of bash reads it.
func allDigits(s string) (int64, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, _ := strconv.ParseInt(s, 10, 64)
	return n, true
}

// cmpInt compares two numbers.
func cmpInt(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
