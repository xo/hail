package applet

import (
	"golang.org/x/sys/unix"
)

const (
	// watchOpenFlags opens a file for its events.
	watchOpenFlags = unix.O_RDONLY | unix.O_NONBLOCK
	// watchOpenLink is 0, because hail opens no symbolic link itself.
	watchOpenLink = 0
	// watchTruncate is the note of a shorter file, which only OpenBSD has.
	watchTruncate = 0
	// watchMoreKnown holds the events that FreeBSD tells and the other
	// systems with kqueue do not.
	watchMoreKnown = WatchAccess | WatchOpen | WatchCloseWrite | WatchCloseNoWrite
)

// watchMore holds the notes that only FreeBSD has, with their events, in the
// order in which a program makes them.
var watchMore = [...]struct {
	mask WatchMask
	note uint32
}{
	{WatchOpen, unix.NOTE_OPEN},
	{WatchAccess, unix.NOTE_READ},
	{WatchCloseWrite, unix.NOTE_CLOSE_WRITE},
	{WatchCloseNoWrite, unix.NOTE_CLOSE},
}

// watchMoreNotes returns the notes that only FreeBSD has, as mask asks for
// them.
func watchMoreNotes(mask WatchMask) uint32 {
	var notes uint32
	for _, m := range watchMore {
		if mask&m.mask != 0 {
			notes |= m.note
		}
	}
	return notes
}

// watchMoreEvents returns the events of the notes that only FreeBSD has: an
// open with before, and else those that come after a write.
func watchMoreEvents(notes uint32, before bool) []WatchMask {
	var events []WatchMask
	for _, m := range watchMore {
		if notes&m.note != 0 && (m.mask == WatchOpen) == before {
			events = append(events, m.mask)
		}
	}
	return events
}

// statKey returns the key of the file of st.
func statKey(st *unix.Stat_t) fileKey {
	return fileKey{dev: st.Dev, ino: st.Ino}
}
