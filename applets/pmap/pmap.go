// Package pmap is the applet pmap, which follows pmap of procps-ng (D47,
// D51). It writes the maps of the memory of processes from /proc/PID/maps
// and /proc/PID/smaps, through the part Procs of the host.
package pmap

import (
	"bufio"
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/proc"
	"github.com/xo/ox"
)

// Pmap is the applet pmap.
var Pmap = &applet.Command{Name: "pmap", Run: run}

// width is the number of hexadecimal digits in an address.
const width = strconv.IntSize / 4

// The bits of the status of pmap: missing for a process that does not
// exist, and unread for a process whose maps it cannot read.
const (
	missing = 42
	unread  = 1
)

// options holds what the flags of pmap ask for.
type options struct {
	extended bool
	device   bool
	quiet    bool
	path     bool
	kernel   bool
}

// run runs pmap.
func run(_ context.Context, inv *applet.Invocation) applet.Result {
	var o options
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "write the maps of the memory of processes",
		Operands:     "PID...",
		HelpShort:    "h",
		VersionShort: "V",
		Flags: ox.Flags().
			Bool("extended", "write the resident and the dirty memory", ox.Short("x"), ox.Bind(&o.extended)).
			Bool("device", "write the offset and the device of each map", ox.Short("d"), ox.Bind(&o.device)).
			Bool("quiet", "write no header and no total", ox.Short("q"), ox.Bind(&o.quiet)).
			Bool("show-path", "write the whole path of each file", ox.Short("p"), ox.Bind(&o.path)).
			Bool("use-kernel-name", "write the names that the kernel gives the maps", ox.Short("k"), ox.Bind(&o.kernel)),
	})
	if !ok {
		return res
	}
	if len(operands) == 0 {
		return inv.Usage(1, "")
	}
	if o.extended && o.device {
		inv.Errorf("options -c, -C, -d, -n, -N, -x, -X are mutually exclusive")
		return applet.Exit(1)
	}
	procs, err := proc.Procs(inv)
	if err != nil {
		inv.Errorf("%s", applet.ErrorText(err))
		return applet.Exit(1)
	}
	out := bufio.NewWriter(inv.Stdout)
	status := 0
	for _, arg := range operands {
		pid, err := strconv.Atoi(arg)
		if err != nil || pid < 1 {
			return inv.Usage(1, "")
		}
		status |= write(out, &o, procs, pid)
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// mapping is one line of /proc/PID/maps.
type mapping struct {
	start, end uint64
	perms      string
	offset     uint64
	major      uint64
	minor      uint64
	name       string
}

// parseMaps reads the lines of /proc/PID/maps.
func parseMaps(buf []byte) []mapping {
	var maps []mapping
	for _, line := range strings.Split(string(buf), "\n") {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		lo, hi, _ := strings.Cut(f[0], "-")
		major, minor, _ := strings.Cut(f[3], ":")
		m := mapping{perms: f[1]}
		m.start, _ = strconv.ParseUint(lo, 16, 64)
		m.end, _ = strconv.ParseUint(hi, 16, 64)
		m.offset, _ = strconv.ParseUint(f[2], 16, 64)
		m.major, _ = strconv.ParseUint(major, 16, 64)
		m.minor, _ = strconv.ParseUint(minor, 16, 64)
		// The name runs from the sixth field to the end of the line, and
		// can hold spaces.
		if len(f) > 5 {
			rest := line
			for i := 0; i < 5; i++ {
				rest = strings.TrimLeft(rest, " ")
				rest = rest[strings.IndexByte(rest, ' ')+1:]
			}
			m.name = strings.TrimSpace(rest)
		}
		maps = append(maps, m)
	}
	return maps
}

// smaps holds the resident and the dirty kibibytes of each map of
// /proc/PID/smaps, by the start of the map.
func parseSmaps(buf []byte) map[uint64][2]uint64 {
	sizes := make(map[uint64][2]uint64)
	var start uint64
	for _, line := range strings.Split(string(buf), "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			// A line that starts a map has no colon before its range.
			f := strings.Fields(line)
			if len(f) > 0 {
				lo, _, _ := strings.Cut(f[0], "-")
				start, _ = strconv.ParseUint(lo, 16, 64)
			}
			continue
		}
		if strings.Contains(k, " ") {
			// The colon of the device of a line that starts a map.
			f := strings.Fields(line)
			lo, _, _ := strings.Cut(f[0], "-")
			start, _ = strconv.ParseUint(lo, 16, 64)
			continue
		}
		f := strings.Fields(v)
		if len(f) == 0 {
			continue
		}
		n, _ := strconv.ParseUint(f[0], 10, 64)
		s := sizes[start]
		switch k {
		case "Rss":
			s[0] = n
		case "Shared_Dirty", "Private_Dirty":
			s[1] += n
		}
		sizes[start] = s
	}
	return sizes
}

// write writes the maps of the process pid, and returns the bits of the
// status for it: 0, missing or unread.
func write(out *bufio.Writer, o *options, procs applet.Procs, pid int) int {
	p, err := proc.Read(procs, pid)
	if err != nil {
		return missing
	}
	cmd := strings.Join(p.Cmdline(), " ")
	if cmd == "" {
		cmd = "[" + p.Comm + "]"
	}
	fmt.Fprintf(out, "%d:   %s\n", pid, cmd)
	buf, err := procs.ReadFile(pid, "maps")
	if err != nil {
		return unread
	}
	maps := parseMaps(buf)
	var sizes map[uint64][2]uint64
	if o.extended {
		if buf, err := procs.ReadFile(pid, "smaps"); err == nil {
			sizes = parseSmaps(buf)
		}
	}
	if !o.quiet {
		switch {
		case o.extended:
			fmt.Fprintf(out, "%-*s  Kbytes     RSS   Dirty Mode  Mapping\n", width, "Address")
		case o.device:
			fmt.Fprintf(out, "%-*s  Kbytes Mode  Offset           Device    Mapping\n", width, "Address")
		}
	}
	stack := uint64(p.Field(28))
	var total, rss, dirty, writable, shared uint64
	for _, m := range maps {
		kib := (m.end - m.start) / 1024
		total += kib
		if len(m.perms) >= 4 {
			if m.perms[3] == 's' {
				shared += kib
			} else if m.perms[1] == 'w' {
				writable += kib
			}
		}
		mode := modeText(m.perms)
		name := o.mapName(m, stack)
		switch {
		case o.extended:
			s := sizes[m.start]
			rss += s[0]
			dirty += s[1]
			fmt.Fprintf(out, "%0*x %7d %7d %7d %s %s\n", width, m.start, kib, s[0], s[1], mode, name)
		case o.device:
			fmt.Fprintf(out, "%0*x %7d %s %0*x %03x:%05x %s\n", width, m.start, kib, mode, width, m.offset, m.major, m.minor, name)
		default:
			fmt.Fprintf(out, "%0*x %6dK %s %s\n", width, m.start, kib, mode, name)
		}
	}
	if o.quiet {
		return 0
	}
	switch {
	case o.extended:
		fmt.Fprintf(out, "%s ------- ------- ------- \n", strings.Repeat("-", width))
		fmt.Fprintf(out, "total kB %*d %7d %7d\n", width-1, total, rss, dirty)
	case o.device:
		fmt.Fprintf(out, "mapped: %dK    writeable/private: %dK    shared: %dK\n", total, writable, shared)
	default:
		fmt.Fprintf(out, " total %*dK\n", width, total)
	}
	return 0
}

// modeText writes the permissions perms of a map as pmap does: read,
// write, execute, s for a shared map, and a dash.
func modeText(perms string) string {
	b := []byte("-----")
	for i := 0; i < 3 && i < len(perms); i++ {
		if perms[i] != '-' {
			b[i] = perms[i]
		}
	}
	if len(perms) > 3 && perms[3] == 's' {
		b[3] = 's'
	}
	return string(b)
}

// mapName names the map m: the base name of its file, its whole path with
// -p, or a name in brackets for a map without a file. stack is the start
// of the stack of the process, or 0 on a system that only names the map.
func (o *options) mapName(m mapping, stack uint64) string {
	if o.kernel && m.name != "" && !strings.Contains(m.name, "/") {
		return m.name
	}
	if i := strings.LastIndexByte(m.name, '/'); i >= 0 {
		if o.path {
			return m.name[strings.IndexByte(m.name, '/'):]
		}
		if i+1 < len(m.name) {
			return m.name[i+1:]
		}
		return m.name[i:]
	}
	if stack >= m.start && stack <= m.end || m.name == "[stack]" {
		return "  [ stack ]"
	}
	return "  [ anon ]"
}
