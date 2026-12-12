package app

// This file gives the file system of a host page the files that a user and
// a program expect on Linux (W135). /usr/bin/hail stands for the binary of
// hail, /usr/bin holds a link to it for each applet, and /bin, /sbin and
// /usr/sbin lead to /usr/bin, as on a system whose /bin is in /usr. ls,
// which, type and hash then show each command where a user looks for it,
// and the shell runs the applet of a link to /usr/bin/hail, as it does on
// a system. A terminfo entry for the terminal of the page lets clear,
// reset, less, more and hail nano find its strings.
//
// The shell of the page runs as the user "user", with the ID 1000, and
// /etc/passwd and /etc/group hold the users and groups that Debian gives
// every system (W136). The files of the system belong to root.
//
// The page makes up a system, as pageSystem gives it, and /etc/hostname
// and /etc/hosts name its host as Debian names one (W140).
//
// /dev holds null, zero, full, random and urandom, and the links stdin,
// stdout, stderr and fd (W139). A command that the browser build cannot
// run, such as ps, still has its link in /usr/bin, and says so when it
// runs.

import (
	"bytes"
	"errors"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/env"
	"github.com/xo/hail/vfs"
)

// standInPath is the file that stands for the binary of hail in the file
// system of a host page.
const standInPath = "/usr/bin/hail"

// standInText is what the file at standInPath holds.
const standInText = "hail runs in this page, built for WebAssembly. This file stands for its\n" +
	"binary, and each command in /usr/bin is a link to it.\n"

// pageIDs are the IDs of the user of a host page: the user "user", with
// the IDs 1000, in the groups audio, video, plugdev and users.
var pageIDs = applet.IDs{UID: 1000, EUID: 1000, GID: 1000, EGID: 1000, Groups: []int{1000, 29, 44, 46, 100}}

// pageHome is the home directory of the user of a host page.
const pageHome = "/home/user"

// passwdText is /etc/passwd of a host page: the users of base-passwd of
// Debian 12, and the user of the page.
var passwdText = strings.Join([]string{
	"root:x:0:0:root:/root:/bin/bash",
	"daemon:x:1:1:daemon:/usr/sbin:/usr/sbin/nologin",
	"bin:x:2:2:bin:/bin:/usr/sbin/nologin",
	"sys:x:3:3:sys:/dev:/usr/sbin/nologin",
	"sync:x:4:65534:sync:/bin:/bin/sync",
	"games:x:5:60:games:/usr/games:/usr/sbin/nologin",
	"man:x:6:12:man:/var/cache/man:/usr/sbin/nologin",
	"lp:x:7:7:lp:/var/spool/lpd:/usr/sbin/nologin",
	"mail:x:8:8:mail:/var/mail:/usr/sbin/nologin",
	"news:x:9:9:news:/var/spool/news:/usr/sbin/nologin",
	"uucp:x:10:10:uucp:/var/spool/uucp:/usr/sbin/nologin",
	"proxy:x:13:13:proxy:/bin:/usr/sbin/nologin",
	"www-data:x:33:33:www-data:/var/www:/usr/sbin/nologin",
	"backup:x:34:34:backup:/var/backups:/usr/sbin/nologin",
	"list:x:38:38:Mailing List Manager:/var/list:/usr/sbin/nologin",
	"irc:x:39:39:ircd:/run/ircd:/usr/sbin/nologin",
	"nobody:x:65534:65534:nobody:/nonexistent:/usr/sbin/nologin",
	"user:x:1000:1000:user:" + pageHome + ":/bin/hail",
}, "\n") + "\n"

// groupText is /etc/group of a host page: the groups of base-passwd of
// Debian 12, and the group of the user of the page.
var groupText = strings.Join([]string{
	"root:x:0:", "daemon:x:1:", "bin:x:2:", "sys:x:3:", "adm:x:4:",
	"tty:x:5:", "disk:x:6:", "lp:x:7:", "mail:x:8:", "news:x:9:",
	"uucp:x:10:", "man:x:12:", "proxy:x:13:", "kmem:x:15:",
	"dialout:x:20:", "fax:x:21:", "voice:x:22:", "cdrom:x:24:",
	"floppy:x:25:", "tape:x:26:", "sudo:x:27:", "audio:x:29:user",
	"dip:x:30:", "www-data:x:33:", "backup:x:34:", "operator:x:37:",
	"list:x:38:", "irc:x:39:", "src:x:40:", "shadow:x:42:", "utmp:x:43:",
	"video:x:44:user", "sasl:x:45:", "plugdev:x:46:user", "staff:x:50:",
	"games:x:60:", "users:x:100:user", "nogroup:x:65534:",
	"user:x:1000:",
}, "\n") + "\n"

// pageHost is the name of the host of a host page (W140).
const pageHost = "hail"

// hostnameText and hostsText are /etc/hostname and /etc/hosts of a host
// page, as the installer of Debian 12 writes them for the host pageHost.
var (
	hostnameText = pageHost + "\n"
	hostsText    = "127.0.0.1\tlocalhost\n" +
		"127.0.1.1\t" + pageHost + "\n" +
		"\n" +
		"# The following lines are desirable for IPv6 capable hosts\n" +
		"::1     localhost ip6-localhost ip6-loopback\n" +
		"ff02::1 ip6-allnodes\n" +
		"ff02::2 ip6-allrouters\n"
)

// pageSystem returns the system of a host page, whose files ns holds. The
// page has no kernel to ask, so the system is made up (W140): Linux, as
// the files of the page are those of Linux, on the host pageHost and the
// machine wasm32. The release of its kernel is the version of hail.
// hostid and hostname -i find the address of the host in /etc/hosts.
func pageSystem(ns vfs.Namespace) applet.System {
	return &applet.NamedSystem{FS: ns, Info: applet.Uname{
		Sysname:    "Linux",
		Nodename:   pageHost,
		Release:    strings.TrimPrefix(version(), "v"),
		Version:    "#1 hail in a web page",
		Machine:    "wasm32",
		Domainname: "(none)",
	}}
}

// hostedFiles writes the files of the system into ns as root, with
// systemFiles, and returns the files of ns as the user of the page, with
// the part Users that gives the IDs of that user. Only a file system in
// memory has users that hail gives. Another ns gets the files as it is,
// and keeps the users of the system. The files that the function returns
// are good to use when it fails.
func hostedFiles(ns vfs.Namespace, names []string) (vfs.Namespace, applet.Users, error) {
	m, ok := ns.(*vfs.Mem)
	if !ok {
		if err := systemFiles(ns, names); err != nil {
			return ns, nil, err
		}
		return ns, nil, pageConfig(ns)
	}
	user := m.As(pageIDs.UID, pageIDs.GID, pageIDs.Groups)
	users := &applet.FileUsers{FS: user, Process: &pageIDs}
	if err := systemFiles(m.As(0, 0, nil), names); err != nil {
		return user, users, err
	}
	return user, users, pageConfig(user)
}

// pageConfigDir is the configuration directory of the user of a page.
const pageConfigDir = pageHome + "/.config/hail"

// pageConfig writes the config.yaml of a page in pageConfigDir, when the
// directory does not exist (W143). It is the file that hail writes at its
// first start, with z turned on. A page that gave its own directory keeps
// it, and a shell that starts after another one only looks.
func pageConfig(ns vfs.Namespace) error {
	if exists(ns, pageConfigDir) {
		return nil
	}
	if err := mkdirAll(ns, path.Dir(pageConfigDir)); err != nil {
		return err
	}
	fsys, name, err := ns.Resolve(pageConfigDir)
	if err != nil {
		return err
	}
	if err := vfs.Mkdir(fsys, name, 0o700); err != nil {
		return err
	}
	return writeNew(ns, path.Join(pageConfigDir, env.FileName), pageConfigText())
}

// pageConfigText returns the config.yaml of a page: the file that hail
// writes at its first start, with the key z turned on.
func pageConfigText() []byte {
	return bytes.Replace(env.DefaultConfig(), []byte("\n#z: false\n"), []byte("\nz: true\n"), 1)
}

// systemFiles writes into ns the files that a system of Linux has: the
// file at standInPath, a link to it in /usr/bin for each name of names,
// /bin, /sbin and /usr/sbin, /etc/passwd, /etc/group, /etc/hostname and
// /etc/hosts, the directories
// /root, /tmp and the home of the user, the entries of terminfoEntries,
// and the files of devFiles. It writes only a file that does not exist, so that a
// page can give its own file in place of one, and a shell that starts
// after another one only looks.
func systemFiles(ns vfs.Namespace, names []string) error {
	for _, d := range []struct {
		path     string
		mode     fs.FileMode
		uid, gid int
	}{
		{"/root", 0o700, 0, 0},
		{"/tmp", fs.ModeSticky | 0o777, 0, 0},
		{pageHome, 0o755, pageIDs.UID, pageIDs.GID},
	} {
		if exists(ns, d.path) {
			continue
		}
		if err := mkdirAll(ns, d.path); err != nil {
			return err
		}
		fsys, name, err := ns.Resolve(d.path)
		if err != nil {
			return err
		}
		if err := vfs.Chmod(fsys, name, d.mode); err != nil {
			return err
		}
		if err := vfs.Chown(fsys, name, d.uid, d.gid); err != nil && !errors.Is(err, errors.ErrUnsupported) {
			return err
		}
	}
	for _, f := range []struct {
		path string
		data string
		mode fs.FileMode
	}{
		{standInPath, standInText, 0o755},
		{"/etc/passwd", passwdText, 0o644},
		{"/etc/group", groupText, 0o644},
		{"/etc/hostname", hostnameText, 0o644},
		{"/etc/hosts", hostsText, 0o644},
	} {
		if exists(ns, f.path) {
			continue
		}
		if err := writeFile(ns, f.path, []byte(f.data)); err != nil {
			return err
		}
		fsys, name, err := ns.Resolve(f.path)
		if err != nil {
			return err
		}
		if err := vfs.Chmod(fsys, name, f.mode); err != nil {
			return err
		}
	}
	base := path.Base(standInPath)
	for _, name := range names {
		if name == base || name == "" || name == "." || name == ".." || path.Base(name) != name {
			continue
		}
		if err := symlink(ns, base, path.Join(path.Dir(standInPath), name)); err != nil {
			return err
		}
	}
	for _, l := range [][2]string{{"usr/bin", "/bin"}, {"usr/bin", "/sbin"}, {"bin", "/usr/sbin"}} {
		if err := symlink(ns, l[0], l[1]); err != nil {
			return err
		}
	}
	for _, e := range terminfoEntries {
		p := path.Join("/usr/share/terminfo", e.name[:1], e.name)
		if exists(ns, p) {
			continue
		}
		if err := writeFile(ns, p, e.encode()); err != nil {
			return err
		}
	}
	return devFiles(ns)
}

// devices are the files of /dev that a host page gets, with the device
// numbers of Linux. A file system in memory gives each one what Linux
// gives (W139).
var devices = []struct {
	name         string
	major, minor uint64
}{
	{"null", 1, 3},
	{"zero", 1, 5},
	{"full", 1, 7},
	{"random", 1, 8},
	{"urandom", 1, 9},
}

// devLinks are the symbolic links of /dev on Linux. The shell reads the
// names /dev/stdin, /dev/stdout, /dev/stderr and /dev/fd/N itself, so they
// work where /proc does not exist, as in the browser.
var devLinks = [][2]string{
	{"/proc/self/fd", "/dev/fd"},
	{"/proc/self/fd/0", "/dev/stdin"},
	{"/proc/self/fd/1", "/dev/stdout"},
	{"/proc/self/fd/2", "/dev/stderr"},
}

// devFiles writes /dev into ns: the devices of devices, owned by root with
// the mode 0666, and the links of devLinks. It writes only a file that
// does not exist. A file system that cannot make a device gets the rest.
func devFiles(ns vfs.Namespace) error {
	if !exists(ns, "/dev") {
		if err := mkdirAll(ns, "/dev"); err != nil {
			return err
		}
	}
	for _, d := range devices {
		p := path.Join("/dev", d.name)
		if exists(ns, p) {
			continue
		}
		fsys, name, err := ns.Resolve(p)
		if err != nil {
			return err
		}
		dev := d.major<<8 | d.minor
		err = vfs.Mknod(fsys, name, fs.ModeDevice|fs.ModeCharDevice|0o666, dev)
		switch {
		case errors.Is(err, errors.ErrUnsupported), errors.Is(err, fs.ErrPermission):
			continue
		case err != nil:
			return err
		}
	}
	for _, l := range devLinks {
		if err := symlink(ns, l[0], l[1]); err != nil {
			return err
		}
	}
	return nil
}

// hostedNames returns the names of the commands that /usr/bin of a host
// page holds: the applets of the build, and the names of the shells where
// hail runs a new shell in its own process.
func hostedNames() []string {
	names := appletNames()
	if !canStart {
		names = append(slices.Clone(names), shellNames...)
	}
	return names
}

// writePageFile writes a file that a host page gives, with its
// directories. In a file system in memory, it writes as root, so that a
// page can put a file anywhere, such as /bin/prog. It gives a new file, and
// each directory that it makes, to the user of the page, who can then
// change them (W136). A file that was there keeps its owner. Another ns
// gets the file as the system lets it.
func writePageFile(ns vfs.Namespace, p string, data []byte) error {
	m, ok := ns.(*vfs.Mem)
	if !ok {
		return writeFile(ns, p, data)
	}
	root := m.As(0, 0, nil)
	var made []string
	if !exists(root, p) {
		made = append(made, p)
	}
	for d := path.Dir(p); d != "/" && d != "." && !exists(root, d); d = path.Dir(d) {
		made = append(made, d)
	}
	if err := writeFile(root, p, data); err != nil {
		return err
	}
	for _, q := range made {
		fsys, name, err := root.Resolve(q)
		if err != nil {
			return err
		}
		if err := vfs.Chown(fsys, name, pageIDs.UID, pageIDs.GID); err != nil {
			return err
		}
	}
	return nil
}

// isStandIn reports whether ns holds at standInPath the file that
// systemFiles writes, which stands for the binary of hail.
func isStandIn(ns vfs.Namespace) bool {
	if ns == nil {
		return false
	}
	fsys, name, err := ns.Resolve(standInPath)
	if err != nil {
		return false
	}
	data, err := fs.ReadFile(fsys, name)
	return err == nil && string(data) == standInText
}

// exists reports whether a file is at the absolute path p in ns. A
// symbolic link counts, wherever it leads.
func exists(ns vfs.Namespace, p string) bool {
	fsys, name, err := ns.Resolve(p)
	if err != nil {
		return false
	}
	_, err = fs.Lstat(fsys, name)
	return err == nil
}

// symlink makes the file at the absolute path p in ns a symbolic link to
// the text target, unless a file is there.
func symlink(ns vfs.Namespace, target, p string) error {
	if exists(ns, p) {
		return nil
	}
	fsys, name, err := ns.Resolve(p)
	if err != nil {
		return err
	}
	if err := vfs.Symlink(fsys, target, name); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}
