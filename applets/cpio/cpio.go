// Package cpio is the applet cpio, which follows GNU cpio 2.15 (D47, D51).
// It creates (-o), lists (-t) and extracts (-i) archives in the formats bin,
// odc, newc, crc, ustar, tar, hpbin and hpodc, and copies a tree of files to
// another folder (-p).
//
// An extraction never writes outside its folder (D56). It removes a leading
// "/" from a name and refuses a name that holds "..", unless
// --absolute-filenames is given. The reference keeps such names unless
// --no-absolute-filenames is given. A symbolic link is made only at the end,
// so that no member goes through a link that the archive itself made. The
// length of a name and of the text of a link has a limit, and no length of an
// archive makes the applet take memory.
//
// The applet reads no archive of another host. It does not ask for the next
// volume at the end of a tape.
package cpio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Cpio is the applet cpio.
var Cpio = &applet.Command{Name: "cpio", Run: run}

// statusFail is the status of cpio when it fails.
const statusFail = 2

// The modes of cpio.
const (
	modeNone    = 0
	modeExtract = 'i'
	modeCreate  = 'o'
	modePass    = 'p'
)

// options holds what the flags of cpio ask for.
type options struct {
	mode       byte
	list       bool
	format     format
	formatSet  bool
	file       string
	fileSet    bool
	input      string
	inputSet   bool
	output     string
	outputSet  bool
	dir        string
	dirSet     bool
	patterns   []string
	patFiles   []string
	blockSize  int64
	owner      string
	ownerSet   bool
	noOwner    bool
	uid, gid   int
	absolute   bool
	relative   bool
	appendTo   bool
	null       bool
	resetAtime bool
	makeDirs   bool
	nonmatch   bool
	deref      bool
	link       bool
	keepTime   bool
	numeric    bool
	quiet      bool
	rename     bool
	swapBytes  bool
	swapHalf   bool
	sparse     bool
	toStdout   bool
	replace    bool
	verbose    bool
	dot        bool
	verify     bool
	ignoreDev  bool
	ignoreLink bool
	renumber   bool
	forceLocal bool
	truncate   bool
}

// flags returns the flags of cpio, which set o. A bad value ends the parse
// at once, as in the reference.
func (o *options) flags(inv *applet.Invocation) *ox.FlagSet {
	bad := func(text string, args ...any) error {
		quotestyle.Errorf(inv, text, args...)
		return &applet.Stop{Status: statusFail, Usage: true}
	}
	mode := func(m byte) func(*ox.Context) error {
		return func(*ox.Context) error {
			if o.mode != modeNone {
				return bad("Mode already defined")
			}
			o.mode = m
			return nil
		}
	}
	setFormat := func(name string) error {
		if o.formatSet {
			return bad("Archive format multiply defined")
		}
		f, ok := formatOf(name)
		if !ok {
			return bad("invalid archive format `%s'; valid formats are:\ncrc newc odc bin ustar tar (all-caps also recognized)", name)
		}
		o.format, o.formatSet = f, true
		return nil
	}
	size := func(unit int64) ox.Option {
		return ox.Default(func(_ *ox.Context, s string) error {
			n, err := strconv.ParseInt(s, 10, 32)
			if err != nil || n < 1 {
				return bad("invalid block size")
			}
			o.blockSize = n * unit
			return nil
		})
	}
	value := func(v *string, set *bool) ox.Option {
		return ox.Default(func(_ *ox.Context, s string) error {
			*v, *set = s, true
			return nil
		})
	}
	return ox.Flags().
		Hook("extract", "extract files from an archive", mode(modeExtract), ox.Short("i")).
		Hook("create", "create an archive of the files that the standard input names", mode(modeCreate), ox.Short("o")).
		Hook("pass-through", "copy the files that the standard input names to a folder", mode(modePass), ox.Short("p")).
		Bool("list", "list the files of an archive", ox.Short("t"), ox.Bind(&o.list)).
		Var("block-size", "write and read blocks of N times 512 bytes", ox.HookT, ox.Spec("N"), size(512)).
		Hook("5120", "write and read blocks of 5120 bytes", func(*ox.Context) { o.blockSize = 5120 }, ox.Short("B"), ox.ShortOnly()).
		Hook("odc", "the same as --format=odc", func(*ox.Context) error { return setFormat("odc") }, ox.Short("c"), ox.ShortOnly()).
		Var("io-size", "write and read blocks of N bytes", ox.HookT, ox.Short("C"), ox.Spec("N"), size(1)).
		Var("directory", "change to the folder DIR first", ox.HookT, ox.Short("D"), ox.Spec("DIR"), value(&o.dir, &o.dirSet)).
		Bool("force-local", "take an archive with a colon in its name as a local file", ox.Bind(&o.forceLocal)).
		Var("format", "use the format FORMAT: crc, newc, odc, bin, ustar, tar, hpodc or hpbin", ox.HookT, ox.Short("H"), ox.Spec("FORMAT"),
			ox.Default(func(_ *ox.Context, s string) error { return setFormat(s) })).
		Bool("quiet", "do not write the count of blocks", ox.Bind(&o.quiet)).
		Var("owner", "give each file the owner and the group [USER][:GROUP]", ox.HookT, ox.Short("R"), ox.Spec("OWNER"),
			ox.Default(func(_ *ox.Context, s string) error {
				if o.noOwner {
					return bad("--owner cannot be used with --no-preserve-owner")
				}
				if err := o.setOwner(inv.Host.Users, s); err != nil {
					return bad("%s: %v", s, err)
				}
				return nil
			})).
		Bool("verbose", "name each file, and list more with -t", ox.Short("v"), ox.Bind(&o.verbose)).
		Bool("dot", "write a dot for each file", ox.Short("V"), ox.Bind(&o.dot)).
		Var("warning", "control the warnings: none, truncate or all", ox.HookT, ox.Short("W"), ox.Spec("FLAG"),
			ox.Default(func(_ *ox.Context, s string) error {
				switch s {
				case "none":
					o.truncate = false
				case "truncate", "all":
					o.truncate = true
				default:
					return bad("Invalid value for --warning option: %s", s)
				}
				return nil
			})).
		Var("file", "use the archive ARCHIVE", ox.HookT, ox.Short("F"), ox.Spec("ARCHIVE"), value(&o.file, &o.fileSet)).
		String("message", "taken, and left out: cpio asks for no next volume", ox.Short("M"), ox.Spec("STRING")).
		String("rsh-command", "taken, and left out: cpio reads no archive of another host", ox.Spec("COMMAND")).
		Hook("swap", "swap the halfwords of words and the bytes of halfwords", func(*ox.Context) { o.swapBytes, o.swapHalf = true, true }, ox.Short("b")).
		Bool("nonmatching", "take only the files that match no pattern", ox.Short("f"), ox.Bind(&o.nonmatch)).
		Var("input", "read the archive ARCHIVE", ox.HookT, ox.Short("I"), ox.ShortOnly(), ox.Spec("ARCHIVE"), value(&o.input, &o.inputSet)).
		Bool("numeric-uid-gid", "show the numbers of the owner and the group", ox.Short("n"), ox.Bind(&o.numeric)).
		Bool("rename", "ask for a new name for each file", ox.Short("r"), ox.Bind(&o.rename)).
		Bool("swap-bytes", "swap the bytes of each halfword of the files", ox.Short("s"), ox.Bind(&o.swapBytes)).
		Bool("swap-halfwords", "swap the halfwords of each word of the files", ox.Short("S"), ox.Bind(&o.swapHalf)).
		Bool("to-stdout", "extract the files to the standard output", ox.Bind(&o.toStdout)).
		Array("pattern-file", "read patterns from FILE", ox.Short("E"), ox.Spec("FILE"), ox.Bind(&o.patFiles)).
		Bool("only-verify-crc", "check the sums of an archive in the format crc, and extract nothing", ox.Bind(&o.verify)).
		Bool("append", "append to an archive that exists", ox.Short("A"), ox.Bind(&o.appendTo)).
		Hook("device-independent", "create an archive that does not depend on the numbers of the files", func(*ox.Context) {
			o.ignoreDev, o.ignoreLink, o.renumber = true, true, true
		}, ox.Aliases("reproducible")).
		Bool("ignore-devno", "store 0 for the device of each file", ox.Bind(&o.ignoreDev)).
		Bool("ignore-dirnlink", "store 2 links for each folder", ox.Bind(&o.ignoreLink)).
		Bool("renumber-inodes", "number the files from 0", ox.Bind(&o.renumber)).
		Var("output", "write the archive ARCHIVE", ox.HookT, ox.Short("O"), ox.ShortOnly(), ox.Spec("ARCHIVE"), value(&o.output, &o.outputSet)).
		Bool("link", "make a hard link in place of a copy, where possible", ox.Short("l"), ox.Bind(&o.link)).
		Bool("absolute-filenames", "keep a leading / and .. in the names", ox.Bind(&o.absolute)).
		Bool("no-absolute-filenames", "remove a leading / from the names, the default of an extraction", ox.Bind(&o.relative)).
		Bool("null", "names in the standard input end with a NUL", ox.Short("0"), ox.Bind(&o.null)).
		Bool("reset-access-time", "restore the time of the last access of each file that cpio read", ox.Short("a"), ox.Bind(&o.resetAtime)).
		Bool("dereference", "store or copy the files that symbolic links point to", ox.Short("L"), ox.Bind(&o.deref)).
		Bool("make-directories", "make the folders that are missing", ox.Short("d"), ox.Bind(&o.makeDirs)).
		Bool("preserve-modification-time", "keep the times of the files", ox.Short("m"), ox.Bind(&o.keepTime)).
		Hook("no-preserve-owner", "do not change the owner of the files", func(*ox.Context) error {
			if o.ownerSet {
				return bad("--no-preserve-owner cannot be used with --owner")
			}
			o.noOwner = true
			return nil
		}).
		Bool("sparse", "leave holes for the blocks of zeros", ox.Bind(&o.sparse)).
		Bool("unconditional", "replace a file that is newer too", ox.Short("u"), ox.Bind(&o.replace))
}

// The errors of the value of --owner.
var (
	errNoOwner    = errors.New("can not omit both user and group")
	errBadUser    = errors.New("invalid user")
	errBadGroup   = errors.New("invalid group")
	errLoginGroup = errors.New("cannot get the login group of a numeric UID")
)

// setOwner reads the value of --owner: USER, USER:GROUP, :GROUP, or "USER:"
// for the login group of USER. A "." can take the place of ":". An ID that s
// leaves out is -1.
func (o *options) setOwner(users applet.Users, s string) error {
	o.ownerSet, o.uid, o.gid = true, -1, -1
	user, group, sep := s, "", false
	if i := strings.IndexAny(s, ":."); i >= 0 {
		user, group, sep = s[:i], s[i+1:], true
		if s[i] == '.' && users != nil {
			if _, err := users.LookupUser(s, 0, false); err == nil {
				user, group, sep = s, "", false
			}
		}
	}
	if user == "" && group == "" {
		return errNoOwner
	}
	if user != "" {
		u, err := lookup(user, func() (applet.User, error) {
			if users == nil {
				return applet.User{}, applet.ErrNotFound
			}
			return users.LookupUser(user, 0, false)
		}, func(n int) applet.User { return applet.User{UID: n, GID: -1} })
		if err != nil {
			return errBadUser
		}
		o.uid = u.UID
		if sep && group == "" {
			if u.GID == -1 {
				return errLoginGroup
			}
			o.gid = u.GID
		}
	}
	if group != "" {
		g, err := lookup(group, func() (applet.Group, error) {
			if users == nil {
				return applet.Group{}, applet.ErrNotFound
			}
			return users.LookupGroup(group, 0, false)
		}, func(n int) applet.Group { return applet.Group{GID: n} })
		if err != nil {
			return errBadGroup
		}
		o.gid = g.GID
	}
	return nil
}

// lookup finds the user or the group s by its name, and takes a number as an
// ID when there is no such name. A "+" at the start asks for a number.
func lookup[T any](s string, find func() (T, error), number func(int) T) (T, error) {
	if !strings.HasPrefix(s, "+") {
		if v, err := find(); err == nil {
			return v, nil
		}
	}
	n, err := strconv.ParseUint(strings.TrimPrefix(s, "+"), 10, 32)
	if err != nil {
		var zero T
		return zero, err
	}
	return number(int(n)), nil
}

// check returns the message for flags that have no meaning together, or "".
// The first one that the reference finds counts.
func (o *options) check() string {
	type test struct {
		set  bool
		name string
	}
	find := func(with string, tests []test) string {
		for _, t := range tests {
			if t.set {
				return t.name + " is meaningless with " + with
			}
		}
		return ""
	}
	const (
		swapBytes = "--swap-bytes (--swap)"
		swapHalf  = "--swap-halfwords (--swap)"
	)
	switch o.mode {
	case modeCreate:
		return find("--create", []test{
			{o.makeDirs, "--make-directories"},
			{o.rename, "--rename"},
			{o.list, "--list"},
			{o.replace, "--unconditional"},
			{o.link, "--link"},
			{o.sparse, "--sparse"},
			{o.keepTime, "--preserve-modification-time"},
			{o.noOwner, "--no-preserve-owner"},
			{o.swapBytes, swapBytes},
			{o.swapHalf, swapHalf},
			{o.toStdout, "--to-stdout"},
			{o.inputSet && !(o.appendTo && !o.fileSet && !o.outputSet), "-I"},
		})
	case modeExtract:
		if s := find("--extract", []test{
			{o.link, "--link"},
			{o.resetAtime, "--reset"},
			{o.deref, "--dereference"},
			{o.appendTo, "--append"},
			{o.outputSet, "-O"},
			{o.renumber, "--renumber-inodes"},
			{o.ignoreDev, "--ignore-devno"},
		}); s != "" || !o.toStdout {
			return s
		}
		return find("--to-stdout", []test{
			{o.makeDirs, "--make-directories"},
			{o.rename, "--rename"},
			{o.noOwner, "--no-preserve-owner"},
			{o.ownerSet, "--owner"},
			{o.keepTime, "--preserve-modification-time"},
		})
	case modePass:
		if o.formatSet {
			return "Archive format is not specified in copy-pass mode (use --format option)"
		}
		return find("--pass-through", []test{
			{o.list, "--list"},
			{o.rename, "--rename"},
			{o.swapBytes, swapBytes},
			{o.swapHalf, swapHalf},
			{o.appendTo, "--append"},
			{o.relative, "--no-absolute-pathnames"},
			{o.toStdout, "--to-stdout"},
			{o.renumber, "--renumber-inodes"},
			{o.ignoreDev, "--ignore-devno"},
		})
	}
	return ""
}

// run runs cpio.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{blockSize: 512, uid: -1, gid: -1}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:       "copy files to and from archives, and from one folder to another",
		Operands:    "[PATTERN | DIR]...",
		Argp:        true,
		Flags:       o.flags(inv),
		LongOptions: []string{"force-local", "format", "file", "nonmatching", "no-absolute-filenames", "no-preserve-owner", "verbose", "version"},
	})
	if !ok {
		return res
	}
	if o.mode == modeNone {
		if !o.list {
			return inv.Usage(statusFail, "You must specify one of -oipt options.")
		}
		o.mode = modeExtract
	}
	if o.mode == modePass && len(operands) == 0 {
		return inv.Usage(statusFail, "Not enough arguments")
	}
	if o.mode == modePass && len(operands) > 1 || o.mode == modeCreate && len(operands) > 0 {
		return inv.Usage(statusFail, "Too many arguments")
	}
	if msg := o.check(); msg != "" {
		return inv.Usage(statusFail, "%s", msg)
	}
	c := &copier{ctx: ctx, inv: inv, files: inv, o: o, removed: map[string]bool{}, users: map[int]string{}, groups: map[int]string{}, chown: o.ownerSet}
	if !o.noOwner && !o.ownerSet && inv.Host.Users != nil {
		ids, err := inv.Host.Users.IDs()
		c.chown = err == nil && ids.EUID == 0
	}
	switch o.mode {
	case modeCreate:
		switch {
		case o.fileSet && o.outputSet:
			return inv.Usage(statusFail, "Both -O and -F are used in copy-out mode")
		case o.outputSet:
			o.file, o.fileSet = o.output, true
		case o.appendTo && !o.fileSet:
			return inv.Usage(statusFail, "--append is used but no archive file name is given (use -F or -O options)")
		}
		return c.create()
	case modePass:
		if o.fileSet {
			return c.fatal("-F can be used only with --create or --extract")
		}
		return c.pass(operands[0])
	}
	if o.fileSet && o.inputSet {
		return inv.Usage(statusFail, "Both -I and -F are used in copy-in mode")
	}
	if o.inputSet {
		o.file, o.fileSet = o.input, true
	}
	o.patterns = operands
	return c.read()
}

// copier holds the state of one run of cpio.
type copier struct {
	ctx context.Context
	inv *applet.Invocation
	// files is inv in the folder of -D. The names of the files that cpio
	// stores and extracts are relative to it, and the names of archives
	// are not.
	files *applet.Invocation
	o     *options
	// failed is true after an error that cpio goes on after.
	failed bool
	// chown is true when cpio sets the owners of files.
	chown bool
	// removed holds the prefixes that a message already named.
	removed map[string]bool
	// users and groups hold the names that owners looked up.
	users, groups map[int]string
	// links holds the first name of each file that has more names.
	links map[fileKey]string
	// linkErr is the error of the last hard link that failed.
	linkErr error
	// symlinks holds the symbolic links that wait for the end of an
	// extraction, and dirs the folders whose mode and time wait for it.
	symlinks []symlink
	dirs     []delayedDir
	// linkNames holds the index in symlinks of the link of each place, and
	// linkIDs the index of the link of each placeholder.
	linkNames map[string]int
	linkIDs   map[[2]uint64]int
}

// fileKey is the device and the inode of a file.
type fileKey struct {
	dev, ino uint64
}

// warn writes a message and marks the run as failed.
func (c *copier) warn(format string, args ...any) {
	c.failed = true
	quotestyle.Errorf(c.inv, format, args...)
}

// fatal writes a message and returns the result of a failed run.
func (c *copier) fatal(format string, args ...any) applet.Result {
	quotestyle.Errorf(c.inv, format, args...)
	return applet.Exit(statusFail)
}

// changeDir goes to the folder of -D. When make is true, it makes a folder
// that is missing.
func (c *copier) changeDir(make bool) (applet.Result, bool) {
	if !c.o.dirSet {
		return applet.Result{}, true
	}
	if make {
		if _, err := c.inv.Stat(c.o.dir); errors.Is(err, fs.ErrNotExist) {
			c.parents(c.o.dir + "/.")
		}
	}
	fi, err := c.inv.Stat(c.o.dir)
	if err == nil && !fi.IsDir() {
		err = syscall.ENOTDIR
	}
	if err != nil {
		return c.fatal("cannot change to directory `%s': %s", c.o.dir, applet.ErrorText(err)), false
	}
	files := *c.inv
	files.Dir = c.inv.Abs(c.o.dir)
	c.files = &files
	return applet.Result{}, true
}

// named writes the name of a file for -v, and a dot for -V.
func (c *copier) named(name string) {
	if c.o.verbose {
		_, _ = io.WriteString(c.inv.Stderr, quotestyle.Terminal(c.inv, 2, name)+"\n")
	}
	if c.o.dot {
		_, _ = io.WriteString(c.inv.Stderr, ".")
	}
}

// endDots ends the line of the dots of -V.
func (c *copier) endDots() {
	if c.o.dot {
		_, _ = io.WriteString(c.inv.Stderr, "\n")
	}
}

// end writes the count of the blocks of n bytes, and returns the result of
// the run.
func (c *copier) end(n int64) applet.Result {
	if !c.o.quiet {
		blocks := (n + c.o.blockSize - 1) / c.o.blockSize
		s := "s"
		if blocks == 1 {
			s = ""
		}
		_, _ = fmt.Fprintf(c.inv.Stderr, "%d block%s\n", blocks, s)
	}
	if c.failed {
		return applet.Exit(statusFail)
	}
	return applet.Exit(0)
}

// remote reports whether the archive name names a file of another host, in
// the form HOST:FILE, and writes a message for it.
func (c *copier) remote(name string) bool {
	host, _, colon := strings.Cut(name, ":")
	if c.o.forceLocal || !colon || host == "" || strings.Contains(host, "/") || vfs.IsAbs(name) {
		return false
	}
	quotestyle.Errorf(c.inv, "Cannot open %s: an archive of another host is not supported (use --force-local for a file with a colon in its name)", name)
	return true
}

// userName returns the name of the user uid, or its number when the user has
// no name or -n is given.
func (c *copier) userName(uid int) string {
	return idName(c.users, uid, func() (string, error) {
		if c.o.numeric || c.inv.Host.Users == nil {
			return "", applet.ErrNotFound
		}
		u, err := c.inv.Host.Users.LookupUser("", uid, true)
		return u.Name, err
	})
}

// groupName returns the name of the group gid, as userName does for a user.
func (c *copier) groupName(gid int) string {
	return idName(c.groups, gid, func() (string, error) {
		if c.o.numeric || c.inv.Host.Users == nil {
			return "", applet.ErrNotFound
		}
		g, err := c.inv.Host.Users.LookupGroup("", gid, true)
		return g.Name, err
	})
}

// idName returns the name of id from the cache names, and calls find for a
// name that is not there yet.
func idName(names map[int]string, id int, find func() (string, error)) string {
	if s, ok := names[id]; ok {
		return s
	}
	s, err := find()
	if err != nil || s == "" {
		s = strconv.FormatUint(uint64(uint32(id)), 10)
	}
	names[id] = s
	return s
}

// stripPrefix returns name without a leading "/" and without everything up
// to its last part "..". It writes a message once for each prefix that it
// removes.
func (c *copier) stripPrefix(name string) string {
	end := len(name) - len(strings.TrimLeft(name, "/"))
	for i := 0; i < len(name); {
		part, _, more := strings.Cut(name[i:], "/")
		next := i + len(part)
		if more {
			next++
		}
		if part == ".." {
			end = next
		}
		i = next
	}
	for end > 0 && end < len(name) && name[end] == '/' {
		end++
	}
	if end == 0 {
		return name
	}
	if prefix := name[:end]; !c.removed[prefix] {
		c.removed[prefix] = true
		quotestyle.Errorf(c.inv, "Removing leading `%s' from member names", prefix)
	}
	if end == len(name) {
		return "."
	}
	return name[end:]
}

// escapes reports whether name can lead out of the folder of an extraction
// after its leading slashes are removed: it holds a part "..", or, on
// Windows, a drive or a "\" at its start.
func escapes(name string) bool {
	name = strings.TrimLeft(name, "/")
	seps := "/"
	if vfs.IsAbs(`C:\`) {
		if vfs.IsAbs(name) || vfs.HasDrive(name) {
			return true
		}
		seps = `/\`
	}
	for part := range strings.FieldsFuncSeq(name, func(r rune) bool { return strings.ContainsRune(seps, r) }) {
		if part == ".." {
			return true
		}
	}
	return false
}
