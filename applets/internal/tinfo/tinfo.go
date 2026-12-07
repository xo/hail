// Package tinfo finds and reads the terminfo entry of a terminal for the
// applets clear and reset. It searches the directories that ncurses
// searches, through the environment and the file system of the
// invocation, and decodes the entry with github.com/xo/terminfo.
package tinfo

import (
	"errors"
	"io"
	"path"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/terminfo"
)

// ErrUnknown is the error of a terminal that has no entry.
var ErrUnknown = errors.New("unknown terminal type")

// dirs returns the directories to search, in the order of ncurses.
func dirs(inv *applet.Invocation) []string {
	var list []string
	if dir, ok := inv.Env.Lookup("TERMINFO"); ok && dir != "" {
		list = append(list, dir)
	}
	if home, ok := inv.Env.Lookup("HOME"); ok && home != "" {
		list = append(list, path.Join(home, ".terminfo"))
	}
	if v, ok := inv.Env.Lookup("TERMINFO_DIRS"); ok {
		for _, dir := range strings.Split(v, ":") {
			if dir == "" {
				dir = "/usr/share/terminfo"
			}
			list = append(list, dir)
		}
	}
	return append(list, "/etc/terminfo", "/lib/terminfo", "/usr/share/terminfo")
}

// Load reads the entry of the terminal name. It fails with ErrUnknown
// when no directory has one.
func Load(inv *applet.Invocation, name string) (*terminfo.Terminfo, error) {
	if name == "" || strings.Contains(name, "/") || name == "." || name == ".." {
		return nil, ErrUnknown
	}
	for _, dir := range dirs(inv) {
		// A directory holds an entry under its first letter, or under the
		// hexadecimal value of that letter.
		for _, sub := range []string{name[:1], strconv.FormatInt(int64(name[0]), 16)} {
			f, err := inv.Open(path.Join(dir, sub, name))
			if err != nil {
				continue
			}
			buf, err := io.ReadAll(f)
			f.Close()
			if err != nil {
				continue
			}
			if ti, err := terminfo.Decode(buf); err == nil {
				return ti, nil
			}
		}
	}
	return nil, ErrUnknown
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
