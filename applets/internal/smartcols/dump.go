package smartcols

import (
	"bufio"
	"strconv"
	"strings"

	"github.com/xo/hail/internal/ldouble"
)

// Dump writes the tree of the expression of f as JSON, in the way of the
// option --debug-filter of lsfd.
func (f *Filter) Dump(w *bufio.Writer) {
	w.WriteString("{\n")
	if f.root != nil {
		f.dump(w, f.root, 1)
	}
	w.WriteString("\n}\n")
}

// dump writes n and what is below it, with indent levels of blanks. As in
// eval, a loop walks the left operands.
func (f *Filter) dump(w *bufio.Writer, n *node, indent int) {
	pad := func() { w.WriteString(strings.Repeat("   ", indent)) }
	var above []*node
	for ; n.left != nil; n = n.left {
		above = append(above, n)
		pad()
		w.WriteString("\"expr\": {\n")
		indent++
		pad()
		w.WriteString(`"type": "` + dumpNames[n.tok] + "\",\n")
	}
	pad()
	w.WriteString("\"param\": {\n")
	indent++
	pad()
	w.WriteString(f.dumpValue(n) + "\n")
	indent--
	pad()
	w.WriteString("}")
	for i := len(above) - 1; i >= 0; i-- {
		if right := above[i].right; right != nil {
			w.WriteString(",\n")
			f.dump(w, right, indent)
		}
		indent--
		w.WriteByte('\n')
		pad()
		w.WriteByte('}')
	}
}

// dumpNames holds the names of the operators in the tree.
var dumpNames = [...]string{
	tokNot: "NOT", tokAnd: "AND", tokOr: "OR", tokEQ: "EQ", tokNE: "NE", tokLT: "LT", tokLE: "LE", tokGT: "GT", tokGE: "GE", tokMatch: "REG", tokNoMatch: "NREG",
}

// dumpValue returns the column or the value n for the tree.
func (f *Filter) dumpValue(n *node) string {
	switch {
	case n.tok == tokName:
		return `"column": ` + JSONString(f.names[n.column])
	case n.value.kind == Number:
		return `"number": ` + strconv.FormatUint(n.value.n, 10)
	case n.value.kind == Bool:
		return `"bool": ` + strconv.FormatBool(n.value.b)
	case n.value.kind == Float:
		return `"float": ` + ldouble.Format(ldouble.Spec{}, 'g', n.value.f)
	}
	if n.value.s == "" {
		return `"string": null`
	}
	return `"string": ` + JSONString(n.value.s)
}
