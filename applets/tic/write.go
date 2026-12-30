package tic

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"path"
	"runtime"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/hail/vfs"
)

// systemDir is the database of the system.
const systemDir = "/usr/share/terminfo"

// database is a folder of compiled entries.
type database struct {
	inv *applet.Invocation
	dir string
	// made holds the folders that are there.
	made map[string]bool
	// hexadecimal names the folders in it by the number of the first letter,
	// and not by the letter. A file system that does not tell the case of
	// letters needs that.
	hexadecimal bool
	// written holds the files of this run.
	written map[string]*group
}

// group is the set of the files that are one entry of this run.
type group struct{ files int }

// outputs returns the databases that tic can write, the best one first. specific
// is true when the user names the first one.
func (c *compiler) outputs() (dirs []string, specific bool) {
	first := c.dir
	if v := c.inv.Env.Get("TERMINFO"); first == "" && !tinfo.IsQuickdump(v) {
		first = v
	}
	if specific = first != ""; !specific {
		first = systemDir
	}
	dirs = []string{first}
	if home := c.inv.Env.Get("HOME"); home != "" {
		dirs = append(dirs, path.Join(home, ".terminfo"))
	}
	return dirs, specific
}

// usable reports whether tic can write the database dir, or can make it.
func (c *compiler) usable(dir string) bool {
	if fi, err := c.inv.Stat(dir); err == nil {
		return fi.IsDir() && access(c.inv, dir)
	}
	fi, err := c.inv.Stat(path.Dir(c.inv.Abs(dir)))
	return err == nil && fi.IsDir() && access(c.inv, path.Dir(c.inv.Abs(dir)))
}

// access reports whether the user can write in the folder dir.
func access(inv *applet.Invocation, dir string) bool {
	fsys, rel, err := inv.Resolve(dir)
	return err == nil && vfs.Access(fsys, rel, vfs.AccessRead|vfs.AccessWrite|vfs.AccessExec) == nil
}

// openDatabase returns the database to write, and makes its folder. Without -o,
// the database in the home folder takes the place of one that tic cannot write.
func (c *compiler) openDatabase() (*database, error) {
	dirs, _ := c.outputs()
	if c.dir != "" {
		dirs = dirs[:1]
	}
	var first error
	for _, dir := range dirs {
		d := &database{inv: c.inv, dir: dir, made: map[string]bool{}, written: map[string]*group{}}
		d.hexadecimal = runtime.GOOS == "darwin" || runtime.GOOS == "windows"
		err := d.mkdir(dir)
		if err == nil {
			return d, nil
		}
		if first == nil {
			first = err
		}
	}
	return nil, first
}

// mkdir makes the folder dir when it is not there. It fails for a folder that
// tic cannot write.
func (d *database) mkdir(dir string) error {
	if d.made[dir] {
		return nil
	}
	fsys, rel, err := d.inv.Resolve(dir)
	if err == nil {
		err = vfs.Mkdir(fsys, rel, 0o777&^d.inv.Umask)
		if errors.Is(err, fs.ErrExist) {
			err = nil
		}
	}
	if err != nil {
		return fmt.Errorf("cannot make the folder %s: %w", tinfo.Printable(dir), reason(err))
	}
	if fi, err := d.inv.Stat(dir); err != nil || !fi.IsDir() {
		return fmt.Errorf("%s is not a folder", tinfo.Printable(dir))
	}
	if !access(d.inv, dir) {
		return fmt.Errorf("%s: %w", tinfo.Printable(dir), fs.ErrPermission)
	}
	d.made[dir] = true
	return nil
}

// file returns the file of the terminal name, and makes its folder.
func (d *database) file(name string) (string, error) {
	if strings.ContainsAny(name, "/\\\x00") || name == "" || !alnum(name[0]) {
		return "", fmt.Errorf("%s is not a name for a file", tinfo.Printable(name))
	}
	leaf := name[:1]
	if d.hexadecimal {
		leaf = strconv.FormatInt(int64(name[0]), 16)
	}
	dir := strings.TrimSuffix(d.dir, "/") + "/" + leaf
	if err := d.mkdir(dir); err != nil {
		return "", err
	}
	return dir + "/" + name, nil
}

// alnum reports whether c is a letter or a digit of ASCII.
func alnum(c byte) bool {
	return c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z'
}

// write writes the entry with the compiled form code under its first name, and
// links its other names to that file. warn writes a message about the entry.
func (d *database) write(names []string, code []byte, warn func(string)) error {
	names = tinfo.Aliases(names)
	first, err := d.file(names[0])
	if err != nil {
		return err
	}
	if g := d.written[first]; g != nil {
		if g.files > 1 {
			warn("name redefined.")
		} else {
			warn("name multiply defined.")
		}
		g.files--
	}
	old := d.content(first)
	if err := d.create(first, code); err != nil {
		return err
	}
	own := &group{files: 1}
	d.written[first] = own
	for _, name := range names[1:] {
		if strings.Contains(name, "/") {
			warn("cannot link alias " + tinfo.Printable(name) + ".")
			continue
		}
		file, err := d.file(name)
		switch {
		case err != nil:
			// The entry is there without this name.
			warn(err.Error())
			continue
		case file == first:
			warn("self-synonym ignored")
			continue
		}
		if g := d.written[file]; g == own {
			continue
		} else if g != nil {
			g.files--
		} else if b := d.content(file); b != nil && !bytes.Equal(b, old) {
			// An entry of an earlier run has the name, and keeps it. A copy
			// of the old entry with the first name is no such entry.
			warn("alias " + tinfo.Printable(name) + " multiply defined.")
			continue
		}
		if err := d.link(first, file, code); err != nil {
			return err
		}
		own.files++
		d.written[file] = own
	}
	return nil
}

// maxContent is the most that content reads. No compiled entry is longer.
const maxContent = 1 << 16

// content returns the bytes of file, or nil when tic cannot read it.
func (d *database) content(file string) []byte {
	f, err := d.inv.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxContent))
	if err != nil {
		return nil
	}
	return b
}

// create writes code to the file file. It puts a new file in the place of an
// old one, because the old one can be another name of another entry, and because
// a program can read it at this moment.
func (d *database) create(file string, code []byte) error {
	err := d.replace(file, code)
	if err != nil {
		return fmt.Errorf("cannot write %s: %w", tinfo.Printable(file), reason(err))
	}
	return nil
}

// maxTries is how often replace looks for a name that no file has.
const maxTries = 100

// replace writes code to a new file beside file, and renames it to file. A
// signal removes the new file.
func (d *database) replace(file string, code []byte) error {
	var f vfs.File
	var done func()
	var err error
	temp := ""
	for range maxTries {
		temp = path.Dir(file) + "/.tic-" + strconv.FormatUint(rand.Uint64(), 36)
		f, done, err = d.inv.OpenUnfinished(temp, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0o666)
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	if err != nil {
		return err //nolint:wrapcheck // the caller wraps it
	}
	_, err = f.Write(code)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = d.pair(temp, file, vfs.Rename)
	}
	if err != nil {
		_ = d.remove(temp)
	}
	done()
	return err //nolint:wrapcheck // the caller wraps it
}

// link makes file another name of first. A file system without links gets a
// copy.
func (d *database) link(first, file string, code []byte) error {
	err := d.remove(file)
	if err == nil && d.pair(first, file, vfs.Link) == nil {
		return nil
	}
	return d.create(file, code)
}

// remove removes file, when it is there.
func (d *database) remove(file string) error {
	fsys, rel, err := d.inv.Resolve(file)
	if err == nil {
		err = vfs.Remove(fsys, rel)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err //nolint:wrapcheck // the caller wraps it
}

// pair calls f for two files of the database.
func (d *database) pair(from, to string, f func(fsys fs.FS, from, to string) error) error {
	fsys, a, err := d.inv.Resolve(from)
	if err != nil {
		return err
	}
	_, b, err := d.inv.Resolve(to)
	if err != nil {
		return err
	}
	return f(fsys, a, b)
}
