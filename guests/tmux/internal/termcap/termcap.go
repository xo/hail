// Package termcap reads from the database of terminals what a client of tmux
// tells its server (D103, D109).
package termcap

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/xo/terminfo"

	"github.com/xo/hail/internal/terminals"
)

var (
	// ErrMissing is the error of a terminal that the database does not have.
	ErrMissing = errors.New("missing or unsuitable terminal")
	// ErrHardcopy is the error of a terminal that prints on paper.
	ErrHardcopy = errors.New("can't use hardcopy terminal")
)

// fallbackDirs are the folders that every system searches last.
var fallbackDirs = []string{"/etc/terminfo", "/lib/terminfo", "/usr/share/terminfo", "/usr/share/misc/terminfo"}

// sourceFiles are the databases that are text. NetBSD has the first one and
// FreeBSD has the second one, and neither has a folder of compiled terminals.
var sourceFiles = []string{"/usr/share/misc/terminfo", "/usr/share/misc/termcap"}

// builtinNames are the terminals that a client finds without a database: the
// ones that a pane has, and those of common terminal programs and consoles.
const builtinNames = " alacritty ansi cons25 contour cygwin foot ghostty gnome-256color iterm2" +
	" konsole-256color linux mlterm ms-terminal pccon putty-256color rxvt" +
	" rxvt-256color screen screen-256color st-256color tmux tmux-256color" +
	" tmux-direct vt100 vt220 vte-256color wezterm wsvt25 xterm xterm-256color" +
	" xterm-color xterm-direct "

// readBuiltin returns the capabilities of a terminal of builtinNames, or nil.
// The entries are those that the applets of hail use too.
func readBuiltin(name string) []string {
	if name == "" || strings.Contains(name, " ") || !strings.Contains(builtinNames, " "+name+" ") {
		return nil
	}
	ti := terminals.Load(name)
	if ti == nil {
		return nil
	}
	return list(ti)
}

// Read returns the capabilities of the terminal name, each as NAME=VALUE. It
// finds the database with the variables that getenv returns, as ncurses does.
// Without an entry there, it takes the one in the program.
func Read(name string, getenv func(string) string) ([]string, error) {
	ti, err := load(name, getenv)
	if err != nil {
		if caps := readBuiltin(name); caps != nil && errors.Is(err, ErrMissing) {
			return caps, nil
		}
		return nil, err
	}
	if ti.Has(terminfo.GenericType) {
		if !usable(ti) {
			return nil, fmt.Errorf("%w: %s", ErrMissing, name)
		}
		// ncurses gives such a terminal the same status as one of paper.
		return nil, fmt.Errorf("%w: %s", ErrHardcopy, name)
	}
	if ti.Has(terminfo.HardCopy) {
		return nil, fmt.Errorf("%w: %s", ErrHardcopy, name)
	}
	return list(ti), nil
}

// usable reports whether a terminal can move the cursor and clear the screen.
func usable(ti *terminfo.Terminfo) bool {
	has := func(i int) bool { return len(ti.Strings[i]) != 0 }
	return has(terminfo.ClearScreen) &&
		(has(terminfo.CursorAddress) || has(terminfo.CursorDown) && has(terminfo.CursorHome))
}

func load(name string, getenv func(string) string) (*terminfo.Terminfo, error) {
	// A name with a slash would leave the folder of the database.
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return nil, fmt.Errorf("%w: %s", ErrMissing, name)
	}
	var dirs []string
	if dir := getenv("TERMINFO"); dir != "" {
		dirs = append(dirs, dir)
	}
	if home := getenv("HOME"); home != "" {
		dirs = append(dirs, filepath.Join(home, ".terminfo"))
	}
	if list := getenv("TERMINFO_DIRS"); list != "" {
		dirs = append(dirs, filepath.SplitList(list)...)
	}
	for _, dir := range append(dirs, fallbackDirs...) {
		if dir == "" {
			continue
		}
		ti, err := terminfo.Open(dir, name)
		switch {
		case err == nil:
			return ti, nil
		case !errors.Is(err, terminfo.ErrFileNotFound) && !errors.Is(err, os.ErrNotExist):
			return nil, fmt.Errorf("reading the terminal %s in %s: %w", name, dir, err)
		}
	}
	return loadSource(sourceFiles, name)
}

// loadSource reads the terminal name from the first of the files that has it.
func loadSource(files []string, name string) (*terminfo.Terminfo, error) {
	for _, file := range files {
		ti, err := terminfo.OpenSource(file, name)
		switch {
		case err == nil:
			return ti, nil
		case !errors.Is(err, terminfo.ErrFileNotFound):
			return nil, fmt.Errorf("reading the terminal %s: %w", name, err)
		}
	}
	return nil, fmt.Errorf("%w: %s", ErrMissing, name)
}

func list(ti *terminfo.Terminfo) []string {
	flags, extFlags := ti.BoolCapsShort(), ti.ExtBoolCapsShort()
	nums, extNums := ti.NumCapsShort(), ti.ExtNumCapsShort()
	strs, extStrs := ti.StringCapsShort(), ti.ExtStringCapsShort()
	var caps []string
	for _, c := range codes {
		switch c.kind {
		case kindString:
			s, ok := strs[c.name]
			if !ok {
				s, ok = extStrs[c.name]
			}
			if ok {
				caps = append(caps, c.name+"="+string(s))
			}
		case kindNumber:
			n, ok := nums[c.name]
			if !ok {
				n, ok = extNums[c.name]
			}
			if ok && n >= 0 {
				caps = append(caps, c.name+"="+strconv.Itoa(n))
			}
		case kindFlag:
			on, ok := flags[c.name]
			if !ok {
				on, ok = extFlags[c.name]
			}
			switch {
			case on:
				caps = append(caps, c.name+"=1")
			case ok || isStandardFlag(c.name):
				caps = append(caps, c.name+"=0")
			}
		}
	}
	return caps
}

// isStandardFlag reports whether every terminal has the flag name, on or off.
// Only a flag that a terminal defines for itself can be absent.
func isStandardFlag(name string) bool {
	for i := range terminfo.CapCountBool {
		if terminfo.BoolCapNameShort(i) == name {
			return true
		}
	}
	return false
}
