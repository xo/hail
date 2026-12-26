package applet

import (
	"encoding/binary"
	"time"
)

// Logins reads the log of the logins of a system that has no file of them
// that a program can read, for last. The other systems keep a file, such as
// /var/log/wtmp.
type Logins interface {
	// EachLogin calls yield for each entry of the log, from the newest to
	// the oldest, until yield returns false. The strings of an entry can
	// hold control characters.
	EachLogin(yield func(Login) bool) error
}

// LoginKind says what an entry of the log of logins records.
type LoginKind int

// The kinds of a [Login].
const (
	// LoginOther is an entry that records nothing of these.
	LoginOther LoginKind = iota
	// LoginStart and LoginEnd are a login and its end.
	LoginStart
	LoginEnd
	// LoginBoot and LoginShutdown are a boot and a shutdown of the system.
	LoginBoot
	LoginShutdown
	// LoginOldTime and LoginNewTime are the times before and after a change
	// of the clock.
	LoginOldTime
	LoginNewTime
)

// Login is one entry of the log of logins.
type Login struct {
	Kind LoginKind
	// User is the name of the user, Line that of the terminal without
	// /dev/, and Host that of the host of a login over the network.
	User, Line, Host string
	PID              int
	Time             time.Time
}

// utmpxSize is the size of struct utmpx of macOS on a system of 64 bits.
const utmpxSize = 640

// decodeUtmpx returns the entry of the structure utmpx b of macOS.
func decodeUtmpx(b *[utmpxSize]byte) Login {
	le := binary.LittleEndian
	l := Login{
		User: cText(b[0:256]),
		Line: cText(b[260:292]),
		PID:  int(int32(le.Uint32(b[292:]))),
		Time: time.Unix(int64(le.Uint64(b[304:])), int64(int32(le.Uint32(b[312:])))*1000),
		Host: cText(b[320:576]),
	}
	switch le.Uint16(b[296:]) {
	case 2:
		l.Kind = LoginBoot
	case 3:
		l.Kind = LoginOldTime
	case 4:
		l.Kind = LoginNewTime
	case 7:
		l.Kind = LoginStart
	case 8:
		l.Kind = LoginEnd
	case 11:
		l.Kind = LoginShutdown
	}
	return l
}
