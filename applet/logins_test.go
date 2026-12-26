package applet

import (
	"encoding/binary"
	"errors"
	"runtime"
	"testing"
	"time"
)

// utmpx returns the structure utmpx of macOS of a login.
func utmpx(typ uint16, user, line, host string, pid int32, sec int64, usec uint32) *[utmpxSize]byte {
	b := new([utmpxSize]byte)
	copy(b[0:], user)
	copy(b[256:], "s000")
	copy(b[260:], line)
	le := binary.LittleEndian
	le.PutUint32(b[292:], uint32(pid))
	le.PutUint16(b[296:], typ)
	le.PutUint64(b[304:], uint64(sec))
	le.PutUint32(b[312:], usec)
	copy(b[320:], host)
	return b
}

func TestDecodeUtmpx(t *testing.T) {
	for typ, kind := range map[uint16]LoginKind{0: LoginOther, 2: LoginBoot, 3: LoginOldTime, 4: LoginNewTime, 7: LoginStart, 8: LoginEnd, 9: LoginOther, 11: LoginShutdown} {
		got := decodeUtmpx(utmpx(typ, "ann", "ttys000", "192.0.2.7", 77, 1797000000, 5))
		want := Login{Kind: kind, User: "ann", Line: "ttys000", Host: "192.0.2.7", PID: 77, Time: time.Unix(1797000000, 5000)}
		if got != want {
			t.Errorf("type %d = %+v, want %+v", typ, got, want)
		}
	}
	// A string can fill its field, with no NUL.
	full := new([utmpxSize]byte)
	for i := range full {
		full[i] = 'x'
	}
	if got := decodeUtmpx(full); len(got.User) != 256 || len(got.Line) != 32 || len(got.Host) != 256 {
		t.Errorf("full fields give %d, %d and %d bytes", len(got.User), len(got.Line), len(got.Host))
	}
}

// TestSystemLogins reads the log of the system. macOS records each boot, so
// its log is not empty, and the entries go back in time.
func TestSystemLogins(t *testing.T) {
	var n, boots int
	var last time.Time
	err := SystemHost().Logins.EachLogin(func(l Login) bool {
		if n > 0 && l.Time.After(last.Add(24*time.Hour)) {
			t.Errorf("entry %d is of %v, after %v", n, l.Time, last)
		}
		last = l.Time
		if l.Kind == LoginBoot {
			boots++
		}
		n++
		return n < 10000
	})
	if runtime.GOOS != "darwin" {
		if !errors.Is(err, errors.ErrUnsupported) || n != 0 {
			t.Errorf("%d entries, error %v", n, err)
		}
		return
	}
	if err != nil || boots == 0 {
		t.Errorf("%d entries, %d boots, error %v", n, boots, err)
	}
	t.Logf("%d entries, %d boots, the oldest of %v", n, boots, last)
}
