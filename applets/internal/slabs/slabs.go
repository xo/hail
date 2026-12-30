// Package slabs reads /proc/slabinfo, the caches of the slab allocator of
// Linux, for the applets slabtop and vmstat.
package slabs

import (
	"errors"
	"fmt"
	"io/fs"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
)

// Cache is one cache of the slab allocator.
type Cache struct {
	Name string
	// Active is the number of the objects in use, among Objects.
	Active, Objects uint32
	// Size is the size of an object in bytes.
	Size uint32
	// PerSlab is the number of objects in a slab, and Pages the number of
	// pages of a slab.
	PerSlab, Pages uint32
	// ActiveSlabs is the number of the slabs in use, among Slabs.
	ActiveSlabs, Slabs uint32
}

// maxName is the longest name of a cache, as in procps-ng.
const maxName = 127

// ErrSystem is the error of a system without /proc/slabinfo.
var ErrSystem = errors.New("only Linux has /proc/slabinfo")

// Read returns the caches of the system of inv, in the order of the file. Only
// root can read them.
func Read(inv *applet.Invocation) ([]Cache, error) {
	procs := inv.Host.Procs
	if procs == nil {
		return nil, ErrSystem
	}
	buf, err := procs.ReadFile(0, "slabinfo")
	if errors.Is(err, errors.ErrUnsupported) || runtime.GOOS != "linux" && errors.Is(err, fs.ErrNotExist) {
		return nil, ErrSystem
	}
	if err != nil {
		return nil, err
	}
	return Parse(string(buf))
}

// Parse returns the caches of the file text. It takes the versions 2.x of the
// file. Another version and a line that is not of its form give ERANGE, as in
// the library of procps-ng, and an empty file gives EINVAL.
func Parse(text string) ([]Cache, error) {
	if text == "" {
		return nil, syscall.EINVAL
	}
	head, text, _ := strings.Cut(text, "\n")
	var major, minor int
	if n, _ := fmt.Sscanf(head, "slabinfo - version: %d.%d", &major, &minor); n != 2 || major != 2 {
		return nil, syscall.ERANGE
	}
	var list []Cache
	for line := range strings.Lines(text) {
		if line[0] == '#' {
			continue
		}
		c, ok := parseLine(line)
		if !ok {
			return nil, syscall.ERANGE
		}
		list = append(list, c)
	}
	return list, nil
}

// parseLine reads the line of one cache:
//
//	NAME ACTIVE OBJECTS SIZE PERSLAB PAGES : tunables N N N : slabdata ACTIVE SLABS N
func parseLine(line string) (Cache, bool) {
	f := strings.Fields(line)
	if len(f) < 15 || len(f[0]) > maxName || f[6] != ":" || f[7] != "tunables" || f[11] != ":" || f[12] != "slabdata" {
		return Cache{}, false
	}
	c := Cache{Name: f[0]}
	for _, n := range []struct {
		to *uint32
		s  string
	}{{&c.Active, f[1]}, {&c.Objects, f[2]}, {&c.Size, f[3]}, {&c.PerSlab, f[4]}, {&c.Pages, f[5]}, {&c.ActiveSlabs, f[13]}, {&c.Slabs, f[14]}} {
		v, err := strconv.ParseUint(n.s, 10, 32)
		if err != nil {
			return Cache{}, false
		}
		*n.to = uint32(v)
	}
	return c, true
}
