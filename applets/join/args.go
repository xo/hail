package join

import (
	"slices"
	"strings"
)

// The kinds of an operand, from the argument before it. An operand after
// -o may be a part of the list of -o, and an operand after -j1 or -j2 may
// be the field of the old forms -j1 FIELD and -j2 FIELD.
const (
	mustBeOperand = iota
	mightBeO
	mightBeJ1
	mightBeJ2
)

// operand is an operand, and the kind that the argument before it gives.
type operand struct {
	s    string
	kind int
	// j is the index in the output of the -j1 or -j2 before the operand.
	j int
}

// rewrite reads the old forms of the arguments of join, and returns the
// arguments in the modern form, with every operand after "--". The
// reference takes a third operand that follows -o as a part of the list
// of -o, and a third operand that follows -j1 or -j2 as the field of -1 or
// -2. It reads -j1 and -j2 as -j 1 and -j 2 after every other option,
// when no operand takes them.
func rewrite(args []string) []string {
	var out []string
	// pending holds the indexes in out of the -j1 and -j2 still to apply,
	// and done marks the ones that an operand took.
	var pending []int
	done := make(map[int]bool)
	var ops []operand
	// prev is the kind that the next operand takes from the argument
	// before it.
	prev, prevJ := mustBeOperand, -1
	add := func(s string) {
		if len(ops) == 2 {
			for k, op := range ops {
				switch op.kind {
				case mightBeO:
					out = append(out, "-o", op.s)
				case mightBeJ1:
					out = append(out, "-1", op.s)
					done[op.j] = true
				case mightBeJ2:
					out = append(out, "-2", op.s)
					done[op.j] = true
				default:
					continue
				}
				ops = append(ops[:k:k], ops[k+1:]...)
				break
			}
		}
		op := operand{s: s, kind: prev, j: prevJ}
		ops = append(ops, op)
		if op.kind != mightBeO {
			prev = mustBeOperand
		}
	}
	end, dangling := false, ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case end || a == "-" || !strings.HasPrefix(a, "-"):
			add(a)
			continue
		case a == "--":
			end, prev = true, mustBeOperand
			continue
		case strings.HasPrefix(a, "--"):
			out = append(out, a)
			prev = mustBeOperand
			continue
		}
		prev = mustBeOperand
		for j := 1; j < len(a); j++ {
			c := a[j]
			if !strings.ContainsRune("ae12jotv", rune(c)) {
				out = append(out, "-"+string(c))
				continue
			}
			var val string
			switch {
			case j+1 < len(a):
				val = a[j+1:]
			case i+1 < len(args):
				i++
				val = args[i]
			default:
				// the reference says that the value is missing
				dangling = "-" + string(c)
				j = len(a)
				continue
			}
			switch {
			case c == 'o':
				prev = mightBeO
			case c == 'j' && j == 1 && (a == "-j1" || a == "-j2"):
				prev, prevJ = mightBeJ1, len(out)
				if a == "-j2" {
					prev = mightBeJ2
				}
				pending = append(pending, len(out))
			}
			out = append(out, "-"+string(c), val)
			break
		}
	}
	// drop the -j1 and -j2 still to apply, and put them at the end
	var opts []string
	for i := 0; i < len(out); i++ {
		if slices.Contains(pending, i) {
			i++
			continue
		}
		opts = append(opts, out[i])
	}
	for _, p := range pending {
		if !done[p] {
			opts = append(opts, out[p], out[p+1])
		}
	}
	// a value can go missing only at the end of the arguments, and then
	// no "--" came before it, and no operand starts with "-"
	if dangling == "" {
		opts = append(opts, "--")
	}
	for _, op := range ops {
		opts = append(opts, op.s)
	}
	if dangling != "" {
		opts = append(opts, dangling)
	}
	return opts
}
