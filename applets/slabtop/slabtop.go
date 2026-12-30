// Package slabtop is the applet slabtop, which follows slabtop of procps-ng
// (D47, D51). It shows the caches of the slab allocator of the kernel from
// /proc/slabinfo, through the part Procs of the host.
package slabtop

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xo/ox"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/num"
	"github.com/xo/hail/applets/internal/slabs"
	"github.com/xo/hail/internal/numeric"
)

// Slabtop is the applet slabtop.
var Slabtop = &applet.Command{Name: "slabtop", Run: run}

// The default options.
const (
	defaultDelay = 3 * time.Second
	defaultSort  = 'o'
)

// The size of a terminal that says none.
const (
	defaultRows = 24
	defaultCols = 80
)

// viewer holds the options and the state of one run of slabtop.
type viewer struct {
	inv   *applet.Invocation
	out   *bufio.Writer
	delay time.Duration
	sort  byte
	once  bool
	human bool
	// numbers gives the decimal sign.
	numbers numeric.Locale

	rows, cols int
	sess       *applet.Session
	// keys holds the keys of the last read that slabtop did not take yet.
	keys []byte
}

// run runs slabtop.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	v := &viewer{inv: inv, out: bufio.NewWriter(inv.Stdout), delay: defaultDelay, sort: defaultSort, numbers: inv.Numbers(), rows: defaultRows, cols: defaultCols}
	delayed := false
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:        "show the caches of the slab allocator of the kernel",
		HelpShort:    "h",
		VersionShort: "V",
		Flags: ox.Flags().
			Var("delay", "wait N seconds between two screens, 3 by default", ox.HookT, ox.Short("d"), ox.Spec("N"), ox.Default(func(_ *ox.Context, s string) error {
				n, err := strconv.ParseInt(strings.TrimLeft(s, " \t\n\v\f\r"), 10, 64)
				switch {
				case err != nil && !errors.Is(err, strconv.ErrRange):
					inv.Errorf("illegal delay: '%s'", s)
					return &applet.Stop{Status: 1}
				case n < 1:
					inv.Errorf("delay must be positive integer")
					return &applet.Stop{Status: 1}
				}
				v.delay = time.Duration(min(n, math.MaxInt32)) * time.Second
				delayed = true
				return nil
			})).
			Bool("once", "show the caches once, and exit", ox.Bind(&v.once), ox.Short("o")).
			Bool("human", "show each size in a unit that fits it", ox.Bind(&v.human)).
			Var("sort", "sort by the column C: a, b, c, l, n, o, p, s, u or v", ox.HookT, ox.Short("s"), ox.Spec("C"), ox.Default(func(_ *ox.Context, s string) error {
				v.sort = defaultSort
				if s != "" {
					v.sort = sortKey(s[0])
				}
				return nil
			})),
	})
	switch {
	case !ok:
		return res
	case len(ops) > 0:
		return inv.Usage(1, "")
	case delayed && v.once:
		inv.Errorf("Cannot combine -d and -o options")
		return applet.Exit(1)
	}
	list, err := slabs.Read(inv)
	if err != nil {
		inv.Errorf("Unable to create slabinfo structure: %s", applet.ErrorText(err))
		return applet.Exit(1)
	}
	if v.once || !inv.IsTerminal(1) {
		// The screen is only for a terminal.
		for _, line := range v.lines(list) {
			v.out.WriteString(line + "\n")
		}
		if err := v.out.Flush(); err != nil {
			return inv.WriteError(err)
		}
		return applet.Exit(0)
	}
	return v.loop(ctx, list)
}

// The sequences of the terminal.
const (
	enterScreen = "\x1b[?1049h"
	leaveScreen = "\x1b[?1049l"
	clearScreen = "\x1b[H\x1b[2J"
	reverse     = "\x1b[7m"
	plain       = "\x1b[m"
)

// headLines is the number of lines before the caches: the counts, an empty
// line and the names of the columns. The names are the last of them.
const headLines = 7

// loop shows the caches on the terminal until a key ends it. list is what the
// first screen shows.
func (v *viewer) loop(ctx context.Context, list []slabs.Cache) applet.Result {
	inv := v.inv
	if ws, err := inv.TerminalSize(1); err == nil {
		v.resize(ws)
	}
	v.out.WriteString(enterScreen)
	defer func() {
		v.out.WriteString(leaveScreen)
		_ = v.out.Flush()
	}()
	if sess, err := inv.OpenSession(inv.Stdin, inv.Stdout); err == nil {
		v.sess = sess
		defer sess.Close()
		if inv.IsTerminal(0) {
			_ = sess.SetMode(applet.Mode{Signals: true, Newline: true, Flow: true})
		}
	}
	for {
		v.frame(list)
		if err := v.out.Flush(); err != nil {
			return inv.WriteError(err)
		}
		key, ok, err := v.wait(ctx)
		switch {
		case ctx.Err() != nil || err != nil:
			return applet.Canceled(ctx)
		case ok && (key == 0 || key == 'q' || key == 'Q'):
			return applet.Exit(0)
		case ok:
			// As in the reference, another key sorts by the default column.
			v.sort = sortKey(key)
		}
		if list, err = slabs.Read(inv); err != nil {
			inv.Errorf("Unable to get slabinfo node data: %s", applet.ErrorText(err))
			return applet.Exit(1)
		}
	}
}

// resize takes the size of the window for the next frame.
func (v *viewer) resize(ws applet.WinSize) {
	if ws.Rows > 0 && ws.Cols > 0 {
		v.rows, v.cols = int(ws.Rows), int(ws.Cols)
	}
}

// frame draws one screen. A line that is wider than the terminal is cut. As in
// the reference, the last row stays empty.
func (v *viewer) frame(list []slabs.Cache) {
	v.out.WriteString(clearScreen)
	for i, line := range v.lines(list) {
		if i >= v.rows-1 {
			break
		}
		line = cut(line, v.cols)
		if i == headLines-1 {
			line = reverse + line + plain
		}
		v.out.WriteString(line + "\r\n")
	}
}

// cut returns the first n characters of s.
func cut(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

// wait waits for the time between two screens. A key ends it early, and wait
// returns the key with ok true. The key 0 is the end of the keys.
func (v *viewer) wait(ctx context.Context) (key byte, ok bool, err error) {
	if v.sess == nil {
		return 0, false, v.inv.Sleep(ctx, v.delay)
	}
	if len(v.keys) > 0 {
		key, v.keys = v.keys[0], v.keys[1:]
		return key, true, nil
	}
	// The bound holds even when the session gives events without end.
	for range 1 << 20 {
		ev, err := v.sess.Next(ctx, v.delay)
		if err != nil {
			return 0, false, err
		}
		switch ev.Kind {
		case applet.EventTimeout:
			return 0, false, nil
		case applet.EventInput:
			if len(ev.Input) == 0 || ev.Input[0] == '\x1b' {
				// The keys with an escape, such as an arrow, do nothing.
				continue
			}
			v.keys = append(v.keys[:0], ev.Input[1:]...)
			return ev.Input[0], true, nil
		case applet.EventHangup:
			return 0, true, nil
		case applet.EventResize:
			v.resize(ev.Size)
			return 0, false, nil
		case applet.EventStop:
			v.out.WriteString(leaveScreen)
			if err := v.out.Flush(); err != nil {
				return 0, false, err
			}
		case applet.EventResume:
			v.out.WriteString(enterScreen)
			return 0, false, nil
		}
	}
	return 0, true, nil
}

// sorts holds the value of each column that sorts the caches, with the
// largest first. The name sorts from a to z.
var sorts = map[byte]func(c *slabs.Cache) uint64{
	'a': func(c *slabs.Cache) uint64 { return uint64(c.Active) },
	'b': func(c *slabs.Cache) uint64 { return uint64(c.PerSlab) },
	'c': size,
	'l': func(c *slabs.Cache) uint64 { return uint64(c.Slabs) },
	'n': nil,
	'o': func(c *slabs.Cache) uint64 { return uint64(c.Objects) },
	'p': func(c *slabs.Cache) uint64 { return uint64(c.Pages) },
	's': func(c *slabs.Cache) uint64 { return uint64(c.Size) },
	'u': use,
	'v': func(c *slabs.Cache) uint64 { return uint64(c.ActiveSlabs) },
}

// sortKey returns the key of sorts for the key b in any case, or the default
// one.
func sortKey(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		b += 'a' - 'A'
	}
	if _, ok := sorts[b]; ok {
		return b
	}
	return defaultSort
}

// pageSize is the size of a page of memory in bytes. A test sets it.
var pageSize = os.Getpagesize()

// size returns the size of the slabs of c in KiB.
func size(c *slabs.Cache) uint64 {
	return uint64(c.Slabs) * uint64(c.Pages) * uint64(pageSize) / 1024
}

// use returns how much of the objects of c is in use, in percent.
func use(c *slabs.Cache) uint64 {
	if c.Objects == 0 {
		return 0
	}
	return 100 * uint64(c.Active) / uint64(c.Objects)
}

// total holds a count of all caches: what is in use, and all.
type total struct{ active, all float64 }

// add adds the counts of one cache.
func (t *total) add(active, all float64) {
	t.active += active
	t.all += all
}

// percent returns how much of t is in use.
func (t *total) percent() float64 {
	if t.all == 0 {
		return 0
	}
	return 100 * t.active / t.all
}

// lines returns the counts of all caches, the names of the columns, and a line
// for each cache.
func (v *viewer) lines(list []slabs.Cache) []string {
	list = slices.Clone(list)
	slices.SortStableFunc(list, func(a, b slabs.Cache) int {
		value := sorts[v.sort]
		if value == nil {
			return strings.Compare(a.Name, b.Name)
		}
		switch x, y := value(&a), value(&b); {
		case x > y:
			return -1
		case x < y:
			return 1
		}
		return 0
	})
	var objects, all, caches, bytes total
	least, most := uint32(math.MaxUint32), uint32(0)
	for _, c := range list {
		objects.add(float64(c.Active), float64(c.Objects))
		all.add(float64(c.ActiveSlabs), float64(c.Slabs))
		used := 0.0
		if c.Objects > 0 {
			used = 1
		}
		caches.add(used, 1)
		bytes.add(float64(c.Active)*float64(c.Size), float64(c.Objects)*float64(c.Size))
		least, most = min(least, c.Size), max(most, c.Size)
	}
	if len(list) == 0 {
		least = 0
	}
	average := 0.0
	if objects.all > 0 {
		average = math.Floor(bytes.all / objects.all)
	}
	count := func(name string, t total, text func(float64) string) string {
		return fmt.Sprintf(" %-35s: %s / %s (%s%%)", name, text(t.active), text(t.all), v.numbers.Fixed(t.percent(), 1))
	}
	whole := func(n float64) string { return strconv.FormatFloat(n, 'f', 0, 64) }
	kib := func(n float64) string {
		if v.human {
			return v.numbers.Swap(num.Human(uint64(n)>>10<<10, false))
		}
		return whole(math.Floor(n / 1024))
	}
	lines := []string{
		count("Active / Total Objects (% used)", objects, whole),
		count("Active / Total Slabs (% used)", all, whole),
		count("Active / Total Caches (% used)", caches, whole),
		count("Active / Total Size (% used)", bytes, kib),
		fmt.Sprintf(" %-35s: %sK / %sK / %sK", "Minimum / Average / Maximum Object",
			v.numbers.Fixed(float64(least)/1024, 2), v.numbers.Fixed(average/1024, 2), v.numbers.Fixed(float64(most)/1024, 2)),
		"",
		"    OBJS   ACTIVE  USE OBJ SIZE  SLABS OBJ/SLAB CACHE SIZE NAME                 ",
	}
	for i := range list {
		c := &list[i]
		sum := strconv.FormatUint(size(c), 10)
		if v.human {
			sum = v.numbers.Swap(num.Human(size(c)*1024, false))
		}
		lines = append(lines, fmt.Sprintf("%8d %8d %3d%% %7sK %6d %8d %10s %-23s",
			c.Objects, c.Active, use(c), v.numbers.Fixed(float64(c.Size)/1024, 2), c.Slabs, c.PerSlab, sum, clean(c.Name)))
	}
	return lines
}

// clean returns the name s with ? for each byte that a terminal could act on.
// The kernel gives the names, and a module can choose one.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r >= 0x7f && r < 0xa0 || r == utf8.RuneError {
			return '?'
		}
		return r
	}, s)
}
