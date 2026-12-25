// Package backup makes the backups of ln, cp, mv and install, as the GNU
// programs make them with --backup and --suffix. The rules come from what
// GNU coreutils 9.13 does. The applet patch takes the names of its backups
// from it. No code of GNU is in it.
package backup

import (
	"errors"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/argmatch"
	"github.com/xo/hail/vfs"
)

// Mode says which backup a program makes of a file that it replaces.
type Mode int

// The kinds of Mode.
const (
	// None makes no backup.
	None Mode = iota
	// Simple makes the backup NAME followed by the suffix.
	Simple
	// Existing makes a numbered backup of a file that has one, and a simple
	// backup of another file.
	Existing
	// Numbered makes the backup NAME.~N~, with N one more than the largest
	// number of a backup of NAME.
	Numbered
)

// words and values are the names of the modes, as --backup and
// VERSION_CONTROL take them.
var (
	words  = []string{"none", "off", "simple", "never", "existing", "nil", "numbered", "t"}
	values = []int{int(None), int(None), int(Simple), int(Simple), int(Existing), int(Existing), int(Numbered), int(Numbered)}
)

// Options holds the backup flags of a program.
type Options struct {
	// Control is the value of --backup, and ControlSet is true when the
	// flag has a value.
	Control    string
	ControlSet bool
	// Backup is true when -b, --backup or --suffix is given.
	Backup bool
	// Suffix is the value of --suffix, and SuffixSet is true when it is
	// given.
	Suffix    string
	SuffixSet bool
}

// On reports whether an option asks for a backup. --suffix does it alone.
func (o Options) On() bool {
	return o.Backup || o.SuffixSet
}

// Parse returns the mode and the suffix of the options o, as the GNU
// programs read them: the value of --backup, else VERSION_CONTROL, else
// Existing, and the suffix from --suffix, else SIMPLE_BACKUP_SUFFIX, else
// "~". A suffix with a slash is "~". Without -b, --backup or --suffix, the
// mode is None. For a word that is not valid, Parse returns an error, which
// the caller writes with [Error.Write] before it returns inv.Usage(1, "").
func Parse(inv *applet.Invocation, o Options) (Mode, string, *Error) {
	suffix := "~"
	if s, ok := inv.Env.Lookup("SIMPLE_BACKUP_SUFFIX"); ok && s != "" {
		suffix = s
	}
	if o.SuffixSet {
		suffix = o.Suffix
	}
	if strings.Contains(suffix, "/") {
		suffix = "~"
	}
	if !o.Backup && !o.SuffixSet {
		return None, suffix, nil
	}
	word, what := o.Control, "backup type"
	if !o.ControlSet {
		var ok bool
		if word, ok = inv.Env.Lookup("VERSION_CONTROL"); !ok || word == "" {
			return Existing, suffix, nil
		}
		what = "$VERSION_CONTROL"
	}
	m, err := control(word, what)
	return m, suffix, err
}

// Control returns the mode that the word word names for GNU patch, which reads
// it from -V or from the environment. An empty word is Existing. what names
// the source of word in the error.
func Control(word, what string) (Mode, *Error) {
	if word == "" {
		return Existing, nil
	}
	return control(word, what)
}

// control returns the mode that the word word names.
func control(word, what string) (Mode, *Error) {
	i := match(word)
	if i < 0 {
		return None, &Error{what: what, word: word, res: i}
	}
	return Mode(values[i]), nil
}

// match returns the index in words of the word that s names, as
// [argmatch.Match] does: -1 when none matches, and -2 when s abbreviates
// words of more than one mode. argmatch.Match fails on a third word after
// two that differ, as "n" is for none, never and nil, so match counts the
// modes itself.
func match(s string) int {
	found := -1
	for i, w := range words {
		switch {
		case w == s:
			return i
		case !strings.HasPrefix(w, s):
		case found == -1:
			found = i
		case values[found] != values[i]:
			return -2
		}
	}
	return found
}

// Error is a backup type that is not valid.
type Error struct {
	what, word string
	res        int
}

// Error returns the text of e.
func (e *Error) Error() string {
	return "invalid argument " + strconv.Quote(e.word) + " for " + e.what
}

// Write writes e and the list of the backup types, as the GNU programs
// write them.
func (e *Error) Write(inv *applet.Invocation) {
	_ = argmatch.Fail(inv, 1, e.what, e.word, e.res, words, values)
}

// Name returns the name of the backup of the file name of fsys in the mode
// m, with the suffix suffix. It returns "" for None.
func Name(fsys fs.FS, name string, m Mode, suffix string) (string, error) {
	switch m {
	case None:
		return "", nil
	case Simple:
		return name + suffix, nil
	}
	dir, base := path.Split(name)
	d := strings.TrimSuffix(dir, "/")
	if d == "" {
		d = "."
	}
	entries, err := fs.ReadDir(fsys, d)
	if err != nil && !errors.Is(err, fs.ErrPermission) {
		return "", err
	}
	high := 0
	for _, e := range entries {
		n, ok := number(e.Name(), base)
		if ok && n > high {
			high = n
		}
	}
	if m == Existing && high == 0 {
		return name + suffix, nil
	}
	return name + ".~" + strconv.Itoa(high+1) + "~", nil
}

// Destroys reports whether the backup of the file name of fsys in the mode m
// can replace src, the source of the same copy or move, whose information
// is info. That is so when src has the name of a simple backup of name. The
// GNU programs then refuse to work.
func Destroys(fsys fs.FS, name string, m Mode, suffix, src string, info fs.FileInfo) bool {
	if m == None || m == Numbered || path.Base(src) != path.Base(name)+suffix {
		return false
	}
	// The GNU programs look only at the file that a link names, and lose a
	// source that is itself a link.
	for _, stat := range []func(fs.FS, string) (fs.FileInfo, error){fs.Stat, fs.Lstat} {
		if old, err := stat(fsys, name+suffix); err == nil && vfs.SameFile(old, info) {
			return true
		}
	}
	return false
}

// number returns N of a name base.~N~.
func number(name, base string) (int, bool) {
	rest, ok := strings.CutPrefix(name, base+".~")
	if !ok {
		return 0, false
	}
	digits, ok := strings.CutSuffix(rest, "~")
	if !ok || digits == "" || digits[0] == '0' || strings.Trim(digits, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.Atoi(digits)
	return n, err == nil
}

// Make renames the file name of fsys to its backup in the mode m, and
// returns the name of the backup. It returns "" when m is None. The caller
// checks first that name exists.
func Make(fsys fs.FS, name string, m Mode, suffix string) (string, error) {
	b, err := Name(fsys, name, m, suffix)
	if err != nil || b == "" {
		return "", err
	}
	if m == Numbered || b != name+suffix {
		// In a folder that Make cannot read, the number can be in use. A
		// numbered backup never replaces another one.
		if _, err := fs.Lstat(fsys, b); err == nil {
			return "", syscall.EEXIST
		}
	}
	if err := vfs.Rename(fsys, name, b); err != nil {
		return "", err
	}
	return b, nil
}

// Created holds the files that one run of a program made for its operands.
// A later operand with the same name never replaces one of them, because
// that loses the data of the first operand.
type Created map[string]bool

// Add records the file at the path dest.
func (c Created) Add(dest string) {
	c[path.Clean(dest)] = true
}

// Refuses reports whether a program in the mode m keeps the file at the path
// dest, because it made that file for an earlier operand. A numbered backup
// keeps the data, so it allows the change.
func (c Created) Refuses(dest string, m Mode) bool {
	return m != Numbered && c[path.Clean(dest)]
}
