// Package df is the applet df, which follows df of GNU coreutils (D47,
// D51). It reads the mounts from the part Mounts of the host, which macOS,
// the BSD systems and Windows have, or from /proc/self/mountinfo, or from
// /proc/self/mounts. Without any of them, it knows one file system: the one
// of each file, mounted where the device of the file starts.
package df

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/blocks"
	"github.com/xo/hail/applets/realpath"
	"github.com/xo/hail/applets/stat"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Df is the applet df.
var Df = &applet.Command{Name: "df", Run: run}

// mount is an entry of the table of mounts.
type mount struct {
	source, target, fstype string
	dev                    uint64
	hasDev                 bool
	// remote is true when the system says that the mount is on another
	// host.
	remote bool
}

// dummies are the types of file systems that hold no files on a disk,
// which df skips without -a.
var dummies = map[string]bool{
	"autofs": true, "proc": true, "subfs": true, "debugfs": true, "devpts": true,
	"fusectl": true, "fuse.portal": true, "mqueue": true, "rpc_pipefs": true,
	"sysfs": true, "devfs": true, "kernfs": true, "ignore": true, "none": true,
	"cgroup": true, "cgroup2": true, "binfmt_misc": true, "bpf": true,
	"configfs": true, "efivarfs": true, "hugetlbfs": true, "pstore": true,
	"securityfs": true, "selinuxfs": true, "tracefs": true, "nsfs": true,
	"rootfs": true,
	// The types of macOS and of the BSD systems.
	"procfs": true, "fdescfs": true, "fdesc": true, "ptyfs": true,
	"linprocfs": true, "linsysfs": true,
}

// remotes are the types of file systems on another host, which -l skips.
var remotes = map[string]bool{
	"nfs": true, "nfs4": true, "cifs": true, "smb3": true, "smbfs": true,
	"ncpfs": true, "afs": true, "coda": true, "9p": true, "sshfs": true,
	"fuse.sshfs": true, "ceph": true, "glusterfs": true, "lustre": true,
}

// field is a column of df.
type field struct {
	name   string
	header string
	left   bool
}

// fields are the columns that --output names.
var fields = map[string]field{
	"source": {"source", "Filesystem", true},
	"fstype": {"fstype", "Type", true},
	"itotal": {"itotal", "Inodes", false},
	"iused":  {"iused", "IUsed", false},
	"iavail": {"iavail", "IFree", false},
	"ipcent": {"ipcent", "IUse%", false},
	"size":   {"size", "", false},
	"used":   {"used", "Used", false},
	"avail":  {"avail", "Avail", false},
	"pcent":  {"pcent", "Use%", false},
	"file":   {"file", "File", true},
	"target": {"target", "Mounted on", true},
}

// fieldOrder is the order of the columns of --output without a list.
var fieldOrder = []string{"source", "fstype", "itotal", "iused", "iavail", "ipcent", "size", "used", "avail", "pcent", "file", "target"}

// lister holds the options and the rows of one run of df.
type lister struct {
	inv      *applet.Invocation
	all      bool
	inodes   bool
	local    bool
	posix    bool
	size     blocks.Size
	types    []string
	exclude  []string
	cols     []field
	rows     [][]string
	total    [4]uint64
	itotal   [3]uint64
	output   bool
	printTyp bool
}

// run runs df.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	l := &lister{inv: inv}
	l.size = blocks.FromEnv(inv, "DF_BLOCK_SIZE", 1024)
	var sizeErr error
	var sizeText string
	// sizeFlag is true when a flag gave the block size.
	var sizeFlag bool
	var outputs []string
	var outputSet, total bool
	setSize := func(sz blocks.Size) func(*ox.Context) {
		return func(*ox.Context) { l.size, sizeErr, sizeFlag = sz, nil, true }
	}
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:    "show the used and the free space of the file systems of each FILE, or of all",
		Operands: "[FILE]...",
		Flags: ox.Flags().
			Bool("all", "show the file systems that hold no files on a disk, and repeated ones", ox.Short("a"), ox.Bind(&l.all)).
			Var("block-size", "show sizes in blocks of SIZE", ox.HookT, ox.Short("B"), ox.Spec("SIZE"), ox.Default(func(_ *ox.Context, s string) {
				sizeText, sizeFlag = s, true
				l.size, sizeErr = blocks.Parse(s)
			})).
			Hook("human-readable", "show sizes with a suffix of a power of 1024, as 1K and 234M", setSize(blocks.Size{Block: 1, Human: true, Base: 1024}), ox.Short("h")).
			Hook("si", "show sizes with a suffix of a power of 1000", setSize(blocks.Size{Block: 1, Human: true, Base: 1000}), ox.Short("H")).
			Bool("inodes", "show inodes, not blocks", ox.Short("i"), ox.Bind(&l.inodes)).
			Hook("k", "same as --block-size=1K", setSize(blocks.Size{Block: 1024, Base: 1024}), ox.Short("k"), ox.ShortOnly()).
			Bool("local", "show only the file systems of this host", ox.Short("l"), ox.Bind(&l.local)).
			Hook("no-sync", "do not sync before the counts (the default)", func(*ox.Context) {}).
			Var("output", "show the columns FIELD_LIST, or all", ox.HookT, ox.OptionalValue("FIELD_LIST"), ox.Default(func(_ *ox.Context, s string) {
				outputSet = true
				if s != "" {
					outputs = append(outputs, strings.Split(s, ",")...)
				}
			})).
			Bool("portability", "use the format of POSIX", ox.Short("P"), ox.Bind(&l.posix)).
			Hook("sync", "sync before the counts", func(*ox.Context) {
				if fsys, _, err := inv.Resolve("/"); err == nil {
					_ = vfs.Sync(fsys)
				}
			}).
			Bool("total", "show a total of each column", ox.Bind(&total)).
			Array("type", "show only the file systems of TYPE", ox.Short("t"), ox.Spec("TYPE"), ox.Bind(&l.types)).
			Bool("print-type", "show the type of each file system", ox.Short("T"), ox.Bind(&l.printTyp)).
			Array("exclude-type", "skip the file systems of TYPE", ox.Short("x"), ox.Spec("TYPE"), ox.Bind(&l.exclude)),
	})
	if !ok {
		return res
	}
	if sizeErr != nil {
		name := "--block-size"
		for _, a := range inv.Args[1:] {
			if strings.HasPrefix(a, "-B") {
				name = "-B"
			}
		}
		switch {
		case errors.Is(sizeErr, blocks.ErrTooLarge):
			inv.Errorf("%s argument %s too large", name, inv.Quote(sizeText))
		case errors.Is(sizeErr, blocks.ErrSuffix):
			inv.Errorf("invalid suffix in %s argument %s", name, inv.Quote(sizeText))
		default:
			inv.Errorf("invalid %s argument %s", name, inv.Quote(sizeText))
		}
		return applet.Exit(1)
	}
	if l.posix && !sizeFlag {
		// -P takes no block size from the environment.
		l.size = blocks.Default(inv, 1024)
	}
	if outputSet {
		for _, o := range []struct {
			set  bool
			name string
		}{{l.inodes, "-i"}, {l.printTyp, "-T"}, {l.posix, "-P"}} {
			if o.set {
				inv.Errorf("options %s and --output are mutually exclusive", o.name)
				return inv.Usage(1, "")
			}
		}
		if len(outputs) == 0 {
			outputs = fieldOrder
		}
		for _, o := range outputs {
			f, ok := fields[o]
			if !ok {
				inv.Errorf("option --output: field %s unknown", inv.Quote(o))
				return inv.Usage(1, "")
			}
			l.cols = append(l.cols, f)
		}
		l.output = true
	} else {
		l.cols = l.defaultColumns()
	}
	mounts := l.mounts()
	status := 0
	if len(ops) == 0 {
		seen := map[uint64]int{}
		var list []mount
		for _, m := range mounts {
			if !l.wanted(m) {
				continue
			}
			if m.hasDev && !l.all {
				if i, ok := seen[m.dev]; ok {
					if len(m.target) < len(list[i].target) {
						list[i] = m
					}
					continue
				}
				seen[m.dev] = len(list)
			}
			list = append(list, m)
		}
		for _, m := range list {
			if ctx.Err() != nil {
				break
			}
			l.add(m, "-", false)
		}
	} else {
		for _, p := range ops {
			if ctx.Err() != nil {
				break
			}
			info, err := inv.Stat(p)
			if err != nil {
				inv.Errorf("%s: %s", inv.QuoteFile(p), applet.ErrorText(applet.Unwrap(err)))
				status = 1
				continue
			}
			m := l.find(p, info, mounts)
			if !l.wanted(m) {
				continue
			}
			l.add(m, p, true)
		}
	}
	if len(l.rows) == 0 {
		if status == 0 || len(ops) == 0 {
			inv.Errorf("no file systems processed")
		}
		return applet.Exit(1)
	}
	if total {
		l.addTotal()
	}
	if err := l.write(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// defaultColumns returns the columns without --output.
func (l *lister) defaultColumns() []field {
	cols := []field{fields["source"]}
	if l.printTyp {
		cols = append(cols, fields["fstype"])
	}
	if l.inodes {
		cols = append(cols, fields["itotal"], fields["iused"], fields["iavail"], fields["ipcent"])
	} else {
		avail := fields["avail"]
		pcent := fields["pcent"]
		if !l.size.Human {
			avail.header = "Available"
		}
		if l.posix && !l.size.Human {
			pcent.header = "Capacity"
		}
		cols = append(cols, fields["size"], fields["used"], avail, pcent)
	}
	return append(cols, fields["target"])
}

// sizeHeader returns the header of the column of the size: the block size
// in bytes under -P, 1 and the suffix of a block size such as KiB, and
// otherwise the block size with the suffix of a power of 1024 when 1024
// divides it, or of a power of 1000 and a B.
func (l *lister) sizeHeader() string {
	if l.size.Human {
		return "Size"
	}
	b := l.size.Block
	if l.posix {
		return strconv.FormatUint(b, 10) + "-blocks"
	}
	if l.size.Suffix != "" {
		return "1" + l.size.Suffix + "-blocks"
	}
	base, unit := uint64(1000), "B"
	if b%1024 == 0 {
		base, unit = 1024, ""
	}
	h := blocks.Human(b, base)
	if n, letter, ok := strings.Cut(h, ".0"); ok {
		h = n + letter
	}
	return h + unit + "-blocks"
}

// wanted reports whether df shows the file system of m, by -a, -l, -t and
// -x.
func (l *lister) wanted(m mount) bool {
	if len(l.types) > 0 {
		ok := false
		for _, t := range l.types {
			ok = ok || t == m.fstype
		}
		if !ok {
			return false
		}
	}
	for _, t := range l.exclude {
		if t == m.fstype {
			return false
		}
	}
	if l.local && (m.remote || remotes[m.fstype]) {
		return false
	}
	return l.all || len(l.types) > 0 || !dummies[m.fstype]
}

// mounts reads the table of mounts. It returns nil when there is none.
func (l *lister) mounts() []mount {
	if h := l.inv.Host.Mounts; h != nil {
		if points, err := h.Mounts(); err == nil {
			list := make([]mount, 0, len(points))
			for _, p := range points {
				list = append(list, mount{source: p.Source, target: p.Target, fstype: p.Type, remote: p.Remote})
			}
			return list
		}
	}
	if data, err := l.read("/proc/self/mountinfo"); err == nil {
		return parseMountinfo(data)
	}
	if data, err := l.read("/proc/self/mounts"); err == nil {
		return parseMounts(data)
	}
	return nil
}

// read reads the file p, up to 16 MiB.
func (l *lister) read(p string) ([]byte, error) {
	f, err := l.inv.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 1<<24))
}

// unescape reads the octal escapes of a field of the table of mounts, such
// as \040 for a space.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// parseMountinfo reads the lines of /proc/self/mountinfo.
func parseMountinfo(data []byte) []mount {
	var list []mount
	for _, line := range bytes.Split(data, []byte("\n")) {
		f := strings.Fields(string(line))
		sep := -1
		for i, v := range f {
			if v == "-" && i >= 6 {
				sep = i
				break
			}
		}
		if sep < 0 || sep+2 >= len(f) {
			continue
		}
		m := mount{target: unescape(f[4]), fstype: f[sep+1], source: unescape(f[sep+2])}
		if maj, min, ok := strings.Cut(f[2], ":"); ok {
			a, err1 := strconv.ParseUint(maj, 10, 32)
			b, err2 := strconv.ParseUint(min, 10, 32)
			if err1 == nil && err2 == nil {
				m.dev = a<<8&0xfff00 | a<<32&^0xfffffffffff | b&0xff | b<<12&^0xfffff
				m.hasDev = true
			}
		}
		list = append(list, m)
	}
	return list
}

// parseMounts reads the lines of /proc/self/mounts.
func parseMounts(data []byte) []mount {
	var list []mount
	for _, line := range bytes.Split(data, []byte("\n")) {
		f := strings.Fields(string(line))
		if len(f) < 3 {
			continue
		}
		list = append(list, mount{source: unescape(f[0]), target: unescape(f[1]), fstype: f[2]})
	}
	return list
}

// find returns the mount of the file p, whose information is info: the
// mount with the longest target above the path of p on its device.
func (l *lister) find(p string, info fs.FileInfo, mounts []mount) mount {
	inv := l.inv
	if m, ok := l.mountOf(p, mounts); ok {
		return m
	}
	c, err := realpath.Canonicalize(inv, p, realpath.Options{Missing: realpath.Existing})
	if err != nil {
		c = inv.Abs(p)
	}
	st, hasSt := vfs.StatOf(info)
	best := -1
	for i, m := range mounts {
		if m.target != "/" && c != m.target && !strings.HasPrefix(c, m.target+"/") {
			continue
		}
		if hasSt && m.hasDev && m.dev != st.Dev {
			continue
		}
		if best < 0 || len(m.target) >= len(mounts[best].target) {
			best = i
		}
	}
	if best >= 0 {
		return mounts[best]
	}
	// Without a table, the mount is where the device of p starts.
	target := c
	if !info.IsDir() {
		target = path.Dir(c)
	}
	for target != "/" && hasSt {
		pi, err := inv.Stat(path.Dir(target))
		if err != nil {
			break
		}
		ps, ok := vfs.StatOf(pi)
		if !ok || ps.Dev != st.Dev {
			break
		}
		target = path.Dir(target)
	}
	fstype := "-"
	if fsys, name, err := inv.Resolve(p); err == nil {
		if sf, err := vfs.StatFilesystem(fsys, name); err == nil {
			fstype = stat.TypeName(sf)
		}
	}
	return mount{source: fstype, target: target, fstype: fstype}
}

// mountOf returns the mount that the file system of the file p names itself,
// as statfs(2) of macOS and of the BSD systems does, and false when it names
// none. On macOS the path of a file does not tell its mount: /Users is a
// folder of /System/Volumes/Data.
func (l *lister) mountOf(p string, mounts []mount) (mount, bool) {
	fsys, name, err := l.inv.Resolve(p)
	if err != nil {
		return mount{}, false
	}
	sf, err := vfs.StatFilesystem(fsys, name)
	if err != nil || sf.Target == "" {
		return mount{}, false
	}
	m := mount{source: sf.Source, target: sf.Target, fstype: sf.TypeName}
	for _, e := range mounts {
		if e.target == m.target && e.source == m.source {
			m.remote = e.remote
		}
	}
	return m, true
}

// percent returns used of used+avail in percent, rounded up, or "-".
func percent(used, avail uint64) string {
	if used+avail == 0 {
		return "-"
	}
	p := (used*100 + used + avail - 1) / (used + avail)
	return strconv.FormatUint(p, 10) + "%"
}

// add adds the row of the mount m, for the operand file.
func (l *lister) add(m mount, file string, operand bool) {
	inv := l.inv
	fsys, name, err := inv.Resolve(m.target)
	if operand {
		fsys, name, err = inv.Resolve(file)
	}
	var sf vfs.Statfs
	if err == nil {
		sf, err = vfs.StatFilesystem(fsys, name)
	}
	if err != nil {
		inv.Errorf("%s: %s", inv.QuoteFile(m.target), applet.ErrorText(applet.Unwrap(err)))
		return
	}
	if !operand && !l.all && sf.Blocks == 0 && len(l.types) == 0 {
		return
	}
	frsize := uint64(sf.Frsize)
	if frsize == 0 {
		frsize = uint64(sf.Bsize)
	}
	size := sf.Blocks * frsize
	used := (sf.Blocks - min(sf.Bfree, sf.Blocks)) * frsize
	avail := sf.Bavail * frsize
	iused := sf.Files - min(sf.Ffree, sf.Files)
	l.total[0] += size
	l.total[1] += used
	l.total[2] += avail
	l.itotal[0] += sf.Files
	l.itotal[1] += iused
	l.itotal[2] += sf.Ffree
	row := make([]string, len(l.cols))
	for i, c := range l.cols {
		switch c.name {
		case "source":
			row[i] = m.source
		case "fstype":
			row[i] = m.fstype
		case "itotal":
			row[i] = l.count(sf.Files)
		case "iused":
			row[i] = l.count(iused)
		case "iavail":
			row[i] = l.count(sf.Ffree)
		case "ipcent":
			row[i] = percent(iused, sf.Ffree)
		case "size":
			row[i] = l.size.Format(size)
		case "used":
			row[i] = l.size.Format(used)
		case "avail":
			row[i] = l.size.Format(avail)
		case "pcent":
			row[i] = percent(used, avail)
		case "file":
			row[i] = file
		case "target":
			row[i] = m.target
		}
	}
	l.rows = append(l.rows, row)
}

// count returns a number of inodes, in the human form with -h.
func (l *lister) count(n uint64) string {
	if l.size.Human {
		return blocks.Human(n, l.size.Base)
	}
	return strconv.FormatUint(n, 10)
}

// addTotal adds the row of --total.
func (l *lister) addTotal() {
	row := make([]string, len(l.cols))
	for i, c := range l.cols {
		switch c.name {
		case "source":
			row[i] = "total"
		case "itotal":
			row[i] = l.count(l.itotal[0])
		case "iused":
			row[i] = l.count(l.itotal[1])
		case "iavail":
			row[i] = l.count(l.itotal[2])
		case "ipcent":
			row[i] = percent(l.itotal[1], l.itotal[2])
		case "size":
			row[i] = l.size.Format(l.total[0])
		case "used":
			row[i] = l.size.Format(l.total[1])
		case "avail":
			row[i] = l.size.Format(l.total[2])
		case "pcent":
			row[i] = percent(l.total[1], l.total[2])
		default:
			row[i] = "-"
		}
	}
	if !l.output || l.cols[0].name != "source" {
		// The row is named by its first column of text.
		for i, c := range l.cols {
			if c.name == "target" || c.name == "file" {
				row[i] = "-"
			}
		}
	}
	l.rows = append(l.rows, row)
}

// minWidths are the least widths of the columns.
var minWidths = map[string]int{"source": 14, "fstype": 4, "itotal": 5, "iused": 5, "iavail": 5, "ipcent": 4, "size": 5, "used": 5, "avail": 5, "pcent": 4, "file": 4}

// write writes the header and the rows, in columns.
func (l *lister) write() error {
	header := make([]string, len(l.cols))
	for i, c := range l.cols {
		header[i] = c.header
		if c.name == "size" {
			header[i] = l.sizeHeader()
		}
	}
	all := append([][]string{header}, l.rows...)
	widths := make([]int, len(l.cols))
	for i, c := range l.cols {
		widths[i] = minWidths[c.name]
		for _, r := range all {
			widths[i] = max(widths[i], len(r[i]))
		}
	}
	out := bufio.NewWriter(l.inv.Stdout)
	for _, r := range all {
		var b strings.Builder
		for i, c := range l.cols {
			if i > 0 {
				b.WriteByte(' ')
			}
			pad := strings.Repeat(" ", widths[i]-len(r[i]))
			switch {
			case c.left && i == len(l.cols)-1:
				b.WriteString(r[i])
			case c.left:
				b.WriteString(r[i] + pad)
			default:
				b.WriteString(pad + r[i])
			}
		}
		fmt.Fprintln(out, b.String())
	}
	return out.Flush()
}
