// Package termcap reads from the database of terminals what a client of tmux
// tells its server (D103, D109).
package termcap

import (
	_ "embed" // for the terminals of the program
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/xo/terminfo"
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

// builtin holds terminals for a system whose database does not have them, such
// as Windows. A line has the name of a terminal or a capability after a tab, as
// a string of Go.
//
//go:embed builtin.txt
var builtin string

// readBuiltin returns the capabilities of a terminal in the program, or nil.
func readBuiltin(name string) []string {
	var caps []string
	found := false
	for line := range strings.Lines(builtin) {
		line = strings.TrimSuffix(line, "\n")
		quoted, isCap := strings.CutPrefix(line, "\t")
		switch {
		case !isCap && found:
			return caps
		case !isCap:
			found = line == name
		case found:
			if c, err := strconv.Unquote(quoted); err == nil {
				caps = append(caps, c)
			}
		}
	}
	return caps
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
			case ok || standardFlags[c.name]:
				caps = append(caps, c.name+"=0")
			}
		}
	}
	return caps
}

// standardFlags holds the flags that every terminal has, on or off. Only a
// flag that a terminal defines for itself can be absent.
var standardFlags = func() map[string]bool {
	m := make(map[string]bool, terminfo.CapCountBool)
	for i := range terminfo.CapCountBool {
		m[terminfo.BoolCapNameShort(i)] = true
	}
	return m
}()
