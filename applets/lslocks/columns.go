package lslocks

import (
	"errors"
	"fmt"
	"strings"

	"github.com/xo/hail/applets/internal/smartcols"
)

// The columns of lslocks, in the order of --output-all.
const (
	colCommand = iota
	colPID
	colType
	colSize
	colInode
	colDevice
	colMode
	colMandatory
	colStart
	colEnd
	colPath
	colBlocker
	colHolders
)

// columns describes the columns.
var columns = [...]struct {
	smartcols.Column
	help string
}{
	colCommand:   {smartcols.Column{Name: "COMMAND", Hint: 15}, "the name of the process that holds the lock"},
	colPID:       {smartcols.Column{Name: "PID", Kind: smartcols.Number, Right: true, Hint: 5}, "the number of that process"},
	colType:      {smartcols.Column{Name: "TYPE", Right: true, Hint: 5}, "the kind of the lock"},
	colSize:      {smartcols.Column{Name: "SIZE", Right: true, Hint: 4}, "the size of the file, which is a number with --bytes"},
	colInode:     {smartcols.Column{Name: "INODE", Kind: smartcols.Number, Right: true, Hint: 5}, "the number of the inode of the file"},
	colDevice:    {smartcols.Column{Name: "MAJ:MIN", Hint: 6}, "the numbers of the device of the file"},
	colMode:      {smartcols.Column{Name: "MODE", Hint: 5}, "what the lock is for: READ or WRITE, with a star when it waits"},
	colMandatory: {smartcols.Column{Name: "M", Kind: smartcols.Bool, Right: true, Hint: 1}, "whether the kernel enforces the lock: 0 or 1"},
	colStart:     {smartcols.Column{Name: "START", Kind: smartcols.Number, Right: true, Hint: 10}, "the first byte that the lock covers"},
	colEnd:       {smartcols.Column{Name: "END", Kind: smartcols.Number, Right: true, Hint: 10}, "the last byte that the lock covers, or 0 for the end of the file"},
	colPath:      {smartcols.Column{Name: "PATH", Cut: true}, "the path of the file"},
	colBlocker:   {smartcols.Column{Name: "BLOCKER", Kind: smartcols.Number, Right: true}, "the process whose lock this one waits for"},
	colHolders:   {smartcols.Column{Name: "HOLDERS", Kind: smartcols.Array, Split: true}, "every process that has the lock, as PID,COMMAND,DESCRIPTOR"},
}

// columnID returns the number of the column name, in any case, or -1.
func columnID(name string) int {
	for i := range columns {
		if strings.EqualFold(columns[i].Name, name) {
			return i
		}
	}
	return -1
}

// findColumn returns the number of the column name and the type of its values
// for a filter. A filter sees a size as a number of bytes.
func findColumn(name string) (int, smartcols.Kind, bool) {
	id := columnID(name)
	switch {
	case id < 0:
		return 0, smartcols.String, false
	case id == colSize:
		return id, smartcols.Number, true
	case id == colHolders:
		// A filter sees every line of the holders as one string.
		return id, smartcols.String, true
	}
	return id, columns[id].Kind, true
}

// errReported is the error of a run that wrote its message already, or that
// has none, as for an empty list of columns.
var errReported = errors.New("reported")

// columns returns the columns to show. env is LSLOCKS_COLUMNS, when set is
// true.
func (o *options) columns(env string, set bool) ([]int, error) {
	cols := []int{colCommand, colPID, colType, colSize, colMode, colMandatory, colStart, colEnd, colPath}
	if o.outputAll {
		cols = nil
		for i := range columns {
			cols = append(cols, i)
		}
	}
	list := o.output
	switch {
	case o.hasOutput:
	case set:
		list = env
	default:
		return cols, nil
	}
	list, add := strings.CutPrefix(list, "+")
	if !add {
		cols = nil
	}
	ids, unknown, ok := smartcols.ParseList(list, 2*len(columns)-len(cols), columnID)
	switch {
	case unknown != "":
		return nil, fmt.Errorf("unknown column: %s", unknown)
	case !ok:
		return nil, errReported
	}
	return append(cols, ids...), nil
}
