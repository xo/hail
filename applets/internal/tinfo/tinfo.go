// Package tinfo finds and reads the terminfo entry of a terminal for the
// applets, such as tput, clear, less and nano. It searches the databases that
// ncurses searches, through the environment and the file system of the
// invocation, and decodes an entry with github.com/xo/terminfo. FreeBSD and
// NetBSD have a database that is one text file, which it reads next (W314). A
// terminal that no database of the system holds comes from the list in hail
// (W325).
package tinfo

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/internal/terminals"
	"github.com/xo/hail/vfs"
	"github.com/xo/terminfo"
)

// Builtin is the place that Find gives for an entry of the list in hail. No
// file has this name.
const Builtin = "$HAIL"

// quickdump is the place that Find gives for an entry that the variable
// TERMINFO holds itself, as ncurses names it.
const quickdump = "$TERMINFO"

// defaultDir is the database that an empty name in TERMINFO_DIRS stands for.
const defaultDir = "/usr/share/terminfo"

// maxEntry is the largest size of an entry, as MAX_ENTRY_SIZE in ncurses.
const maxEntry = 32768

// maxSource is the largest size of a database that is one text file. That of
// NetBSD has 1.2 MB.
const maxSource = 4 << 20

// maxName is the largest size of the name of a terminal, as MAX_NAME_SIZE in
// ncurses.
const maxName = 512

// ErrUnknown is the error of a terminal that has no entry.
var ErrUnknown = errors.New("unknown terminal type")

// Term returns the name of the terminal of the invocation: the variable TERM,
// or "" when it is not set. Windows does not set TERM, and its console reads
// the sequences of xterm-256color, so this is the name there (D115).
func Term(inv *applet.Invocation) string {
	return termName(inv.Env.Get("TERM"), runtime.GOOS)
}

// termName returns the name of the terminal on system, where TERM is value.
func termName(value, system string) string {
	if value == "" && system == "windows" {
		return "xterm-256color"
	}
	return value
}

// dirs returns the databases to search, in the order of ncurses. A database
// is a folder, or an entry that TERMINFO holds itself. FreeBSD and OpenBSD
// build ncurses with the folders of their packages too.
func dirs(inv *applet.Invocation, system string) []string {
	var list []string
	if v := inv.Env.Get("TERMINFO"); v != "" {
		list = append(list, trimFormatting(v))
	}
	if home := inv.Env.Get("HOME"); home != "" {
		list = append(list, path.Join(home, ".terminfo"))
	}
	if v := inv.Env.Get("TERMINFO_DIRS"); v != "" {
		sep := ":"
		if runtime.GOOS == "windows" {
			sep = ";"
		}
		for dir := range strings.SplitSeq(v, sep) {
			if dir = trimFormatting(dir); dir == "" {
				dir = defaultDir
			}
			list = append(list, dir)
		}
	}
	list = append(list, "/etc/terminfo", "/lib/terminfo", defaultDir)
	switch system {
	case "freebsd":
		list = append(list, "/usr/local/share/terminfo", "/usr/local/share/site-terminfo")
	case "openbsd":
		list = append(list, "/usr/local/share/terminfo")
	}
	return list
}

// Sources returns the databases of the system that are one text file, each
// once: the termcap file of FreeBSD, or the terminfo file of NetBSD. Beside
// each one, the system has the same entries in a form that hail does not read,
// termcap.db and terminfo.cdb.
func Sources(inv *applet.Invocation) []string { return sources(inv, runtime.GOOS) }

// sources is Sources on system.
func sources(inv *applet.Invocation, system string) []string {
	var files []string
	switch system {
	case "freebsd":
		// The first name is a link to the second one, until a user changes it.
		files = []string{"/etc/termcap", "/usr/share/misc/termcap"}
	case "netbsd":
		files = []string{"/usr/share/misc/terminfo"}
	}
	var list []string
	var seen []fs.FileInfo
	for _, file := range files {
		fi, err := inv.Stat(file)
		if err != nil || !fi.Mode().IsRegular() ||
			slices.ContainsFunc(seen, func(o fs.FileInfo) bool { return vfs.SameFile(fi, o) }) {
			continue
		}
		list, seen = append(list, file), append(seen, fi)
	}
	return list
}

// ReadText reads the whole text file of a database. It fails for a file that is
// too large to be one.
func ReadText(inv *applet.Invocation, file string) ([]byte, error) {
	f, err := inv.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf, err := ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", file, err)
	}
	return buf, nil
}

// ReadAll reads the whole text of a database from r, as [ReadText] does.
func ReadAll(r io.Reader) ([]byte, error) {
	buf, err := io.ReadAll(io.LimitReader(r, maxSource+1))
	if err != nil {
		return nil, err //nolint:wrapcheck // the caller names the file
	}
	if len(buf) > maxSource {
		return nil, terminfo.ErrInvalidFileSize
	}
	return buf, nil
}

// readSource reads the entry of the terminal name from the text file of a
// database. It fails with ErrUnknown when the file does not hold the name.
func readSource(inv *applet.Invocation, file, name string) (*terminfo.Terminfo, error) {
	buf, err := ReadText(inv, file)
	switch {
	case err != nil:
		return nil, err
	case !bytes.Contains(buf, []byte(name)):
		// This look is much faster than the search for the entries.
		return nil, ErrUnknown
	}
	ti, err := terminfo.DecodeSource(buf, name)
	if err != nil {
		return nil, fmt.Errorf("decoding %s: %w", file, err)
	}
	return ti, nil
}

// trimFormatting removes the tabs and the ends of lines from the name of a
// database, as ncurses does, so that a script can wrap a long entry.
func trimFormatting(s string) string {
	if !strings.ContainsAny(s, "\n\t") {
		return s
	}
	return strings.NewReplacer("\\\n", "", "\n", "", "\t", "").Replace(s)
}

// IsQuickdump reports whether the database dir is an entry that TERMINFO
// holds itself, and not a folder.
func IsQuickdump(dir string) bool {
	return strings.HasPrefix(dir, "b64:") || strings.HasPrefix(dir, "hex:")
}

// decodeQuickdump returns the compiled entry in the database dir, or nil.
func decodeQuickdump(dir string) []byte {
	if len(dir) > 2*maxEntry+4 {
		return nil
	}
	if s, ok := strings.CutPrefix(dir, "hex:"); ok {
		if b, err := hex.DecodeString(s); err == nil {
			return b
		}
		return nil
	}
	s := strings.NewReplacer("+", "-", "/", "_").Replace(strings.TrimPrefix(dir, "b64:"))
	if b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "=")); err == nil {
		return b
	}
	return nil
}

// Databases returns the databases of compiled entries that exist, each once, in
// the order of ncurses.
func Databases(inv *applet.Invocation) []string {
	return databases(inv, runtime.GOOS)
}

// databases is Databases on system.
func databases(inv *applet.Invocation, system string) []string {
	var list []string
	for _, dir := range dirs(inv, system) {
		switch {
		case slices.Contains(list, dir):
			continue
		case IsQuickdump(dir):
			list = append(list, dir)
			continue
		}
		fi, err := inv.Stat(dir)
		if err != nil || !fi.IsDir() {
			continue
		}
		same := func(other string) bool {
			o, err := inv.Stat(other)
			return err == nil && vfs.SameFile(fi, o)
		}
		// On many systems, /lib/terminfo is a link to the default folder,
		// whose name is the better one.
		if slices.ContainsFunc(list, same) || dir == "/lib/terminfo" && same(defaultDir) {
			continue
		}
		list = append(list, dir)
	}
	return list
}

// validName reports whether name can be the name of a terminal, and not a
// path out of the database.
func validName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, `/\:`)
}

// ReadFile reads the compiled entry in the file name.
func ReadFile(inv *applet.Invocation, name string) (*terminfo.Terminfo, error) {
	f, err := inv.Open(name)
	if err != nil {
		return nil, err
	}
	buf, err := io.ReadAll(io.LimitReader(f, maxEntry+1))
	f.Close()
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", name, err)
	}
	ti, err := terminfo.Decode(buf)
	if err != nil {
		return nil, fmt.Errorf("decoding %s: %w", name, err)
	}
	return ti, nil
}

// FindIn reads the entry of the terminal name from the database dir. It
// returns the entry and its place, which is the name of its file for a
// folder. It fails with ErrUnknown when the database has no such entry.
func FindIn(inv *applet.Invocation, dir, name string) (*terminfo.Terminfo, string, error) {
	if !validName(name) {
		return nil, "", ErrUnknown
	}
	if IsQuickdump(dir) {
		if ti, err := terminfo.Decode(decodeQuickdump(dir)); err == nil && slices.Contains(ti.Names, name) {
			return ti, quickdump, nil
		}
		return nil, "", ErrUnknown
	}
	// A folder holds an entry under its first letter, or under the
	// hexadecimal value of that letter.
	for _, sub := range []string{name[:1], strconv.FormatInt(int64(name[0]), 16)} {
		file := strings.TrimSuffix(dir, "/") + "/" + sub + "/" + name
		if ti, err := ReadFile(inv, file); err == nil {
			// ncurses shows the name with a "./" before the letter.
			return ti, dir + "/./" + sub + "/" + name, nil
		}
	}
	return nil, "", ErrUnknown
}

// Find reads the entry of the terminal name. It searches the compiled entries
// of the system, then its text file, and then the list in hail. It returns the
// entry and its place, which is Builtin for the list. It fails with ErrUnknown
// when none has the entry.
func Find(inv *applet.Invocation, name string) (*terminfo.Terminfo, string, error) {
	return find(inv, runtime.GOOS, dirs(inv, runtime.GOOS), name)
}

// find is Find on system, for the databases list of compiled entries.
func find(inv *applet.Invocation, system string, list []string, name string) (*terminfo.Terminfo, string, error) {
	if !validName(name) {
		return nil, "", ErrUnknown
	}
	for _, dir := range list {
		if ti, place, err := FindIn(inv, dir, name); err == nil {
			return ti, place, nil
		}
	}
	for _, file := range sources(inv, system) {
		if ti, err := readSource(inv, file, name); err == nil {
			return ti, file, nil
		}
	}
	if ti := terminals.Load(name); ti != nil {
		return ti, Builtin, nil
	}
	return nil, "", ErrUnknown
}

// FindListed is Find in the databases that [Databases] gives, so that the
// place of an entry has the name that the user knows.
func FindListed(inv *applet.Invocation, name string) (*terminfo.Terminfo, string, error) {
	return find(inv, runtime.GOOS, Databases(inv), name)
}

// Load reads the entry of the terminal name. It fails with ErrUnknown when
// neither the system nor the list in hail has one.
func Load(inv *applet.Invocation, name string) (*terminfo.Terminfo, error) {
	ti, _, err := Find(inv, name)
	return ti, err
}

// String returns the string capability i of ti, or "" when ti lacks it.
func String(ti *terminfo.Terminfo, i int) string {
	return string(ti.Strings[i])
}

// Ext returns the extended string capability name of ti, or "".
func Ext(ti *terminfo.Terminfo, name string) string {
	for i, n := range ti.ExtStringNames {
		if string(n) == name {
			return string(ti.ExtStrings[i])
		}
	}
	return ""
}
