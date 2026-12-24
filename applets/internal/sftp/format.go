package sftp

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/xo/hail/applets/internal/mode"
)

// LongName holds what a line of ls -l shows about a file beside its [Attr].
type LongName struct {
	// Links is the number of links, or "?" where nobody knows it.
	Links string
	// User and Group are the names of the owner and the group.
	User, Group string
	// Now is the time, which says whether the line shows the year.
	Now time.Time
	// Zone is the time zone.
	Zone *time.Location
	// Human writes the size with a unit, as in 1.5K.
	Human bool
}

// Format returns the line of ls -l for the file name with the attributes a,
// as ls_file of OpenSSH writes it.
func (l *LongName) Format(name string, a *Attr) string {
	const halfYear = 365 * 24 * 60 * 60 / 2
	now, mtime := l.Now.Unix(), int64(a.Mtime)
	layout := "Jan _2  2006"
	if now-halfYear < mtime && now >= mtime {
		layout = "Jan _2 15:04"
	}
	size := strconv.FormatUint(a.Size, 10)
	if l.Human {
		size = Scaled(a.Size)
	}
	return fmt.Sprintf("%s %3s %-8s %-8s %8s %s %s", modeString(a.Perm), l.Links, l.User, l.Group,
		size, time.Unix(mtime, 0).In(l.Zone).Format(layout), name)
}

// modeString returns the mode m as strmode(3) of BSD writes it, with a
// space at the end.
func modeString(m uint32) string {
	c := byte('?')
	switch m & ModeType {
	case ModeRegular:
		c = '-'
	case ModeDir:
		c = 'd'
	case ModeLink:
		c = 'l'
	case ModeChar:
		c = 'c'
	case ModeBlock:
		c = 'b'
	case ModeFIFO:
		c = 'p'
	case ModeSocket:
		c = 's'
	}
	return string(c) + mode.String(m) + " "
}

// Scaled returns the size n with a unit, as fmt_scaled of OpenBSD writes
// it: with one digit after the point below 100.
func Scaled(n uint64) string {
	const units = "BKMGTPE"
	if n > math.MaxInt64 {
		return ""
	}
	i, scale := 0, uint64(1)
	for n/1024 >= scale && i < len(units)-1 {
		i++
		scale *= 1024
	}
	whole := n / scale
	fract := uint64(0)
	if i > 0 {
		fract = n % scale / (scale / 1024)
	}
	fract = (10*fract + 512) / 1024
	if fract >= 10 {
		whole++
		fract = 0
	}
	switch {
	case whole == 0:
		return "0B"
	case i == 0 || whole >= 100:
		if fract >= 5 {
			whole++
		}
		return fmt.Sprintf("%d%c", whole, units[i])
	}
	return fmt.Sprintf("%d.%d%c", whole, fract, units[i])
}
