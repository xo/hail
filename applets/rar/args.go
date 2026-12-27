package rar

import (
	"cmp"
	"fmt"
	"io"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// The answers to a file that exists.
const (
	overwriteAsk    = 0
	overwriteAll    = 'a'
	overwriteNever  = 'e'
	overwriteRename = 'r'
)

// The ways to store the paths, by the switches -ep, -ep1, -ep2 and -ep3, and
// -ep4.
const (
	pathsKeep = iota
	pathsNone
	pathsNoBase
	pathsFull
	pathsNoPrefix
)

// The ways to store symbolic links.
const (
	linksFollow = iota
	linksStore
	linksSkip
)

// options holds a command line.
type options struct {
	command string
	// count is the number after the commands rr and rv, and percent says
	// that it is a percentage.
	count   int
	percent bool
	// find is what the command i searches for.
	find pattern
	// module is the name after the command s, and sfxOff is true for s-.
	module  string
	sfxOff  bool
	archive string
	names   []string
	// dest is the folder of the extraction, with "/" at its end, or "".
	dest string

	// The messages.
	quiet, silent, errOut, noBanner, noDone, noNames, noPercent bool
	showVersion, noComment, yes                                 bool

	// logs holds the files of -log.
	logs []*logFile

	// The limits of -lim, or 0 for none: the bytes that the program writes
	// to the disk, the bytes of a dictionary, and the seconds that it runs.
	diskLimit, memoryLimit, timeLimit int64

	// The character sets of -sc: those of the list files and of the comments.
	listSet, commentSet charset

	// Lists.
	noLists, scanned bool
	exclude, include []string

	// The password. askPassword is true for -p and -hp without one, and
	// noPassword for -p-.
	password                             string
	hasPassword, askPassword, noPassword bool
	encryptHeaders                       bool

	// The names.
	recurse, noRecurse, recurseWild bool
	paths                           int
	prefix                          string // -ep4
	inside                          string // -ap
	lower, upper                    bool
	noDirs                          bool
	dateName                        string // -ag
	hasDate                         bool
	outDir                          int // -ad, -ad1 and -ad2

	// The choice of files.
	fresh, update, sync    bool
	smaller, larger        int64
	after, before          time.Time
	newerThan, olderThan   time.Duration
	links                  int
	hardLinks, unsafeLinks bool
	identical              int
	identicalMin           int64
	versions               int
	hasVersions            bool

	// The extraction.
	overwrite                           byte
	keepBroken, noAttributes, deleteArc bool

	// The packing.
	level         int
	dictionary    int64
	maxDictionary int64
	solid         bool
	byVolume      bool
	solidCount    int
	solidExt      bool
	noSort        bool
	store         []string
	blake, crc    bool
	quickAll      bool
	quickOff      bool
	recovery      int
	lock          bool
	comment       string
	hasComment    bool
	volumes       []int64
	allVolumes    bool
	recVolumes    int
	recPercent    bool
	sfx           string
	hasSFX        bool
	saveName      bool
	restoreName   bool
	owners        bool
	stdinName     string
	hasStdin      bool
	keepTime      bool
	latestTime    bool
	testAfter     bool
	deleteFiles   bool
	wipeFiles     bool
	workDir       string
	// delta, x86 and text are what -mc says about the parts of the packing.
	delta, x86, text switchState
	// deltaChannels is the number of channels of -mcNd.
	deltaChannels int
	// threads is the number of goroutines that pack, or 0 for the usual one.
	threads int
	// mtime, ctime and atime are the precision of each time that -ts sets:
	// 0 for no time, 1 for seconds and more for all digits.
	mtime, ctime, atime int
}

// commands holds the commands, and whether unrar has each one.
var commands = map[string]bool{
	"a": false, "u": false, "f": false, "m": false, "mf": false, "d": false,
	"c": false, "ch": false, "cw": false, "k": false, "r": false,
	"i": false, "rc": false, "rn": false, "rr": false, "rv": false, "s": false,
	"e": true, "x": true, "t": true, "p": true,
	"l": true, "lt": true, "lb": true, "v": true, "vt": true, "vb": true,
}

// parse reads the arguments and the switches of the environment.
func (p *program) parse(args []string) (*options, error) {
	o := &options{level: -1, larger: -1, smaller: -1, mtime: 9, recovery: -1}
	config := !slices.ContainsFunc(args, func(a string) bool { return strings.EqualFold(a, "-cfg-") })
	if config {
		// The manual of RAR names the variable RAR too, which RAR 7.30 does
		// not read.
		for _, f := range strings.Fields(p.inv.Env.Get("RARINISWITCHES")) {
			if err := o.set(p.name, strings.TrimPrefix(f, "-")); err != nil {
				return o, err
			}
		}
	}
	var words []string
	for i, a := range args {
		if a == "--" {
			words = append(words, args[i+1:]...)
			break
		}
		if a == "--help" && len(args) == 1 {
			break
		}
		if len(a) < 2 || a[0] != '-' {
			words = append(words, a)
			continue
		}
		if err := o.set(p.name, a[1:]); err != nil {
			return o, err
		}
	}
	if o.showVersion {
		return o, nil
	}
	if len(words) == 0 {
		if len(args) > 0 && !slices.Contains([]string{"-?", "-h", "--help"}, args[0]) {
			return o, usageError("")
		}
		return o, nil
	}
	if err := o.setCommand(p.name, words[0]); err != nil {
		return o, err
	}
	if config {
		if err := p.readConfig(o); err != nil {
			return o, err
		}
	}
	if words = words[1:]; len(words) == 0 {
		return o, usageError("")
	}
	o.archive, o.names = words[0], words[1:]
	if i := slices.IndexFunc(o.names, func(n string) bool { return strings.HasSuffix(n, "/") }); i >= 0 && takesFolder(o.command) {
		o.dest = o.names[i]
		o.names = slices.Delete(o.names, i, i+1)
	} else if o.command == "x" || o.command == "e" {
		// A name of a folder that is there is the folder to write to.
		i := slices.IndexFunc(o.names, func(n string) bool {
			fi, err := p.inv.Stat(n)
			return err == nil && fi.IsDir()
		})
		if i >= 0 {
			o.dest = o.names[i] + "/"
			o.names = slices.Delete(o.names, i, i+1)
		}
	}
	return o, nil
}

// takesFolder reports whether a name with "/" at its end is the folder that
// the command c writes to. RAR leaves such a name out for the commands that
// write no file.
func takesFolder(c string) bool {
	return slices.Contains([]string{"x", "e", "r", "t", "p"}, c) || c != "" && (c[0] == 'l' || c[0] == 'v')
}

// setCommand reads the command word.
func (o *options) setCommand(program, word string) error {
	c := strings.ToLower(word)
	switch {
	case strings.HasPrefix(c, "rr"):
		n, percent, err := parseCount(c[2:])
		if err != nil {
			return usageError("")
		}
		o.command, o.count, o.percent = "rr", n, percent
	case strings.HasPrefix(c, "rv"):
		n, percent, err := parseCount(c[2:])
		if err != nil {
			return usageError("")
		}
		o.command, o.count, o.percent = "rv", n, percent
	case c == "s-":
		o.command, o.sfxOff = "s", true
	case strings.HasPrefix(c, "s"):
		o.command, o.module = "s", word[1:]
	case strings.HasPrefix(c, "i"):
		o.command = "i"
		var ok bool
		if o.find, ok = parsePattern(word[1:]); !ok {
			return usageError("")
		}
	case c == "la", c == "va":
		o.command = c[:1]
	default:
		o.command = c
	}
	if forUnrar, ok := commands[o.command]; !ok || program == "unrar" && !forUnrar {
		o.command = ""
		return usageError("")
	}
	return nil
}

// parseCount reads a number with an optional "%" or "p" at its end. No
// number gives -1.
func parseCount(s string) (n int, percent bool, err error) {
	t := strings.TrimRight(strings.ToLower(s), "%p")
	percent = t != strings.ToLower(s)
	if t == "" {
		return -1, percent, nil
	}
	n, err = strconv.Atoi(t)
	if err != nil || n < 0 {
		return 0, false, cmp.Or(err, strconv.ErrRange)
	}
	return n, percent, nil
}

// readConfig reads the switches of the file .rarrc in the home folder.
func (p *program) readConfig(o *options) error {
	home := p.inv.Env.Get("HOME")
	if home == "" {
		return nil
	}
	f, err := p.inv.Open(path.Join(home, ".rarrc"))
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxList))
	if err != nil {
		return nil
	}
	for line := range strings.Lines(string(b)) {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		key = strings.ToLower(strings.TrimSpace(key))
		if !ok || key != "switches" && key != "switches_"+o.command {
			continue
		}
		for _, s := range strings.Fields(value) {
			if err := o.set(p.name, strings.TrimPrefix(s, "-")); err != nil {
				return err
			}
		}
	}
	return nil
}

// ignored holds the switches that change nothing in hail. They set the
// priority, how other programs open a file, or a sound.
var ignored = []string{"ri", "isnd", "dh", "cfg-", "idv", "vn"}

// packs holds the first letters of the switches that unrar does not have.
var packs = []string{"df", "dw", "ma", "oi", "tk", "tl", "sfx", "log"}

// set reads one switch, without the "-" before it.
func (o *options) set(program, s string) error {
	l := strings.ToLower(s)
	unknown := usageError("Unknown option: " + shown(s))
	if program == "unrar" && slices.ContainsFunc(packs, func(p string) bool { return strings.HasPrefix(l, p) }) {
		return unknown
	}
	if ok, err := o.setExact(l); ok || err != nil {
		return err
	}
	if slices.ContainsFunc(ignored, func(p string) bool { return strings.HasPrefix(l, p) }) {
		return nil
	}
	ok := false
	switch {
	case strings.HasPrefix(l, "ag"):
		o.dateName, o.hasDate, ok = s[2:], true, true
	case strings.HasPrefix(l, "ap"):
		o.inside, ok = strings.ReplaceAll(s[2:], `\`, "/"), true
	case strings.HasPrefix(l, "ep4"):
		o.paths, o.prefix, ok = pathsNoPrefix, strings.ReplaceAll(s[3:], `\`, "/"), true
	case strings.HasPrefix(l, "hp"):
		o.encryptHeaders, ok = true, true
		o.setPassword(s[2:])
	case strings.HasPrefix(l, "id"):
		ok = o.setMessages(l[2:])
	case strings.HasPrefix(l, "log"):
		ok = o.setLog(s[3:])
	case strings.HasPrefix(l, "lim"):
		ok = o.setLimit(s[3:])
	case strings.HasPrefix(l, "mc"):
		ok = o.setModule(l[2:])
	case strings.HasPrefix(l, "md"):
		ok = o.setDictionary(l[2:])
	case strings.HasPrefix(l, "mt"):
		o.threads, ok = parseThreads(l[2:])
	case strings.HasPrefix(l, "ms"):
		o.store, ok = parseTypes(l[2:]), true
	case len(l) == 2 && l[0] == 'm' && l[1] >= '0' && l[1] <= '5':
		o.level, ok = int(l[1]-'0'), true
	case strings.HasPrefix(l, "oi"):
		ok = o.setIdentical(l[2:])
	case l == "os" && runtime.GOOS == "windows":
		return usageError("-os: hail does not save the streams of NTFS")
	case strings.HasPrefix(l, "op"):
		o.dest, ok = strings.TrimSuffix(s[2:], "/")+"/", len(s) > 2
	case strings.HasPrefix(l, "n"):
		o.include, ok = append(o.include, s[1:]), true
	case strings.HasPrefix(l, "p"):
		ok = true
		o.setPassword(s[1:])
	case strings.HasPrefix(l, "rr"):
		n, _, err := parseCount(l[2:])
		o.recovery, ok = cmp.Or(max(n, 0), 3), err == nil
		if n == 0 {
			o.recovery = 0
		}
	case strings.HasPrefix(l, "rv"):
		n, percent, err := parseCount(l[2:])
		o.recVolumes, o.recPercent, ok = n, percent || n < 0, err == nil
		if n < 0 {
			o.recVolumes = 10
		}
	case strings.HasPrefix(l, "sc"):
		ok = o.setCharset(l[2:])
	case strings.HasPrefix(l, "sfx"):
		o.sfx, o.hasSFX, ok = s[3:], true, true
	case strings.HasPrefix(l, "si"):
		o.stdinName, o.hasStdin, ok = cmp.Or(s[2:], "stdin"), true, true
	case strings.HasPrefix(l, "sl"):
		o.smaller, ok = parseSize(l[2:], 1)
	case strings.HasPrefix(l, "sm"):
		o.larger, ok = parseSize(l[2:], 1)
	case strings.HasPrefix(l, "s"):
		ok = o.setSolid(l[1:])
	case strings.HasPrefix(l, "ta"), strings.HasPrefix(l, "tb"), strings.HasPrefix(l, "tn"), strings.HasPrefix(l, "to"):
		ok = o.setAge(l[1], strings.TrimPrefix(l[2:], "m"))
	case strings.HasPrefix(l, "ts"):
		ok = o.setTimes(l[2:])
	case strings.HasPrefix(l, "ver"):
		n, _, err := parseCount(l[3:])
		o.versions, o.hasVersions, ok = max(n, 0), true, err == nil
	case strings.HasPrefix(l, "v"):
		var size int64
		if size, ok = parseSize(l[1:], 1000); ok && size > 0 {
			o.volumes = append(o.volumes, size)
		}
	case strings.HasPrefix(l, "w"):
		o.workDir, ok = s[1:], len(s) > 1
	case strings.HasPrefix(l, "x"):
		o.exclude, ok = append(o.exclude, s[1:]), true
	case strings.HasPrefix(l, "z"):
		o.comment, o.hasComment, ok = s[1:], true, true
	}
	if !ok {
		return unknown
	}
	return nil
}

// maxThreads is the most threads that -mt takes, as in RAR.
const maxThreads = 64

// parseThreads reads the number of -mt.
func parseThreads(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= 1 && n <= maxThreads
}

// setExact reads a switch without a value. ok is false when l is none.
func (o *options) setExact(l string) (ok bool, err error) {
	switch l {
	case "@", "@-":
		o.noLists = true
	case "@+":
		o.noLists = false
	case "ad", "ad1":
		o.outDir = 1
	case "ad2":
		o.outDir = 2
	case "ai":
		o.noAttributes = true
	case "am", "ams":
		o.saveName = true
	case "amr":
		o.restoreName = true
	case "as":
		o.sync = true
	case "c-":
		o.noComment = true
	case "cl":
		o.lower = true
	case "cu":
		o.upper = true
	case "da":
		o.deleteArc = true
	case "df":
		o.deleteFiles = true
	case "dw":
		o.deleteFiles, o.wipeFiles = true, true
	case "ds":
		o.noSort = true
	case "ed":
		o.noDirs = true
	case "ep":
		o.paths = pathsNone
	case "ep1":
		o.paths = pathsNoBase
	case "ep2", "ep3":
		o.paths = pathsFull
	case "f":
		o.fresh = true
	case "ht", "htc":
		o.crc = true
	case "htb":
		o.blake = true
	case "ierr":
		o.errOut = true
	case "inul":
		o.quiet, o.silent = true, true
	case "iver":
		o.showVersion = true
	case "k":
		o.lock = true
	case "kb":
		o.keepBroken = true
	case "o+", "y":
		if l == "y" {
			o.yes = true
			if o.overwrite != overwriteAsk {
				break
			}
		}
		o.overwrite = overwriteAll
	case "o-":
		o.overwrite = overwriteNever
	case "or":
		o.overwrite = overwriteRename
	case "oh":
		o.hardLinks = true
	case "ol":
		o.links = linksStore
	case "ola":
		o.links, o.unsafeLinks = linksStore, true
	case "ol-":
		o.links = linksSkip
	case "ow":
		o.owners = true
	case "p-":
		o.noPassword = true
	case "qo", "qo+":
		o.quickAll = true
	case "qo-":
		o.quickOff = true
	case "r":
		o.recurse = true
	case "r-":
		o.noRecurse = true
	case "r0":
		o.recurseWild = true
	case "t":
		o.testAfter = true
	case "tk":
		o.keepTime = true
	case "tl":
		o.latestTime = true
	case "u":
		o.update = true
	case "v":
		o.allVolumes = true
	case "?", "h":
	default:
		return false, nil
	}
	return true, nil
}

// setPassword keeps the password s of -p or -hp.
func (o *options) setPassword(s string) {
	o.password, o.hasPassword, o.askPassword = s, s != "", s == ""
}

// setMessages reads the letters of -id.
func (o *options) setMessages(l string) bool {
	for _, c := range l {
		switch c {
		case 'c':
			o.noBanner = true
		case 'd':
			o.noDone = true
		case 'n':
			o.noNames = true
		case 'p':
			o.noPercent = true
		case 'q':
			o.quiet = true
		case 'x':
		default:
			return false
		}
	}
	return true
}

// setDictionary reads the size of -md and -mdx.
func (o *options) setDictionary(l string) bool {
	limit := strings.HasPrefix(l, "x")
	size, ok := parseSize(strings.TrimPrefix(l, "x"), 1<<20)
	if !ok || size < 128<<10 || size > 64<<30 {
		return false
	}
	o.maxDictionary = max(o.maxDictionary, size)
	if limit {
		return true
	}
	o.dictionary = size
	if size <= 4<<30 {
		return size&(size-1) == 0
	}
	// RAR 7 has 33 to 63 times a power of two.
	return size%(1<<27) == 0
}

// The modes of -oi that differ from the usual one.
const (
	// identicalShow also lists the groups of files with the same data.
	identicalShow = 2
	// identicalList only lists them, and identicalNames only the names of the
	// copies.
	identicalList  = 3
	identicalNames = 4
)

// setIdentical reads the mode and the least size of -oi.
func (o *options) setIdentical(l string) bool {
	mode, least, has := strings.Cut(l, ":")
	o.identical, o.identicalMin = 1, 64<<10
	if mode == "-" {
		mode = "0"
	}
	if mode != "" {
		if len(mode) > 1 || mode[0] < '0' || mode[0] > '4' {
			return false
		}
		o.identical = int(mode[0] - '0')
	}
	ok := true
	if has {
		o.identicalMin, ok = parseSize(least, 1)
	}
	return ok
}

// setSolid reads the letters of -s.
func (o *options) setSolid(l string) bool {
	switch {
	case l == "-":
		o.solid = false
	case l == "":
		o.solid = true
	case l == "e":
		o.solid, o.solidExt = true, true
	case l == "v":
		o.solid, o.byVolume = true, true
	case l == "v-":
		o.solid, o.byVolume = true, false
	case isDigits(l):
		n, err := strconv.Atoi(l)
		o.solid, o.solidCount = true, n
		return err == nil
	default:
		return false
	}
	return true
}

// setAge reads the value of -ta, -tb, -tn or -to, which the letter kind
// names.
func (o *options) setAge(kind byte, v string) bool {
	if kind == 'n' || kind == 'o' {
		d, ok := parsePeriod(v)
		if kind == 'n' {
			o.newerThan = d
		} else {
			o.olderThan = d
		}
		return ok
	}
	t, ok := parseDate(v)
	if kind == 'a' {
		o.after = t
	} else {
		o.before = t
	}
	return ok
}

// setTimes reads the value of -ts: the letters of the times, and their
// precision.
func (o *options) setTimes(l string) bool {
	precision := 9
	switch {
	case l == "":
	case strings.HasSuffix(l, "-"):
		precision = 0
	case strings.HasSuffix(l, "1"):
		precision = 1
	}
	letters := strings.TrimRight(l, "-+0123456789")
	if letters == "" {
		o.mtime, o.ctime, o.atime = precision, precision, precision
		return true
	}
	for _, c := range letters {
		switch c {
		case 'm':
			o.mtime = precision
		case 'c':
			o.ctime = precision
		case 'a':
			o.atime = precision
		case 'p':
		default:
			return false
		}
	}
	return true
}

// parsePeriod reads a period such as 1d2h30m.
func parsePeriod(s string) (time.Duration, bool) {
	var d time.Duration
	for s != "" {
		i := strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' })
		if i <= 0 {
			return 0, false
		}
		n, err := strconv.ParseInt(s[:i], 10, 32)
		unit, ok := map[byte]time.Duration{'d': 24 * time.Hour, 'h': time.Hour, 'm': time.Minute, 's': time.Second}[s[i]]
		if err != nil || !ok || n > 100000 {
			return 0, false
		}
		d += time.Duration(n) * unit
		s = s[i+1:]
	}
	return d, d > 0
}

// parseDate reads a date as YYYYMMDDHHMMSS, whose last parts can be
// missing. Other characters can divide the parts. The date has no zone yet.
func parseDate(s string) (time.Time, bool) {
	digits := strings.Map(func(r rune) rune {
		if r < '0' || r > '9' {
			return -1
		}
		return r
	}, s)
	const full = "00010101000000"
	if len(digits) < 4 || len(digits) > len(full) || len(digits)%2 != 0 {
		return time.Time{}, false
	}
	t, err := time.Parse("20060102150405", digits+full[len(digits):])
	return t, err == nil
}

// parseSize reads a size with a unit: b, k, m, g or t for a power of 1024.
// A number without a unit counts in unit bytes.
func parseSize(s string, unit int64) (int64, bool) {
	i := strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' })
	if i < 0 {
		i = len(s)
	}
	n, err := strconv.ParseInt(s[:i], 10, 64)
	if err != nil {
		return 0, false
	}
	switch s[i:] {
	case "":
	case "b":
		unit = 1
	case "k":
		unit = 1 << 10
	case "m":
		unit = 1 << 20
	case "g":
		unit = 1 << 30
	case "t":
		unit = 1 << 40
	default:
		return 0, false
	}
	if n > (1<<62)/unit {
		return 0, false
	}
	return n * unit, true
}

// setLimit reads the letter and the value of -lim: d for the disk, m for the
// memory and t for the time. As in RAR, no value and 0 set no limit.
func (o *options) setLimit(s string) bool {
	if s == "" {
		return false
	}
	limit, ok := parseLimit(s[1:])
	switch s[0] {
	case 'd', 'D':
		o.diskLimit = limit
	case 'm', 'M':
		o.memoryLimit = limit
	case 't', 'T':
		// The time has no unit in RAR, which takes seconds.
		n, err := strconv.ParseInt(cmp.Or(s[1:], "0"), 10, 32)
		o.timeLimit, ok = n, err == nil && n >= 0
	default:
		return false
	}
	return ok
}

// parseLimit reads the size of -lim in bytes. A lower case unit is a power
// of 1024, and an upper case unit is a power of 1000.
func parseLimit(s string) (int64, bool) {
	if s == "" {
		return 0, true
	}
	unit := 1.0
	if i := strings.IndexByte("bkmgtBKMGT", s[len(s)-1]); i >= 0 {
		base := 1024.0
		if i >= 5 {
			base = 1000
		}
		for range i % 5 {
			unit *= base
		}
		s = s[:len(s)-1]
	}
	if strings.Trim(s, "0123456789.") != "" {
		return 0, false
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil || n*unit > 1<<62 {
		return 0, false
	}
	return int64(n * unit), true
}

// switchState is what a switch says about a part of the packing.
type switchState int

// The states of a part of the packing.
const (
	stateAuto switchState = iota
	stateOff
	stateOn
)

// setModule reads the value of -mc: the numbers of a part of the packing, the
// letter of the part, and "+" or "-".
func (o *options) setModule(l string) bool {
	if l == "-" {
		o.delta, o.x86, o.text = stateOff, stateOff, stateOff
		return true
	}
	state := stateAuto
	if t, ok := strings.CutSuffix(l, "+"); ok {
		l, state = t, stateOn
	} else if t, ok := strings.CutSuffix(l, "-"); ok {
		l, state = t, stateOff
	}
	if l == "" {
		return state == stateAuto
	}
	numbers, module := l[:len(l)-1], l[len(l)-1]
	first, second, _ := strings.Cut(numbers, ":")
	if strings.Trim(first+second, "0123456789") != "" {
		return false
	}
	switch module {
	case 'd':
		o.delta, o.deltaChannels = state, 0
		// As in RAR, a number of channels that is out of range changes nothing.
		if n, err := strconv.Atoi(first); err == nil && n <= maxChannels {
			o.deltaChannels = n
		}
	case 'e':
		o.x86 = state
	case 't':
		o.text = state
	case 'a', 'c', 'i', 'l', 'x':
		// RAR 5 has none of the first three. The last two choose searches of
		// RAR that the library does not have.
	default:
		return false
	}
	return true
}

// maxChannels is the most channels of the delta compression.
const maxChannels = 31

// charset is a character set of -sc.
type charset byte

// The character sets of -sc. The zero value finds the set from the first
// bytes of a file.
const (
	charsetAuto charset = iota
	charsetNative
	charsetUTF8
	charsetUTF16
)

// setCharset reads the letter of the set of -sc and the letters of what it
// is for.
func (o *options) setCharset(l string) bool {
	if l == "" {
		return false
	}
	var set charset
	switch l[0] {
	case 'a', 'o':
		// On Unix, RAR reads both in the locale, which is UTF-8 in hail.
		set = charsetNative
	case 'f':
		set = charsetUTF8
	case 'u':
		set = charsetUTF16
	default:
		return false
	}
	for _, c := range cmp.Or(l[1:], "lc") {
		switch c {
		case 'l':
			o.listSet = set
		case 'c':
			o.commentSet = set
		case 'g':
			// The log of the errors, which hail does not have.
		default:
			return false
		}
	}
	return true
}

// packedTypes holds the extensions of files that -ms stores: their data is
// packed already.
const packedTypes = "7z;ace;arj;bz2;cab;gz;jpeg;jpg;lha;lz;lzh;mp3;rar;taz;tbz;tbz2;tgz;txz;xz;z;zip;zipx;zst;tzst"

// parseTypes reads the list of extensions of -ms.
func parseTypes(l string) []string {
	return strings.Split(cmp.Or(l, packedTypes), ";")
}

// maxList is the size of the largest list file that the program reads.
const maxList = 16 << 20

// readList reads the names of the list file name, one on each line. An
// empty name is the standard input. A line can have a comment after "//".
func (p *program) readList(name string) ([]string, error) {
	var r io.Reader = p.in
	if name != "" {
		f, err := p.inv.Open(name)
		if err != nil {
			p.fail(statusOpen, "Cannot open", name, err)
			return nil, errAbort
		}
		defer func() { _ = f.Close() }()
		r = f
	}
	b, err := io.ReadAll(io.LimitReader(r, maxList))
	if err != nil {
		p.fail(statusRead, "Cannot read", name, err)
		return nil, errAbort
	}
	var names []string
	for line := range strings.Lines(decodeText(b, p.o.listSet)) {
		if i := strings.Index(line, "//"); i == 0 || i > 0 && (line[i-1] == ' ' || line[i-1] == '\t') {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if len(line) > 1 && line[0] == '"' && line[len(line)-1] == '"' {
			line = line[1 : len(line)-1]
		}
		if line != "" {
			names = append(names, line)
		}
	}
	return names, nil
}

// decodeText returns the text of a file in the character set set. Without a
// set, it is UTF-8, or UTF-16 with the mark of its byte order. UTF-16 without
// a mark has the low byte first.
func decodeText(b []byte, set charset) string {
	s := string(b)
	if set == charsetNative {
		return s
	}
	if t, ok := strings.CutPrefix(s, "\ufeff"); ok && set != charsetUTF16 {
		return t
	}
	start := 2
	little := strings.HasPrefix(s, "\xff\xfe")
	if !little && !strings.HasPrefix(s, "\xfe\xff") {
		start, little = 0, true
		if set == charsetAuto {
			return s
		}
	}
	if set == charsetUTF8 {
		return s
	}
	u := make([]uint16, 0, len(b)/2)
	for i := start; i+1 < len(b); i += 2 {
		if little {
			u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
		} else {
			u = append(u, uint16(b[i+1])|uint16(b[i])<<8)
		}
	}
	return string(utf16.Decode(u))
}

// readLists replaces each @NAME with the names of the list file, in the
// names and in the masks of -x and -n.
func (p *program) readLists() error {
	o := p.o
	if o.scanned {
		return nil
	}
	o.scanned = true
	for i, list := range []*[]string{&o.names, &o.exclude, &o.include} {
		var all []string
		for _, n := range *list {
			if n == "" && i > 0 || !strings.HasPrefix(n, "@") || o.noLists && i == 0 {
				all = append(all, n)
				continue
			}
			names, err := p.readList(n[1:])
			if err != nil {
				return err
			}
			all = append(all, names...)
		}
		*list = all
	}
	return nil
}

// help writes the help of hail (D53).
func (p *program) help(w io.Writer) {
	unrar := p.name == "unrar"
	what := "makes, changes, repairs, lists and extracts"
	if unrar {
		what = "lists, tests and extracts"
	}
	fmt.Fprintf(w, "\n%s\n\n%s %s archives of the format RAR.\n\nUsage:\n  %s COMMAND [SWITCH]... ARCHIVE [NAME]... [@LISTFILE]... [FOLDER/]\n\nCommands:\n",
		p.version(), p.name, what, p.name)
	for _, c := range helpCommands {
		if !unrar || c.unrar {
			fmt.Fprintf(w, "  %-12s  %s\n", c.name, c.text)
		}
	}
	fmt.Fprint(w, "\nSwitches:\n")
	for _, c := range helpSwitches {
		if !unrar || c.unrar {
			fmt.Fprintf(w, "  -%-12s %s\n", c.name, c.text)
		}
	}
}

// helpLine is a line of the help. unrar says that unrar has it too.
type helpLine struct {
	name, text string
	unrar      bool
}

// helpCommands holds the commands.
var helpCommands = []helpLine{
	{"a", "add files to the archive", false},
	{"c", "set the comment of the archive", false},
	{"ch", "change the archive as the switches say", false},
	{"cw", "write the comment of the archive to a file", false},
	{"d", "delete files from the archive", false},
	{"e", "extract files into one folder, without their paths", true},
	{"f", "replace the files of the archive that are newer on the disk", false},
	{"i[c|h]=TEXT", "find TEXT in the files of the archives, with its case (c) or as hexadecimal bytes (h)", false},
	{"k", "lock the archive, so that nothing changes it", false},
	{"l[t|b]", "list the archive, with all facts (t) or only the names (b)", true},
	{"m[f]", "move files, or with f only files and no folders, into the archive", false},
	{"p", "write files to the standard output", true},
	{"r", "repair the archive", false},
	{"rc", "make the missing volumes again from the recovery volumes", false},
	{"rn", "rename files in the archive: OLD NEW, and more pairs", false},
	{"rr[N]", "add a recovery record of N percent", false},
	{"rv[N]", "make N recovery volumes, or N% of the volumes", false},
	{"s[NAME|-]", "add the self-extracting module in the file NAME, or remove it (-)", false},
	{"t", "test the archive", true},
	{"u", "add the files that are newer than those in the archive", false},
	{"v[t|b]", "list the archive with the packed sizes and the checksums", true},
	{"x", "extract files with their paths", true},
}

// helpSwitches holds the switches.
var helpSwitches = []helpLine{
	{"-", "read no switches after this", true},
	{"@", "take a name that starts with @ as a name", true},
	{"ad", "extract into a folder with the name of the archive, or beside the archive (-ad2)", true},
	{"agFORMAT", "add the date to the name of the archive", false},
	{"ai", "do not set the modes of the files", true},
	{"am", "keep the name and the time of the archive in it", false},
	{"apPATH", "put PATH before the names in the archive, or remove it", true},
	{"as", "delete the files of the archive that the command does not add", false},
	{"c-", "do not show the comment", true},
	{"cfg-", "do not read .rarrc and the environment", true},
	{"cl, -cu", "change the names to lower case or to upper case", true},
	{"df", "delete the files after they are in the archive", false},
	{"ds", "do not sort the files of a solid archive", false},
	{"dw", "write zeros over the files and then delete them", false},
	{"ed", "add no folders", false},
	{"ep", "leave out the paths, -ep1 the path of the argument, -ep3 nothing, -ep4PATH the path PATH", true},
	{"f, -u", "take only files that are newer, for -f only those that exist", true},
	{"hpPASSWORD", "encrypt the names too", false},
	{"htb, -htc", "use the checksum BLAKE2 or CRC32", false},
	{"id[cdnpq]", "leave out the version (c), Done (d), the names (n), the percentages (p) or all messages (q)", true},
	{"ierr", "send all messages to the standard error", true},
	{"inul", "write no messages", true},
	{"k", "lock the archive", false},
	{"kb", "keep a file with an error", true},
	{"lim[dmt]N", "stop after N bytes on the disk (d), at a dictionary over N bytes (m) or after N seconds (t)", true},
	{"log[af]=NAME", "write the names of the archives (a) or of the files (f) to the file NAME, -logp after its text, -logu in UTF-16", false},
	{"mN", "pack from 0 (store) to 5 (best)", false},
	{"mcNd+, -mce+", "use the filter for N channels of data (d) or for x86 programs (e), or no filter (-mc-)", false},
	{"mdSIZE", "set the size of the dictionary, such as 64m, or the largest to accept (-mdx)", true},
	{"msTYPES", "store the files with these extensions", false},
	{"mtN", "pack with N threads, from 1 to 64", false},
	{"nMASK", "take only the files that MASK or @LISTFILE names", true},
	{"o+, -o-", "overwrite all files, or none", true},
	{"or", "rename a file when the name exists", true},
	{"oh", "store hard links as links", false},
	{"oi[MODE][:MIN]", "store files with the same data once, or only list them with their sizes (3) or the copies alone (4)", false},
	{"ol", "store symbolic links as links, -ol- skips them, -ola extracts those that lead out of the folder", true},
	{"opPATH", "extract into the folder PATH", true},
	{"ow", "keep the owner and the group", true},
	{"pPASSWORD", "use PASSWORD, or ask for it, or never ask (-p-)", true},
	{"qo-, -qo+", "keep no copy of the headers, or a copy of all", false},
	{"r, -r-, -r0", "search the folders below, or never, or only for a name with a wildcard", true},
	{"rrN", "add a recovery record of N percent", false},
	{"rvN", "make N recovery volumes", false},
	{"s[N|e|v|-]", "make a solid archive", false},
	{"sc[afu][lc]", "read the list files (l) and the comments (c) in the locale (a), in UTF-8 (f) or in UTF-16 (u)", true},
	{"sfxNAME", "add the self-extracting module in the file NAME", false},
	{"siNAME", "read the data of the file NAME from the standard input", false},
	{"slN, -smN", "take only files smaller or larger than N bytes", true},
	{"t", "test the files after they are in the archive", false},
	{"ta, -tbDATE", "take only files after or before DATE", true},
	{"tn, -toTIME", "take only files newer or older than TIME, such as 1d", true},
	{"tk, -tl", "keep the time of the archive, or set the time of the newest file", false},
	{"tsTIMES", "keep the times m, c and a", true},
	{"vSIZE", "make volumes of SIZE", false},
	{"v", "list all volumes", true},
	{"ver[N]", "keep the old copies of the files, at most N", true},
	{"wPATH", "put the temporary files into the folder PATH", false},
	{"xMASK", "leave out the files that MASK or @LISTFILE names", true},
	{"y", "answer yes to each question", true},
	{"zNAME", "read the comment from the file NAME", false},
}
