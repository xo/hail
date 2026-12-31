package rsync

import (
	"io/fs"
	"path"
	"strconv"
	"strings"
	"time"
)

// serverArgs returns the options for the other side. sender is true when this
// side sends.
func (o *options) serverArgs(sender bool) []string {
	b := []byte("-")
	put := func(on bool, c byte) {
		if on {
			b = append(b, c)
		}
	}
	receives := sender
	put(o.protect == 1, 's')
	for range min(o.verbose, 5) {
		b = append(b, 'v')
	}
	put(o.quiet && receives, 'q')
	put(o.backup, 'b')
	put(o.update && receives, 'u')
	put(o.dryRun, 'n')
	put(o.links, 'l')
	put(o.copyLinks && !receives, 'L')
	put(o.copyDirlinks && !receives, 'k')
	put(o.keepDirlink && receives, 'K')
	put(o.prune, 'm')
	put(o.omitDirTimes && receives && !(o.backup && o.backupDir == ""), 'O')
	put(o.omitLinks && receives, 'J')
	put(o.whole > 0 && receives, 'W')
	put(o.hardLinks, 'H')
	put(o.owner, 'o')
	put(o.group, 'g')
	put(o.devices, 'D')
	put(o.times, 't')
	put(o.atimes, 'U')
	put(o.perms, 'p')
	put(o.executable && receives, 'E')
	put(o.acls, 'A')
	put(o.xattrs, 'X')
	put(o.recursive > 0, 'r')
	put(o.recursive == 0 && o.dirs > 0, 'd')
	put(o.checksum, 'c')
	put(o.cvs, 'C')
	put(o.ignoreTimes, 'I')
	put(o.relative > 0, 'R')
	put(o.oneFS > 0, 'x')
	put(o.oneFS > 1, 'x')
	put(o.sparse, 'S')
	zips := o.compress && (o.zipChoice == "" || o.zipChoice == "zlib")
	put(zips, 'z')
	steps := o.allowsSteps(sender)
	if o.protocol >= 30 {
		b = append(b, "e"+letters(o, steps)...)
	}
	var args []string
	if len(b) > 1 {
		args = append(args, string(b))
	}
	add := func(on bool, a ...string) {
		if on {
			args = append(args, a...)
		}
	}
	number := func(on bool, name string, n int64) {
		add(on, "--"+name+"="+strconv.FormatInt(n, 10))
	}
	add(o.compress && o.zipChoice == "zlib", "--old-compress")
	add(o.compress && o.zipChoice == "zlibx", "--new-compress")
	add(o.compress && (o.zipChoice == "zstd" || o.zipChoice == "lz4"), "--compress-choice="+o.zipChoice)
	number(o.compress && o.zipLevelSet, "compress-level", int64(o.zipLevel))
	add(o.sumChoice != "", "--checksum-choice="+o.sumChoice)
	number(o.seedSet, "checksum-seed", int64(o.seed))
	add(o.specials && !o.devices, "--specials")
	add(o.devices && !o.specials, "--no-specials")
	number(o.blockSize > 0 && receives, "block-size", int64(o.blockSize))
	number(o.timeout > 0, "timeout", int64(o.timeout/time.Second))
	add(o.bwlimit > 0, "--bwlimit="+strconv.FormatInt((o.bwlimit+512)/1024, 10))
	add(o.numeric, "--numeric-ids")
	add(o.safeLinks, "--safe-links")
	add(o.removeSource, "--remove-source-files")
	add(o.impliedDirs == 0, "--no-implied-dirs")
	add(o.ignoreErrs && o.del, "--ignore-errors")
	add(o.listOnly, "--list-only")
	if !receives {
		add(o.copyUnsafe && !o.copyLinks, "--copy-unsafe-links")
		add(o.inplace && o.appendMode == 0, "--inplace")
		for range o.appendMode {
			add(true, "--append")
		}
		add(o.ignoreMissing && !o.delMissing, "--ignore-missing-args")
		add(o.delMissing, "--delete-missing-args")
		add(o.backup && o.backupDir != "", "--backup-dir", o.backupDir)
		if o.filesFrom != "" {
			name, remote := strings.CutPrefix(o.filesFrom, ":")
			add(remote, "--files-from", name)
			add(remote && o.from0, "--from0")
			add(!remote, "--files-from=-", "--from0")
			add(o.relative == 0, "--no-relative")
		}
		return append(args, o.remote...)
	}
	// What only a receiver needs.
	switch {
	case o.itemize > 1:
		add(true, "--log-format=%i%I")
	case o.itemize > 0:
		add(true, "--log-format=%i")
	case o.hasFormat:
		add(true, "--log-format="+pick(strings.Contains(o.format, "%o"), "%o", "X"))
	case o.level(infoProgress) > 0:
		add(true, "--log-format=X")
	}
	add(o.stats, "--stats")
	var info []string
	for i, v := range o.info.set {
		if infoFlag(i) != infoProgress && infoFlag(i) != infoFlist && v > 0 {
			info = append(info, infoNames[i].name+strconv.Itoa(v-1))
		}
	}
	add(len(info) > 0, "--info="+strings.Join(info, ","))
	add(o.partial && o.partialDir == "" && !o.inplace, "--partial")
	add(o.partialDir != "" && !o.delay, "--partial-dir", o.partialDir)
	if o.delay {
		add(o.partialDir != ".~tmp~", "--partial-dir", o.partialDir)
		add(true, "--delay-updates")
	}
	add(o.inplace && o.appendMode == 0, "--inplace")
	for range o.appendMode {
		add(true, "--append")
	}
	if o.del {
		when := map[int]string{deleteBefore: "--delete-before", deleteDuring: "--delete-during", deleteDelay: "--delete-delay", deleteAfter: "--delete-after"}[o.delWhen]
		if o.delAny {
			// The version tells the other side when. openrsync knows no other
			// option.
			when = "--delete"
		}
		add(!o.delExcluded || !o.delAny && o.delWhen != deleteDuring, when)
		add(o.delExcluded, "--delete-excluded")
	}
	add(o.force, "--force")
	number(o.maxDelete >= 0, "max-delete", int64(o.maxDelete))
	number(o.maxSize >= 0, "max-size", o.maxSize)
	number(o.minSize >= 0, "min-size", o.minSize)
	number(o.window != 0, "modify-window", int64(o.window))
	add(o.sizeOnly, "--size-only")
	add(o.timeOnly, "--time-only")
	add(o.existing, "--existing")
	add(o.ignoreExisting, "--ignore-existing")
	add(o.delMissing, "--delete-missing-args")
	add(o.usermap != "", "--usermap="+o.usermap)
	add(o.groupmap != "", "--groupmap="+o.groupmap)
	add(o.super == 1, "--super")
	add(o.super == 0, "--no-super")
	add(o.fsync, "--fsync")
	add(o.preallocate, "--preallocate")
	add(o.mkpath, "--mkpath")
	add(o.tempDir != "", "--temp-dir", o.tempDir)
	add(o.backupDir != "", "--backup-dir", o.backupDir)
	add(o.backup && o.suffix != pick(o.backupDir == "", "~", ""), "--suffix="+o.suffix)
	for _, d := range o.dest {
		add(true, map[int]string{destCompare: "--compare-dest", destCopy: "--copy-dest", destLink: "--link-dest"}[o.destKind], d)
	}
	return append(args, o.remote...)
}

// shellQuote returns the argument s for the shell of the other host. A name
// keeps its wildcards, and "~" at its start.
func shellQuote(s string, name bool) string {
	if s == "" {
		return "''"
	}
	if name && strings.HasPrefix(s, "-") {
		s = "./" + s
	}
	active := "\t\n\r \"$&'()*;<>?[\\]`{|}~!#^"
	if name {
		active = "\t\n\r \"$&'();<>\\`{|}!#^"
	}
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		switch {
		case name && c == '\\' && i+1 < len(s) && strings.IndexByte("*?[]", s[i+1]) >= 0:
			// The user escapes a wildcard.
		case c == '\n':
			// A backslash before a newline joins two lines.
			b.WriteString("'\n'")
			continue
		case strings.IndexByte(active, c) >= 0:
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
	return b.String()
}

// maxGlob is the number of names that the patterns of one argument give.
const maxGlob = 1 << 20

// expand returns the paths that the pattern p of the other side names. A
// pattern that names nothing stays.
func (s *session) expand(p string) []string {
	if !hasWild(p) {
		return []string{p}
	}
	bases := []string{""}
	elems := strings.Split(p, "/")
	for i, elem := range elems {
		last := i == len(elems)-1
		if !hasWild(elem) {
			for k := range bases {
				bases[k] += elem + pick(last, "", "/")
			}
			continue
		}
		g := compile(elem)
		var next []string
		for _, b := range bases {
			fsys, name, err := s.inv.Resolve(pick(b == "", ".", b))
			if err != nil {
				continue
			}
			list, err := fs.ReadDir(fsys, name)
			if err != nil {
				continue
			}
			for _, de := range list {
				n := de.Name()
				if strings.HasPrefix(n, ".") != strings.HasPrefix(elem, ".") || !g.match(n) {
					continue
				}
				full := b + n
				if !last {
					if fi, err := s.inv.Stat(full); err != nil || !fi.IsDir() {
						continue
					}
					full += "/"
				}
				if next = append(next, full); len(next) >= maxGlob {
					break
				}
			}
		}
		bases = next
	}
	var out []string
	for _, b := range bases {
		if _, err := s.inv.Lstat(path.Clean(b)); err == nil {
			out = append(out, b)
		}
	}
	if len(out) == 0 {
		return []string{p}
	}
	return out
}
