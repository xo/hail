package applet

import (
	"golang.org/x/sys/unix"
)

// watchTruncate is the note of a file that got shorter.
const watchTruncate = unix.NOTE_TRUNCATE
