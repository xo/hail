package mpstat

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applets/internal/sysstat"
)

// columns names the columns of the use, in the text and in the JSON.
var columns = []struct {
	head, key string
	time      int
	kind      sysstat.Kind
}{
	{"%usr", "usr", sysstat.User, sysstat.Load},
	{"%nice", "nice", sysstat.Nice, sysstat.Load},
	{"%sys", "sys", sysstat.System, sysstat.Load},
	{"%iowait", "iowait", sysstat.IOWait, sysstat.Load},
	{"%irq", "irq", sysstat.IRQ, sysstat.Load},
	{"%soft", "soft", sysstat.SoftIRQ, sysstat.Load},
	{"%steal", "steal", sysstat.Steal, sysstat.Load},
	{"%guest", "guest", sysstat.Guest, sysstat.Load},
	{"%gnice", "gnice", sysstat.GuestNice, sysstat.Load},
	{"%idle", "idle", sysstat.Idle, sysstat.Rest},
}

// view is a report from the sample prev to the sample cur.
type view struct {
	*report
	prev, cur sample
	centis    uint64
	average   bool
	// stale says that the last header does not fit the next rows.
	stale bool
}

// write writes a report. average asks for the averages of all reports.
func (m *report) write(prev, cur sample, average bool) error {
	v := &view{report: m, prev: prev, cur: cur, centis: cur.uptime - min(prev.uptime, cur.uptime), average: average}
	if m.o.JSON {
		if m.written {
			m.out.WriteString(",\n")
		}
		m.written = true
		fmt.Fprintf(m.out, "\t\t\t\t{\n\t\t\t\t\t\"timestamp\": \"%s\"", m.o.Time(m.inv, cur.at, false))
	}
	for _, t := range []struct {
		table table
		write func() error
	}{
		{tableCPU, v.writeCPUs}, {tableNode, v.writeNodes}, {tableSum, v.writeSums},
		{tableIRQ, func() error { return v.writeCounts("individual-interrupts", prev.irqs, cur.irqs) }},
		{tableSoftIRQ, func() error { return v.writeCounts("soft-interrupts", prev.softIRQs, cur.softIRQs) }},
	} {
		if m.o.tables&t.table != 0 {
			if err := t.write(); err != nil {
				return err
			}
		}
	}
	if m.o.JSON {
		m.out.WriteString("\n\t\t\t\t}")
	}
	return nil
}

// repeats reports whether each report has its header.
func (v *view) repeats() bool {
	return v.o.cpus.given || v.o.nodes.given || v.o.tables&(v.o.tables-1) != 0
}

// header writes the names of the columns, where the report needs them.
func (v *view) header(first string, heads ...string) {
	if !v.repeats() && v.written && (v.page == 0 || v.rows < v.page || v.average) && !v.stale {
		return
	}
	v.stale = false
	v.written = true
	v.rows = 0
	fmt.Fprintf(v.out, "\n%-11s %4s", v.label(v.prev), first)
	for _, h := range heads {
		v.out.WriteString(h)
	}
	v.out.WriteString("\n")
}

// label returns the start of a line: the time of the sample s, or the word
// for the averages.
func (v *view) label(s sample) string {
	if v.average {
		return "Average:"
	}
	return v.o.Time(v.inv, s.at, false)
}

// row starts the row of name.
func (v *view) row(name string) {
	v.rows++
	fmt.Fprintf(v.out, "%-11s%s", v.label(v.cur), v.colors.Item(fmt.Sprintf(" %4s", name)))
}

// number writes a number in a column of width characters.
func (v *view) number(n float64, width int, kind sysstat.Kind) {
	v.out.WriteString(v.colors.Number(v.numbers.Swap(fmt.Sprintf(" %*.*f", width-1, v.o.Decimals, n)), n, kind))
}

// array writes the rows of a table of the JSON.
func (v *view) array(key string, rows []string) {
	fmt.Fprintf(v.out, ",\n\t\t\t\t\t\"%s\": [\n", key)
	for i, r := range rows {
		if i > 0 {
			v.out.WriteString(",\n")
		}
		v.out.WriteString("\t\t\t\t\t\t" + r)
	}
	v.out.WriteString("\n\t\t\t\t\t]")
}

// use is a row of the use of a processor or of a node.
type use struct {
	name  string
	place string
	// json holds the place in the JSON.
	json  string
	times sysstat.Times
	total uint64
}

// writeUses writes a table of rows, whose first column is first.
func (v *view) writeUses(first, key, field string, heads []string, rows []use) {
	var array []string
	if !v.o.JSON {
		for _, c := range columns {
			heads = append(heads, fmt.Sprintf(" %7s", c.head))
		}
		v.header(first, heads...)
	}
	for _, r := range rows {
		t := r.times
		t[sysstat.User] = sysstat.Diff(t[sysstat.User], t[sysstat.Guest])
		t[sysstat.Nice] = sysstat.Diff(t[sysstat.Nice], t[sysstat.GuestNice])
		if r.total == 0 {
			// The clock of a processor without work can stand still.
			t, r.total = sysstat.Times{sysstat.Idle: 1}, 1
		}
		if v.o.JSON {
			b := fmt.Appendf(nil, "{\"%s\": \"%s\"%s", field, r.name, r.json)
			for _, c := range columns {
				b = fmt.Appendf(b, ", \"%s\": %.*f", c.key, v.o.Decimals, sysstat.Percent(t[c.time], r.total))
			}
			array = append(array, string(append(b, '}')))
			continue
		}
		v.row(r.name)
		v.out.WriteString(r.place)
		for _, c := range columns {
			v.number(sysstat.Percent(t[c.time], r.total), 8, c.kind)
		}
		v.out.WriteString("\n")
	}
	if v.o.JSON {
		v.array(key, array)
	}
}

// running returns the processors that both samples have, in order. The report
// since the start of the system has one sample.
func (v *view) running() []int {
	var cpus []int
	for cpu := range v.cur.stat.CPUs {
		if _, ok := v.prev.stat.CPUs[cpu]; ok || v.prev.stat.CPUs == nil {
			cpus = append(cpus, cpu)
		}
	}
	slices.Sort(cpus)
	return cpus
}

// uses returns the row of the sum, and the rows of the processors.
func (v *view) uses() (sum use, rows map[int]use) {
	sum.name = "all"
	rows = make(map[int]use)
	if len(v.cur.stat.CPUs) == 0 {
		sum.times, sum.total = v.cur.stat.Total.Since(v.prev.stat.Total)
	}
	for _, cpu := range v.running() {
		u := use{name: strconv.Itoa(cpu)}
		u.times, u.total = v.cur.stat.CPUs[cpu].Since(v.prev.stat.CPUs[cpu])
		sum.times, sum.total = sum.times.Add(u.times), sum.total+u.total
		rows[cpu] = u
	}
	return sum, rows
}

// errNoCPUs is the error of a system that counts only the times of all
// processors together.
var errNoCPUs = fmt.Errorf("the system does not give the times of each processor: %w", errors.ErrUnsupported)

// writeCPUs writes the use of the processors.
func (v *view) writeCPUs() error {
	sum, uses := v.uses()
	var rows []use
	if v.o.cpus.sum || !v.o.cpus.given {
		if v.o.topology {
			sum.place = strings.Repeat(" ", 15)
			sum.json = `, "core": "", "socket": "", "node": ""`
		}
		rows = append(rows, sum)
	}
	if len(v.o.cpus.ids) > 0 && len(uses) == 0 {
		return errNoCPUs
	}
	for _, cpu := range v.running() {
		if !v.o.cpus.ids[cpu] {
			continue
		}
		u := uses[cpu]
		if v.o.topology {
			p, ok := v.places[cpu]
			if !ok {
				p.node = -1
			}
			for _, n := range []int{p.core, p.socket, p.node} {
				u.place += v.colors.Item(fmt.Sprintf(" %4d", n))
			}
			u.json = fmt.Sprintf(", \"core\": \"%d\", \"socket\": \"%d\", \"node\": \"%d\"", p.core, p.socket, p.node)
		}
		rows = append(rows, u)
	}
	var heads []string
	if v.o.topology {
		heads = append(heads, " CORE SOCK NODE")
	}
	v.writeUses("CPU", "cpu-load", "cpu", heads, rows)
	return nil
}

// writeNodes writes the use of the NUMA nodes.
func (v *view) writeNodes() error {
	sum, uses := v.uses()
	var rows []use
	if v.o.nodes.sum || !v.o.nodes.given {
		rows = append(rows, sum)
	}
	nodes := make([]int, 0, len(v.nodes))
	for n := range v.nodes {
		nodes = append(nodes, n)
	}
	slices.Sort(nodes)
	for _, n := range nodes {
		if !v.o.nodes.ids[n] {
			continue
		}
		u := use{name: strconv.Itoa(n)}
		found := false
		for _, cpu := range v.nodes[n] {
			c, ok := uses[cpu]
			found = found || ok
			u.times, u.total = u.times.Add(c.times), u.total+c.total
		}
		if found {
			rows = append(rows, u)
		}
	}
	v.writeUses("NODE", "node-load", "node", nil, rows)
	return nil
}

// writeSums writes the number of interrupts in a second.
func (v *view) writeSums() error {
	type sum struct {
		name string
		rate float64
	}
	var rows []sum
	if v.o.cpus.sum || !v.o.cpus.given {
		if v.cur.stat.Interrupts == 0 {
			return fmt.Errorf("the system does not count its interrupts: %w", errors.ErrUnsupported)
		}
		rows = append(rows, sum{"all", sysstat.Rate(sysstat.Diff(v.cur.stat.Interrupts, v.prev.stat.Interrupts), v.centis)})
	}
	// The reference counts the software interrupts here when it shows
	// them too.
	cur, prev := v.cur.irqs, v.prev.irqs
	if v.o.tables&tableSoftIRQ != 0 {
		cur, prev = v.cur.softIRQs, v.prev.softIRQs
	}
	for _, cpu := range v.running() {
		if v.o.cpus.ids[cpu] {
			rows = append(rows, sum{strconv.Itoa(cpu), sysstat.Rate(cur.since(prev, cpu), v.centis)})
		}
	}
	if !v.o.JSON {
		v.header("CPU", fmt.Sprintf(" %9s", "intr/s"))
		for _, r := range rows {
			v.row(r.name)
			v.number(r.rate, 10, sysstat.Count)
			v.out.WriteString("\n")
		}
		return nil
	}
	var array []string
	for _, r := range rows {
		array = append(array, fmt.Sprintf("{\"cpu\": \"%s\", \"intr\": %.*f}", r.name, v.o.Decimals, r.rate))
	}
	v.array("sum-interrupts", array)
	return nil
}

// writeCounts writes the number of each interrupt in a second.
func (v *view) writeCounts(key string, prev, cur counts) error {
	// width returns the width of the column of name.
	width := func(name string) int { return max(11, len(name)+3) }
	if !v.o.JSON {
		heads := make([]string, len(cur.names))
		for i, name := range cur.names {
			heads[i] = fmt.Sprintf(" %*s", width(name)-1, sysstat.Clean(name)+"/s")
		}
		if len(prev.names) > 0 && !slices.Equal(prev.names, cur.names) {
			// The rows do not fit the last header.
			v.stale = true
		}
		v.header("CPU", heads...)
	}
	var array []string
	for _, cpu := range v.running() {
		if v.o.cpus.given && !v.o.cpus.ids[cpu] {
			continue
		}
		var values []string
		if !v.o.JSON {
			v.row(strconv.Itoa(cpu))
		}
		for _, name := range cur.names {
			rate := sysstat.Rate(sysstat.Diff(cur.cpus[cpu][name], prev.cpus[cpu][name]), v.centis)
			if v.o.JSON {
				values = append(values, fmt.Sprintf("\t\t\t\t\t\t\t{\"name\": %s, \"value\": %.*f}", sysstat.Quote(name), v.o.Decimals, rate))
			} else {
				v.number(rate, width(name), sysstat.Count)
			}
		}
		if v.o.JSON {
			array = append(array, fmt.Sprintf("{\"cpu\": \"%d\", \"intr\": [\n%s\n\t\t\t\t\t\t] }", cpu, strings.Join(values, ",\n")))
		} else {
			v.out.WriteString("\n")
		}
	}
	if v.o.JSON {
		v.array(key, array)
	}
	return nil
}
