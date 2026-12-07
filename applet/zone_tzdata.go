package applet

// The database of time zones that comes with Go, so that an applet finds a
// zone on a system without zone files, such as Windows. It adds about 450
// KB to a binary. See builtinZone.
import _ "time/tzdata"
