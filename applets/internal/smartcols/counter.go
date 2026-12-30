package smartcols

import (
	"errors"
	"fmt"
	"strings"
)

// summary is what a counter makes of the values of its column.
type summary int

const (
	countRows summary = iota
	largest
	smallest
	total
)

// summaries gives the kinds of counters by their names.
var summaries = map[string]summary{"count": countRows, "max": largest, "min": smallest, "sum": total}

// Counter counts the rows that a [Filter] takes, or gives the largest value,
// the smallest value or the sum of the values of a column of them.
type Counter struct {
	Name string
	// Result is the number for the rows so far.
	Result uint64

	summary summary
	// param is the name of the column, and id and kind are what Bind found.
	param string
	id    int
	kind  Kind
	// any is true after the first value.
	any bool
}

// ParseCounter reads the counter spec, which has the form
// NAME[:COLUMN[:FUNCTION]]. As in the reference, a run of colons is one colon.
func ParseCounter(spec string) (*Counter, error) {
	f := strings.FieldsFunc(spec, func(r rune) bool { return r == ':' })
	switch {
	case len(f) == 0:
		return nil, errors.New("counter not properly specified")
	case len(f) > 3:
		return nil, fmt.Errorf("unexpected counter specification: %s", spec)
	}
	c := &Counter{Name: f[0]}
	if len(f) > 1 {
		c.param = f[1]
	}
	if len(f) > 2 {
		var ok bool
		if c.summary, ok = summaries[f[2]]; !ok {
			return nil, fmt.Errorf("unsupported counter type: %s", f[2])
		}
	}
	return c, nil
}

// Count adds a row to the counters of f when f takes the row. cell returns
// the value of a column, as for [Filter.Match]. A row whose values f cannot
// compare does not count.
func (f *Filter) Count(cell func(id int) string) {
	if ok, err := f.Match(cell); !ok || err != nil {
		return
	}
	for _, c := range f.Counters {
		c.add(cell)
	}
}

// add adds a row to c. A value that is missing or no number changes only the
// count of the rows.
func (c *Counter) add(cell func(id int) string) {
	if c.summary == countRows {
		c.Result++
		return
	}
	kind := c.kind
	if kind != Bool && kind != Array && kind != Numbers {
		kind = String
	}
	v, err := parseValue(cell(c.id), kind)
	if err != nil || v.null {
		return
	}
	if v, err = v.to(Number); err != nil {
		return
	}
	switch {
	case c.summary == total:
		c.Result += v.n
	case !c.any, c.summary == largest && v.n > c.Result, c.summary == smallest && v.n < c.Result:
		c.Result = v.n
	}
	c.any = true
}
