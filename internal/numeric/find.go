package numeric

import (
	"bytes"
	"encoding/binary"
	"io"
	"io/fs"
	"runtime"
	"slices"
	"strings"
)

// Opener opens the file at path to read it. Only LOCPATH gives a path that is
// not absolute.
type Opener func(path string) (fs.File, error)

// lcNumeric is the category of the signs in a number, and the name of its
// variable and of its file.
const lcNumeric = "LC_NUMERIC"

// The other categories of a locale. A program of C sets all of them at its
// start with setlocale(LC_ALL, ""), and one name that the system does not have
// makes the call fail. The program then stays in the locale C.
var categories = [...]string{
	"LC_CTYPE", "LC_MESSAGES", "LC_MONETARY", "LC_TIME", "LC_COLLATE",
	// These are categories of glibc only.
	"LC_ADDRESS", "LC_IDENTIFICATION", "LC_MEASUREMENT", "LC_NAME", "LC_PAPER", "LC_TELEPHONE",
}

const (
	// posixCategories is the number of the categories that every system has.
	posixCategories = 5
	// netbsdCategories is their number on NetBSD, which has no files for
	// LC_COLLATE and takes each name there.
	netbsdCategories = 4
)

// Categories returns the names of the variables of the categories other than
// LC_NUMERIC.
func Categories() []string { return categories[:] }

// Find returns the signs of the locale that LC_ALL, LC_NUMERIC and LANG name,
// in this order, where get gives the value of a variable, or "". It is the
// locale C when setlocale(LC_ALL, "") of the system fails.
//
// Find opens no file for the locales C, POSIX and C.UTF-8.
func Find(get func(string) string, open Opener) Locale {
	return find(runtime.GOOS, get, open)
}

// find is Find for the system goos.
func find(goos string, get func(string) string, open Opener) Locale {
	if IsC(first(get("LC_ALL"), get(lcNumeric), get("LANG"))) {
		return Locale{}
	}
	l, _ := newSystem(goos, get("LOCPATH"), open).Environment(get)
	return l
}

// first returns the first value that is not empty, or "".
func first(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// IsC reports whether name is the locale C, which every system has. C.UTF-8
// writes numbers as C does.
func IsC(name string) bool {
	lang, _ := split(name)
	return lang == "" || lang == "C" || lang == "POSIX"
}

// The places of the locales of a system.
const (
	// glibcDir is the folder of glibc. Its file locale-archive can hold many
	// locales, and a locale can also have a folder.
	glibcDir     = "/usr/lib/locale"
	glibcArchive = glibcDir + "/locale-archive"
	// glibcAlias holds other names for locales, such as german.
	glibcAlias = "/usr/share/locale/locale.alias"
	// bsdDir is the folder of macOS, FreeBSD, NetBSD and DragonFly BSD.
	bsdDir = "/usr/share/locale"
)

const (
	// maxName is the length of the longest name of a locale that a System
	// looks for.
	maxName = 128
	// maxFile bounds the file LC_NUMERIC, which has less than 100 bytes in
	// every locale of glibc, macOS and BSD.
	maxFile = 4 << 10
	// maxAlias bounds the file locale.alias.
	maxAlias = 64 << 10
)

// System reads the locales of the system. It keeps what it read of the archive
// of glibc, and is for one question or for a few at one time.
type System struct {
	goos string
	open Opener
	// path is the value of LOCPATH, which only glibc reads.
	path string
	// archive is the file locale-archive, once read.
	archive *archive
}

// NewSystem returns the locales of this system. locpath is the value of the
// variable LOCPATH.
func NewSystem(locpath string, open Opener) *System {
	return newSystem(runtime.GOOS, locpath, open)
}

// newSystem is NewSystem for the system goos.
func newSystem(goos, locpath string, open Opener) *System {
	return &System{goos: goos, path: locpath, open: open}
}

// Environment returns the signs of the locale that the variables choose, as
// setlocale(LC_ALL, "") does. It is false when the system lacks the locale of a
// category.
func (s *System) Environment(get func(string) string) (Locale, bool) {
	if all := get("LC_ALL"); all != "" {
		return s.All(all)
	}
	lang := get("LANG")
	name := first(get(lcNumeric), lang)
	l, ok := s.Numbers(name)
	if !ok {
		return Locale{}, false
	}
	for _, c := range s.others() {
		if v := first(get(c), lang); !s.has(v, c) {
			return Locale{}, false
		}
	}
	return l, true
}

// All returns the signs of the locale name, as setlocale(LC_ALL, name) does. It
// is false when the system does not have every category of the locale.
func (s *System) All(name string) (Locale, bool) {
	l, ok := s.Numbers(name)
	if !ok {
		return Locale{}, false
	}
	for _, c := range s.others() {
		if !s.has(name, c) {
			return Locale{}, false
		}
	}
	return l, true
}

// Numbers returns the signs of the locale name, as setlocale(LC_NUMERIC, name)
// does. It is false when the system does not have the locale, or when its file
// is broken.
func (s *System) Numbers(name string) (Locale, bool) {
	if IsC(name) {
		return Locale{}, true
	}
	if !valid(name) {
		return Locale{}, false
	}
	switch s.goos {
	case "linux":
		return s.glibcNumbers(name)
	case "darwin", "freebsd", "netbsd", "dragonfly":
		data, ok := s.read(bsdDir+"/"+name+"/"+lcNumeric, maxFile)
		if !ok {
			return Locale{}, false
		}
		if s.goos == "netbsd" && bytes.HasPrefix(data, []byte(netbsdMagic)) {
			return parseNetBSD(data)
		}
		return parseText(data)
	case "openbsd", "js", "wasip1":
		// The C library of OpenBSD writes numbers as in C in every locale, and
		// WebAssembly has no locales.
		return Locale{}, true
	}
	// The bash of MSYS2 and of Git asks Windows, which has the locales of every
	// language.
	return lookup(name), true
}

// others returns the categories other than LC_NUMERIC that the system has in
// files.
func (s *System) others() []string {
	switch s.goos {
	case "linux":
		return categories[:]
	case "darwin", "freebsd", "dragonfly":
		return categories[:posixCategories]
	case "netbsd":
		return categories[:netbsdCategories]
	}
	return nil
}

// has reports whether the system has the category category of the locale name.
func (s *System) has(name, category string) bool {
	if IsC(name) {
		return true
	}
	if !valid(name) {
		return false
	}
	if s.goos != "linux" {
		return s.exists(bsdDir + "/" + name + "/" + category)
	}
	_, ok := s.glibcFind(name, category)
	return ok
}

// valid reports whether name can be the name of a locale. It is a part of a
// path.
func valid(name string) bool {
	return len(name) <= maxName && name[0] != '.' && strings.IndexByte(name, '/') < 0 && strings.IndexByte(name, 0) < 0
}

// exists reports whether the file or the folder path is there and can be read.
func (s *System) exists(path string) bool {
	f, err := s.open(path)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

// read returns the bytes of the file path. It is false when the file cannot be
// read, or has more than limit bytes.
func (s *System) read(path string, limit int64) ([]byte, bool) {
	f, err := s.open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	return data, err == nil && int64(len(data)) <= limit
}

// parseText reads the file LC_NUMERIC of macOS, FreeBSD and an old NetBSD. It
// has a line for the decimal sign, one for the sign of the thousands, and one
// for the groups, such as 3 or 3;2.
func parseText(data []byte) (Locale, bool) {
	lines := strings.Split(string(data), "\n")
	// Each line ends with a newline, so an empty element follows the last one.
	if len(lines) < 4 || lines[len(lines)-1] != "" {
		return Locale{}, false
	}
	return newLocale(first(lines[0], "."), lines[1], textGroups(lines[2]))
}

// textGroups returns the sizes of the groups in s, one for each byte. It is ""
// for no groups.
func textGroups(s string) string {
	var groups []byte
	for _, word := range strings.Split(s, ";") {
		switch {
		case word == "":
			continue
		case word == "-1":
			groups = append(groups, noGroup)
			continue
		}
		n := 0
		for _, c := range []byte(word) {
			if c < '0' || c > '9' || n > noGroup {
				return ""
			}
			n = n*10 + int(c-'0')
		}
		groups = append(groups, byte(min(n, noGroup)))
	}
	return string(groups)
}

// The layout of the file LC_NUMERIC of NetBSD, a small database. A head follows
// the magic, with the number of the entries and the offset of the first one.
// Each entry has the hash of its key, the offset of the next entry with that
// hash, and the offset and the length of the key and of the value. Every number
// has 32 bits, with the highest byte first.
const (
	netbsdMagic = "CtrsNU10"
	netbsdHead  = len(netbsdMagic) + 2*4
	netbsdEntry = 6 * 4
)

// parseNetBSD reads the file LC_NUMERIC of NetBSD.
func parseNetBSD(data []byte) (Locale, bool) {
	if len(data) < netbsdHead {
		return Locale{}, false
	}
	field := func(at int) uint32 { return binary.BigEndian.Uint32(data[at:]) }
	// part returns the bytes whose offset and length are at the offset at.
	part := func(at int) (string, bool) {
		off, size := int64(field(at)), int64(field(at+4))
		if off+size > int64(len(data)) {
			return "", false
		}
		return string(data[off : off+size]), true
	}
	n, first := int64(field(len(netbsdMagic))), int64(field(len(netbsdMagic)+4))
	if n > maxElems || first+n*int64(netbsdEntry) > int64(len(data)) {
		return Locale{}, false
	}
	values := make(map[string]string)
	for i := range int(n) {
		at := int(first) + i*netbsdEntry
		key, ok := part(at + 8)
		if !ok {
			return Locale{}, false
		}
		value, ok := part(at + 16)
		if !ok {
			return Locale{}, false
		}
		// A value is a string of C.
		values[key], _, _ = strings.Cut(value, "\x00")
	}
	return newLocale(values["decimal_point"], values["thousands_sep"], values["grouping"])
}

// maxSign bounds the length of a sign. The longest one is a space of 3 bytes.
const maxSign = 8

// newLocale returns the locale of the signs in a file of the system. It is
// false when a sign cannot be one. groups is "" for no groups.
func newLocale(point, thousands, groups string) (Locale, bool) {
	if point == "" || !isSign(point) || !isSign(thousands) {
		return Locale{}, false
	}
	l := Locale{Point: point, Thousands: thousands}
	if point == "." {
		l.Point = ""
	}
	if thousands == "" {
		return l, true
	}
	switch {
	case groups == "" || groups[0] == 0 || groups[0] >= noGroup:
		l.Groups = string(rune(noGroup))
	case strings.Trim(groups, "\x03") != "":
		l.Groups = groups
	}
	return l, true
}

// isSign reports whether s can stand in a number as a sign. A digit cannot, and
// a control character must not reach a terminal.
func isSign(s string) bool {
	if len(s) > maxSign {
		return false
	}
	for i := range len(s) {
		if c := s[i]; c < ' ' || c == 0x7f || c >= '0' && c <= '9' {
			return false
		}
		if s[i] == 0xc2 && i+1 < len(s) && s[i+1] < 0xa0 {
			// A control character of C1 in UTF-8.
			return false
		}
	}
	return true
}

// alias returns the name that the file locale.alias of glibc gives for the
// locale name, or "".
func (s *System) alias(name string) string {
	data, ok := s.read(glibcAlias, maxAlias)
	if !ok {
		return ""
	}
	for line := range strings.Lines(string(data)) {
		words := strings.Fields(line)
		if len(words) >= 2 && words[0][0] != '#' && strings.EqualFold(words[0], name) && valid(words[1]) {
			return words[1]
		}
	}
	return ""
}

// folders returns the folders in which glibc looks for the locale name, in
// order. With LOCPATH, its folders come first.
func (s *System) folders(name string) []string {
	dirs := slices.DeleteFunc(strings.Split(s.path, ":"), func(dir string) bool { return dir == "" })
	dirs = append(dirs, glibcDir)
	var list []string
	for _, n := range glibcNames(name) {
		for _, dir := range dirs {
			list = append(list, strings.TrimRight(dir, "/")+"/"+n+"/")
		}
	}
	return list
}
