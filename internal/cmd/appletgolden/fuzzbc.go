package main

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
)

// bcProgram returns a random program for bc. Each loop of the program ends,
// each number stays small enough for a quick answer, and no function calls
// itself, because GNU bc has no limit for either. The program leaves out
// what the two answer in different ways on purpose: read() at the end of
// the input, random(), a comment with no end, the wrong kind of an
// argument, a variable such as scale or an index between 0 and 1, and the sine and the cosine of a large number.
func bcProgram(r *rand.Rand) string {
	g := &bcMaker{Rand: r}
	var b strings.Builder
	for range 1 + r.IntN(7) {
		switch r.IntN(8) {
		case 0:
			b.WriteString(g.define())
		case 1:
			b.WriteString(pick(r, []string{"scale", "obase", "ibase", "last", "history"}) + pick(r, []string{"=", "=", "=", "+=", "-="}) +
				pick(r, []string{"0", "1", "2", "3", "5", "A", "10", "20", "G", "37", "100", "-1", "1000"}))
		default:
			b.WriteString(g.statement(2))
		}
		b.WriteByte('\n')
	}
	s := b.String()
	if r.IntN(6) == 0 {
		// A fault in the text of the program.
		at := r.IntN(len(s) + 1)
		s = s[:at] + pick(r, bcJunk) + s[at:]
	}
	if r.IntN(15) == 0 {
		s = strings.TrimSuffix(s, "\n")
	}
	return s
}

// bcJunk holds texts that a program can hold in a wrong place. None of them
// can make a loop with no end or start a comment.
var bcJunk = []string{
	" ", "\n", ";", "}", "{", ")", "(", "]", "[", ",", ".", "$", "_", "&", "&&", "|", "||", "!", "\\", "\\\n", "\r", "\xe9", "\x01",
	"else", "return", "return(1)", "auto x;", "break", "continue", "define", "void", "print", "print ", "\"", "#", "/**/", "=", "==", "<", "1", "x", "abc",
	"limits", "halt", "quit", "length", "sqrt", "last", "scale", ".1", "1.2.3", "Z", "'", "\t", "a[", "f(", "if", "while(0)",
}

// bcMaker makes the parts of a program for bc.
type bcMaker struct {
	*rand.Rand
	// functions holds the number of parameters of each function so far.
	functions []int
	loops     int
}

// number returns a random number.
func (g *bcMaker) number() string {
	switch g.IntN(8) {
	case 0:
		return pick(g.Rand, []string{"0", "1", "0.0", ".00", "1.0", "00.10", "A", "F", ".F", "1A.B", "2.", "10", "100"})
	case 1:
		var b strings.Builder
		for range 1 + g.IntN(60) {
			b.WriteByte('0' + byte(g.IntN(10)))
		}
		if g.IntN(2) == 0 {
			b.WriteString("." + strconv.Itoa(g.IntN(100000)))
		}
		return b.String()
	case 2, 3:
		return fmt.Sprintf("%d.%0*d", g.IntN(200), 1+g.IntN(9), g.IntN(10))
	}
	return strconv.Itoa(g.IntN(300))
}

// name returns a random variable.
func (g *bcMaker) name() string {
	return pick(g.Rand, []string{"a", "b", "c", "x", "y", "long_name", "a[1]", "b[length(x)]", "c[scale(y)]", "last", ".", "scale", "a[-1]"})
}

// expr returns a random expression with at most depth levels.
func (g *bcMaker) expr(depth int) string {
	if depth == 0 || g.IntN(6) == 0 {
		if g.IntN(2) == 0 {
			return g.name()
		}
		return g.number()
	}
	e := func() string { return g.expr(depth - 1) }
	switch g.IntN(16) {
	case 0, 1, 2, 3, 4:
		return e() + pick(g.Rand, []string{"+", "-", "*", "/", "%", "/", " + ", " - "}) + e()
	case 5:
		return g.number() + "^" + pick(g.Rand, []string{"0", "1", "2", "3", "7", "-1", "-3", "1.5", "2^2", "(-2)"})
	case 6:
		return "(" + e() + ")"
	case 7:
		return "-" + e()
	case 8:
		return e() + pick(g.Rand, []string{"==", "!=", "<", "<=", ">", ">="}) + e()
	case 9:
		return e() + pick(g.Rand, []string{"&&", "||"}) + e()
	case 10:
		return "!" + e()
	case 11:
		return pick(g.Rand, []string{"length", "scale", "sqrt"}) + "(" + e() + ")"
	case 12:
		return pick(g.Rand, []string{"++", "--"}) + g.name()
	case 13:
		return g.name() + pick(g.Rand, []string{"++", "--"})
	case 14:
		return "(" + g.assign(depth-1) + ")"
	}
	return g.call(depth - 1)
}

// call returns the call of a function: one of the program, one of the
// library of -l, or one that the program does not define.
func (g *bcMaker) call(depth int) string {
	n := g.IntN(len(g.functions) + 3)
	switch {
	case n < len(g.functions):
		args := make([]string, g.functions[n])
		for i := range args {
			args[i] = g.expr(depth)
		}
		if g.IntN(12) == 0 {
			args = append(args, "1")
		}
		return fmt.Sprintf("f%d(%s)", n, strings.Join(args, ","))
	case n == len(g.functions):
		return "g()"
	}
	return pick(g.Rand, []string{"e", "l", "a"}) + "(" + pick(g.Rand, []string{"-", ""}) + fmt.Sprintf("%d.%d", g.IntN(30), g.IntN(1000)) + ")"
}

// assign returns a random assignment.
func (g *bcMaker) assign(depth int) string {
	name := g.name()
	if name == "scale" {
		// A large scale takes GNU bc too long.
		return name + "=" + strconv.Itoa(g.IntN(40))
	}
	return name + pick(g.Rand, []string{"=", "=", "=", "+=", "-=", "*=", "/=", "%="}) + g.expr(depth)
}

// statement returns a random statement with at most depth levels.
func (g *bcMaker) statement(depth int) string {
	if depth > 0 {
		s := func() string { return g.statement(depth - 1) }
		switch g.IntN(9) {
		case 0:
			t := "if(" + g.expr(1) + ") " + s()
			if g.IntN(2) == 0 {
				t += " else " + s()
			}
			return t
		case 1:
			// Nothing else changes the variable of a loop.
			g.loops++
			i := "i" + strconv.Itoa(g.loops)
			if g.IntN(2) == 0 {
				return fmt.Sprintf("for(%s=0;%s<%d;%s++) {%s%s}", i, i, g.IntN(5), i, s(), pick(g.Rand, []string{"", ";break", ";continue"}))
			}
			return fmt.Sprintf("%s=%d;while(%s-->0) {%s}", i, g.IntN(5), i, s())
		case 2:
			return "{" + s() + pick(g.Rand, []string{";", "\n", ";\n", "\n\n"}) + s() + "}"
		}
	}
	switch g.IntN(7) {
	case 0, 1:
		return g.assign(2)
	case 2:
		return "print " + g.expr(1) + "," + pick(g.Rand, []string{`"\n"`, `"a\tb\q\\"`, `"text"`, g.expr(1)})
	case 3:
		return pick(g.Rand, []string{`"a b"`, "\"a\nb\"", "\"\n\"", `"\n"`, ""})
	}
	return g.expr(3)
}

// define returns the definition of a function. It calls only the functions
// before it.
func (g *bcMaker) define() string {
	params := []string{"x", "y", "a", "b"}[:g.IntN(5)]
	autos := slices.DeleteFunc([]string{"a", "c", "a[]", "b[]"}, func(s string) bool {
		return slices.Contains(params, s) || g.IntN(2) == 0
	})
	var b strings.Builder
	fmt.Fprintf(&b, "define f%d(%s) {\n", len(g.functions), strings.Join(params, ","))
	if len(autos) > 0 {
		b.WriteString("auto " + strings.Join(autos, ",") + "\n")
	}
	for range g.IntN(4) {
		b.WriteString(g.statement(1) + "\n")
	}
	if g.IntN(4) > 0 {
		b.WriteString("return(" + g.expr(2) + ")\n")
	}
	b.WriteString("}")
	g.functions = append(g.functions, len(params))
	return b.String()
}
