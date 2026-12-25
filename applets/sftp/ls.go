package sftp

import (
	"cmp"
	"errors"
	"fmt"
	"strconv"
	"strings"

	proto "github.com/xo/hail/applets/internal/sftp"
	"github.com/xo/hail/internal/ptrsort"
)

// listing is how ls shows and sorts files.
type listing struct {
	long, short, numeric, human, all, reverse bool
	// sort is 'n' for the name, 't' for the time, 'S' for the size, and 0
	// for the order of the server.
	sort byte
}

// item is a file that ls shows.
type item struct {
	// name is the name that ls shows, and key the one that it sorts by.
	name, key string
	// line is the line of ls -l that the server gives, or "".
	line string
	attr *proto.Attr
}

// listingOf reads the flags of ls. A later flag wins over an earlier one.
func listingOf(flags string) listing {
	l := listing{sort: 'n'}
	for _, f := range flags {
		switch f {
		case '1':
			l.short, l.long, l.numeric, l.human = true, false, false, false
		case 'S', 't':
			l.sort = byte(f)
		case 'a':
			l.all = true
		case 'f':
			l.sort = 0
		case 'h':
			l.human = true
		case 'l':
			l.short, l.long = false, true
		case 'n':
			l.short, l.long, l.numeric = false, true, true
		case 'r':
			l.reverse = true
		}
	}
	return l
}

// strip takes the directory dir from the start of the path p.
func strip(p, dir string) string {
	rest, ok := strings.CutPrefix(p, dir)
	if dir == "" || !ok {
		return p
	}
	if !strings.HasSuffix(dir, "/") {
		rest = strings.TrimPrefix(rest, "/")
	}
	return rest
}

// ls runs ls.
func (s *client) ls(c command) bool {
	l := listingOf(c.flags)
	if c.path1 == nil {
		// OpenSSH drops the error of this form
		s.lsDir(s.pwd, s.pwd, l)
		return true
	}
	dir := ""
	if !strings.HasPrefix(*c.path1, "/") {
		dir = s.pwd
	}
	pat := s.pattern(*c.path1)
	matches, err := s.conn.Glob(pat, proto.GlobMark|proto.GlobNoCheck|proto.GlobBrace|proto.GlobNoSort)
	n := matched(matches)
	switch {
	case errors.Is(err, proto.ErrGlobSpace):
		return s.errorf("Can't ls: Too many matches for \"%s\"", pat)
	case err != nil || n == 0:
		return s.errorf("Can't ls: \"%s\" not found", pat)
	case n == 1 && matches[0].Attr != nil && matches[0].Attr.IsDir():
		return s.lsDir(matches[0].Path, dir, l)
	}
	longest := 0
	items := make([]item, 0, len(matches))
	for _, m := range matches {
		longest = max(longest, len(m.Path))
		items = append(items, item{name: strip(m.Path, dir), key: m.Path, attr: m.Attr})
	}
	s.show(items, longest, l)
	return true
}

// lsDir lists the directory p, without the directory dir in the names.
func (s *client) lsDir(p, dir string, l listing) bool {
	ents, err := s.conn.ReadDir(p)
	if err != nil {
		return false
	}
	longest := 0
	items := make([]item, 0, len(ents))
	for i := range ents {
		e := &ents[i]
		if strings.HasPrefix(e.Name, ".") && !l.all {
			continue
		}
		longest = max(longest, len(e.Name))
		it := item{name: strip(proto.Join(p, e.Name), dir), key: e.Name, attr: &e.Attr}
		if !l.numeric && !l.human && !s.conn.CanNameIDs() {
			it.line = e.Long
		}
		items = append(items, it)
	}
	s.show(items, longest+len(strip(p, dir)), l)
	return true
}

// show prints items, whose longest name has longest bytes.
func (s *client) show(items []item, longest int, l listing) {
	columns, width := 1, 0
	if !l.short {
		total := s.columns(0)
		columns = max(total/(longest+2), 1)
		width = total / columns
	}
	if l.sort != 0 {
		ptrsort.StableFunc(items, func(a, b *item) int {
			n := 0
			switch {
			case a.attr == nil || b.attr == nil:
				// a file without attributes comes last
				if (a.attr == nil) == (b.attr == nil) {
					return 0
				}
				if n = -1; a.attr == nil {
					n = 1
				}
			case l.sort == 'n':
				n = strings.Compare(a.key, b.key)
			case l.sort == 't':
				n = cmp.Compare(b.attr.Mtime, a.attr.Mtime)
			default:
				n = cmp.Compare(b.attr.Size, a.attr.Size)
			}
			if l.reverse {
				n = -n
			}
			return n
		})
	}
	s.nameIDs(items)
	if s.dead() {
		return
	}
	if l.long {
		for _, it := range items {
			switch {
			case s.dead():
				return
			case it.line != "":
				s.out.Printf("%s\n", it.line)
			case it.attr == nil:
				s.errorf("no stat information for %s", it.name)
			default:
				s.out.Printf("%s\n", s.longName(it, l))
			}
		}
		return
	}
	var row strings.Builder
	n := 0
	for _, it := range items {
		fmt.Fprintf(&row, "%s%s", it.name, strings.Repeat(" ", max(width-len(it.name), 0)))
		if n++; n == columns {
			s.out.Printf("%s\n", row.String())
			row.Reset()
			n = 0
		}
	}
	if n > 0 {
		s.out.Printf("%s\n", row.String())
	}
}

// longName returns the line of ls -l for the file it.
func (s *client) longName(it item, l listing) string {
	name := func(id uint32, names map[uint32]string) string {
		if n := names[id]; n != "" && !l.numeric {
			return n
		}
		return strconv.FormatUint(uint64(id), 10)
	}
	long := proto.LongName{
		Links: "?", User: name(it.attr.UID, s.users), Group: name(it.attr.GID, s.groups),
		Now: s.inv.Now(), Zone: s.inv.Zone(), Human: l.human,
	}
	return long.Format(it.name, it.attr)
}

// maxIDs is the most users or groups that one request asks for.
const maxIDs = 8192

// nameIDs asks the server for the names of the owners of items that it did
// not name yet.
func (s *client) nameIDs(items []item) {
	if !s.conn.CanNameIDs() {
		return
	}
	var uids, gids []uint32
	seenU, seenG := map[uint32]bool{}, map[uint32]bool{}
	add := func(ids *[]uint32, seen map[uint32]bool, names map[uint32]string, id uint32) {
		if names[id] == "" && !seen[id] && len(*ids) < maxIDs {
			seen[id] = true
			*ids = append(*ids, id)
		}
	}
	for _, it := range items {
		if it.attr != nil {
			add(&uids, seenU, s.users, it.attr.UID)
			add(&gids, seenG, s.groups, it.attr.GID)
		}
	}
	if len(uids)+len(gids) == 0 {
		return
	}
	users, groups, err := s.conn.NameIDs(uids, gids)
	if err != nil {
		return
	}
	for i, id := range uids {
		s.users[id] = users[i]
	}
	for i, id := range gids {
		s.groups[id] = groups[i]
	}
}

// df runs df for the path p.
func (s *client) df(p string, human, inodes bool) bool {
	st, err := s.conn.Statvfs(p)
	if err != nil {
		return false
	}
	percent := func(all, free uint64) string {
		if all == 0 {
			return "ERR"
		}
		return fmt.Sprintf("%3d%%", 100*(all-free)/all)
	}
	used := st.Blocks - st.Bfree
	switch {
	case inodes:
		s.print("     Inodes        Used       Avail      (root)    %%Capacity\n")
		s.print("%11d %11d %11d %11d         %s\n", st.Files, st.Files-st.Ffree, st.Favail, st.Ffree, percent(st.Files, st.Ffree))
	case human:
		scaled := func(n uint64) string {
			if t := proto.Scaled(n * st.Frsize); t != "" {
				return t
			}
			return "error"
		}
		s.print("    Size     Used    Avail   (root)    %%Capacity\n")
		s.print("%7sB %7sB %7sB %7sB         %s\n", scaled(st.Blocks), scaled(used), scaled(st.Bavail), scaled(st.Bfree), percent(st.Blocks, st.Bfree))
	default:
		s.print("        Size         Used        Avail       (root)    %%Capacity\n")
		s.print("%12d %12d %12d %12d         %s\n", st.Frsize*st.Blocks/1024, st.Frsize*used/1024,
			st.Frsize*st.Bavail/1024, st.Frsize*st.Bfree/1024, percent(st.Blocks, st.Bfree))
	}
	return true
}
