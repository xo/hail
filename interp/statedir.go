package interp

import (
	"errors"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/xo/hail/vfs"
)

// This file finds the directory in which hail keeps what it writes from one
// run to the next: the history, and the data file of z (D116).

// zData returns the path of the data file of z, and the directory to make for
// it. _Z_DATA names the file, as in z.sh, and then the directory is "".
// Without _Z_DATA, the file is z in the state directory of hail.
func (s *Shell) zData() (file, dir string) {
	if file = s.zVar("_Z_DATA"); file != "" {
		return file, ""
	}
	if dir = s.stateDir(); dir == "" {
		return "", ""
	}
	return filepath.Join(dir, "z"), dir
}

// defaultHistFile returns the history file of a shell without HISTFILE. Under
// the name hail it is history in the state directory, as in usql, and under
// bash, sh and rbash it is ~/.bash_history. It is "" when the variables do
// not say where the directory is.
func (s *Shell) defaultHistFile() string {
	if s.asHail {
		if dir := s.stateDir(); dir != "" {
			return filepath.Join(dir, "history")
		}
		return ""
	}
	home, ok := s.vars.get("HOME")
	if !ok {
		return ""
	}
	return strings.TrimSuffix(home, "/") + "/.bash_history"
}

// stateDir returns the directory hail in the state directory of the user, or
// "" when the variables do not say it.
func (s *Shell) stateDir() string {
	dir := userStateDir(runtime.GOOS, s.zVar)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "hail")
}

// userStateDir returns the directory in which the programs of a user keep their
// state on the system goos, or "" when the variables do not say it. It
// follows the rules of ox.UserStateDir, but reads the variables of the
// shell through getenv. It also ignores a relative XDG_STATE_HOME, as the XDG
// Base Directory Specification asks.
func userStateDir(goos string, getenv func(string) string) string {
	if dir := getenv("XDG_STATE_HOME"); filepath.IsAbs(dir) {
		return dir
	}
	if goos == "windows" {
		if dir := getenv("LOCALAPPDATA"); dir != "" {
			return dir
		}
	}
	home := getenv("HOME")
	switch {
	case home == "":
		return ""
	case goos == "windows":
		return filepath.Join(home, "AppData", "Local")
	case goos == "darwin" || goos == "ios":
		return filepath.Join(home, "Library", "Application Support")
	}
	return filepath.Join(home, ".local", "state")
}

// makeStateDir makes the directory dir and those above it that do not exist.
// Only the user can read them, as the XDG Base Directory Specification asks.
func (s *Shell) makeStateDir(dir string) {
	if _, err := s.stat(dir, true); !errors.Is(err, fs.ErrNotExist) {
		return
	}
	if up := filepath.Dir(dir); up != dir {
		s.makeStateDir(up)
	}
	if fsys, name, err := s.resolve(dir); err == nil {
		_ = vfs.Mkdir(fsys, name, 0o700)
	}
}

// foreignFile reports whether the file name belongs to another user. It is
// false on a system on which hail knows no owner of a file, such as Windows.
func (s *Shell) foreignFile(name string) bool {
	info, err := s.stat(name, true)
	if err != nil {
		return false
	}
	uid, _, ok := ownerOf(info)
	ids, known := s.ids()
	return ok && known && uid != ids.EUID
}
