package applet

import (
	"golang.org/x/sys/unix"
)

const (
	// watchOpenFlags opens a file only for its events, so that the file
	// system can still be unmounted.
	watchOpenFlags = unix.O_EVTONLY
	// watchOpenLink opens a symbolic link itself.
	watchOpenLink = unix.O_SYMLINK
	// watchTruncate is the note of a shorter file, which only OpenBSD has.
	watchTruncate = 0
	// watchMoreKnown holds the events that only FreeBSD tells.
	watchMoreKnown WatchMask = 0
)

// watchMoreNotes returns the notes that only this system has.
func watchMoreNotes(WatchMask) uint32 { return 0 }

// watchMoreEvents returns the events of the notes that only this system has.
func watchMoreEvents(uint32, bool) []WatchMask { return nil }

// statKey returns the key of the file of st.
func statKey(st *unix.Stat_t) fileKey {
	return fileKey{dev: uint64(st.Dev), ino: st.Ino}
}
