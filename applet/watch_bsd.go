//go:build netbsd || openbsd || dragonfly

package applet

import (
	"golang.org/x/sys/unix"
)

const (
	// watchOpenFlags opens a file for its events. kqueue of these systems
	// needs a file that hail can read.
	watchOpenFlags = unix.O_RDONLY | unix.O_NONBLOCK
	// watchOpenLink is 0, because these systems open no symbolic link itself.
	watchOpenLink = 0
	// watchMoreKnown holds the events that only FreeBSD tells.
	watchMoreKnown WatchMask = 0
)

// watchMoreNotes returns the notes that only this system has.
func watchMoreNotes(WatchMask) uint32 { return watchTruncate }

// watchMoreEvents returns the events of the notes that only this system has.
func watchMoreEvents(uint32, bool) []WatchMask { return nil }

// statKey returns the key of the file of st.
func statKey(st *unix.Stat_t) fileKey {
	return fileKey{dev: uint64(st.Dev), ino: uint64(st.Ino)}
}
