package lsmem

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/smartcols"
)

// The columns of lsmem, in the order of --output-all.
const (
	colRange = iota
	colSize
	colState
	colRemovable
	colBlock
	colNode
	colZones
	colConfigured
	colMemmap
)

// columns describes the columns.
var columns = [...]struct {
	name string
	kind smartcols.Kind
	hint int
}{
	colRange:      {name: "RANGE"},
	colSize:       {name: "SIZE", hint: 5},
	colState:      {name: "STATE"},
	colRemovable:  {name: "REMOVABLE", kind: smartcols.Bool},
	colBlock:      {name: "BLOCK"},
	colNode:       {name: "NODE", kind: smartcols.Number},
	colZones:      {name: "ZONES"},
	colConfigured: {name: "CONFIGURED"},
	colMemmap:     {name: "MEMMAP-ON-MEMORY"},
}

// columnID returns the number of the column name, in any case, or -1.
func columnID(name string) int {
	for i := range columns {
		if strings.EqualFold(columns[i].name, name) {
			return i
		}
	}
	return -1
}

// columnNames returns the names of the columns, for the help.
func columnNames() string {
	var list []string
	for i := range columns {
		list = append(list, columns[i].name)
	}
	return strings.Join(list, ", ")
}

// errNoColumns is the error of a list that lsmem cannot read. util-linux has
// no message for it.
var errNoColumns = errors.New("no columns")

// parse reads a list of columns. count is the number of columns that lsmem
// shows before those of the list.
func parse(list string, count int) ([]int, error) {
	ids, unknown, ok := smartcols.ParseList(list, 2*len(columns)-count, columnID)
	switch {
	case unknown != "":
		return nil, fmt.Errorf("unknown column: %s", unknown)
	case !ok:
		return nil, errNoColumns
	}
	return ids, nil
}

// choose returns the columns to show of m, and sets the columns of m that
// start a range.
func (o *options) choose(m *memory, env applet.Environ) ([]int, error) {
	cols := []int{colRange, colSize, colState, colRemovable, colBlock}
	if o.outputAll {
		cols = append(cols, colNode, colZones, colConfigured, colMemmap)
	}
	list, ok := o.output, o.hasOutput
	if !ok {
		list, ok = env.Lookup("LSMEM_COLUMNS")
	}
	if ok {
		more, add := strings.CutPrefix(list, "+")
		if !add {
			cols = nil
		}
		ids, err := parse(more, len(cols))
		if err != nil {
			return nil, err
		}
		cols = append(cols, ids...)
	}
	m.split = cols
	if o.hasSplit {
		m.split = nil
		if !strings.EqualFold(o.split, "none") {
			ids, err := parse(strings.TrimPrefix(o.split, "+"), 0)
			if err != nil {
				return nil, err
			}
			m.split = ids
		}
	}
	// Only a machine that can add memory has the last two columns.
	return slices.DeleteFunc(slices.Clone(cols), func(id int) bool {
		return !m.configurable && (id == colConfigured || id == colMemmap)
	}), nil
}

// yes returns the text of b.
func yes(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// value returns the value of the column id for the range b of m.
func (o *options) value(m *memory, b *blocks, id int) string {
	switch id {
	case colRange:
		start := b.index * m.blockSize
		return fmt.Sprintf("0x%016x-0x%016x", start, start+b.count*m.blockSize-1)
	case colSize:
		if o.bytes {
			return strconv.FormatUint(b.count*m.blockSize, 10)
		}
		return o.numbers.Swap(smartcols.Size(b.count * m.blockSize))
	case colState:
		return b.state
	case colRemovable:
		if b.state == stateOnline {
			return yes(b.removable)
		}
	case colBlock:
		if b.count == 1 {
			return strconv.FormatInt(int64(b.index), 10)
		}
		return fmt.Sprintf("%d-%d", int64(b.index), int64(b.index+b.count-1))
	case colNode:
		if m.hasNodes {
			return strconv.Itoa(b.node)
		}
	case colZones:
		return b.zones
	case colConfigured:
		return yes(b.configured)
	case colMemmap:
		return yes(b.memmap)
	}
	return ""
}
