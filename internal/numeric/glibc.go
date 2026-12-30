package numeric

import (
	"bytes"
	"encoding/binary"
	"io"
	"strings"
)

// The layout of the file of a category of glibc: numbers of 32 bits in the
// order of the bytes of the machine, and strings that end with a zero. The
// first number says which category it is, and the second how many elements it
// has. The offset of each element follows. localedef writes these files.
const (
	numericMagic = 0x20031114
	// The elements of LC_NUMERIC.
	elemPoint     = 0
	elemThousands = 1
	elemGroups    = 2
	elemCodeset   = 5
	numElems      = 6
	// maxElems bounds the elements, for a later glibc with more of them.
	maxElems = 64
)

// byteOrder returns the order of the bytes of a file that starts with the
// number magic.
func byteOrder(data []byte, magic uint32) (binary.ByteOrder, bool) {
	if len(data) < 4 {
		return nil, false
	}
	for _, order := range [...]binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		if order.Uint32(data) == magic {
			return order, true
		}
	}
	return nil, false
}

// parseGlibc reads the category LC_NUMERIC of glibc. It returns the signs and
// the character set of the locale.
func parseGlibc(data []byte) (l Locale, codeset string, ok bool) {
	order, ok := byteOrder(data, numericMagic)
	if !ok || len(data) < 8 {
		return Locale{}, "", false
	}
	n := order.Uint32(data[4:])
	if n < numElems || n > maxElems || len(data) < 8+4*int(n) {
		return Locale{}, "", false
	}
	var elems [numElems]string
	for i := range elems {
		at := order.Uint32(data[8+4*i:])
		if int64(at) >= int64(len(data)) {
			return Locale{}, "", false
		}
		if i != elemPoint && i != elemThousands && i != elemGroups && i != elemCodeset {
			// The others are the signs as numbers of Unicode.
			continue
		}
		s, _, found := strings.Cut(string(data[at:]), "\x00")
		if !found {
			return Locale{}, "", false
		}
		elems[i] = s
	}
	l, ok = newLocale(elems[elemPoint], elems[elemThousands], elems[elemGroups])
	return l, elems[elemCodeset], ok
}

// glibcFind looks for the category category of the locale name. glibc looks in
// the archive first, unless LOCPATH is set, and then in the folders. A name of
// the file locale.alias stands for another one. The first folder that has the
// category must have the character set of the name. For LC_NUMERIC, data is the
// category, or nil when it is broken.
//
// musl has no files of locales and writes a point in every locale, so there
// the locale C is the right answer too.
func (s *System) glibcFind(name, category string) (data []byte, ok bool) {
	if s.path == "" {
		rec, ok := s.locales().record(name)
		if !ok {
			if other := s.alias(name); other != "" {
				rec, ok = s.locales().record(other)
			}
		}
		if ok {
			// The archive has every category of a locale.
			if category == lcNumeric {
				s.useArchive(func(r io.ReaderAt) { data = readCategory(r, s.locales().order, rec) })
			}
			return data, true
		}
	}
	if other := s.alias(name); other != "" {
		name = other
	}
	for _, dir := range s.folders(name) {
		if category != lcNumeric && !s.exists(dir+category) {
			continue
		}
		data, ok := s.read(dir+lcNumeric, maxFile)
		_, codeset, good := parseGlibc(data)
		switch {
		case ok && good:
			// The categories of one folder have one character set.
			return data, codesetFits(name, codeset)
		case category != lcNumeric:
			return nil, true
		}
	}
	return nil, false
}

// glibcNumbers is Numbers for glibc.
func (s *System) glibcNumbers(name string) (Locale, bool) {
	data, ok := s.glibcFind(name, lcNumeric)
	if !ok {
		return Locale{}, false
	}
	l, _, ok := parseGlibc(data)
	return l, ok
}

// codesetFits reports whether the locale name can use a folder whose locale has
// the character set codeset. A name without a character set can use each one.
func codesetFits(name, codeset string) bool {
	_, _, want, _ := explode(name)
	return want == "" || normalize(want) == normalize(codeset)
}

// explode splits the name of a locale of glibc into its parts, such as de_DE,
// UTF-8 and euro of de_DE.UTF-8@euro.
func explode(name string) (lang, territory, codeset, modifier string) {
	name, modifier, _ = strings.Cut(name, "@")
	name, codeset, _ = strings.Cut(name, ".")
	lang, territory, _ = strings.Cut(name, "_")
	return lang, territory, codeset, modifier
}

// normalize returns the name of a character set in the form that glibc gives
// it. This form has only the letters, in lower case, and the digits, with "iso"
// before a name of digits alone. So UTF-8 is utf8.
func normalize(codeset string) string {
	letters := false
	norm := strings.Map(func(r rune) rune {
		switch {
		case r >= 'A' && r <= 'Z':
			letters = true
			return r + 'a' - 'A'
		case r >= 'a' && r <= 'z':
			letters = true
			return r
		case r >= '0' && r <= '9':
			return r
		}
		return -1
	}, codeset)
	if !letters {
		norm = "iso" + norm
	}
	return norm
}

// glibcNames returns the names of the folders that serve the locale name, the
// best one first. glibc leaves out the character set first, then the country,
// and then the modifier.
func glibcNames(name string) []string {
	lang, territory, codeset, modifier := explode(name)
	modifiers, territories, codesets := []string{""}, []string{""}, []string{""}
	if modifier != "" {
		modifiers = []string{"@" + modifier, ""}
	}
	if territory != "" {
		territories = []string{"_" + territory, ""}
	}
	if codeset != "" {
		codesets = []string{"." + codeset, "." + normalize(codeset), ""}
		if codesets[0] == codesets[1] {
			codesets = codesets[1:]
		}
	}
	var names []string
	for _, m := range modifiers {
		for _, t := range territories {
			for _, c := range codesets {
				names = append(names, lang+t+c+m)
			}
		}
	}
	return names
}

// The layout of the file locale-archive. The head holds numbers of 32 bits in
// the order of the bytes of the machine. The entries of the table of names have
// three numbers: a hash of the name, the offset of the name in the file, and the
// offset of the record of the locale, which is 0 in an empty entry. A record has
// one number, and then the offset and the length of each category.
const (
	archiveMagic = 0xde020109
	archiveHead  = 8 * 4
	archiveEntry = 3 * 4
	// archiveNumeric is the place of LC_NUMERIC in a record.
	archiveNumeric = 4 + 1*8
	// maxArchive bounds the parts of the archive that a System reads.
	maxArchive = 1 << 20
)

// archive holds the table of names of the file locale-archive, and the names.
// The zero value is an archive without locales.
type archive struct {
	order          binary.ByteOrder
	entries, names []byte
	// base is the offset of names in the file.
	base int64
}

// locales returns the archive of the system. It reads the names once.
func (s *System) locales() *archive {
	if s.archive == nil {
		s.archive = new(archive)
		s.useArchive(func(r io.ReaderAt) { *s.archive = readArchive(r) })
	}
	return s.archive
}

// useArchive calls f with the open file locale-archive.
func (s *System) useArchive(f func(io.ReaderAt)) {
	file, err := s.open(glibcArchive)
	if err != nil {
		return
	}
	defer file.Close()
	if r, ok := file.(io.ReaderAt); ok {
		f(r)
	}
}

// readArchive reads the names in the archive r. An archive that is broken has
// no names.
func readArchive(r io.ReaderAt) archive {
	head := make([]byte, archiveHead)
	if _, err := r.ReadAt(head, 0); err != nil {
		return archive{}
	}
	order, ok := byteOrder(head, archiveMagic)
	if !ok {
		return archive{}
	}
	field := func(i int) int64 { return int64(order.Uint32(head[4*i:])) }
	hashOff, hashSize := field(2), field(4)
	strOff, strUsed := field(5), field(6)
	if hashSize > maxArchive/archiveEntry || strUsed > maxArchive {
		return archive{}
	}
	a := archive{order: order, base: strOff}
	a.entries = make([]byte, hashSize*archiveEntry)
	if _, err := r.ReadAt(a.entries, hashOff); err != nil {
		return archive{}
	}
	a.names = make([]byte, strUsed)
	if _, err := r.ReadAt(a.names, strOff); err != nil {
		return archive{}
	}
	return a
}

// record returns the offset of the record of the locale name. The archive holds
// each name with its character set in the form of normalize.
func (a *archive) record(name string) (int64, bool) {
	rest, modifier, hasModifier := strings.Cut(name, "@")
	if lang, codeset, ok := strings.Cut(rest, "."); ok && codeset != "" {
		name = lang + "." + normalize(codeset)
		if hasModifier {
			name += "@" + modifier
		}
	}
	key := []byte(name + "\x00")
	for e := a.entries; len(e) >= archiveEntry; e = e[archiveEntry:] {
		rec := int64(a.order.Uint32(e[8:]))
		at := int64(a.order.Uint32(e[4:])) - a.base
		if rec != 0 && at >= 0 && at < int64(len(a.names)) && bytes.HasPrefix(a.names[at:], key) {
			return rec, true
		}
	}
	return 0, false
}

// readCategory reads LC_NUMERIC of the record at rec of the archive r. It
// returns nil for a record that is broken.
func readCategory(r io.ReaderAt, order binary.ByteOrder, rec int64) []byte {
	place := make([]byte, 8)
	if _, err := r.ReadAt(place, rec+archiveNumeric); err != nil {
		return nil
	}
	at, size := order.Uint32(place), order.Uint32(place[4:])
	if size > maxFile {
		return nil
	}
	data := make([]byte, size)
	if _, err := r.ReadAt(data, int64(at)); err != nil {
		return nil
	}
	return data
}
