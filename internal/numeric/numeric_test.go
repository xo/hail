package numeric

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func TestLookup(t *testing.T) {
	tests := []struct {
		name string
		want Locale
	}{
		{"de_DE.UTF-8", Locale{Point: ",", Thousands: "."}},
		{"de", Locale{Point: ",", Thousands: "."}},
		{"de_DE.UTF-8@euro", Locale{Point: ",", Thousands: "."}},
		{"de_CH.UTF-8", Locale{Thousands: "\u2019"}},
		{"de_CH.ISO-8859-1", Locale{Thousands: "'"}},
		{"nb_NO.UTF-8", Locale{Point: ",", Thousands: "\u00a0"}},
		{"nb_NO.ISO-8859-1", Locale{Point: ",", Thousands: "\xa0"}},
		{"no_NO.UTF-8", Locale{Point: ",", Thousands: "\u00a0"}},
		{"pt_BR.UTF-8", Locale{Point: ",", Thousands: "."}},
		{"en_US.UTF-8", Locale{Thousands: ","}},
		{"en_IN.UTF-8", Locale{Thousands: ",", Groups: "\x03\x02"}},
		{"C.UTF-8", Locale{}},
		{"xx_XX.UTF-8", Locale{}},
		{"de fr", Locale{}},
		{"", Locale{}},
	}
	for _, tt := range tests {
		if got := lookup(tt.name); got != tt.want {
			t.Errorf("lookup(%q) = %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

func TestSwap(t *testing.T) {
	comma := Locale{Point: ",", Thousands: "."}
	arabic := Locale{Point: "\u066b", Thousands: "\u066c"}
	tests := []struct {
		l                  Locale
		in, swap, accepted string
	}{
		{Locale{}, "1.5", "1.5", "1.5"},
		{Locale{}, "1,5", "1,5", "1,5"},
		{comma, "1.5", "1,5", "1.5"},
		{comma, "1,5", "1.5", "1.5"},
		{comma, "15", "15", "15"},
		{comma, "1.0,1", "1,0.1", "1.0,1"},
		{arabic, "1.5", "1\u066b5", "1.5"},
		{arabic, "1\u066b5", "1.5", "1.5"},
		{arabic, "15", "15", "15"},
	}
	for _, tt := range tests {
		if got := tt.l.Swap(tt.in); got != tt.swap {
			t.Errorf("%+v.Swap(%q) = %q, want %q", tt.l, tt.in, got, tt.swap)
		}
		if got := tt.l.Either(tt.in); got != tt.accepted {
			t.Errorf("%+v.Either(%q) = %q, want %q", tt.l, tt.in, got, tt.accepted)
		}
		for n := range len(tt.swap) + 1 {
			if got, want := tt.l.Offset(tt.in, n), offset(tt.l, tt.in, n); got != want {
				t.Errorf("%+v.Offset(%q, %d) = %d, want %d", tt.l, tt.in, n, got, want)
			}
		}
	}
	if got := comma.Fixed(2.345, 1); got != "2,3" {
		t.Errorf("Fixed gives %q, want 2,3", got)
	}
}

// offset is Offset in another way: the length of the shortest part of s whose
// Swap has n bytes or more.
func offset(l Locale, s string, n int) int {
	for i := range len(s) + 1 {
		if i > 0 && len(l.Point) > 1 && strings.HasSuffix(s[:i], l.Point[:1]) {
			// Half of a sign is not a part of its own.
			continue
		}
		if len(l.Swap(s[:i])) >= n {
			return i
		}
	}
	return len(s)
}

func TestGroup(t *testing.T) {
	tests := []struct {
		l        Locale
		in, want string
	}{
		{Locale{}, "1234567", "1234567"},
		{Locale{Thousands: "."}, "", ""},
		{Locale{Thousands: "."}, "123", "123"},
		{Locale{Thousands: "."}, "1234", "1.234"},
		{Locale{Thousands: "."}, "123456", "123.456"},
		{Locale{Thousands: "\u2019"}, "1234567", "1\u2019234\u2019567"},
		{Locale{Thousands: ",", Groups: "\x03\x02"}, "123456789", "12,34,56,789"},
		{Locale{Thousands: ",", Groups: "\x03\x02"}, "12345678", "1,23,45,678"},
		{Locale{Thousands: ",", Groups: "\x04"}, "123456789", "1,2345,6789"},
		{Locale{Thousands: ",", Groups: "\x03\x7f"}, "123456789", "123456,789"},
		{Locale{Thousands: ",", Groups: "\x7f"}, "123456789", "123456789"},
	}
	for _, tt := range tests {
		if got := tt.l.Group(tt.in); got != tt.want {
			t.Errorf("%+v.Group(%q) = %q, want %q", tt.l, tt.in, got, tt.want)
		}
	}
}

// category returns the file LC_NUMERIC of glibc for the signs.
func category(order binary.AppendByteOrder, point, thousands, groups, codeset string) string {
	elems := []string{point, thousands, groups, "\x01\x02\x03\x04", "\x01\x02\x03\x04", codeset}
	head := order.AppendUint32(nil, numericMagic)
	head = order.AppendUint32(head, uint32(len(elems)))
	body := ""
	for _, e := range elems {
		head = order.AppendUint32(head, uint32(8+4*len(elems)+len(body)))
		body += e + "\x00"
	}
	return string(head) + body
}

// newArchive returns a file locale-archive with the locales, whose values are
// the files LC_NUMERIC.
func newArchive(order binary.ByteOrder, locales map[string]string) string {
	const head = 14 * 4
	slots := 2*len(locales) + 1
	table := make([]byte, slots*archiveEntry)
	names, records := "\x00", ""
	strOff := head + len(table)
	keys := slices.Sorted(maps.Keys(locales))
	size := 1
	for _, name := range keys {
		size += len(name) + 1
	}
	recOff := strOff + size
	for i, name := range keys {
		entry := table[2*i*archiveEntry:]
		order.PutUint32(entry[4:], uint32(strOff+len(names)))
		order.PutUint32(entry[8:], uint32(recOff+len(records)))
		names += name + "\x00"
		rec := make([]byte, 4+13*8)
		order.PutUint32(rec[archiveNumeric:], uint32(recOff+len(records)+len(rec)))
		order.PutUint32(rec[archiveNumeric+4:], uint32(len(locales[name])))
		records += string(rec) + locales[name]
	}
	b := make([]byte, head)
	order.PutUint32(b, archiveMagic) // too large for an int of 32 bits
	for i, v := range []int{1, head, len(locales), slots, strOff, size, size, recOff, len(records), len(records)} {
		order.PutUint32(b[4*(i+1):], uint32(v))
	}
	return string(b) + string(table) + names + records
}

// netbsdGerman is the file LC_NUMERIC of de_DE.UTF-8 of NetBSD 11.1.
const netbsdGerman = "Q3Ryc05VMTAAAAAEAAAAEAAAAAAAAAAoAAAAcAAAAA0AAACgAAAAAgAAAAAAAAAAAAAAfQAAAA0AAACwAAAAAgAAAAIAAAAAAAAAigAAAAcAAADAAAAABAAAAAMAAAAAAAAAkQAAAAgAAADQAAAAAmRlY2ltYWxfcG9pbnR0aG91c2FuZHNfc2VwdmVyc2lvbmdyb3VwaW5nAAAAAAAAACwAAAAAAAAAAAAAAAAAAAAuAAAAAAAAAAAAAAAAAAAAAAAAAQAAAAAAAAAAAAAAAAMAAAAAAAAAAAAAAAAAAAA="

func TestFind(t *testing.T) {
	de := Locale{Point: ",", Thousands: "."}
	us := Locale{Thousands: ","}
	german := category(binary.LittleEndian, ",", ".", "\x03\x03", "UTF-8")
	latin := category(binary.LittleEndian, ",", "\xa0", "\x03\x03", "ISO-8859-1")
	english := category(binary.LittleEndian, ".", ",", "\x03\x03", "UTF-8")
	// folder returns the files of a locale in dir.
	folder := func(dir, numbers string, cats []string) map[string]string {
		m := map[string]string{dir + "/" + lcNumeric: numbers}
		for _, c := range cats {
			m[dir+"/"+c] = "x"
		}
		return m
	}
	all := folder("/usr/lib/locale/de_DE.utf8", german, categories[:])
	old := folder("/usr/lib/locale/de_DE", latin, categories[:])
	bsd := folder("/usr/share/locale/de_DE.UTF-8", ",\n.\n3\n", categories[:posixCategories])
	maps.Copy(bsd, folder("/usr/share/locale/ar_SA.UTF-8", "\u066b\n\u066c\n3\n", categories[:posixCategories]))
	maps.Copy(bsd, folder("/usr/share/locale/hi_IN.UTF-8", ".\n,\n3;2\n", categories[:posixCategories]))
	maps.Copy(bsd, folder("/usr/share/locale/pl_PL.UTF-8", ",\n\n3\n", categories[:posixCategories]))
	maps.Copy(bsd, folder("/usr/share/locale/xx_XX.UTF-8", ",\n.\n3", categories[:posixCategories]))
	maps.Copy(bsd, folder("/usr/share/locale/yy_YY.UTF-8", ",\n", categories[:posixCategories]))
	maps.Copy(bsd, folder("/usr/share/locale/zz_ZZ.UTF-8", "\x1b[2J\n.\n3\n", categories[:posixCategories]))
	database, err := base64.StdEncoding.DecodeString(netbsdGerman)
	if err != nil {
		t.Fatal(err)
	}
	netbsd := folder("/usr/share/locale/de_DE.UTF-8", string(database), categories[:netbsdCategories])
	locales := map[string]string{"en_US.utf8": english, "de_DE.utf8": german, "de_DE.iso88591": latin, "german": latin, "de_DE@euro": latin}
	packed := map[string]string{glibcArchive: newArchive(binary.LittleEndian, locales)}
	big := map[string]string{glibcArchive: newArchive(binary.BigEndian, map[string]string{
		"de_DE.utf8": category(binary.BigEndian, ",", ".", "\x03\x03", "UTF-8"),
	})}
	alias := map[string]string{glibcAlias: "# a comment\nGerman  de_DE.ISO-8859-1\nother de_DE.UTF-8\nup ../x\n"}
	aliasFolder := maps.Clone(old)
	maps.Copy(aliasFolder, alias)
	aliasPacked := maps.Clone(packed)
	maps.Copy(aliasPacked, alias)
	oldLocale := Locale{Point: ",", Thousands: "\xa0"}
	cut := packed[glibcArchive]
	broken := func(data string) map[string]string { return map[string]string{glibcArchive: data} }
	none := map[string]string{}
	tests := []struct {
		name  string
		goos  string
		files map[string]string
		env   string
		want  Locale
	}{
		{"LANG", "linux", all, "LANG=de_DE.UTF-8", de},
		{"LC_ALL", "linux", all, "LC_ALL=de_DE.UTF-8", de},
		{"another form of the codeset", "linux", all, "LANG=de_DE.utf-8", de},
		{"another codeset", "linux", all, "LANG=de_DE.ISO-8859-1", Locale{}},
		{"a folder without the codeset", "linux", old, "LANG=de_DE.ISO-8859-1", oldLocale},
		{"a folder of another codeset", "linux", old, "LANG=de_DE.UTF-8", Locale{}},
		{"no codeset", "linux", old, "LANG=de_DE", oldLocale},
		{"no such locale", "linux", none, "LANG=de_DE.UTF-8", Locale{}},
		{"the archive", "linux", packed, "LANG=de_DE.UTF-8", de},
		{"a point in the archive", "linux", packed, "LANG=en_US.UTF-8", us},
		{"a modifier in the archive", "linux", packed, "LANG=de_DE@euro", oldLocale},
		{"another modifier in the archive", "linux", packed, "LANG=de_DE.UTF-8@euro", Locale{}},
		{"a codeset in the archive", "linux", packed, "LANG=de_DE.iso88591", oldLocale},
		{"an alias in the archive", "linux", packed, "LANG=german", oldLocale},
		{"an alias for the archive", "linux", aliasPacked, "LANG=other", de},
		{"an alias for a folder", "linux", aliasFolder, "LANG=german", oldLocale},
		{"an alias out of the folder", "linux", aliasFolder, "LANG=up", Locale{}},
		{"the archive of the other order of bytes", "linux", big, "LANG=de_DE.UTF-8", de},
		{"a part of a name in the archive", "linux", packed, "LANG=de_DE.UTF", Locale{}},
		{"an archive that is cut in its names", "linux", broken(cut[:80]), "LANG=de_DE.UTF-8", Locale{}},
		{"an archive that is cut in its records", "linux", broken(cut[:len(cut)-600]), "LANG=de_DE.UTF-8", Locale{}},
		{"an archive of another kind", "linux", broken(strings.Repeat("\xff", 400)), "LANG=de_DE.UTF-8", Locale{}},
		{"an archive with sizes that are too large", "linux", broken(cut[:16] + strings.Repeat("\xff", 400)), "LANG=de_DE.UTF-8", Locale{}},
		{"a broken category", "linux", folder("/usr/lib/locale/de_DE.utf8", german[:20], categories[:]), "LANG=de_DE.UTF-8", Locale{}},
		{"LC_NUMERIC over LANG", "linux", all, "LC_NUMERIC=de_DE.UTF-8 LANG=C.UTF-8", de},
		{"LC_ALL over LC_NUMERIC", "linux", all, "LC_ALL=C LC_NUMERIC=de_DE.UTF-8", Locale{}},
		{"an empty LC_ALL", "linux", all, "LC_ALL= LC_NUMERIC=de_DE.UTF-8", de},
		{"only the numbers", "linux", folder("/usr/lib/locale/de_DE.utf8", german, nil), "LC_NUMERIC=de_DE.UTF-8", de},
		{"LC_ALL with only the numbers", "linux", folder("/usr/lib/locale/de_DE.utf8", german, nil), "LC_ALL=de_DE.UTF-8", Locale{}},
		{"another category is missing", "linux", all, "LANG=de_DE.UTF-8 LC_TIME=fr_FR.UTF-8", Locale{}},
		{"another category is C", "linux", all, "LANG=de_DE.UTF-8 LC_TIME=C", de},
		{"LOCPATH", "linux", folder("/l/de_DE.UTF-8", german, nil), "LC_NUMERIC=de_DE.UTF-8 LOCPATH=/x::/l/", de},
		{"LOCPATH before the folder of the system", "linux", all, "LANG=de_DE.UTF-8 LOCPATH=/l", de},
		{"LOCPATH hides the archive", "linux", packed, "LANG=de_DE.UTF-8 LOCPATH=/l", Locale{}},
		{"a modifier", "linux", all, "LANG=de_DE.UTF-8@euro", de},
		{"a path", "linux", all, "LANG=de/../de_DE.UTF-8", Locale{}},
		{"a long name", "linux", all, "LANG=de_DE." + strings.Repeat("x", maxName), Locale{}},
		{"macOS", "darwin", bsd, "LANG=de_DE.UTF-8", de},
		{"macOS with a sign of two bytes", "darwin", bsd, "LANG=ar_SA.UTF-8", Locale{Point: "\u066b", Thousands: "\u066c"}},
		{"macOS with groups of two digits", "darwin", bsd, "LANG=hi_IN.UTF-8", Locale{Thousands: ",", Groups: "\x03\x02"}},
		{"macOS without a sign of the thousands", "darwin", bsd, "LANG=pl_PL.UTF-8", Locale{Point: ","}},
		{"macOS with a file that is cut", "darwin", bsd, "LANG=xx_XX.UTF-8", Locale{}},
		{"macOS with a file of one line", "darwin", bsd, "LANG=yy_YY.UTF-8", Locale{}},
		{"macOS with a control character", "darwin", bsd, "LANG=zz_ZZ.UTF-8", Locale{}},
		{"macOS without the locale", "darwin", bsd, "LANG=de_AT.UTF-8", Locale{}},
		{"macOS with another form of the codeset", "darwin", bsd, "LANG=de_DE.utf8", Locale{}},
		{"FreeBSD", "freebsd", bsd, "LANG=de_DE.UTF-8", de},
		{"NetBSD", "netbsd", netbsd, "LANG=de_DE.UTF-8", de},
		{"an old NetBSD", "netbsd", bsd, "LANG=de_DE.UTF-8", de},
		{"OpenBSD", "openbsd", bsd, "LANG=de_DE.UTF-8", Locale{}},
		{"Windows", "windows", none, "LANG=de_DE.UTF-8", de},
		{"Windows with another category", "windows", none, "LANG=de_DE.UTF-8 LC_TIME=xx", de},
		{"WebAssembly", "js", all, "LANG=de_DE.UTF-8", Locale{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := find(tt.goos, getter(tt.env), opener(tt.files)); got != tt.want {
				t.Errorf("find(%s, %s) = %+v, want %+v", tt.goos, tt.env, got, tt.want)
			}
		})
	}
}

// opener returns a function that opens the files, whose keys are absolute paths.
func opener(files map[string]string) Opener {
	fsys := fstest.MapFS{}
	for name, data := range files {
		fsys[strings.TrimPrefix(name, "/")] = &fstest.MapFile{Data: []byte(data)}
	}
	return func(p string) (fs.File, error) { return fsys.Open(strings.TrimPrefix(p, "/")) }
}

// TestFindOpensNothing checks that a program in the locale C pays nothing for
// this package.
func TestFindOpensNothing(t *testing.T) {
	for _, env := range []string{"", "LANG=C", "LANG=C.UTF-8", "LC_ALL=POSIX LANG=de_DE.UTF-8", "LC_NUMERIC=C LANG=de_DE.UTF-8"} {
		open := func(p string) (fs.File, error) {
			t.Errorf("%s: find opened %s", env, p)
			return nil, fs.ErrNotExist
		}
		if got := find("linux", getter(env), open); got != (Locale{}) {
			t.Errorf("%s: find gives %+v", env, got)
		}
	}
}

// getter returns a function that reads env, words of the form NAME=value.
func getter(env string) func(string) string {
	vars := make(map[string]string)
	for _, word := range strings.Fields(env) {
		name, value, _ := strings.Cut(word, "=")
		vars[name] = value
	}
	return func(name string) string { return vars[name] }
}

// FuzzArchive reads files of the system that are broken. Each one must give a
// locale whose signs can stand in a number, and no panic.
func FuzzArchive(f *testing.F) {
	for _, order := range []interface {
		binary.ByteOrder
		binary.AppendByteOrder
	}{binary.LittleEndian, binary.BigEndian} {
		data := category(order, ",", "\u202f", "\x03\x02", "UTF-8")
		f.Add([]byte(newArchive(order, map[string]string{"de_DE.utf8": data, "en_US.utf8": data})))
		f.Add([]byte(data))
	}
	database, err := base64.StdEncoding.DecodeString(netbsdGerman)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(database)
	f.Add([]byte(",\n.\n3;2;-1\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		a := readArchive(bytes.NewReader(data))
		var got []Locale
		if rec, ok := a.record("de_DE.UTF-8"); ok {
			l, _, _ := parseGlibc(readCategory(bytes.NewReader(data), a.order, rec))
			got = append(got, l)
		}
		l, _, _ := parseGlibc(data)
		got = append(got, l)
		l, _ = parseNetBSD(data)
		got = append(got, l)
		l, _ = parseText(data)
		got = append(got, l)
		for _, l := range got {
			if !isSign(l.Point) || !isSign(l.Thousands) || strings.Trim(l.Group("1234567890"), "0123456789") != "" && l.Thousands == "" {
				t.Errorf("got the locale %+v", l)
			}
			if n := strings.Count(l.Group("1234567890"), ""); n < 11 {
				t.Errorf("%+v loses digits", l)
			}
		}
	})
}
