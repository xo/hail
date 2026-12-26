package mpstat

import (
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sysstat"
)

// counts holds the counters of /proc/interrupts or of /proc/softirqs.
type counts struct {
	names []string
	// cpus holds the counters of each processor by the name.
	cpus map[int]map[string]uint64
}

// readCounts reads the file name of /proc. Its first line names the
// processors of the columns, and each other line starts with the name of an
// interrupt.
func readCounts(inv *applet.Invocation, name string) (counts, error) {
	c := counts{cpus: make(map[int]map[string]uint64)}
	b, err := sysstat.Proc(inv, name)
	if err != nil {
		return c, err
	}
	var columns []int
	for line := range strings.Lines(string(b)) {
		if columns == nil {
			for _, f := range strings.Fields(line) {
				n, err := strconv.ParseUint(strings.TrimPrefix(f, "CPU"), 10, 16)
				if err != nil {
					continue
				}
				columns = append(columns, int(n))
				c.cpus[int(n)] = make(map[string]uint64)
			}
			continue
		}
		irq, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		irq = strings.TrimSpace(irq)
		c.names = append(c.names, irq)
		for i, f := range strings.Fields(rest) {
			n, err := strconv.ParseUint(f, 10, 64)
			if err != nil || i >= len(columns) {
				break
			}
			c.cpus[columns[i]][irq] = n
		}
	}
	return c, nil
}

// since returns the number of all interrupts of the processor cpu from prev
// to c.
func (c counts) since(prev counts, cpu int) uint64 {
	sum := uint64(0)
	for _, name := range c.names {
		sum += sysstat.Diff(c.cpus[cpu][name], prev.cpus[cpu][name])
	}
	return sum
}
