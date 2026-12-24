package sftp

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	proto "github.com/xo/hail/applets/internal/sftp"
	"github.com/xo/hail/applets/internal/sshrun"
	"github.com/xo/hail/vfs"
)

// The results of dispatch.
const (
	dispatchOK = iota
	dispatchFailed
	dispatchQuit
)

// absolute returns the path p of the server, which starts at the working
// directory.
func (s *client) absolute(p string) string {
	if strings.HasPrefix(p, "/") {
		return p
	}
	return proto.Join(s.pwd, p)
}

// pattern returns the absolute path of the pattern p. The working directory
// itself is no pattern.
func (s *client) pattern(p string) string {
	if strings.HasPrefix(p, "/") {
		return p
	}
	return proto.Join(proto.EscapePattern(s.pwd), p)
}

// errorf writes the message of an error, unless the run already ends.
func (s *client) errorf(format string, args ...any) bool {
	if !s.dead() {
		s.log.Errorf(format, args...)
	}
	return false
}

// say writes the name of a file that a command works on.
func (s *client) say(format string, args ...any) {
	if !s.quiet && !s.dead() {
		s.out.Printf(format, args...)
	}
}

// dispatch runs the command in line. abort makes an error end the batch,
// and echo prints the command first.
func (s *client) dispatch(line string, abort, echo bool) int {
	c := s.parse(line)
	if c.ignore {
		abort = false
	}
	if echo && !c.silent {
		s.out.Printf("sftp> %s\n", line)
	}
	if !s.do(c, abort) && abort {
		return dispatchFailed
	}
	if c.verb == verbQuit {
		return dispatchQuit
	}
	return dispatchOK
}

// do runs the command c, and reports whether it succeeded.
func (s *client) do(c command, abort bool) bool {
	switch c.verb {
	case verbNone, verbQuit:
	case verbBad:
		return false
	case verbGet, verbReget:
		return s.get(c)
	case verbPut, verbReput:
		return s.put(c)
	case verbCopy:
		return s.conn.Copy(s.absolute(*c.path1), s.absolute(*c.path2)) == nil
	case verbRename:
		return s.conn.Rename(s.absolute(*c.path1), s.absolute(*c.path2), c.has("l")) == nil
	case verbLink, verbSymlink:
		if c.verb == verbSymlink || c.has("s") {
			return s.conn.Symlink(*c.path1, s.absolute(*c.path2)) == nil
		}
		return s.conn.Hardlink(s.absolute(*c.path1), s.absolute(*c.path2)) == nil
	case verbRm:
		return s.each(c, abort, func(p string) (bool, bool) {
			s.say("Removing %s\n", p)
			return s.conn.Remove(p) == nil, true
		})
	case verbMkdir:
		return s.mkdir(s.absolute(*c.path1), c.has("p"))
	case verbRmdir:
		return s.conn.Rmdir(s.absolute(*c.path1)) == nil
	case verbCd:
		return s.cd(c)
	case verbLs:
		return s.ls(c)
	case verbDf:
		p := s.pwd
		if c.path1 != nil {
			p = s.absolute(*c.path1)
		}
		return s.df(p, c.has("h"), c.has("i"))
	case verbLcd:
		return s.lcd(c)
	case verbLmkdir:
		return s.lmkdir(*c.path1, c.has("p"))
	case verbLls:
		s.shell("ls" + withSpace(c.rest))
	case verbShell:
		s.shell(c.rest)
	case verbLumask:
		s.conn.Files.Umask = fs.FileMode(c.number & 0o777)
		s.inv.Umask = s.conn.Files.Umask
		s.print("Local umask: %03o\n", c.number)
	case verbChmod:
		return s.each(c, abort, func(p string) (bool, bool) {
			s.say("Changing mode on %s\n", p)
			return s.setstat(p, proto.Attr{Flags: proto.AttrPerm, Perm: c.number}, c.has("h")), true
		})
	case verbChown, verbChgrp:
		return s.chown(c, abort)
	case verbPwd:
		s.out.Printf("Remote working directory: %s\n", s.pwd)
	case verbLpwd:
		p, err := s.conn.Files.Realpath(".")
		if err != nil {
			return s.errorf("Couldn't get local cwd: %s", applet.ErrorText(err))
		}
		s.out.Printf("Local working directory: %s\n", p)
	case verbHelp:
		_, _ = io.WriteString(s.inv.Stdout, help)
	case verbVersion:
		s.print("SFTP protocol version %d\n", s.conn.Version())
	case verbProgress:
		s.progress = !s.progress
		if s.progress {
			s.conn.Meter = s.meter
			s.print("Progress meter enabled\n")
		} else {
			s.conn.Meter = nil
			s.print("Progress meter disabled\n")
		}
	}
	return true
}

// print writes to the standard output.
func (s *client) print(format string, args ...any) {
	if !s.dead() {
		_, _ = fmt.Fprintf(s.inv.Stdout, format, args...)
	}
}

// withSpace returns the arguments s of lls after a space.
func withSpace(s string) string {
	if s == "" {
		return ""
	}
	return " " + s
}

// each runs do for each file that the pattern of c matches, or for the
// pattern itself when none does. do returns whether it succeeded, and
// whether the result counts. The result of the last file is the result of
// the command, as in OpenSSH.
func (s *client) each(c command, abort bool, do func(p string) (ok, counts bool)) bool {
	matches, _ := s.conn.Glob(s.pattern(*c.path1), proto.GlobNoCheck)
	result := true
	for _, m := range matches {
		if s.dead() {
			return false
		}
		ok, counts := do(m.Path)
		if counts {
			result = ok
		}
		if !ok && abort {
			return false
		}
	}
	return result
}

// setstat sets the attributes a of the file p. link is true to change a
// link itself.
func (s *client) setstat(p string, a proto.Attr, link bool) bool {
	if link {
		return s.conn.Lsetstat(p, a) == nil
	}
	return s.conn.Setstat(p, a) == nil
}

// chown runs chown and chgrp.
func (s *client) chown(c command, abort bool) bool {
	return s.each(c, abort, func(p string) (bool, bool) {
		stat := s.conn.Stat
		if c.has("h") {
			stat = s.conn.Lstat
		}
		a, err := stat(p, false)
		if err != nil {
			return false, abort
		}
		if a.Flags&proto.AttrIDs == 0 {
			return s.errorf("Can't get current ownership of remote file \"%s\"", p), abort
		}
		a.Flags = proto.AttrIDs
		if c.verb == verbChown {
			s.say("Changing owner on %s\n", p)
			a.UID = c.number
		} else {
			s.say("Changing group on %s\n", p)
			a.GID = c.number
		}
		return s.setstat(p, a, c.has("h")), true
	})
}

// mkdir creates the directory p of the server, and with parents each
// directory above it.
func (s *client) mkdir(p string, parents bool) bool {
	a := proto.Attr{Flags: proto.AttrPerm, Perm: 0o777}
	if !parents {
		return s.conn.Mkdir(p, a, false) == nil
	}
	for i := 0; i < len(p); {
		for i < len(p) && p[i] == '/' {
			i++
		}
		for i < len(p) && p[i] != '/' {
			i++
		}
		if !s.conn.IsDir(p[:i]) && s.conn.Mkdir(p[:i], a, false) != nil {
			return false
		}
	}
	return true
}

// cd changes the working directory on the server.
func (s *client) cd(c command) bool {
	p := s.startDir
	if c.path1 != nil && *c.path1 != "" {
		p = s.absolute(*c.path1)
	}
	dir, err := s.conn.Realpath(p)
	if err != nil {
		return false
	}
	a, err := s.conn.Stat(dir, false)
	switch {
	case err != nil:
		return false
	case a.Flags&proto.AttrPerm == 0:
		return s.errorf("Can't change directory: Can't check target")
	case !a.IsDir():
		return s.errorf("Can't change directory: \"%s\" is not a directory", dir)
	}
	s.pwd = dir
	return true
}

// lcd changes the local working directory.
func (s *client) lcd(c command) bool {
	p := "~"
	if c.path1 != nil && *c.path1 != "" {
		p = *c.path1
	}
	if strings.HasPrefix(p, "~") {
		var err error
		if p, err = s.expandTilde(p); err != nil {
			s.fatal("%s", err)
			return false
		}
	}
	fi, err := s.conn.Files.Stat(p)
	if err == nil && !fi.IsDir() {
		err = syscall.ENOTDIR
	}
	if err != nil {
		return s.errorf("Couldn't change local directory to \"%s\": %s", p, applet.ErrorText(err))
	}
	dir := vfs.Abs(s.conn.Files.Dir, p)
	s.conn.Files.Dir, s.inv.Dir = dir, dir
	return true
}

// expandTilde replaces ~ and ~USER at the start of p.
func (s *client) expandTilde(p string) (string, error) {
	users := s.inv.Host.Users
	var u applet.User
	if users != nil {
		if ids, err := users.IDs(); err == nil {
			u, _ = users.LookupUser("", ids.UID, true)
		}
	}
	if u.Home == "" {
		u.Home = s.inv.Env.Get("HOME")
	}
	return proto.ExpandTilde(users, u, p)
}

// lmkdir creates the local directory p, and with parents each directory
// above it.
func (s *client) lmkdir(p string, parents bool) bool {
	files := &s.conn.Files
	if !parents {
		if err := files.Mkdir(p, 0o777); err != nil {
			return s.errorf("Couldn't create local directory \"%s\": %s", p, applet.ErrorText(err))
		}
		return true
	}
	for i := 0; i < len(p); {
		for i < len(p) && p[i] == '/' {
			i++
		}
		if i == len(p) {
			break
		}
		for i < len(p) && p[i] != '/' {
			i++
		}
		err := files.Mkdir(p[:i], 0o777)
		if err != nil && !errors.Is(err, fs.ErrExist) {
			return s.errorf("mkdir_path: mkdir(\"%s\"): %s", p[:i], applet.ErrorText(err))
		}
		if !files.IsDir(p[:i]) {
			return s.errorf("mkdir_path: open(\"%s\"): %s", p[:i], applet.ErrorText(syscall.ENOTDIR))
		}
	}
	return true
}

// shell runs a command with the shell of the user, or the shell itself.
func (s *client) shell(text string) {
	sh := s.inv.Env.Get("SHELL")
	if sh == "" {
		sh = "/bin/sh"
	}
	argv := []string{sh}
	if text != "" {
		argv = append(argv, "-c", text)
	}
	child := *s.inv
	child.Stdin = s.tty.Stdin
	res, err := sshrun.Run(s.ctx, &child, argv)
	switch {
	case s.dead():
	case err != nil:
		_, _ = fmt.Fprintf(s.inv.Stderr, "Couldn't execute \"%s\": %s\n", sh, startError(err))
		s.errorf("Shell exited with status 1")
	case res.Signal != 0:
		s.errorf("Shell exited abnormally")
	case res.Status != 0:
		s.errorf("Shell exited with status %d", res.Status)
	}
}

// copyFlags returns the flags of a copy for the command c.
func (s *client) copyFlags(c command) proto.CopyFlags {
	return proto.CopyFlags{
		Preserve: s.preserve || c.has("pP"),
		Resume:   s.resume || c.has("a") || c.verb == verbReget || c.verb == verbReput,
		Fsync:    s.fsync || c.has("f"),
		Announce: true,
	}
}

// matched returns the number of the files that matches holds.
func matched(matches []proto.Match) int {
	n := 0
	for _, m := range matches {
		if m.Attr != nil {
			n++
		}
	}
	return n
}

// get copies files from the server.
func (s *client) get(c command) bool {
	pat := s.pattern(*c.path1)
	matches, err := s.conn.Glob(pat, proto.GlobMark)
	switch {
	case errors.Is(err, proto.ErrGlobSpace):
		return s.errorf("Too many matches for \"%s\".", pat)
	case err != nil:
		return s.errorf("File \"%s\" not found.", pat)
	}
	files, many := &s.conn.Files, matched(matches) > 1
	if many && c.path2 != nil && !files.IsDir(*c.path2) {
		return s.errorf("Multiple source paths, but destination \"%s\" is not a directory", *c.path2)
	}
	o, ok := s.copyFlags(c), true
	for _, m := range matches {
		if s.dead() {
			return false
		}
		// The name on this side is the last element of the path. The
		// pattern gave it, or a name of the server that the pattern
		// matches, so it never leads out of the target.
		name := m.Base()
		if name == "" || name == ".." {
			name = "."
		}
		if m.Found && !proto.PlainName(name) {
			ok = s.errorf("Server sent suspect path \"%s\"", m.Path)
			continue
		}
		dst := name
		if c.path2 != nil {
			dst = *c.path2
			if many || files.IsDir(dst) {
				dst = proto.Join(dst, name)
			}
		}
		if o.Resume {
			s.say("Resuming %s to %s\n", m.Path, dst)
		} else {
			s.say("Fetching %s to %s\n", m.Path, dst)
		}
		if strings.HasSuffix(m.Path, "/") && (s.recursive || c.has("rR")) {
			err = s.conn.DownloadDir(m.Path, dst, nil, o)
		} else {
			err = s.conn.Download(m.Path, dst, nil, o)
		}
		ok = ok && err == nil
	}
	return ok
}

// put copies files to the server.
func (s *client) put(c command) bool {
	files := &s.conn.Files
	matches, err := files.Glob(*c.path1, proto.GlobNoCheck|proto.GlobMark)
	if err != nil {
		return s.errorf("File \"%s\" not found.", *c.path1)
	}
	dst, isDir := "", true
	if c.path2 != nil {
		dst = s.absolute(*c.path2)
		isDir = s.conn.IsDir(dst)
	}
	many := matched(matches) > 1
	if many && !isDir {
		return s.errorf("Multiple paths match, but destination \"%s\" is not a directory", dst)
	}
	o, ok := s.copyFlags(c), true
	for _, m := range matches {
		if s.dead() {
			return false
		}
		if _, err := files.Stat(m.Path); err != nil {
			ok = s.errorf("stat %s: %s", m.Path, applet.ErrorText(err))
			continue
		}
		name := m.Base()
		if name == ".." {
			name = "."
		}
		to := dst
		switch {
		case c.path2 == nil:
			to = s.absolute(name)
		case many || isDir:
			to = proto.Join(dst, name)
		}
		if o.Resume {
			s.say("Resuming upload of %s to %s\n", m.Path, to)
		} else {
			s.say("Uploading %s to %s\n", m.Path, to)
		}
		if strings.HasSuffix(m.Path, "/") && (s.recursive || c.has("rR")) {
			err = s.conn.UploadDir(m.Path, to, o)
		} else {
			err = s.conn.Upload(m.Path, to, o)
		}
		ok = ok && err == nil
	}
	return ok
}

// help is the answer of the command help.
const help = `Available commands:
bye                                Quit sftp
cd path                            Change remote directory to 'path'
chgrp [-h] grp path                Change group of file 'path' to 'grp'
chmod [-h] mode path               Change permissions of file 'path' to 'mode'
chown [-h] own path                Change owner of file 'path' to 'own'
copy oldpath newpath               Copy remote file
cp oldpath newpath                 Copy remote file
df [-hi] [path]                    Display statistics for current directory or
                                   filesystem containing 'path'
exit                               Quit sftp
get [-afpR] remote [local]         Download file
help                               Display this help text
lcd path                           Change local directory to 'path'
lls [ls-options [path]]            Display local directory listing
lmkdir [-p] path                   Create local directory
ln [-s] oldpath newpath            Link remote file (-s for symlink)
lpwd                               Print local working directory
ls [-1afhlnrSt] [path]             Display remote directory listing
lumask umask                       Set local umask to 'umask'
mkdir [-p] path                    Create remote directory
progress                           Toggle display of progress meter
put [-afpR] local [remote]         Upload file
pwd                                Display remote working directory
quit                               Quit sftp
reget [-fpR] remote [local]        Resume download file
rename oldpath newpath             Rename remote file
reput [-fpR] local [remote]        Resume upload file
rm path                            Delete remote file
rmdir path                         Remove remote directory
symlink oldpath newpath            Symlink remote file
version                            Show SFTP version
!command                           Execute 'command' in local shell
!                                  Escape to local shell
?                                  Synonym for help
`
