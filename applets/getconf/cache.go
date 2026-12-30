package getconf

import (
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// cacheDir is the folder of Linux that describes the caches of the first
// processor.
const cacheDir = "/sys/devices/system/cpu/cpu0/cache/index"

// maxCaches bounds the caches that cache reads.
const maxCaches = 16

// The ends of the names of the variables of a cache.
const (
	cacheSize  = "_SIZE"
	cacheWays  = "_ASSOC"
	cacheLine  = "_LINESIZE"
	cacheLevel = "LEVEL"
)

// cache returns a variable about a cache, such as LEVEL1_DCACHE_LINESIZE.
func (g *getter) cache(name string) (string, error) {
	if g.caches == nil {
		g.caches = make(map[string]uint64)
		g.findCaches()
	}
	n := g.caches[name]
	if n == 0 {
		return "", errUndefined
	}
	return number(n), nil
}

// findCaches fills g.caches from the files of Linux, or from the part CPUs of
// the host when there are none.
func (g *getter) findCaches() {
	found := false
	for i := range maxCaches {
		dir := cacheDir + strconv.Itoa(i) + "/"
		text := func(name string) string {
			b, err := g.read(dir+name, 256)
			if err != nil {
				return ""
			}
			return strings.TrimSpace(string(b))
		}
		level, err := strconv.Atoi(text("level"))
		if err != nil {
			break
		}
		found = true
		c := applet.CPUCache{Level: level, Type: text("type")}
		size := text("size")
		if kib, ok := strings.CutSuffix(size, "K"); ok {
			n, _ := strconv.ParseUint(kib, 10, 40)
			c.Size = n << 10
		}
		c.Ways, _ = strconv.ParseUint(text("ways_of_associativity"), 10, 32)
		c.Line, _ = strconv.ParseUint(text("coherency_line_size"), 10, 32)
		g.addCache(c)
	}
	if found || g.inv.Host.CPUs == nil {
		return
	}
	info, err := g.inv.Host.CPUs.CPUInfo()
	if err != nil {
		return
	}
	for _, c := range info.Caches {
		g.addCache(c)
	}
}

// addCache puts the values of the cache c into g.caches.
func (g *getter) addCache(c applet.CPUCache) {
	kind := "_CACHE"
	if c.Level == 1 {
		switch c.Type {
		case "Data":
			kind = "_DCACHE"
		case "Instruction":
			kind = "_ICACHE"
		}
	}
	name := cacheLevel + strconv.Itoa(c.Level) + kind
	if g.caches[name+cacheSize] != 0 {
		return
	}
	g.caches[name+cacheSize], g.caches[name+cacheWays], g.caches[name+cacheLine] = c.Size, c.Ways, c.Line
}
