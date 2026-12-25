package zip

import (
	"archive/zip"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"path"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// deferredLink is a symbolic link that unzip makes at the end.
type deferredLink struct {
	// name is the path of the link, and shown the name in the messages.
	name, shown, target string
}

// dirTime is a folder whose mode and time unzip sets at the end, after
// it made the files in it.
type dirTime struct {
	name  string
	mode  fs.FileMode
	mtime time.Time
}

// errStop ends an extraction after an error that Info-ZIP does not go on
// after.
var errStop = errors.New("stop")

// readable reports whether unzip can read the data of f. It writes why
// not, and raises the status.
func (u *unzipper) readable(f *zip.File, shown string) bool {
	switch {
	case f.Flags&1 != 0:
		u.warn("   skipping: %-22s  encrypted (unzip of hail has no passwords)\n", shown)
	case f.Method != zip.Store && f.Method != zip.Deflate:
		u.warn("   skipping: %-22s  unsupported compression method %d\n", shown, f.Method)
	default:
		return true
	}
	u.raise(statusMethod)
	return false
}

// copyData copies the data of f to w and returns its CRC.
func copyData(w io.Writer, f *zip.File) (uint32, error) {
	r, err := f.Open()
	if err != nil {
		return 0, err
	}
	defer r.Close()
	h := crc32.NewIEEE()
	_, err = io.Copy(io.MultiWriter(w, h), r)
	if errors.Is(err, zip.ErrChecksum) {
		err = nil
	}
	return h.Sum32(), err
}

// test tests the members sel for -t.
func (u *unzipper) test(sel []int) {
	bad := false
	for _, i := range sel {
		if u.ctx.Err() != nil {
			return
		}
		f := u.files[i]
		if !u.readable(f, caret(f.Name)) {
			bad = true
			continue
		}
		if u.o.quiet == 0 {
			fmt.Fprintf(u.out, "    testing: %s   ", padded(caret(f.Name)))
		}
		sum, err := copyData(io.Discard, f)
		switch {
		case err != nil:
			bad = true
			if u.o.quiet == 0 {
				fmt.Fprintf(u.out, "error:  %s\n", applet.ErrorText(err))
			}
		case sum != f.CRC32:
			bad = true
			if u.o.quiet == 0 {
				fmt.Fprintf(u.out, "bad CRC %08x  (should be %08x)\n", sum, f.CRC32)
			}
		case u.o.quiet == 0:
			fmt.Fprintln(u.out, "OK")
		}
	}
	if bad {
		u.raise(statusError)
		if u.o.quiet < 2 {
			fmt.Fprintf(u.out, "At least one error was detected in %s.\n", u.o.archive)
		}
		return
	}
	if u.o.quiet < 2 {
		fmt.Fprintf(u.out, "No errors detected in compressed data of %s.\n", u.o.archive)
	}
}

// pipe writes the data of the members sel to the standard output, for -p
// and -c. For -c, each member has a line with its name, unless -q leaves
// it out.
func (u *unzipper) pipe(sel []int) {
	for _, i := range sel {
		if u.ctx.Err() != nil {
			return
		}
		f := u.files[i]
		names := u.o.mode == 'c' && u.o.quiet == 0
		if strings.HasSuffix(f.Name, "/") && !names || !u.readable(f, caret(f.Name)) {
			continue
		}
		if names {
			fmt.Fprintf(u.out, "%11s: %s  \n", verb(f), padded(caret(f.Name)))
		}
		sum, err := copyData(u.out, f)
		if names {
			_ = u.out.WriteByte('\n')
		}
		if err == nil && sum != f.CRC32 {
			u.warn("%s  bad CRC %08x  (should be %08x)\n", padded(caret(f.Name)), sum, f.CRC32)
			u.raise(statusError)
		}
		if err != nil {
			u.warn("error:  %s\n", applet.ErrorText(err))
			u.raise(statusError)
		}
	}
}

// caret returns the name s with each control character as ^ and a letter, as
// Info-ZIP shows a name.
func caret(s string) string {
	if strings.IndexFunc(s, func(r rune) bool { return r < ' ' }) < 0 {
		return s
	}
	var b strings.Builder
	for i := range len(s) {
		if s[i] < ' ' {
			b.WriteByte('^')
			b.WriteByte(s[i] + '@')
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// padded returns s with spaces up to 22 bytes. Info-ZIP counts bytes, and
// fmt counts characters.
func padded(s string) string {
	return s + strings.Repeat(" ", max(0, 22-len(s)))
}

// clean returns the name s without the bytes that Info-ZIP does not extract
// unless -^ is given: each control character, and the byte 255.
func (u *unzipper) clean(s string) string {
	if u.o.control {
		return s
	}
	b := make([]byte, 0, len(s))
	for i := range len(s) {
		if c := s[i]; c >= ' ' && c != 0x7f && c != 0xff {
			b = append(b, c)
		}
	}
	return string(b)
}

// unversioned returns the name s without a version of VMS at its end, such
// as ";1".
func unversioned(s string) string {
	i := strings.LastIndexByte(s, ';')
	if i < 0 || strings.Trim(s[i+1:], "0123456789") != "" {
		return s
	}
	return s[:i]
}

// safeName returns the name of the member name as unzip extracts it,
// without a leading "/" and without its folders "..", as Info-ZIP does, and
// without its folders for -j. It removes the control characters first,
// because they can hide a "..". It writes a warning for each part it
// removes. It returns "" for a member that has no name left.
func (u *unzipper) safeName(name string) string {
	if strings.HasPrefix(name, "/") {
		u.warn("warning:  stripped absolute path spec from %s\n", caret(name))
		u.raise(statusWarn)
	}
	comps := strings.Split(u.clean(name), "/")
	dirs, last := comps[:len(comps)-1], comps[len(comps)-1]
	// A name that ends in "/" is a folder, and last is "".
	dir := strings.HasSuffix(name, "/")
	if !u.o.versions {
		last = unversioned(last)
	}
	switch {
	case !dir && last == "":
		return ""
	case last == ".", last == "..":
		// A file cannot have these names, and Info-ZIP gives it "_" for
		// each dot.
		last = strings.Repeat("_", len(last))
	}
	if u.o.junk {
		return last
	}
	var parts []string
	dots := false
	for _, p := range dirs {
		switch p {
		case "", ".":
		case "..":
			dots = true
		default:
			parts = append(parts, p)
		}
	}
	if dots && u.o.quiet == 0 {
		fmt.Fprintf(u.out, "warning:  skipped \"../\" path component(s) in %s\n", caret(name))
		u.raise(statusWarn)
	}
	if dir && len(parts) == 0 {
		return ""
	}
	return strings.Join(append(parts, last), "/")
}

// verb returns the word for the work that the member f takes.
func verb(f *zip.File) string {
	if f.Method == zip.Deflate {
		return "inflating"
	}
	return "extracting"
}

// extract extracts the members sel.
func (u *unzipper) extract(sel []int) {
	if u.o.dir != "" && !u.makeDir(u.o.dir) {
		return
	}
	var links []deferredLink
	var dirs []dirTime
	for _, i := range sel {
		if u.ctx.Err() != nil {
			return
		}
		f := u.files[i]
		name := u.safeName(f.Name)
		if name == "" {
			if !strings.HasSuffix(f.Name, "/") {
				u.warn("mapname:  conversion of %s failed\n", caret(f.Name))
				u.raise(statusError)
			}
			continue
		}
		target := name
		if u.o.dir != "" {
			target = strings.TrimSuffix(u.o.dir, "/") + "/" + name
		}
		if err := u.member(f, target, caret(target), &links, &dirs); err != nil {
			break
		}
	}
	if len(links) > 0 && u.o.quiet == 0 {
		fmt.Fprintln(u.out, "finishing deferred symbolic links:")
	}
	for _, l := range links {
		if u.o.quiet == 0 {
			fmt.Fprintf(u.out, "  %s -> %s\n", padded(l.shown), caret(l.target))
		}
		u.makeLink(l)
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		d := dirs[i]
		fsys, rel, err := u.inv.Resolve(d.name)
		if err != nil {
			continue
		}
		_ = vfs.Chmod(fsys, rel, d.mode)
		_ = vfs.Chtimes(fsys, rel, d.mtime, d.mtime, false)
	}
}

// mode returns the mode that the member f gets: the mode of Unix that it
// holds, without the bits of set-user-ID, set-group-ID and sticky, or
// else the mode of a new file, less the umask.
func (u *unzipper) mode(f *zip.File, dir bool) fs.FileMode {
	if isUnix(&f.FileHeader) {
		return fs.FileMode(f.ExternalAttrs >> 16 & 0o777)
	}
	m := fs.FileMode(0o666)
	if dir {
		m = 0o777
	}
	if f.ExternalAttrs&1 != 0 {
		m &^= 0o222
	}
	return m &^ u.inv.Umask
}

// isLink reports whether the member f is a symbolic link.
func isLink(f *zip.File) bool {
	return isUnix(&f.FileHeader) && f.ExternalAttrs>>16&0o170000 == 0o120000
}

// member extracts the member f to the path target, which the messages show
// as shown. It returns errStop when unzip must stop.
func (u *unzipper) member(f *zip.File, target, shown string, links *[]deferredLink, dirs *[]dirTime) error {
	if u.o.freshen {
		// -f makes no folder for a file that does not exist.
		if _, err := u.inv.Lstat(target); err != nil {
			return nil
		}
	}
	if strings.HasSuffix(target, "/") {
		target = strings.TrimSuffix(target, "/")
		if !u.parents(caret(f.Name), target) {
			return nil
		}
		fi, err := u.inv.Stat(target)
		if err != nil {
			fsys, rel, rerr := u.inv.Resolve(target)
			if rerr == nil {
				err = vfs.Mkdir(fsys, rel, 0o700)
			} else {
				err = rerr
			}
			if err != nil {
				u.warn("checkdir error:  cannot create %s\n                 %s\n                 unable to process %s.\n", caret(target), applet.ErrorText(err), caret(f.Name))
				u.raise(statusError)
				return nil
			}
			if u.o.quiet == 0 {
				fmt.Fprintf(u.out, "   creating: %s\n", shown)
			}
			// As for Info-ZIP, a folder that is there already keeps its mode
			// and its time. It can also be a link that leads elsewhere.
			*dirs = append(*dirs, dirTime{target, u.mode(f, true), modTime(&f.FileHeader, u.loc)})
		} else if !fi.IsDir() {
			u.warn("checkdir error:  %s exists but is not directory\n                 unable to process %s.\n", caret(target), caret(f.Name))
			u.raise(statusError)
			return nil
		}
		return nil
	}
	if !u.readable(f, shown) {
		return nil
	}
	if !u.parents(caret(f.Name), target) {
		return nil
	}
	target, shown, err := u.place(f, target, shown)
	if err != nil || target == "" {
		return err
	}
	fsys, rel, err := u.inv.Resolve(target)
	if err != nil {
		u.warn("error:  cannot create %s\n        %s\n", shown, applet.ErrorText(err))
		u.raise(statusDisk)
		return nil
	}
	if fi, err := fs.Lstat(fsys, rel); err == nil {
		if fi.IsDir() {
			u.warn("error:  cannot delete old %s\n        Is a directory\n", shown)
			u.raise(statusDisk)
			return nil
		}
		if err := vfs.Remove(fsys, rel); err != nil {
			u.warn("error:  cannot delete old %s\n        %s\n", shown, applet.ErrorText(err))
			u.raise(statusDisk)
			return nil
		}
	}
	if isLink(f) {
		return u.link(f, fsys, rel, target, shown, links)
	}
	if u.o.quiet == 0 {
		fmt.Fprintf(u.out, "%11s: %s  ", verb(f), padded(shown))
	}
	mode := u.mode(f, false)
	w, err := vfs.OpenFile(fsys, rel, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0o600)
	if err != nil {
		u.endLine()
		u.warn("error:  cannot create %s\n        %s\n", shown, applet.ErrorText(err))
		u.raise(statusDisk)
		return nil
	}
	sum, err := copyData(w, f)
	cerr := w.Close()
	switch {
	case err != nil:
		u.endLine()
		u.warn("  error:  %s\n", applet.ErrorText(err))
		u.raise(statusError)
	case cerr != nil:
		u.endLine()
		u.warn("error:  cannot write %s\n        %s\n", shown, applet.ErrorText(cerr))
		u.raise(statusDisk)
		return errStop
	case sum != f.CRC32:
		u.warn(" bad CRC %08x  (should be %08x)\n", sum, f.CRC32)
		u.raise(statusError)
	case u.o.quiet == 0:
		fmt.Fprintln(u.out)
	}
	_ = vfs.Chmod(fsys, rel, mode)
	t := modTime(&f.FileHeader, u.loc)
	_ = vfs.Chtimes(fsys, rel, t, t, false)
	return nil
}

// endLine ends the line of a member that unzip writes, before an error.
func (u *unzipper) endLine() {
	if u.o.quiet == 0 {
		fmt.Fprintln(u.out)
	}
}

// link makes an empty file in the place of the symbolic link f, and
// adds the link to links, to make it at the end.
func (u *unzipper) link(f *zip.File, fsys fs.FS, rel, target, shown string, links *[]deferredLink) error {
	r, err := f.Open()
	if err != nil {
		u.warn("error:  %s\n", applet.ErrorText(err))
		u.raise(statusError)
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(r, 4096))
	_ = r.Close()
	if err != nil && !errors.Is(err, zip.ErrChecksum) {
		u.warn("error:  %s\n", applet.ErrorText(err))
		u.raise(statusError)
		return nil
	}
	dest := string(b)
	if u.o.quiet == 0 {
		fmt.Fprintf(u.out, "    linking: %s  -> %s \n", padded(shown), caret(dest))
	}
	w, err := vfs.OpenFile(fsys, rel, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0o600)
	if err != nil {
		u.warn("error:  cannot create %s\n        %s\n", shown, applet.ErrorText(err))
		u.raise(statusDisk)
		return nil
	}
	_ = w.Close()
	*links = append(*links, deferredLink{name: target, shown: shown, target: dest})
	return nil
}

// makeLink replaces the empty file of the link l with the link.
func (u *unzipper) makeLink(l deferredLink) {
	fsys, rel, err := u.inv.Resolve(l.name)
	if err != nil {
		return
	}
	if fi, err := fs.Lstat(fsys, rel); err == nil && fi.Mode().IsRegular() && fi.Size() == 0 {
		_ = vfs.Remove(fsys, rel)
	}
	if err := vfs.Symlink(fsys, l.target, rel); err != nil {
		u.warn("error:  cannot create symlink %s\n        %s\n", l.shown, applet.ErrorText(err))
		u.raise(statusDisk)
	}
}

// place returns the path where the member f goes, with the name for the
// messages. The path is target, or the new name that the answer to a
// question gives. It is empty when the member is left out: the answer or
// -n keeps the file, or for -u and -f the file is not older than f. place
// returns errStop when unzip must stop.
func (u *unzipper) place(f *zip.File, target, shown string) (string, string, error) {
	for renamed := false; ; renamed = true {
		found, older := u.existing(f, target, shown)
		switch {
		case !found && u.o.freshen && !renamed:
			return "", "", nil
		case !found:
			return target, shown, nil
		case u.o.update && !older:
			return "", "", nil
		}
		name, replace, err := u.replace(shown)
		if err != nil || name == "" && !replace {
			return "", "", err
		}
		if replace {
			return target, shown, nil
		}
		if u.o.dir != "" && !strings.HasPrefix(name, "/") {
			name = strings.TrimSuffix(u.o.dir, "/") + "/" + name
		}
		target, shown = name, caret(name)
		if !u.parents(shown, target) {
			return "", "", nil
		}
	}
}

// existing reports whether the path target exists, and whether it is
// older than the member f. A symbolic link is always older. existing says
// that the path is a link, as Info-ZIP does.
func (u *unzipper) existing(f *zip.File, target, shown string) (found, older bool) {
	fsys, rel, err := u.inv.Resolve(target)
	if err != nil {
		return false, false
	}
	li, err := fs.Lstat(fsys, rel)
	if err != nil {
		return false, false
	}
	fi, err := u.inv.Stat(target)
	if li.Mode()&fs.ModeSymlink != 0 && !u.o.overwrite && !u.all && u.o.quiet == 0 {
		end := "."
		if err != nil {
			end = " with no real file."
		}
		fmt.Fprintf(u.out, "%s exists and is a symbolic link%s\n", shown, end)
	}
	if err != nil || li.Mode()&fs.ModeSymlink != 0 {
		return true, true
	}
	return true, fi.ModTime().Unix() < modTime(&f.FileHeader, u.loc).Unix()
}

// replace asks whether to replace the file shown, as Info-ZIP asks,
// unless -o or -n answers. It returns a new name when the answer gives
// one, and errStop when no answer is one of the five.
func (u *unzipper) replace(shown string) (string, bool, error) {
	switch {
	case u.o.overwrite || u.all:
		return "", true, nil
	case u.o.never || u.none:
		return "", false, nil
	}
	// Each answer that is not one of the five asks again, up to a bound
	// that holds when the input never ends.
	for range 100 {
		_ = u.out.Flush()
		fmt.Fprintf(u.inv.Stderr, "replace %s? [y]es, [n]o, [A]ll, [N]one, [r]ename: ", shown)
		line, err := u.in.ReadString('\n')
		if err != nil && line == "" {
			fmt.Fprint(u.inv.Stderr, " NULL\n(EOF or read error, treating as \"[N]one\" ...)\n")
			u.none = true
			u.raise(statusWarn)
			return "", false, nil
		}
		line = strings.TrimSuffix(line, "\n")
		if line == "" {
			fmt.Fprint(u.inv.Stderr, "error:  invalid response [{ENTER}]\n")
			continue
		}
		switch line[0] {
		case 'y', 'Y':
			return "", true, nil
		case 'n':
			return "", false, nil
		case 'A':
			u.all = true
			return "", true, nil
		case 'N':
			u.none = true
			return "", false, nil
		case 'r', 'R':
			if name := u.newName(); name != "" {
				return name, false, nil
			}
		default:
			fmt.Fprintf(u.inv.Stderr, "error:  invalid response [%s]\n", line)
		}
	}
	return "", false, errStop
}

// newName asks for a new name until the answer has one. It returns an
// empty name at the end of the input.
func (u *unzipper) newName() string {
	for range 100 {
		fmt.Fprint(u.inv.Stderr, "new name: ")
		line, err := u.in.ReadString('\n')
		if line = strings.TrimSuffix(line, "\n"); line != "" || err != nil {
			return line
		}
	}
	return ""
}

// parents makes the folders above the path target that do not exist, as
// Info-ZIP does, without a message. A part that is a file, or the empty
// file in the place of a link of the archive, stops the member.
func (u *unzipper) parents(shown, target string) bool {
	dir := path.Dir(target)
	if dir == "." || dir == "/" {
		return true
	}
	var missing []string
	for d := dir; d != "." && d != "/"; d = path.Dir(d) {
		fi, err := u.inv.Stat(d)
		if err == nil {
			if !fi.IsDir() {
				u.warn("checkdir error:  %s exists but is not directory\n                 unable to process %s.\n", caret(d), shown)
				u.raise(statusError)
				return false
			}
			break
		}
		missing = append(missing, d)
	}
	for i := len(missing) - 1; i >= 0; i-- {
		if !u.makeOne(missing[i], shown) {
			return false
		}
	}
	return true
}

// makeOne makes the folder d, for the member shown.
func (u *unzipper) makeOne(d, shown string) bool {
	fsys, rel, err := u.inv.Resolve(d)
	if err == nil {
		err = vfs.Mkdir(fsys, rel, 0o777&^u.inv.Umask)
	}
	if err != nil && !errors.Is(err, fs.ErrExist) {
		u.warn("checkdir error:  cannot create %s\n                 %s\n                 unable to process %s.\n", caret(d), applet.ErrorText(err), shown)
		u.raise(statusError)
		return false
	}
	return true
}

// makeDir makes the folder of -d and the folders above it.
func (u *unzipper) makeDir(dir string) bool {
	if fi, err := u.inv.Stat(dir); err == nil {
		if fi.IsDir() {
			return true
		}
		u.warn("checkdir:  cannot create extraction directory: %s\n           Not a directory\n", dir)
		u.raise(statusError + 1)
		return false
	}
	var missing []string
	for d := path.Clean(dir); d != "." && d != "/"; d = path.Dir(d) {
		if _, err := u.inv.Stat(d); err == nil {
			break
		}
		missing = append(missing, d)
	}
	for i := len(missing) - 1; i >= 0; i-- {
		fsys, rel, err := u.inv.Resolve(missing[i])
		if err == nil {
			err = vfs.Mkdir(fsys, rel, 0o777&^u.inv.Umask)
		}
		if err != nil && !errors.Is(err, fs.ErrExist) {
			u.warn("checkdir:  cannot create extraction directory: %s\n           %s\n", dir, applet.ErrorText(err))
			u.raise(statusError + 1)
			return false
		}
	}
	return true
}
