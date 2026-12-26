package lsmem

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
)

// The folders of the blocks. Only a machine that can add memory while it runs,
// such as an IBM Z, has the second one.
const (
	memoryDir   = "/sys/devices/system/memory"
	firmwareDir = "/sys/firmware/memory"
	memmapFile  = "/sys/module/memory_hotplug/parameters/memmap_on_memory"
)

// maxFile bounds the size of a file of /sys, which has no more than a page.
const maxFile = 1 << 16

// The states of a block, as lsmem shows them.
const (
	stateOnline  = "online"
	stateOffline = "offline"
	stateLeaving = "on->off"
	stateOther   = "?"
)

// memory holds the blocks of memory of a system.
type memory struct {
	blockSize uint64
	blocks    []blocks
	// hasNodes says that the blocks name their NUMA nodes.
	hasNodes bool
	// configurable says that the firmware lists the blocks.
	configurable bool
	// memmap is the value of the parameter memmap_on_memory, or "".
	memmap string
	// split holds the columns that start a new range where they change.
	split []int
}

// blocks is a range of blocks of memory that follow each other.
type blocks struct {
	index, count       uint64
	node               int
	state, zones       string
	removable          bool
	configured, memmap bool
}

// tree reads the files of a system below root.
type tree struct {
	inv  *applet.Invocation
	root string
}

// at returns the path of the file p, which starts with a slash, below root.
func (t *tree) at(p string) string {
	return strings.TrimRight(t.root, "/") + p
}

// read returns the file p without its last newline.
func (t *tree) read(p string) (string, error) {
	f, err := t.inv.Open(t.at(p))
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxFile))
	return strings.TrimSuffix(string(b), "\n"), err
}

// number returns the number at the start of the file p, or 0.
func (t *tree) number(p string) int {
	s, _ := t.read(p)
	var n int
	if _, err := fmt.Sscanf(s, "%d", &n); err != nil {
		return 0
	}
	return n
}

// names returns the names in the folder p.
func (t *tree) names(p string) ([]string, error) {
	fsys, name, err := t.inv.Resolve(t.at(p))
	if err != nil {
		return nil, err
	}
	list, err := fs.ReadDir(fsys, name)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range list {
		names = append(names, e.Name())
	}
	return names, nil
}

// indexes returns the numbers of the blocks in the folder p, in order.
func (t *tree) indexes(p string) ([]uint64, error) {
	names, err := t.names(p)
	if err != nil {
		return nil, err
	}
	var list []uint64
	for _, name := range names {
		digits, ok := strings.CutPrefix(name, "memory")
		if !ok || digits == "" || strings.Trim(digits, "0123456789") != "" {
			continue
		}
		// A number past the range is the largest one, as for strtoul.
		n, _ := strconv.ParseUint(digits, 10, 64)
		list = append(list, n)
	}
	slices.Sort(list)
	return list, nil
}

// readMemory reads the blocks of the system below root, or of the system that
// hail runs on when root is "".
func readMemory(ctx context.Context, inv *applet.Invocation, root string) (*memory, error) {
	t := &tree{inv: inv, root: root}
	if _, err := inv.Stat(t.at(memoryDir)); err != nil {
		if root == "" && runtime.GOOS != "linux" {
			return nil, errNoBlocks()
		}
		return nil, fmt.Errorf("cannot open %s: %w", memoryDir, err)
	}
	size, err := t.read(memoryDir + "/block_size_bytes")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errors.New("This system does not support memory blocks")
	}
	m := &memory{}
	if err == nil {
		m.blockSize, err = parseHex(size)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read memory block size: %w", err)
	}
	dir := memoryDir
	if _, err := inv.Stat(t.at(firmwareDir + "/memory0")); err == nil {
		dir, m.configurable = firmwareDir, true
	}
	list, err := t.indexes(dir)
	switch {
	case err != nil:
		return nil, fmt.Errorf("Failed to read %s: %w", t.at(dir), err)
	case len(list) == 0:
		return nil, fmt.Errorf("Failed to read %s: it has no blocks of memory", t.at(dir))
	}
	for _, i := range list {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		b, err := t.block(m, i)
		if err != nil {
			return nil, err
		}
		m.blocks = append(m.blocks, b)
	}
	switch s, _ := t.read(memmapFile); {
	case strings.HasPrefix(s, "Y"):
		m.memmap = "yes"
	case strings.HasPrefix(s, "N"):
		m.memmap = "no"
	case strings.HasPrefix(s, "force"):
		m.memmap = "force"
	}
	return m, nil
}

// parseHex reads the number in base 16 at the start of s, as strtoul does. It
// is 0 when s starts with none.
func parseHex(s string) (uint64, error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "0x")
	n := len(s) - len(strings.TrimLeft(s, "0123456789abcdefABCDEF"))
	if n == 0 {
		return 0, nil
	}
	v, err := strconv.ParseUint(s[:n], 16, 64)
	if err != nil {
		return 0, syscall.ERANGE
	}
	return v, nil
}

// block reads the block i of m.
func (t *tree) block(m *memory, i uint64) (blocks, error) {
	name := "memory" + strconv.FormatUint(i, 10)
	b := blocks{index: i, count: 1, configured: true, state: stateOffline}
	if m.configurable {
		b.configured = t.number(firmwareDir+"/"+name+"/config") == 1
		b.memmap = t.number(firmwareDir+"/"+name+"/memmap_on_memory") == 1
		if !b.configured {
			// The kernel has no folder for a block that is not configured.
			return b, nil
		}
	}
	dir := memoryDir + "/" + name
	b.removable = t.number(dir+"/removable") == 1
	switch s, _ := t.read(dir + "/state"); s {
	case "online":
		b.state = stateOnline
	case "offline":
	case "going-offline":
		b.state = stateLeaving
	default:
		b.state = stateOther
	}
	names, err := t.names(dir)
	if err != nil {
		return b, fmt.Errorf("Failed to open %s: %w", name, err)
	}
	b.node = -1
	for _, n := range names {
		if digits, ok := strings.CutPrefix(n, "node"); ok {
			if v, err := strconv.Atoi(digits); err == nil && v >= 0 {
				b.node, m.hasNodes = v, true
				break
			}
		}
	}
	zones, _ := t.read(dir + "/valid_zones")
	b.zones = zoneNames(zones)
	return b, nil
}

// zoneUnknown is the name of a zone that lsmem does not know.
const zoneUnknown = "Unknown"

// zones holds the names of the zones that lsmem knows, by their names in lower
// case.
var zones = map[string]string{
	"dma": "DMA", "dma32": "DMA32", "normal": "Normal", "highmem": "Highmem",
	"movable": "Movable", "device": "Device", "none": "None",
}

// zoneNames returns the names of the zones in the text of a file valid_zones.
func zoneNames(s string) string {
	var list []string
	for name := range strings.SplitSeq(s, " ") {
		if name == "" {
			continue
		}
		known, ok := zones[strings.ToLower(name)]
		if !ok {
			known = zoneUnknown
		}
		list = append(list, known)
	}
	return strings.Join(list, "/")
}

// ranges returns the blocks of m, with those that follow each other and have
// the same values in the columns split as one. A range has the values of its
// first block. With all, each block is a range.
func (m *memory) ranges(all bool) []blocks {
	var list []blocks
	for _, b := range m.blocks {
		if n := len(list); n > 0 && !all && list[n-1].index+list[n-1].count == b.index && m.same(&list[n-1], &b) {
			list[n-1].count++
			continue
		}
		list = append(list, b)
	}
	return list
}

// same reports whether a and b have the same values in the columns split.
func (m *memory) same(a, b *blocks) bool {
	for _, id := range m.split {
		switch {
		case id == colState && a.state != b.state,
			id == colRemovable && a.removable != b.removable,
			id == colNode && a.node != b.node,
			// Two zones that lsmem does not know can differ.
			id == colZones && (a.zones != b.zones || strings.Contains(a.zones, zoneUnknown)),
			id == colConfigured && a.configured != b.configured,
			id == colMemmap && a.memmap != b.memmap:
			return false
		}
	}
	return true
}
