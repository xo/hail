package gettext

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"path"
	"runtime"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/iconv"
)

const (
	// maxCatalog is the size of the largest catalog that the applets read.
	maxCatalog = 64 << 20
	// maxLanguages is how many languages of LANGUAGE count.
	maxLanguages = 64
	// magic is the number at the start of a catalog.
	magic = 0x950412de
	// headerSize is the size of the part of the header that the applets
	// read.
	headerSize = 20
)

// catalog is a file with translations.
type catalog struct {
	data  []byte
	order binary.ByteOrder
	// count is the number of messages. ids and texts are the offsets of the
	// tables of the messages and of their translations.
	count, ids, texts uint32
	charset           string
	plural            plural
}

// parseCatalog reads the header of the catalog data.
func parseCatalog(data []byte) (*catalog, bool) {
	c := &catalog{data: data}
	if len(data) < headerSize {
		return nil, false
	}
	switch uint32(magic) {
	case binary.LittleEndian.Uint32(data):
		c.order = binary.LittleEndian
	case binary.BigEndian.Uint32(data):
		c.order = binary.BigEndian
	default:
		return nil, false
	}
	// The upper half of the revision is 0 or 1 in every catalog that a
	// program can read.
	if c.order.Uint32(data[4:])>>16 > 1 {
		return nil, false
	}
	c.count, c.ids, c.texts = c.order.Uint32(data[8:]), c.order.Uint32(data[12:]), c.order.Uint32(data[16:])
	for _, table := range []uint32{c.ids, c.texts} {
		if uint64(table)+8*uint64(c.count) > uint64(len(data)) {
			return nil, false
		}
	}
	header, _ := c.lookup("")
	info := string(header)
	if _, s, ok := strings.Cut(info, "charset="); ok {
		c.charset = s
		if i := strings.IndexAny(s, " \t\n\x00"); i >= 0 {
			c.charset = s[:i]
		}
	}
	c.plural = parsePluralForms(info)
	return c, true
}

// entry returns the string i of the table at the offset table.
func (c *catalog) entry(table, i uint32) ([]byte, bool) {
	at := uint64(table) + 8*uint64(i)
	size, start := uint64(c.order.Uint32(c.data[at:])), uint64(c.order.Uint32(c.data[at+4:]))
	if start+size > uint64(len(c.data)) {
		return nil, false
	}
	return c.data[start : start+size], true
}

// lookup returns the translation of the message id. A message with a plural
// has the plural after a NUL, and its translation has all forms with a NUL
// between them.
//
// The search reads each message, and not only those that a search in a sorted
// table reads, so it also finds a message in a table that is not in order.
func (c *catalog) lookup(id string) ([]byte, bool) {
	for i := range c.count {
		s, ok := c.entry(c.ids, i)
		if !ok || len(s) < len(id) || string(s[:len(id)]) != id || len(s) > len(id) && s[len(id)] != 0 {
			continue
		}
		return c.entry(c.texts, i)
	}
	return nil, false
}

// catalogs finds the messages of one command line.
type catalogs struct {
	ctx context.Context
	inv *applet.Invocation
	// msgContext is the context of each message.
	msgContext string
	isUTF8     bool
	// files holds the names of the files that can have the catalogs, one
	// list for each language.
	files [][]string
	// open holds the catalogs of the languages that c read. A catalog that
	// is not there is nil.
	open []*catalog
}

// newCatalogs returns the catalogs for the environment of inv.
func newCatalogs(ctx context.Context, inv *applet.Invocation, o *options) *catalogs {
	c := &catalogs{ctx: ctx, inv: inv, msgContext: o.msgContext, isUTF8: inv.LocaleUTF8(applet.LCCtype)}
	if o.domain == "" {
		return c
	}
	roots := localeDirs(runtime.GOOS)
	if dir := inv.Env.Get("TEXTDOMAINDIR"); dir != "" {
		roots = []string{dir}
	}
	for _, language := range languages(inv.Locale(applet.LCMessages), inv.Env.Get("LANGUAGE")) {
		var files []string
		for _, root := range roots {
			for _, name := range variants(language) {
				files = append(files, path.Join(root, name, applet.LCMessages, o.domain+".mo"))
			}
		}
		c.files = append(c.files, files)
	}
	return c
}

// find returns the translation of the message id. With plural, it returns the
// form for the number n, and without it the first form.
func (c *catalogs) find(id string, n uint64, plural bool) (string, bool) {
	if c.msgContext != "" {
		id = c.msgContext + "\x04" + id
	}
	for i := range c.files {
		if i == len(c.open) {
			c.open = append(c.open, c.read(c.files[i]))
		}
		cat := c.open[i]
		if cat == nil {
			continue
		}
		text, ok := cat.lookup(id)
		if !ok {
			continue
		}
		forms := strings.Split(string(text), "\x00")
		form := forms[0]
		if plural {
			if k := cat.plural.index(n); k < uint64(len(forms)) {
				form = forms[k]
			}
		}
		// GNU does not convert a text without a character set, and gives no
		// translation when it cannot convert one.
		if cat.charset == "" || c.isUTF8 && (strings.EqualFold(cat.charset, "UTF-8") || strings.EqualFold(cat.charset, "UTF8")) {
			return form, true
		}
		if b, ok := iconv.Text([]byte(form), cat.charset, c.isUTF8); ok {
			return string(b), true
		}
	}
	return "", false
}

// read reads the first catalog of files that is there.
func (c *catalogs) read(files []string) *catalog {
	for _, name := range files {
		if c.ctx.Err() != nil {
			return nil
		}
		data, err := c.readFile(name)
		if err != nil {
			continue
		}
		if cat, ok := parseCatalog(data); ok {
			return cat
		}
	}
	return nil
}

// errNotCatalog is the error for a file that cannot be a catalog.
var errNotCatalog = errors.New("not a catalog")

// readFile reads the file name, which has to be a regular file, so that the
// read has an end.
func (c *catalogs) readFile(name string) ([]byte, error) {
	fi, err := c.inv.Stat(name)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxCatalog {
		return nil, errNotCatalog
	}
	f, err := c.inv.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxCatalog))
}

// languages returns the names of the languages to try, the best first. locale
// is the locale of the messages, and list is the value of LANGUAGE, which
// counts only when the locale is not C.
func languages(locale, list string) []string {
	if isC(locale) {
		return nil
	}
	if list == "" {
		list = locale
	}
	var names []string
	for name := range strings.SplitSeq(list, ":") {
		switch {
		case name == "" || strings.ContainsAny(name, `/\`):
			// A name cannot leave the folder of the catalogs.
			continue
		case name == "C" || name == "POSIX" || len(names) == maxLanguages:
			return names
		}
		names = append(names, name)
	}
	return names
}

// isC reports whether the locale has no translations.
func isC(locale string) bool {
	return locale == "" || locale == "C" || locale == "POSIX" || strings.HasPrefix(locale, "C.")
}

// variants returns the names of the folders for the language name, such as
// de_AT.UTF-8@euro, the most exact first.
func variants(name string) []string {
	name, modifier, _ := strings.Cut(name, "@")
	name, charset, _ := strings.Cut(name, ".")
	language, _, hasTerritory := strings.Cut(name, "_")
	names := []string{name}
	if hasTerritory {
		names = append(names, language)
	}
	charsets := []string{""}
	if charset != "" {
		charsets = []string{"." + charset}
		if s := normalize(charset); s != charset {
			charsets = append(charsets, "."+s)
		}
		charsets = append(charsets, "")
	}
	modifiers := []string{""}
	if modifier != "" {
		modifiers = []string{"@" + modifier, ""}
	}
	var list []string
	for _, m := range modifiers {
		for _, n := range names {
			for _, c := range charsets {
				list = append(list, n+c+m)
			}
		}
	}
	return list
}

// normalize returns the name of a character set with only its small letters
// and digits, and with iso before a name of only digits.
func normalize(charset string) string {
	letters := false
	s := strings.Map(func(r rune) rune {
		switch {
		case r >= '0' && r <= '9':
			return r
		case r >= 'A' && r <= 'Z':
			r += 'a' - 'A'
			fallthrough
		case r >= 'a' && r <= 'z':
			letters = true
			return r
		}
		return -1
	}, charset)
	if !letters {
		return "iso" + s
	}
	return s
}

// localeDirs returns the folders of the system goos that hold the catalogs.
// Windows has no such folder.
func localeDirs(goos string) []string {
	switch goos {
	case "windows":
		return nil
	case "darwin":
		return []string{"/usr/share/locale", "/usr/local/share/locale", "/opt/homebrew/share/locale", "/opt/local/share/locale"}
	case "freebsd", "netbsd", "openbsd", "dragonfly":
		return []string{"/usr/share/locale", "/usr/local/share/locale", "/usr/pkg/share/locale"}
	}
	return []string{"/usr/share/locale"}
}
