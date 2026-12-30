package lsfd

import (
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// endKey names what connects the files at two ends.
type endKey struct {
	kind endKind
	id   uint64
}

// endKind is a kind of connection.
type endKind int

const (
	noEnd endKind = iota
	pipeEnd
	queueEnd
	eventEnd
	unixEnd
	// terminalEnd is a terminal of devpts, and emulatorEnd its other side.
	terminalEnd
	emulatorEnd
)

// end returns the key of f, and the key of the files at the other end.
func (g *gatherer) end(f *file) (own, other endKey) {
	same := func(kind endKind, id uint64) (endKey, endKey) {
		k := endKey{kind, id}
		return k, k
	}
	if f.failed != nil || f.fd < 0 {
		return endKey{}, endKey{}
	}
	switch {
	case f.class == classFIFO:
		return same(pipeEnd, f.stat.Ino)
	case g.isQueue(f):
		return same(queueEnd, f.stat.Ino)
	case f.anon() == "eventfd":
		if id, err := strconv.ParseUint(g.anonCell(f, colEventfdID), 10, 64); err == nil {
			return same(eventEnd, id)
		}
	case f.isPtmx():
		if n, err := strconv.ParseUint(f.terminalCell(colPtmxTTYIndex), 10, 32); err == nil {
			return endKey{emulatorEnd, n}, endKey{terminalEnd, n}
		}
	case f.class == classChar:
		dev := newDevice(f.stat.Rdev)
		if dev.major >= ptsMajor && dev.major <= lastPtsMajor {
			// Each of these numbers has 256 terminals of its own on a kernel that
			// uses more than one.
			n := uint64(dev.major-ptsMajor)<<20 | uint64(dev.minor)
			return endKey{terminalEnd, n}, endKey{emulatorEnd, n}
		}
	case f.class == classSocket:
		if s := g.socketOf(f); s != nil && s.Kind == applet.SocketUnix {
			other := endKey{}
			if s.PeerInode != 0 {
				other = endKey{unixEnd, s.PeerInode}
			}
			return endKey{unixEnd, s.Inode}, other
		}
	}
	return endKey{}, endKey{}
}

// endpoints returns the files at the other ends of f, one on each line.
func (g *gatherer) endpoints(f *file) string {
	if g.ends == nil {
		g.ends = make(map[endKey][]*file)
		for _, x := range g.files {
			if own, _ := g.end(x); own.kind != noEnd {
				g.ends[own] = append(g.ends[own], x)
			}
		}
	}
	_, other := g.end(f)
	if other.kind == noEnd {
		return ""
	}
	var list []string
	for _, x := range g.ends[other] {
		if x == f {
			continue
		}
		s := strconv.Itoa(x.pid) + "," + x.Comm + "," + x.use()
		switch other.kind {
		case eventEnd:
		case unixEnd:
			s += g.socketOf(x).access()
		default:
			s += x.access()[:2]
		}
		// A newline would start another end.
		list = append(list, strings.ReplaceAll(s, "\n", "?"))
	}
	return strings.Join(list, "\n")
}
