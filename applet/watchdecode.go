package applet

import (
	"encoding/binary"
	"fmt"
	"unicode/utf16"
)

// This file decodes the events of files as the systems give them. It builds
// on every system, so that the tests run everywhere.

// inotifyHeader is the size of struct inotify_event of linux/inotify.h
// without the name.
const inotifyHeader = 16

// decodeInotify reads the records of inotify in b.
func decodeInotify(b []byte) ([]WatchEvent, error) {
	var events []WatchEvent
	for len(b) > 0 {
		if len(b) < inotifyHeader {
			return events, fmt.Errorf("an event of inotify with %d bytes: %w", len(b), unsupported)
		}
		n := uint64(binary.NativeEndian.Uint32(b[12:]))
		if n > uint64(len(b)-inotifyHeader) {
			return events, fmt.Errorf("an event of inotify with a name of %d bytes: %w", n, unsupported)
		}
		end := inotifyHeader + int(n)
		events = append(events, WatchEvent{
			ID:     int(int32(binary.NativeEndian.Uint32(b))),
			Mask:   WatchMask(binary.NativeEndian.Uint32(b[4:])),
			Cookie: binary.NativeEndian.Uint32(b[8:]),
			Name:   cText(b[inotifyHeader:end]),
		})
		b = b[end:]
	}
	return events, nil
}

// The actions of FILE_NOTIFY_INFORMATION, from winnt.h.
const (
	fileActionAdded = iota + 1
	fileActionRemoved
	fileActionModified
	fileActionRenamedOld
	fileActionRenamedNew
)

// dirChange is one record of FILE_NOTIFY_INFORMATION.
type dirChange struct {
	action uint32
	name   string
}

// decodeDirChanges reads the records of ReadDirectoryChangesW in b. Each
// starts with the offset of the next one, the action, and the size of the name
// in UTF-16.
func decodeDirChanges(b []byte) ([]dirChange, error) {
	var list []dirChange
	for {
		if len(b) < 12 {
			return list, fmt.Errorf("a change of a directory with %d bytes: %w", len(b), unsupported)
		}
		next, size := binary.LittleEndian.Uint32(b), binary.LittleEndian.Uint32(b[8:])
		if uint64(size) > uint64(len(b)-12) {
			return list, fmt.Errorf("a change of a directory with a name of %d bytes: %w", size, unsupported)
		}
		name := make([]uint16, size/2)
		for i := range name {
			name[i] = binary.LittleEndian.Uint16(b[12+2*i:])
		}
		list = append(list, dirChange{action: binary.LittleEndian.Uint32(b[4:]), name: string(utf16.Decode(name))})
		if next == 0 {
			return list, nil
		}
		if next < 12 || uint64(next) > uint64(len(b)) {
			return list, fmt.Errorf("a change of a directory with the next one at %d: %w", next, unsupported)
		}
		b = b[next:]
	}
}
