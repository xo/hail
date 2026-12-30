package rsync

import (
	"fmt"
	"math"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xo/hail/applets/internal/mode"
	"github.com/xo/hail/internal/numeric"
)

// This file holds the command line: the table of the options, and the rules
// between them.

// The times of a deletion.
const (
	deleteBefore = iota + 1
	deleteDuring
	deleteDelay
	deleteAfter
)

// The kinds of a directory with other copies of the files.
const (
	destCompare = iota + 1
	destCopy
	destLink
)

// options is what the command line asks for.
type options struct {
	server, sender bool
	// client is the text after -e of a server: what the client can do.
	client string

	verbose            int
	quiet, noMotd      bool
	info               infoLevels
	itemize            int
	format             string
	hasFormat          bool
	stats, progress    bool
	human              int
	raw8               bool
	logFile, logFormat string
	hasLogFormat       bool
	errors             string

	recursive, dirs           int
	incremental               int
	relative, impliedDirs     int
	links, copyLinks          bool
	copyUnsafe, safeLinks     bool
	munge                     bool
	copyDirlinks, keepDirlink bool
	hardLinks                 bool
	perms, executable         bool
	chmod                     []*mode.Mode
	chmodDirs                 []byte
	acls, xattrs              bool
	owner, group              bool
	devices, specials, dropD  bool
	times, atimes             bool
	omitDirTimes, omitLinks   bool
	super                     int
	sparse, preallocate       bool
	numeric                   bool
	usermap, groupmap         string
	oneFS                     int

	checksum                 bool
	sumChoice                string
	seed                     int32
	seedSet                  bool
	ignoreTimes, sizeOnly    bool
	timeOnly                 bool
	window                   int
	update                   bool
	existing, ignoreExisting bool
	maxSize, minSize         int64
	compress                 bool
	zipChoice                string
	zipLevel                 int
	zipLevelSet              bool
	whole                    int
	blockSize                int32
	inplace                  bool
	appendMode               int
	// delAny is true when no option chose the time of the deletions.
	delAny                    bool
	partial                   bool
	partialDir, tempDir       string
	delay                     bool
	backup                    bool
	backupDir, suffix         string
	suffixSet                 bool
	mkpath, fsync             bool
	removeSource              bool
	prune                     bool
	dest                      []string
	destKind                  int
	del                       bool
	delWhen                   int
	delExcluded, delMissing   bool
	ignoreMissing, ignoreErrs bool
	force                     bool
	maxDelete                 int
	cvs                       bool
	filterF                   int
	filters                   []filterArg
	filesFrom                 string
	from0                     bool
	dryRun, listOnly          bool

	shell, rsyncPath string
	remote           []string
	oldArgs, protect int
	trustSender      bool
	protocol         int
	timeout          time.Duration
	conTimeout       time.Duration
	bwlimit          int64
	stopAt           time.Time
	port             int
	address          string
	family           int
	passwordFile     string

	version, help bool

	// signs gives the signs in a number. It reads the locale at its first
	// call, so a run without such a number opens no file for it.
	signs func() signs
}

// filterArg is an option that adds rules, in the order of the command line.
type filterArg struct {
	kind  filterKind
	value string
}

type filterKind int

const (
	argFilter filterKind = iota
	argExclude
	argInclude
	argExcludeFrom
	argIncludeFrom
	argCVS
)

// newOptions returns the defaults. numbers gives the locale of the numbers.
func newOptions(numbers func() numeric.Locale) *options {
	return &options{
		signs: sync.OnceValue(func() signs { return newSigns(numbers()) }),
		human: 1, recursive: 0, dirs: -1, incremental: -1, relative: -1, impliedDirs: 1, super: -1, whole: -1,
		maxSize: -1, minSize: -1, maxDelete: -1, window: 0, oldArgs: -1, protect: -1, protocol: protocolVersion, zipLevel: 0,
		shell: "", rsyncPath: "rsync", errors: "errors",
	}
}

// option is a row of the table.
type option struct {
	long  string
	short byte
	// arg names the value, or is empty for an option that has none.
	arg string
	// neg is true when --no-NAME exists.
	neg  bool
	help string
	// set reads the option. on is false for --no-NAME.
	set func(p *parser, v string, on bool) error
	// hidden leaves the option out of the help.
	hidden bool
}

// parser reads a command line into o.
type parser struct {
	o *options
	// now is the time for --stop-after.
	now  time.Time
	args []string
}

// flag returns the function of an option that sets a boolean.
func flag(f func(o *options) *bool) func(*parser, string, bool) error {
	return func(p *parser, _ string, on bool) error {
		*f(p.o) = on
		return nil
	}
}

// level returns the function of an option that counts.
func level(f func(o *options) *int) func(*parser, string, bool) error {
	return func(p *parser, _ string, on bool) error {
		n := f(p.o)
		if !on {
			*n = 0
			return nil
		}
		*n = max(*n, 0) + 1
		return nil
	}
}

// text returns the function of an option with a string.
func text(f func(o *options) *string) func(*parser, string, bool) error {
	return func(p *parser, v string, on bool) error {
		if !on {
			v = ""
		}
		*f(p.o) = v
		return nil
	}
}

// size returns the function of an option with a size. unit is the unit of a
// bare number.
func size(name string, unit byte, f func(o *options) *int64) func(*parser, string, bool) error {
	return func(p *parser, v string, on bool) error {
		if !on {
			*f(p.o) = 0
			return nil
		}
		n, ok := p.size(v, unit)
		if !ok {
			return usageError("--%s=%s is invalid", name, v)
		}
		*f(p.o) = n
		return nil
	}
}

// seconds returns the function of an option with a number of seconds.
func seconds(name string, f func(o *options) *time.Duration) func(*parser, string, bool) error {
	return func(p *parser, v string, on bool) error {
		if !on {
			*f(p.o) = 0
			return nil
		}
		n, err := strconv.ParseUint(v, 10, 31)
		if err != nil {
			return usageError("--%s=%s: invalid numeric value", name, v)
		}
		*f(p.o) = time.Duration(n) * time.Second
		return nil
	}
}

// deletion returns the function of an option of the family of --delete.
func deletion(when int) func(*parser, string, bool) error {
	return func(p *parser, _ string, _ bool) error {
		p.o.del = true
		if when != 0 {
			if p.o.delWhen != 0 && p.o.delWhen != when {
				return usageError("You may not combine multiple --delete-WHEN options.")
			}
			p.o.delWhen = when
		}
		return nil
	}
}

// rules returns the function of an option that adds rules.
func rules(kind filterKind) func(*parser, string, bool) error {
	return func(p *parser, v string, _ bool) error {
		p.o.filters = append(p.o.filters, filterArg{kind, v})
		return nil
	}
}

// otherDest returns the function of --compare-dest and its family.
func otherDest(kind int) func(*parser, string, bool) error {
	names := map[int]string{destCompare: "compare", destCopy: "copy", destLink: "link"}
	return func(p *parser, v string, _ bool) error {
		if p.o.destKind != 0 && p.o.destKind != kind {
			return usageError("the --%s-dest option conflicts with the --%s-dest option", names[kind], names[p.o.destKind])
		}
		if len(p.o.dest) == maxDests {
			return usageError("at most %d --%s-dest args may be specified", maxDests, names[kind])
		}
		p.o.destKind = kind
		p.o.dest = append(p.o.dest, v)
		return nil
	}
}

const maxDests = 20

// optionTable holds the options, in the order of the help.
var optionTable []option

func init() {
	optionTable = []option{
		{long: "verbose", short: 'v', neg: true, help: "print more", set: level(func(o *options) *int { return &o.verbose })},
		{long: "info", arg: "FLAGS", help: "choose what to print, see --info=help", set: func(p *parser, v string, _ bool) error { return p.o.info.parse(v) }},
		{long: "stderr", arg: "MODE", help: "where the messages go: errors, all or client", set: func(p *parser, v string, _ bool) error {
			for _, m := range []string{"errors", "all", "client"} {
				if v != "" && strings.HasPrefix(m, v) {
					p.o.errors = m
					return nil
				}
			}
			return usageError("--stderr mode \"%s\" is not one of errors, all, or client", v)
		}},
		{long: "msgs2stderr", neg: true, hidden: true, set: func(p *parser, _ string, on bool) error {
			p.o.errors = "client"
			if on {
				p.o.errors = "all"
			}
			return nil
		}},
		{long: "quiet", short: 'q', help: "print only errors", set: flag(func(o *options) *bool { return &o.quiet })},
		{long: "motd", neg: true, help: "with no-: leave out the message of the day of a daemon", set: func(p *parser, _ string, on bool) error {
			p.o.noMotd = !on
			return nil
		}},
		{long: "checksum", short: 'c', neg: true, help: "compare files by checksum, not by time and size", set: flag(func(o *options) *bool { return &o.checksum })},
		{long: "archive", short: 'a', help: "the same as -rlptgoD", set: func(p *parser, _ string, _ bool) error {
			o := p.o
			if o.recursive == 0 {
				o.recursive = 1
			}
			o.links, o.perms, o.times, o.group, o.owner, o.devices, o.specials = true, true, true, true, true, true, true
			return nil
		}},
		{long: "recursive", short: 'r', neg: true, help: "copy directories with what is in them", set: func(p *parser, _ string, on bool) error {
			p.o.recursive = 0
			if on {
				p.o.recursive = 2
			}
			return nil
		}},
		{long: "inc-recursive", neg: true, help: "read the tree while the transfer runs", set: tri(func(o *options) *int { return &o.incremental })},
		{long: "i-r", neg: true, hidden: true, set: tri(func(o *options) *int { return &o.incremental })},
		{long: "relative", short: 'R', neg: true, help: "keep the whole path of each source", set: tri(func(o *options) *int { return &o.relative })},
		{long: "implied-dirs", neg: true, help: "with no-: do not send the parents that -R adds", set: tri(func(o *options) *int { return &o.impliedDirs })},
		{long: "i-d", neg: true, hidden: true, set: tri(func(o *options) *int { return &o.impliedDirs })},
		{long: "backup", short: 'b', neg: true, help: "keep the old files", set: flag(func(o *options) *bool { return &o.backup })},
		{long: "backup-dir", arg: "DIR", help: "keep the old files under DIR", set: text(func(o *options) *string { return &o.backupDir })},
		{long: "suffix", arg: "SUFFIX", help: "the end of the name of an old file (~ without --backup-dir)", set: func(p *parser, v string, _ bool) error {
			p.o.suffix, p.o.suffixSet = v, true
			return nil
		}},
		{long: "update", short: 'u', help: "skip files that are newer on the receiver", set: flag(func(o *options) *bool { return &o.update })},
		{long: "inplace", neg: true, help: "write into the files, without a temporary file", set: flag(func(o *options) *bool { return &o.inplace })},
		{long: "append", neg: true, help: "add to files that are shorter", set: func(p *parser, _ string, on bool) error {
			switch {
			case !on:
				p.o.appendMode = 0
			case p.o.server:
				p.o.appendMode = min(p.o.appendMode+1, 2)
			default:
				p.o.appendMode = 1
			}
			return nil
		}},
		{long: "append-verify", help: "the same, with the old data in the checksum", set: func(p *parser, _ string, _ bool) error {
			p.o.appendMode = 2
			return nil
		}},
		{long: "dirs", short: 'd', neg: true, help: "copy directories without what is in them", set: tri(func(o *options) *int { return &o.dirs })},
		{long: "old-dirs", help: "as --dirs, for an old rsync", set: oldDirs},
		{long: "old-d", hidden: true, set: oldDirs},
		{long: "mkpath", neg: true, help: "make the parents of the destination", set: flag(func(o *options) *bool { return &o.mkpath })},
		{long: "links", short: 'l', neg: true, help: "copy symbolic links as links", set: flag(func(o *options) *bool { return &o.links })},
		{long: "copy-links", short: 'L', help: "copy what a symbolic link names", set: flag(func(o *options) *bool { return &o.copyLinks })},
		{long: "copy-unsafe-links", help: "the same, only for links that leave the tree", set: flag(func(o *options) *bool { return &o.copyUnsafe })},
		{long: "safe-links", help: "leave out links that leave the tree", set: flag(func(o *options) *bool { return &o.safeLinks })},
		{long: "munge-links", neg: true, help: "store links so that they lead nowhere", set: flag(func(o *options) *bool { return &o.munge })},
		{long: "copy-dirlinks", short: 'k', help: "copy a link to a directory as a directory", set: flag(func(o *options) *bool { return &o.copyDirlinks })},
		{long: "keep-dirlinks", short: 'K', neg: true, help: "take a link to a directory on the receiver for a directory", set: flag(func(o *options) *bool { return &o.keepDirlink })},
		{long: "hard-links", short: 'H', neg: true, help: "keep hard links", set: flag(func(o *options) *bool { return &o.hardLinks })},
		{long: "perms", short: 'p', neg: true, help: "keep the permissions", set: flag(func(o *options) *bool { return &o.perms })},
		{long: "executability", short: 'E', help: "keep only the bits to run a file", set: flag(func(o *options) *bool { return &o.executable })},
		{long: "chmod", arg: "CHMOD", help: "change the permissions of the files", set: func(p *parser, v string, _ bool) error { return p.o.addChmod(v) }},
		{long: "acls", short: 'A', neg: true, help: "keep the access control lists (implies -p)", set: flag(func(o *options) *bool { return &o.acls })},
		{long: "xattrs", short: 'X', neg: true, help: "keep the extended attributes", set: flag(func(o *options) *bool { return &o.xattrs })},
		{long: "owner", short: 'o', neg: true, help: "keep the owner (superuser only)", set: flag(func(o *options) *bool { return &o.owner })},
		{long: "group", short: 'g', neg: true, help: "keep the group", set: flag(func(o *options) *bool { return &o.group })},
		{long: "devices", neg: true, help: "keep device files (superuser only)", set: flag(func(o *options) *bool { return &o.devices })},
		{long: "specials", neg: true, help: "keep pipes and sockets", set: flag(func(o *options) *bool { return &o.specials })},
		{long: "", short: 'D', help: "the same as --devices --specials", set: setD},
		{long: "D", neg: true, hidden: true, set: setD},
		{long: "drop-D", help: "make no device file and no special file on this side", set: flag(func(o *options) *bool { return &o.dropD })},
		{long: "times", short: 't', neg: true, help: "keep the times of the last change", set: flag(func(o *options) *bool { return &o.times })},
		{long: "atimes", short: 'U', neg: true, help: "keep the times of the last access", set: flag(func(o *options) *bool { return &o.atimes })},
		{long: "omit-dir-times", short: 'O', neg: true, help: "leave directories out of --times", set: flag(func(o *options) *bool { return &o.omitDirTimes })},
		{long: "omit-link-times", short: 'J', neg: true, help: "leave symbolic links out of --times", set: flag(func(o *options) *bool { return &o.omitLinks })},
		{long: "super", neg: true, help: "try what only the superuser can do", set: tri(func(o *options) *int { return &o.super })},
		{long: "sparse", short: 'S', neg: true, help: "write runs of zero bytes as holes", set: flag(func(o *options) *bool { return &o.sparse })},
		{long: "preallocate", help: "take the space of a file before the data", set: flag(func(o *options) *bool { return &o.preallocate })},
		{long: "dry-run", short: 'n', help: "change nothing, and print what a run would do", set: flag(func(o *options) *bool { return &o.dryRun })},
		{long: "whole-file", short: 'W', neg: true, help: "send whole files, without the search for blocks", set: tri(func(o *options) *int { return &o.whole })},
		{long: "checksum-choice", arg: "STR", help: "choose the checksum (also --cc)", set: text(func(o *options) *string { return &o.sumChoice })},
		{long: "cc", arg: "STR", hidden: true, set: text(func(o *options) *string { return &o.sumChoice })},
		{long: "one-file-system", short: 'x', neg: true, help: "do not enter other file systems", set: level(func(o *options) *int { return &o.oneFS })},
		{long: "block-size", short: 'B', arg: "SIZE", neg: true, help: "the size of the blocks to compare", set: func(p *parser, v string, on bool) error {
			if !on {
				p.o.blockSize = 0
				return nil
			}
			n, ok := p.size(v, 'b')
			if !ok {
				return usageError("--block-size=%s is invalid", v)
			}
			if n > maxBlock {
				return usageError("--block-size=%s is too large (max: 128Ki)", v)
			}
			p.o.blockSize = int32(n)
			return nil
		}},
		{long: "rsh", short: 'e', arg: "COMMAND", help: "the program that reaches the other host", set: func(p *parser, v string, _ bool) error {
			if p.o.server {
				p.o.client = v
				return nil
			}
			p.o.shell = v
			return nil
		}},
		{long: "rsync-path", arg: "PROGRAM", help: "the rsync of the other host", set: text(func(o *options) *string { return &o.rsyncPath })},
		{long: "existing", help: "make no new files on the receiver", set: flag(func(o *options) *bool { return &o.existing })},
		{long: "ignore-non-existing", hidden: true, set: flag(func(o *options) *bool { return &o.existing })},
		{long: "ignore-existing", help: "change no files that exist on the receiver", set: flag(func(o *options) *bool { return &o.ignoreExisting })},
		{long: "remove-source-files", help: "remove the files of the sender that are copied", set: flag(func(o *options) *bool { return &o.removeSource })},
		{long: "remove-sent-files", hidden: true, set: flag(func(o *options) *bool { return &o.removeSource })},
		{long: "del", hidden: true, set: deletion(deleteDuring)},
		{long: "delete", help: "delete the files that the sender does not have", set: deletion(0)},
		{long: "delete-before", help: "delete before the transfer", set: deletion(deleteBefore)},
		{long: "delete-during", help: "delete during the transfer (also --del)", set: deletion(deleteDuring)},
		{long: "delete-delay", help: "find the files during the transfer, and delete after it", set: deletion(deleteDelay)},
		{long: "delete-after", help: "delete after the transfer", set: deletion(deleteAfter)},
		{long: "delete-excluded", help: "delete the excluded files too", set: func(p *parser, _ string, _ bool) error {
			p.o.del, p.o.delExcluded = true, true
			return nil
		}},
		{long: "ignore-missing-args", help: "leave out a source that is not there", set: flag(func(o *options) *bool { return &o.ignoreMissing })},
		{long: "delete-missing-args", help: "delete a source that is not there on the receiver", set: flag(func(o *options) *bool { return &o.delMissing })},
		{long: "ignore-errors", neg: true, help: "delete also after errors of input", set: flag(func(o *options) *bool { return &o.ignoreErrs })},
		{long: "force", neg: true, help: "delete a directory that a file replaces, with what is in it", set: flag(func(o *options) *bool { return &o.force })},
		{long: "max-delete", arg: "NUM", help: "delete at most NUM files", set: func(p *parser, v string, _ bool) error {
			n, err := strconv.Atoi(v)
			if err != nil {
				return usageError("--max-delete=%s: invalid numeric value", v)
			}
			p.o.maxDelete = max(n, 0)
			return nil
		}},
		{long: "max-size", arg: "SIZE", neg: true, help: "leave out larger files", set: limit("max-size", func(o *options) *int64 { return &o.maxSize })},
		{long: "min-size", arg: "SIZE", neg: true, help: "leave out smaller files", set: limit("min-size", func(o *options) *int64 { return &o.minSize })},
		{long: "max-alloc", arg: "SIZE", help: "accepted, without effect", set: func(p *parser, v string, _ bool) error {
			if _, ok := p.size(v, 'b'); !ok {
				return usageError("--max-alloc=%s is invalid", v)
			}
			return nil
		}},
		{long: "partial", neg: true, help: "keep a file that did not arrive whole", set: flag(func(o *options) *bool { return &o.partial })},
		{long: "partial-dir", arg: "DIR", neg: true, help: "keep such a file in DIR", set: func(p *parser, v string, on bool) error {
			p.o.partialDir = ""
			if on {
				p.o.partialDir, p.o.partial = strings.TrimSuffix(path.Clean(v), "/"), true
			}
			return nil
		}},
		{long: "delay-updates", neg: true, help: "put all files in place at the end", set: flag(func(o *options) *bool { return &o.delay })},
		{long: "prune-empty-dirs", short: 'm', neg: true, help: "leave out directories without files", set: flag(func(o *options) *bool { return &o.prune })},
		{long: "numeric-ids", neg: true, help: "keep the numbers of users and groups, not the names", set: flag(func(o *options) *bool { return &o.numeric })},
		{long: "usermap", arg: "STRING", help: "map the names of users", set: mapping("usermap", func(o *options) (*string, *bool) { return &o.usermap, &o.owner })},
		{long: "groupmap", arg: "STRING", help: "map the names of groups", set: mapping("groupmap", func(o *options) (*string, *bool) { return &o.groupmap, &o.group })},
		{long: "chown", arg: "USER:GROUP", help: "give all files this owner and group", set: func(p *parser, v string, _ bool) error {
			user, group, _ := strings.Cut(v, ":")
			if user != "" {
				if p.o.usermap != "" {
					return usageError("--chown conflicts with an earlier --usermap.")
				}
				p.o.usermap, p.o.owner = "*:"+user, true
			}
			if group != "" {
				if p.o.groupmap != "" {
					return usageError("--chown conflicts with an earlier --groupmap.")
				}
				p.o.groupmap, p.o.group = "*:"+group, true
			}
			return nil
		}},
		{long: "timeout", arg: "SECONDS", neg: true, help: "end when nothing moves for SECONDS", set: seconds("timeout", func(o *options) *time.Duration { return &o.timeout })},
		{long: "contimeout", arg: "SECONDS", neg: true, help: "the same for the connection to a daemon", set: seconds("contimeout", func(o *options) *time.Duration { return &o.conTimeout })},
		{long: "ignore-times", short: 'I', neg: true, help: "do not skip files with the same size and time", set: flag(func(o *options) *bool { return &o.ignoreTimes })},
		{long: "size-only", help: "skip files with the same size", set: flag(func(o *options) *bool { return &o.sizeOnly })},
		{long: "time-only", help: "skip files with the same time", set: flag(func(o *options) *bool { return &o.timeOnly })},
		{long: "modify-window", short: '@', arg: "NUM", help: "the seconds that two times can differ", set: func(p *parser, v string, _ bool) error {
			n, err := strconv.Atoi(v)
			if err != nil {
				return usageError("--modify-window=%s: invalid numeric value", v)
			}
			p.o.window = n
			return nil
		}},
		{long: "temp-dir", short: 'T', arg: "DIR", help: "make the temporary files in DIR", set: text(func(o *options) *string { return &o.tempDir })},
		{long: "compare-dest", arg: "DIR", help: "compare with the files in DIR too", set: otherDest(destCompare)},
		{long: "copy-dest", arg: "DIR", help: "the same, and copy equal files", set: otherDest(destCopy)},
		{long: "link-dest", arg: "DIR", help: "the same, and link equal files", set: otherDest(destLink)},
		{long: "compress", short: 'z', neg: true, help: "compress the data on the way", set: flag(func(o *options) *bool { return &o.compress })},
		{long: "compress-choice", arg: "STR", help: "choose the compression (also --zc)", set: setZip},
		{long: "zc", arg: "STR", hidden: true, set: setZip},
		{long: "old-compress", hidden: true, set: func(p *parser, _ string, on bool) error { return setZip(p, "zlib", on) }},
		{long: "new-compress", hidden: true, set: func(p *parser, _ string, on bool) error { return setZip(p, "zlibx", on) }},
		{long: "compress-level", arg: "NUM", help: "the level of the compression (also --zl)", set: setZipLevel},
		{long: "zl", arg: "NUM", hidden: true, set: setZipLevel},
		{long: "skip-compress", arg: "LIST", help: "accepted, without effect", set: func(*parser, string, bool) error { return nil }},
		{long: "cvs-exclude", short: 'C', help: "leave out the files that CVS leaves out", set: func(p *parser, _ string, _ bool) error {
			if !p.o.cvs {
				p.o.cvs = true
				p.o.filters = append(p.o.filters, filterArg{kind: argCVS})
			}
			return nil
		}},
		{long: "filter", short: 'f', arg: "RULE", help: "add a rule for the files", set: rules(argFilter)},
		{long: "", short: 'F', help: "the same as --filter='dir-merge /.rsync-filter', and twice also '- .rsync-filter'", set: func(p *parser, _ string, _ bool) error {
			p.o.filterF++
			switch p.o.filterF {
			case 1:
				return rules(argFilter)(p, ": /.rsync-filter", true)
			case 2:
				return rules(argFilter)(p, "- .rsync-filter", true)
			}
			return nil
		}},
		{long: "exclude", arg: "PATTERN", help: "leave out files that match PATTERN", set: rules(argExclude)},
		{long: "exclude-from", arg: "FILE", help: "read such patterns from FILE", set: rules(argExcludeFrom)},
		{long: "include", arg: "PATTERN", help: "do not leave out files that match PATTERN", set: rules(argInclude)},
		{long: "include-from", arg: "FILE", help: "read such patterns from FILE", set: rules(argIncludeFrom)},
		{long: "files-from", arg: "FILE", help: "read the names of the sources from FILE", set: text(func(o *options) *string { return &o.filesFrom })},
		{long: "from0", short: '0', neg: true, help: "the names in such files end with a zero byte", set: flag(func(o *options) *bool { return &o.from0 })},
		{long: "old-args", neg: true, help: "let the remote shell split the arguments", set: level(func(o *options) *int { return &o.oldArgs })},
		{long: "secluded-args", short: 's', neg: true, help: "send the arguments on the connection, not to the remote shell", set: tri(func(o *options) *int { return &o.protect })},
		{long: "protect-args", neg: true, hidden: true, set: tri(func(o *options) *int { return &o.protect })},
		{long: "trust-sender", help: "do not compare the list of files with the request", set: flag(func(o *options) *bool { return &o.trustSender })},
		{long: "address", arg: "ADDRESS", help: "the local address for a daemon", set: text(func(o *options) *string { return &o.address })},
		{long: "port", arg: "PORT", help: "the port of a daemon", set: func(p *parser, v string, _ bool) error {
			n, err := strconv.ParseUint(v, 10, 16)
			if err != nil {
				return usageError("--port=%s: invalid numeric value", v)
			}
			p.o.port = int(n)
			return nil
		}},
		{long: "blocking-io", neg: true, help: "accepted, without effect", set: func(*parser, string, bool) error { return nil }},
		{long: "outbuf", arg: "MODE", help: "accepted, without effect", set: func(p *parser, v string, _ bool) error {
			if v == "" || !strings.ContainsAny(v[:1], "NnUuLlBbFf") {
				return usageError("Invalid --outbuf setting -- specify N, L, or B.")
			}
			return nil
		}},
		{long: "stats", help: "print numbers about the transfer", set: flag(func(o *options) *bool { return &o.stats })},
		{long: "8-bit-output", short: '8', neg: true, help: "do not escape the high bytes of a name", set: flag(func(o *options) *bool { return &o.raw8 })},
		{long: "human-readable", short: 'h', neg: true, help: "print numbers with units", set: level(func(o *options) *int { return &o.human })},
		{long: "progress", neg: true, help: "print the progress of each file", set: flag(func(o *options) *bool { return &o.progress })},
		{long: "", short: 'P', help: "the same as --partial --progress", set: func(p *parser, _ string, _ bool) error {
			p.o.partial, p.o.progress = true, true
			return nil
		}},
		{long: "itemize-changes", short: 'i', neg: true, help: "print what changes in each file", set: level(func(o *options) *int { return &o.itemize })},
		{long: "remote-option", short: 'M', arg: "OPT", help: "give OPT to the other side only", set: func(p *parser, v string, _ bool) error {
			if !strings.HasPrefix(v, "-") {
				return usageError("Remote option must start with a dash: %s", v)
			}
			p.o.remote = append(p.o.remote, v)
			return nil
		}},
		{long: "out-format", arg: "FORMAT", help: "print changes in the form FORMAT", set: setFormat},
		{long: "log-format", arg: "FORMAT", hidden: true, set: setFormat},
		{long: "log-file", arg: "FILE", help: "write what is done to FILE", set: text(func(o *options) *string { return &o.logFile })},
		{long: "log-file-format", arg: "FMT", help: "the form of the changes in that file", set: func(p *parser, v string, _ bool) error {
			p.o.logFormat, p.o.hasLogFormat = v, true
			return nil
		}},
		{long: "password-file", arg: "FILE", help: "read the password for a daemon from FILE", set: text(func(o *options) *string { return &o.passwordFile })},
		{long: "list-only", help: "print the files, and copy none", set: flag(func(o *options) *bool { return &o.listOnly })},
		{long: "bwlimit", arg: "RATE", neg: true, help: "send at most RATE KiB each second", set: size("bwlimit", 'k', func(o *options) *int64 { return &o.bwlimit })},
		{long: "stop-after", arg: "MINS", help: "stop after MINS minutes", set: stopAfter},
		{long: "time-limit", arg: "MINS", hidden: true, set: stopAfter},
		{long: "fsync", neg: true, help: "wait until each file is on the disk", set: flag(func(o *options) *bool { return &o.fsync })},
		{long: "protocol", arg: "NUM", help: "speak an older version of the protocol, 29 to 32", set: func(p *parser, v string, _ bool) error {
			n, err := strconv.Atoi(v)
			if err != nil {
				return usageError("--protocol=%s: invalid numeric value", v)
			}
			p.o.protocol = n
			return nil
		}},
		{long: "checksum-seed", arg: "NUM", help: "the seed of the checksums of blocks", set: func(p *parser, v string, _ bool) error {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				return usageError("--checksum-seed=%s: invalid numeric value", v)
			}
			p.o.seed, p.o.seedSet = int32(n), n != 0
			return nil
		}},
		{long: "ipv4", short: '4', help: "use IPv4", set: func(p *parser, _ string, _ bool) error { p.o.family = 4; return nil }},
		{long: "ipv6", short: '6', help: "use IPv6", set: func(p *parser, _ string, _ bool) error { p.o.family = 6; return nil }},
		{long: "version", short: 'V', help: "print the version", set: flag(func(o *options) *bool { return &o.version })},
		{long: "help", help: "print this help", set: flag(func(o *options) *bool { return &o.help })},
		{long: "server", hidden: true, set: flag(func(o *options) *bool { return &o.server })},
		{long: "sender", hidden: true, set: flag(func(o *options) *bool { return &o.sender })},
	}
}

// missing holds the options of the reference that hail does not have.
var missing = []string{
	"debug", "fuzzy", "no-fuzzy", "fake-super", "copy-as", "crtimes", "no-crtimes", "copy-devices", "write-devices", "no-write-devices",
	"open-noatime", "no-open-noatime", "write-batch", "only-write-batch", "read-batch", "iconv", "no-iconv", "sockopts", "early-input",
	"daemon", "config", "stop-at", "update-links", "chmod-dest", "delay-symlinks", "preserve-nodump", "stream-source",
	"stream-size", "stream-timeout", "ignore-non-existing-directory", "file-transfer-budget", "compare-dest-per-dir",
	"copy-dest-per-dir", "detach", "no-detach", "dparam",
}

// missingShort holds their letters.
const missingShort = "yN"

// tri returns the function of an option with a default of its own: -1
// before, and 0 or 1 after.
func tri(f func(o *options) *int) func(*parser, string, bool) error {
	return func(p *parser, _ string, on bool) error {
		*f(p.o) = 0
		if on {
			*f(p.o) = 1
		}
		return nil
	}
}

func setD(p *parser, _ string, on bool) error {
	p.o.devices, p.o.specials = on, on
	return nil
}

func oldDirs(p *parser, _ string, _ bool) error {
	p.o.dirs, p.o.recursive = 1, 0
	p.o.filters = append(p.o.filters, filterArg{argExclude, "/*/*"})
	return nil
}

func setFormat(p *parser, v string, _ bool) error {
	p.o.format, p.o.hasFormat = v, true
	return nil
}

func setZip(p *parser, v string, _ bool) error {
	p.o.zipChoice, p.o.compress = v, v != "none"
	if v == "auto" {
		p.o.zipChoice = ""
	}
	return nil
}

func setZipLevel(p *parser, v string, _ bool) error {
	n, err := strconv.Atoi(v)
	if err != nil {
		return usageError("--compress-level=%s: invalid numeric value", v)
	}
	p.o.zipLevel, p.o.zipLevelSet = n, true
	return nil
}

func stopAfter(p *parser, v string, _ bool) error {
	n, err := strconv.ParseUint(v, 10, 31)
	if err != nil || n == 0 {
		return usageError("invalid --stop-after value: %s", v)
	}
	p.o.stopAt = p.now.Add(time.Duration(n) * time.Minute)
	return nil
}

// limit returns the function of --max-size and --min-size.
func limit(name string, f func(o *options) *int64) func(*parser, string, bool) error {
	return func(p *parser, v string, on bool) error {
		if !on {
			*f(p.o) = -1
			return nil
		}
		return size(name, 'b', f)(p, v, on)
	}
}

// mapping returns the function of --usermap and --groupmap.
func mapping(name string, f func(o *options) (*string, *bool)) func(*parser, string, bool) error {
	return func(p *parser, v string, _ bool) error {
		s, on := f(p.o)
		if *s != "" {
			if strings.HasPrefix(*s, "*:") {
				return usageError("--%s conflicts with prior --chown.", name)
			}
			return usageError("You can only specify --%s once.", name)
		}
		*s, *on = v, true
		return nil
	}
}

// addChmod adds the modes of the list v. A clause that starts with D or F is
// for directories or for files only.
func (o *options) addChmod(v string) error {
	for clause := range strings.SplitSeq(v, ",") {
		kind := byte(0)
		if clause != "" && (clause[0] == 'D' || clause[0] == 'F') {
			kind, clause = clause[0], clause[1:]
		}
		m, err := mode.Parse(clause)
		if err != nil || clause == "" {
			return usageError("Invalid argument passed to --chmod (%s)", v)
		}
		o.chmod, o.chmodDirs = append(o.chmod, m), append(o.chmodDirs, kind)
	}
	return nil
}

// parse reads the arguments args and returns the ones that are no options.
func (p *parser) parse(args []string) error {
	p.args = nil
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if len(arg) < 2 || arg[0] != '-' {
			p.args = append(p.args, arg)
			continue
		}
		if arg == "--" {
			p.args = append(p.args, args[i+1:]...)
			break
		}
		next := func() (string, bool) {
			if i+1 >= len(args) {
				return "", false
			}
			i++
			return args[i], true
		}
		var err error
		if strings.HasPrefix(arg, "--") {
			err = p.long(arg[2:], next)
		} else {
			err = p.short(arg[1:], next)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// long reads a long option without its dashes.
func (p *parser) long(arg string, next func() (string, bool)) error {
	name, v, has := strings.Cut(arg, "=")
	opt, on := findOption(name)
	switch {
	case opt == nil && slices.Contains(missing, name):
		return usageError("--%s: this option of rsync is not in hail", name)
	case opt == nil:
		return usageError("--%s: unknown option", arg)
	case has && (opt.arg == "" || !on):
		return usageError("--%s: option does not take an argument", name)
	case opt.arg != "" && on && !has:
		if v, has = next(); !has {
			return usageError("--%s: missing argument", name)
		}
	}
	return opt.set(p, v, on)
}

// findOption returns the row of the long name name, and false for the form
// with no-.
func findOption(name string) (*option, bool) {
	if name == "" {
		return nil, false
	}
	for i := range optionTable {
		if optionTable[i].long == name {
			return &optionTable[i], true
		}
	}
	rest, ok := strings.CutPrefix(name, "no-")
	if !ok || rest == "" {
		return nil, false
	}
	for i := range optionTable {
		if o := &optionTable[i]; o.neg && (o.long == rest || len(rest) == 1 && o.short == rest[0]) {
			return o, false
		}
	}
	return nil, false
}

// short reads a word of letters without its dash.
func (p *parser) short(arg string, next func() (string, bool)) error {
	for i := 0; i < len(arg); i++ {
		c := arg[i]
		k := slices.IndexFunc(optionTable, func(o option) bool { return o.short == c })
		switch {
		case k < 0 && strings.IndexByte(missingShort, c) >= 0:
			return usageError("-%c: this option of rsync is not in hail", c)
		case k < 0:
			return usageError("-%s: unknown option", string(rune(c)))
		}
		opt := &optionTable[k]
		if opt.arg == "" {
			if i+1 < len(arg) && arg[i+1] == '=' {
				return usageError("-%c: option does not take an argument", c)
			}
			if err := opt.set(p, "", true); err != nil {
				return err
			}
			continue
		}
		v := arg[i+1:]
		if v == "" {
			var ok bool
			if v, ok = next(); !ok {
				return usageError("-%c: missing argument", c)
			}
		} else {
			v = strings.TrimPrefix(v, "=")
		}
		return opt.set(p, v, true)
	}
	return nil
}

// maxBlock is the largest block of the protocol.
const maxBlock = 128 << 10

// size reads the size s of the user, with the decimal sign of the locale.
func (p *parser) size(s string, unit byte) (int64, bool) {
	if strings.Trim(s, "0123456789") != "" {
		s = p.o.signs().plain(s)
	}
	return parseSize(s, unit)
}

// parseSize reads a size such as 1.5m, 10KB or 2g+1. unit is the unit of a
// number without one.
func parseSize(s string, unit byte) (int64, bool) {
	add := int64(0)
	switch {
	case strings.HasSuffix(s, "+1"):
		s, add = s[:len(s)-2], 1
	case strings.HasSuffix(s, "-1"):
		s, add = s[:len(s)-2], -1
	}
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.') {
		i++
	}
	number, suffix := s[:i], strings.ToLower(s[i:])
	base := int64(1024)
	if suffix != "" {
		unit = suffix[0]
		switch suffix[1:] {
		case "", "ib":
		case "b":
			base = 1000
		default:
			return 0, false
		}
	}
	power := strings.IndexByte("bkmgtp", unit)
	if power < 0 || power == 0 && len(suffix) > 1 {
		return 0, false
	}
	mult := int64(1)
	for range power {
		mult *= base
	}
	whole, frac, _ := strings.Cut(number, ".")
	if whole == "" && frac == "" {
		return 0, false
	}
	n := int64(0)
	if whole != "" {
		v, err := strconv.ParseInt(whole, 10, 64)
		if err != nil || v > math.MaxInt64/mult {
			return 0, false
		}
		n = v * mult
	}
	// The digits after the point count one by one, so that no binary
	// fraction rounds them.
	part, scale := int64(0), mult
	for _, c := range []byte(frac) {
		if c == '.' {
			return 0, false
		}
		part += int64(c-'0') * scale / 10
		scale /= 10
	}
	if n > math.MaxInt64-part-1 {
		return 0, false
	}
	n += part + add
	return n, n >= 0
}

// settle applies the rules between the options, after all of them.
func (o *options) settle() error {
	if o.hasFormat && strings.Contains(o.format, "%i") {
		o.itemize = max(o.itemize, 1)
	}
	if o.server && strings.Contains(o.format, "%i%I") {
		o.itemize = 2
	}
	if o.itemize > 0 && !o.hasFormat && !o.server {
		o.format, o.hasFormat = "%i %n%L", true
	}
	if o.sender && !o.server {
		return usageError("--sender requires --server")
	}
	if o.filesFrom != "" {
		if o.recursive == 1 {
			o.recursive = 0
		}
		if o.relative < 0 {
			o.relative = 1
		}
		if o.dirs < 0 && o.recursive == 0 {
			o.dirs = 1
		}
	}
	o.recursive = min(o.recursive, 1)
	o.relative = max(o.relative, 0)
	if o.relative == 0 {
		o.impliedDirs = 1
	}
	if o.recursive > 0 {
		o.dirs = 1
	}
	if o.dirs < 0 {
		o.dirs = 0
		if o.listOnly {
			o.dirs = 1
		}
	}
	if o.acls {
		if runtime.GOOS != "linux" {
			return usageError("ACLs are not supported on this %s", pick(o.server, "server", "client"))
		}
		o.perms = true
	}
	if o.xattrs && (runtime.GOOS == "openbsd" || runtime.GOOS == "windows") {
		return usageError("extended attributes are not supported on this %s", pick(o.server, "server", "client"))
	}
	if o.dirs == 0 && o.del {
		return usageError("--delete does not work without --recursive (-r) or --dirs (-d).")
	}
	if o.del && o.delWhen == 0 {
		if o.delWhen, o.delAny = deleteDuring, true; o.protocol < 30 {
			o.delWhen = deleteBefore
		}
	}
	if o.delMissing {
		o.ignoreMissing = true
	}
	if o.appendMode > 0 {
		if o.whole > 0 {
			return usageError("--append cannot be used with --whole-file")
		}
		o.whole, o.inplace = 0, true
	}
	if o.delay && o.partialDir == "" {
		o.partialDir = ".~tmp~"
	}
	if o.inplace {
		if o.partialDir != "" {
			return usageError("--inplace cannot be used with --%s", pick(o.delay, "delay-updates", "partial-dir"))
		}
		o.partial = true
	}
	if o.partialDir != "" {
		if o.partialDir == "." {
			o.partialDir = ""
		} else {
			o.partial = true
		}
	}
	if o.backupDir != "" {
		o.backup = true
	}
	if !o.suffixSet {
		if o.suffix = "~"; o.backupDir != "" {
			o.suffix = ""
		}
	}
	if strings.Contains(o.suffix, "/") {
		return usageError("--suffix cannot contain slashes: %s", o.suffix)
	}
	if o.backup && o.backupDir == "" {
		if o.suffix == "" {
			return usageError("--suffix cannot be empty %s", pick(o.backupDir == "", "when --backup-dir is not used", ""))
		}
		o.omitDirTimes = true
	}
	if o.timeOnly && (o.checksum || o.ignoreTimes || o.hardLinks || o.appendMode > 0 || o.removeSource) {
		return usageError("--time-only cannot be combined with --checksum, --ignore-times, --hard-links, --append or --remove-source-files")
	}
	if o.protocol < protocolLeast {
		return &exitError{code: exitProtocol, text: fmt.Sprintf("--protocol must be at least %d", protocolLeast)}
	}
	if o.protocol > protocolVersion {
		return &exitError{code: exitProtocol, text: fmt.Sprintf("--protocol must be no more than %d.", protocolVersion)}
	}
	if o.bwlimit > 0 && o.bwlimit < 512 {
		return usageError("--bwlimit value is too small: it must be 0 or at least 512 bytes")
	}
	if o.conTimeout > 0 && o.server {
		return usageError("The --contimeout option may only be used when connecting to an rsync daemon.")
	}
	return o.settleChecks()
}

// settleChecks looks at the names of the checksum and of the compression.
func (o *options) settleChecks() error {
	if o.sumChoice != "" {
		transfer, file := o.sumNames()
		for _, name := range []string{transfer, file} {
			if name != "auto" && findSum(name) == nil {
				return usageError("unknown checksum name: %s", name)
			}
		}
		if transfer == "none" {
			o.whole = 1
		}
		if file == "none" && o.checksum {
			return usageError("the checksum none cannot be used with --checksum")
		}
	}
	switch o.zipChoice {
	case "", "zstd", "lz4", "zlibx", "zlib":
	case "none":
		o.compress = false
	default:
		return usageError("unknown compress name: %s", o.zipChoice)
	}
	return nil
}

// sumNames returns the names in --checksum-choice: the one for the transfer
// and the one for whole files.
func (o *options) sumNames() (transfer, file string) {
	transfer, file, two := strings.Cut(o.sumChoice, ",")
	if !two {
		file = transfer
	}
	return transfer, file
}

// pick returns a when c is true, and b otherwise.
func pick(c bool, a, b string) string {
	if c {
		return a
	}
	return b
}

// helpText returns the text of --help.
func helpText() string {
	var b strings.Builder
	b.WriteString(usageLines)
	b.WriteString("\nOptions\n")
	for i := range optionTable {
		o := &optionTable[i]
		if o.hidden {
			continue
		}
		name := ""
		if o.long != "" {
			name = "--" + o.long
		}
		if o.long == "motd" || o.long == "implied-dirs" {
			name = "--no-" + o.long
		}
		if o.arg != "" {
			name += "=" + o.arg
		}
		if o.short != 0 {
			name = strings.TrimSuffix("-"+string(rune(o.short))+", "+name, ", ")
		}
		text := strings.TrimPrefix(o.help, "with no-: ")
		if len(name) > 26 {
			fmt.Fprintf(&b, " %s\n%28s%s\n", name, "", text)
			continue
		}
		fmt.Fprintf(&b, " %-26s %s\n", name, text)
	}
	b.WriteString("\nAlone, -h is short for --help.\n")
	return b.String()
}

const usageLines = `rsync copies files between directories and hosts, and sends only what changed.

Usage: rsync [OPTION]... SRC [SRC]... DEST
  or   rsync [OPTION]... SRC [SRC]... [USER@]HOST:DEST
  or   rsync [OPTION]... SRC [SRC]... [USER@]HOST::DEST
  or   rsync [OPTION]... SRC [SRC]... rsync://[USER@]HOST[:PORT]/DEST
  or   rsync [OPTION]... [USER@]HOST:SRC [DEST]
  or   rsync [OPTION]... [USER@]HOST::SRC [DEST]
  or   rsync [OPTION]... rsync://[USER@]HOST[:PORT]/SRC [DEST]
With ":" rsync reaches the host with ssh. With "::" and "rsync://" it talks to
an rsync daemon, and only then the host can list its modules.
`
