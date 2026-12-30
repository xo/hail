package smartcols

import (
	"cmp"
	"errors"
	"math/big"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/internal/ldouble"
	"github.com/xo/hail/regex"
)

// Filter is an expression that chooses rows, in the language of
// scols-filter(5). Its counters see the rows that it chooses.
type Filter struct {
	Counters []*Counter

	root *node
	// names holds the name of each column in the expression, in its order,
	// also when a name comes again. ids and kinds hold what Bind found.
	names []string
	ids   []int
	kinds []Kind
}

// node is a value, a column or an operator of a filter.
type node struct {
	tok token
	// left is also the operand of !.
	left, right *node
	value       value
	// column is the index of the name of a column.
	column int
	re     *regex.Regexp
}

// value is a value of a filter. A missing value has null set.
type value struct {
	kind Kind
	null bool
	b    bool
	n    uint64
	// f is a float, and nil stands for one that is not a number.
	f *big.Float
	s string
}

// Bind gives each name in the filter, and in its counters, its column. find
// returns the number of the column of a name and its type, or false. Bind
// writes a message with report for each name that names no column, and returns
// false when there is one.
func (f *Filter) Bind(find func(name string) (id int, kind Kind, ok bool), report func(format string, args ...any)) bool {
	found := true
	bind := func(name string) (int, Kind) {
		id, kind, ok := find(name)
		if !ok {
			report("unknown column: %s", name)
			found = false
		}
		return id, kind
	}
	f.ids, f.kinds = make([]int, len(f.names)), make([]Kind, len(f.names))
	for i, name := range f.names {
		f.ids[i], f.kinds[i] = bind(name)
	}
	for _, c := range f.Counters {
		if c.param != "" {
			c.id, c.kind = bind(c.param)
		}
	}
	if !found {
		report("failed to initialize filter")
	}
	return found
}

// Match reports whether the filter takes a row. cell returns the value of a
// column of the row, as it is without a unit and without an escape. An empty
// string is a missing value, and of a value of the types [Array] and [Numbers]
// only the first line counts. Match asks only for the columns that it needs. Its
// error is EINVAL or ERANGE, for a value that is no number where the filter
// needs one.
func (f *Filter) Match(cell func(id int) string) (bool, error) {
	if f.root == nil {
		return true, nil
	}
	v, err := f.eval(f.root, cell)
	if err != nil {
		return false, err
	}
	return v.truth(), nil
}

// eval returns the value of n. The left operands of a long expression are
// deep in the tree, so eval walks them in a loop. A program of TinyGo has a
// stack of a fixed size.
func (f *Filter) eval(n *node, cell func(int) string) (value, error) {
	var above []*node
	for n.left != nil {
		above = append(above, n)
		n = n.left
	}
	v, err := f.leaf(n, cell)
	for i := len(above) - 1; i >= 0 && err == nil; i-- {
		v, err = f.apply(above[i], v, cell)
	}
	return v, err
}

// leaf returns the value of n, which has no left operand.
func (f *Filter) leaf(n *node, cell func(int) string) (value, error) {
	if n.tok == tokName {
		return parseValue(cell(f.ids[n.column]), f.kinds[n.column])
	}
	return n.value, nil
}

// apply returns the value of the operator n, whose left operand is l.
func (f *Filter) apply(n *node, l value, cell func(int) string) (value, error) {
	res := value{kind: Bool}
	switch n.tok {
	case tokNot:
		res.b = !l.truth()
		return res, nil
	case tokAnd, tokOr:
		if l.truth() == (n.tok == tokOr) {
			res.b = l.truth()
			return res, nil
		}
		r, err := f.eval(n.right, cell)
		res.b = r.truth()
		return res, err
	case tokMatch, tokNoMatch:
		// Only a column becomes a string for an expression.
		if l.kind != String && n.left.tok != tokName {
			return res, syscall.EINVAL
		}
		s, err := l.to(String)
		if err != nil {
			return res, err
		}
		ok, err := n.re.Match(s.s)
		res.b = ok == (n.tok == tokMatch)
		return res, err
	}
	r, err := f.eval(n.right, cell)
	if err != nil {
		return res, err
	}
	res.b, err = compare(n.tok, l, r, commonKind(n, l, r))
	return res, err
}

// commonKind returns the type in which n compares l and r: that of the value
// when only the other one is a column, and else that of the left one. A number
// and a float are floats.
func commonKind(n *node, l, r value) Kind {
	kind, other := l.kind, r.kind
	if n.left.tok == tokName && n.right.tok != tokName {
		kind, other = other, kind
	}
	if kind == Number && other == Float {
		return Float
	}
	return kind
}

// compare compares l and r as values of the type kind.
func compare(op token, l, r value, kind Kind) (bool, error) {
	l, err := l.to(kind)
	if err != nil {
		return false, err
	}
	if r, err = r.to(kind); err != nil {
		return false, err
	}
	n := 0
	switch {
	case kind == String:
		// A missing string is before an empty one.
		if n = strings.Compare(l.s, r.s); l.null || r.null {
			n = pick(r.null) - pick(l.null)
		}
	case l.null || r.null:
		return false, nil
	case kind == Number:
		n = cmp.Compare(l.n, r.n)
	case kind == Bool:
		n = pick(l.b) - pick(r.b)
	case l.f == nil || r.f == nil:
		return op == tokNE, nil
	default:
		n = l.f.Cmp(r.f)
	}
	switch op {
	case tokEQ:
		return n == 0, nil
	case tokNE:
		return n != 0, nil
	case tokLT:
		return n < 0, nil
	case tokLE:
		return n <= 0, nil
	case tokGT:
		return n > 0, nil
	default:
		return n >= 0, nil
	}
}

// parseValue reads s, the value of a column of the type kind.
func parseValue(s string, kind Kind) (value, error) {
	if kind == Array || kind == Numbers {
		s, _, _ = strings.Cut(s, "\n")
		kind = String
	}
	return value{kind: String, null: s == "", s: strings.Trim(s, blanks)}.to(kind)
}

// truth reports whether v is true: a string that is not empty, and a number
// that is not 0.
func (v value) truth() bool {
	switch {
	case v.null:
		return false
	case v.kind == String:
		return v.s != ""
	case v.kind == Number:
		return v.n != 0
	case v.kind == Bool:
		return v.b
	}
	return v.f == nil || v.f.Sign() != 0
}

// to returns v as a value of the type kind. A missing string stays missing,
// and any other missing value becomes a 0 of the new type.
func (v value) to(kind Kind) (value, error) {
	if v.kind == kind {
		return v, nil
	}
	to := value{kind: kind, null: v.null && v.kind == String}
	if to.null {
		return to, nil
	}
	switch kind {
	case String:
		to.s = v.text()
	case Number:
		if v.kind == Bool {
			to.n = uint64(pick(v.b))
			break
		}
		var err error
		if to.n, err = parseNumber(v.s); err != nil {
			return to, err
		}
	case Bool:
		switch v.kind {
		case String:
			to.b = parseBool(v.s)
		case Number:
			to.b = v.n > 0
		default:
			to.b = v.f != nil && v.f.Sign() > 0
		}
	case Float:
		switch v.kind {
		case Number:
			to.f = ldouble.New().SetUint64(v.n)
		case Bool:
			to.f = ldouble.New().SetInt64(int64(pick(v.b)))
		default:
			f, err := ldouble.Parse(v.s)
			switch {
			case errors.Is(err, ldouble.ErrRange):
				return to, syscall.ERANGE
			case err != nil && !errors.Is(err, ldouble.ErrNaN):
				return to, syscall.EINVAL
			}
			to.f = f
		}
	}
	return to, nil
}

// text returns v, which is no string, as a string.
func (v value) text() string {
	switch {
	case v.kind == Number:
		return strconv.FormatUint(v.n, 10)
	case v.kind == Bool:
		return strconv.FormatBool(v.b)
	case v.null:
		return "0"
	case v.f == nil:
		return "nan"
	}
	return ldouble.Format(ldouble.Spec{}, 'g', v.f)
}

// parseNumber reads s as a number of 64 bits without a sign.
func parseNumber(s string) (uint64, error) {
	minus := strings.HasPrefix(s, "-")
	n, err := strconv.ParseUint(strings.TrimLeft(s[:min(1, len(s))], "+-")+s[min(1, len(s)):], 10, 64)
	switch {
	case errors.Is(err, strconv.ErrRange), err == nil && minus && n > 0:
		return 0, syscall.ERANGE
	case err != nil:
		return 0, syscall.EINVAL
	}
	return n, nil
}

// parseBool reads s as a boolean value: 1, true in any case, and a word that
// starts with a y are true.
func parseBool(s string) bool {
	return s == "1" || strings.EqualFold(s, "true") || s != "" && (s[0] == 'y' || s[0] == 'Y')
}
