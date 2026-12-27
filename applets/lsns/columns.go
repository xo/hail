package lsns

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/xo/hail/applets/internal/smartcols"
)

// The columns of lsns, in the order of --output-all.
const (
	colNS = iota
	colType
	colPath
	colProcs
	colPID
	colPPID
	colCommand
	colUID
	colUser
	colNetID
	colMounts
	colParent
	colOwner
)

// columns describes the columns.
var columns = [...]struct {
	smartcols.Column
	help string
}{
	colNS:      {smartcols.Column{Name: "NS", Kind: smartcols.Number, Right: true, Hint: 10}, "the number of the namespace, which is that of its inode"},
	colType:    {smartcols.Column{Name: "TYPE", Hint: 5}, "the kind of the namespace"},
	colPath:    {smartcols.Column{Name: "PATH"}, "a path that names the namespace"},
	colProcs:   {smartcols.Column{Name: "NPROCS", Kind: smartcols.Number, Right: true, Hint: 5}, "how many processes are in the namespace"},
	colPID:     {smartcols.Column{Name: "PID", Kind: smartcols.Number, Right: true, Hint: 5}, "the process with the lowest number"},
	colPPID:    {smartcols.Column{Name: "PPID", Kind: smartcols.Number, Right: true, Hint: 5}, "the parent of that process"},
	colCommand: {smartcols.Column{Name: "COMMAND", Cut: true}, "the command line of that process"},
	colUID:     {smartcols.Column{Name: "UID", Kind: smartcols.Number, Right: true}, "the number of the user of that process"},
	colUser:    {smartcols.Column{Name: "USER"}, "the name of the user of that process"},
	colNetID:   {smartcols.Column{Name: "NETNSID", Right: true}, "the number that this namespace of the network gives to the other one"},
	colMounts:  {smartcols.Column{Name: "NSFS", Split: true}, "the mounts that keep the namespace"},
	colParent:  {smartcols.Column{Name: "PNS", Kind: smartcols.Number, Right: true, Hint: 10}, "the number of the namespace above it"},
	colOwner:   {smartcols.Column{Name: "ONS", Kind: smartcols.Number, Right: true, Hint: 10}, "the number of the user namespace that owns it"},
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
// for a filter.
func findColumn(name string) (int, smartcols.Kind, bool) {
	id := columnID(name)
	if id < 0 {
		return 0, smartcols.String, false
	}
	return id, columns[id].Kind, true
}

// errReported is the error of a run that wrote its message already, or that
// has none, such as one with a list of columns that lsns cannot read.
var errReported = errors.New("reported")

// columns returns the columns to show.
func (o *options) columns() ([]int, error) {
	var cols []int
	switch {
	case o.outputAll:
		for i := range columns {
			cols = append(cols, i)
		}
	case o.hasID:
		cols = []int{colPID, colPPID, colUser, colCommand}
	default:
		cols = []int{colNS, colType, colProcs, colPID, colUser}
		if o.hasKinds && o.kinds[netKind] {
			cols = append(cols, colNetID, colMounts)
		}
		cols = append(cols, colCommand)
	}
	if !o.hasOutput {
		return cols, nil
	}
	list, add := strings.CutPrefix(o.output, "+")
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

// value returns the value of the column id for the namespace n. p is the
// process of the line, or nil for a namespace without one.
func (o *options) value(s *system, n *namespace, p *process, id int) string {
	switch id {
	case colNS:
		return strconv.FormatUint(n.id, 10)
	case colType:
		return kinds[n.kind]
	case colProcs:
		return strconv.Itoa(len(n.procs))
	case colNetID:
		switch {
		case n.kind != netKind || !n.described:
			return ""
		case n.netID < 0:
			return "unassigned"
		}
		return strconv.Itoa(int(n.netID))
	case colMounts:
		if o.oneLine() {
			return strings.Join(n.mounts, ",")
		}
		return strings.Join(n.mounts, "\n")
	case colParent:
		return strconv.FormatUint(n.parent, 10)
	case colOwner:
		return strconv.FormatUint(n.owner, 10)
	case colUID:
		return strconv.Itoa(n.user(p))
	case colUser:
		return s.userName(n.user(p))
	}
	if p == nil {
		return ""
	}
	switch id {
	case colPath:
		return nsPath(p.pid, n.kind)
	case colPID:
		return strconv.Itoa(p.pid)
	case colPPID:
		return strconv.Itoa(p.ppid)
	}
	return s.command(p)
}
