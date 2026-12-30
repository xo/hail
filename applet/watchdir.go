package applet

import (
	"maps"
	"slices"
)

// This file finds what happened in a directory from two lists of its entries,
// for the systems whose kqueue says only that a directory changed.

// fileKey names a file of the system.
type fileKey struct {
	dev, ino uint64
}

// dirEntry is an entry of a directory.
type dirEntry struct {
	key fileKey
	dir bool
	// renamed is true when the system said that the file of the entry got
	// another name.
	renamed bool
}

// dirLists holds a watched directory before and after a change.
type dirLists struct {
	id       int
	old, now map[string]dirEntry
}

// dirPlace is a name in one of the directories.
type dirPlace struct {
	list int
	name string
}

// diffDirs returns the events between the lists of the directories. An entry
// that is gone from one place and is in a new one moved there. An entry that
// is gone and has another name in no directory was deleted, unless the system
// said that it was renamed. moved gets each move. cookie holds the last cookie
// and grows with each move.
func diffDirs(lists []dirLists, cookie *uint32, moved func(from, to dirPlace)) []WatchEvent {
	gone := map[fileKey][]dirPlace{}
	came := func(l dirLists, name string) bool {
		o, ok := l.old[name]
		return !ok || o.key != l.now[name].key
	}
	left := func(l dirLists, name string) bool {
		n, ok := l.now[name]
		return !ok || n.key != l.old[name].key
	}
	for i, l := range lists {
		for _, name := range slices.Sorted(maps.Keys(l.old)) {
			if left(l, name) {
				k := l.old[name].key
				gone[k] = append(gone[k], dirPlace{i, name})
			}
		}
	}
	// from holds where each new entry was, and done the old entries that need
	// no event of their own: those that moved, and those whose name an entry
	// that moved took.
	from, done := map[dirPlace]dirPlace{}, map[dirPlace]bool{}
	for i, l := range lists {
		for _, name := range slices.Sorted(maps.Keys(l.now)) {
			if !came(l, name) {
				continue
			}
			if old := gone[l.now[name].key]; len(old) > 0 {
				to := dirPlace{i, name}
				from[to] = old[0]
				gone[l.now[name].key] = old[1:]
				done[old[0]], done[to] = true, true
				moved(old[0], to)
			}
		}
	}
	event := func(id int, mask WatchMask, name string, e dirEntry, c uint32) WatchEvent {
		if e.dir {
			mask |= WatchIsDir
		}
		return WatchEvent{ID: id, Mask: mask, Name: name, Cookie: c}
	}
	next := func() uint32 {
		*cookie++
		if *cookie == 0 {
			*cookie = 1
		}
		return *cookie
	}
	var events []WatchEvent
	for i, l := range lists {
		for _, name := range slices.Sorted(maps.Keys(l.old)) {
			e := l.old[name]
			switch {
			case !left(l, name) || done[dirPlace{i, name}]:
			case e.renamed:
				events = append(events, event(l.id, WatchMovedFrom, name, e, next()))
			default:
				events = append(events, event(l.id, WatchDelete, name, e, 0))
			}
		}
	}
	for i, l := range lists {
		for _, name := range slices.Sorted(maps.Keys(l.now)) {
			if !came(l, name) {
				continue
			}
			e := l.now[name]
			f, ok := from[dirPlace{i, name}]
			if !ok {
				events = append(events, event(l.id, WatchCreate, name, e, 0))
				continue
			}
			c := next()
			events = append(events,
				event(lists[f.list].id, WatchMovedFrom, f.name, e, c),
				event(l.id, WatchMovedTo, name, e, c))
		}
	}
	return events
}
