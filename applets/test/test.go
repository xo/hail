// Package test holds the applets test and [, which follow test and [ of
// GNU coreutils (D47, D51). The shell keeps its builtins test and [, which
// follow bash. These applets run for a link to hail or as standalone
// binaries.
//
// GNU [ takes --help and --version as its sole argument, and GNU test reads
// them as strings. A binary test that runs under the name [ acts as [,
// because [ cannot be a folder of a Go import path (D54). GNU test compares
// integers of any size, and so does this applet.
package test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// Test is the applet test.
var Test = &applet.Command{Name: "test", Run: run}

// Bracket is the applet [.
var Bracket = &applet.Command{Name: "[", Run: run}

// usage is the line of the help.
const usage = "check file types and compare values"

// run runs test, or [ when the name that ran it is [.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	args := inv.Args[1:]
	if inv.ShortName() == "[" || inv.Applet == "[" {
		if len(args) == 1 && (args[0] == "--help" || args[0] == "--version") {
			_, res, _ := inv.Parse(applet.Spec{Usage: usage, Operands: "EXPRESSION ]"})
			return res
		}
		if len(args) == 0 || args[len(args)-1] != "]" {
			inv.Errorf("missing %s", inv.Quote("]"))
			return applet.Exit(2)
		}
		args = args[:len(args)-1]
	}
	if len(args) == 0 {
		return applet.Exit(1)
	}
	t := &tester{inv: inv, args: args}
	v, err := t.eval()
	var se *syntaxError
	switch {
	case errors.As(err, &se):
		inv.Errorf("%s", se.msg)
		return applet.Exit(2)
	case err != nil:
		return applet.Exit(2)
	case v:
		return applet.Exit(0)
	}
	return applet.Exit(1)
}

// syntaxError is an error in the expression, which ends test with status 2.
type syntaxError struct {
	msg string
}

func (e *syntaxError) Error() string {
	return e.msg
}

// tester evaluates one expression.
type tester struct {
	inv  *applet.Invocation
	args []string
	pos  int
}

// eval evaluates the whole expression, and fails when a word is left.
func (t *tester) eval() (v bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			se, ok := r.(*syntaxError)
			if !ok {
				panic(r)
			}
			err = se
		}
	}()
	v = t.posix(len(t.args))
	if t.pos < len(t.args) {
		t.fail("extra argument %s", t.inv.Quote(t.args[t.pos]))
	}
	return v, nil
}

// fail ends the evaluation with a syntax error.
func (t *tester) fail(format string, args ...any) {
	panic(&syntaxError{msg: sprintf(format, args...)})
}

// beyond fails for an expression that ends too soon.
func (t *tester) beyond() {
	t.fail("missing argument after %s", t.inv.Quote(t.args[len(t.args)-1]))
}

// advance moves to the next word. When check is true, a word must follow.
func (t *tester) advance(check bool) {
	t.pos++
	if check && t.pos >= len(t.args) {
		t.beyond()
	}
}

// word returns the word n places after the current one, or "".
func (t *tester) word(n int) string {
	if t.pos+n < len(t.args) {
		return t.args[t.pos+n]
	}
	return ""
}

// posix evaluates n words with the rules of POSIX for up to four of them,
// and with the full grammar beyond.
func (t *tester) posix(n int) bool {
	switch n {
	case 1:
		return t.one()
	case 2:
		return t.two()
	case 3:
		return t.three()
	case 4:
		switch {
		case t.word(0) == "!":
			t.advance(true)
			return !t.three()
		case t.word(0) == "(" && t.word(3) == ")":
			t.advance(false)
			v := t.two()
			t.advance(false)
			return v
		}
	}
	return t.or()
}

// one evaluates a single word: true when it is not empty.
func (t *tester) one() bool {
	v := t.word(0) != ""
	t.advance(false)
	return v
}

// two evaluates two words.
func (t *tester) two() bool {
	w := t.word(0)
	switch {
	case w == "!":
		t.advance(true)
		return !t.one()
	case len(w) == 2 && w[0] == '-':
		if !isUnary(w[1]) {
			t.fail("%s: unary operator expected", t.inv.Quote(w))
		}
		return t.unary()
	}
	t.beyond()
	return false
}

// three evaluates three words.
func (t *tester) three() bool {
	switch {
	case isBinary(t.word(1)):
		return t.binary(false)
	case t.word(1) == "-a", t.word(1) == "-o":
		// Both sides are strings, even when they look like operators.
		a, b, and := t.word(0) != "", t.word(2) != "", t.word(1) == "-a"
		t.pos += 3
		return and && a && b || !and && (a || b)
	case t.word(0) == "!":
		t.advance(true)
		return !t.two()
	case t.word(0) == "(" && t.word(2) == ")":
		t.advance(false)
		v := t.one()
		t.advance(false)
		return v
	}
	t.fail("%s: binary operator expected", t.inv.Quote(t.word(1)))
	return false
}

// or evaluates EXPR -o EXPR.
func (t *tester) or() bool {
	v := t.and()
	for t.pos < len(t.args) && t.word(0) == "-o" {
		t.advance(false)
		v = t.and() || v
	}
	return v
}

// and evaluates EXPR -a EXPR.
func (t *tester) and() bool {
	v := t.term()
	for t.pos < len(t.args) && t.word(0) == "-a" {
		t.advance(false)
		v = t.term() && v
	}
	return v
}

// term evaluates a primary, after any number of !.
func (t *tester) term() bool {
	if t.pos >= len(t.args) {
		t.beyond()
	}
	negate := false
	for t.pos < len(t.args) && t.word(0) == "!" {
		negate = !negate
		t.advance(true)
	}
	var v bool
	left := len(t.args) - t.pos
	switch w := t.word(0); {
	case w == "(":
		t.advance(true)
		n := 1
		for ; t.pos+n < len(t.args) && t.args[t.pos+n] != ")"; n++ {
			if n == 4 {
				n = len(t.args) - t.pos
				break
			}
		}
		v = t.posix(n)
		switch {
		case t.pos >= len(t.args):
			t.fail("%s expected", t.inv.Quote(")"))
		case t.word(0) != ")":
			t.fail("%s expected, found %s", t.inv.Quote(")"), t.inv.Quote(t.word(0)))
		}
		t.advance(false)
	case left >= 4 && w == "-l" && isBinary(t.word(2)):
		v = t.binary(true)
	case left >= 3 && isBinary(t.word(1)):
		v = t.binary(false)
	case len(w) == 2 && w[0] == '-' && isUnary(w[1]):
		v = t.unary()
	default:
		v = w != ""
		t.advance(false)
	}
	return v != negate
}

// isBinary reports whether w is a binary operator.
func isBinary(w string) bool {
	switch w {
	case "=", "==", "!=", "<", ">", "-nt", "-ot", "-ef", "-eq", "-ne", "-lt", "-le", "-gt", "-ge":
		return true
	}
	return false
}

// isUnary reports whether -c is a unary operator.
func isUnary(c byte) bool {
	return strings.IndexByte("bcdefgGhkLNOprsStuwxzn", c) >= 0
}

// binary evaluates a binary operator at the next word. leftLen is true
// when the left side is -l STRING, the length of STRING.
func (t *tester) binary(leftLen bool) bool {
	if leftLen {
		t.advance(false)
	}
	left, op, right := t.word(0), t.word(1), t.word(2)
	rightLen := len(t.args)-t.pos >= 4 && right == "-l"
	rightStr := t.word(3)
	t.pos += 3
	if rightLen {
		t.pos++
	}
	if intOp(op) {
		l := t.integer(left, leftLen)
		var r string
		if rightLen {
			r = t.integer(rightStr, true)
		} else {
			r = t.integer(right, false)
		}
		c := compareInt(l, r)
		switch op {
		case "-eq":
			return c == 0
		case "-ne":
			return c != 0
		case "-lt":
			return c < 0
		case "-le":
			return c <= 0
		case "-gt":
			return c > 0
		}
		return c >= 0
	}
	if (leftLen || rightLen) && (op == "-nt" || op == "-ot" || op == "-ef") {
		t.fail("%s does not accept -l", op)
	}
	switch op {
	case "=", "==":
		return left == right
	case "!=":
		return left != right
	case "<":
		return left < right
	case ">":
		return left > right
	case "-nt", "-ot":
		lt, lok := t.mtime(left)
		rt, rok := t.mtime(right)
		if op == "-nt" {
			return lok && (!rok || lt.After(rt))
		}
		return rok && (!lok || lt.Before(rt))
	}
	// -ef
	return t.sameFile(left, right)
}

// intOp reports whether op compares integers.
func intOp(op string) bool {
	switch op {
	case "-eq", "-ne", "-lt", "-le", "-gt", "-ge":
		return true
	}
	return false
}

// integer returns the integer s, without its sign and leading zeros, and
// whether it is negative, as text: "-12" for -0012. When length is true
// the integer is the length of s. A bad integer fails.
func (t *tester) integer(s string, length bool) string {
	if length {
		return itoa(len(s))
	}
	v := strings.TrimLeft(s, " \t\n\v\f\r")
	neg := false
	if v != "" && (v[0] == '+' || v[0] == '-') {
		neg = v[0] == '-'
		v = v[1:]
	}
	i := 0
	for i < len(v) && v[i] >= '0' && v[i] <= '9' {
		i++
	}
	if i == 0 || strings.TrimLeft(v[i:], " \t\n\v\f\r") != "" {
		t.fail("invalid integer %s", t.inv.Quote(s))
	}
	digits := strings.TrimLeft(v[:i], "0")
	if digits == "" {
		return "0"
	}
	if neg {
		return "-" + digits
	}
	return digits
}

// compareInt compares the integers a and b, as integer gives them.
func compareInt(a, b string) int {
	an, bn := strings.HasPrefix(a, "-"), strings.HasPrefix(b, "-")
	switch {
	case an && !bn:
		return -1
	case !an && bn:
		return 1
	case an:
		return compareDigits(b[1:], a[1:])
	}
	return compareDigits(a, b)
}

// compareDigits compares two numbers written in decimal without leading
// zeros.
func compareDigits(a, b string) int {
	switch {
	case len(a) != len(b):
		if len(a) < len(b) {
			return -1
		}
		return 1
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// unary evaluates a unary operator at the next word.
func (t *tester) unary() bool {
	op := t.word(0)[1]
	t.advance(true)
	arg := t.word(0)
	t.advance(false)
	switch op {
	case 'z':
		return arg == ""
	case 'n':
		return arg != ""
	case 't':
		n := t.integer(arg, false)
		return len(n) == 1 && n[0] >= '0' && n[0] <= '2' && t.inv.IsTerminal(int(n[0]-'0'))
	case 'h', 'L':
		fi, err := t.inv.Lstat(arg)
		return err == nil && fi.Mode()&fs.ModeSymlink != 0
	case 'r', 'w', 'x':
		mode := map[byte]vfs.AccessMode{'r': vfs.AccessRead, 'w': vfs.AccessWrite, 'x': vfs.AccessExec}[op]
		fsys, name, err := t.inv.Resolve(arg)
		return err == nil && vfs.Access(fsys, name, mode) == nil
	}
	fi, err := t.inv.Stat(arg)
	if err != nil {
		return false
	}
	m := fi.Mode()
	switch op {
	case 'e':
		return true
	case 'f':
		return m.IsRegular()
	case 'd':
		return m.IsDir()
	case 'b':
		return m&fs.ModeDevice != 0 && m&fs.ModeCharDevice == 0
	case 'c':
		return m&fs.ModeCharDevice != 0
	case 'p':
		return m&fs.ModeNamedPipe != 0
	case 'S':
		return m&fs.ModeSocket != 0
	case 's':
		return fi.Size() > 0
	case 'g':
		return m&fs.ModeSetgid != 0
	case 'u':
		return m&fs.ModeSetuid != 0
	case 'k':
		return m&fs.ModeSticky != 0
	case 'O', 'G':
		st, ok := vfs.StatOf(fi)
		if !ok || t.inv.Host.Users == nil {
			return false
		}
		ids, err := t.inv.Host.Users.IDs()
		if err != nil {
			return false
		}
		if op == 'O' {
			return st.UID == ids.EUID
		}
		return st.GID == ids.EGID
	case 'N':
		st, ok := vfs.StatOf(fi)
		return ok && st.Mtime.After(st.Atime)
	}
	return false
}

// mtime returns the time of the last change of the data of the file p,
// and whether the file exists.
func (t *tester) mtime(p string) (time.Time, bool) {
	fi, err := t.inv.Stat(p)
	if err != nil {
		return time.Time{}, false
	}
	return fi.ModTime(), true
}

// sameFile reports whether the paths a and b name one file.
func (t *tester) sameFile(a, b string) bool {
	fa, err1 := t.inv.Stat(a)
	fb, err2 := t.inv.Stat(b)
	if err1 != nil || err2 != nil {
		return false
	}
	return vfs.SameFile(fa, fb)
}

// sprintf is fmt.Sprintf.
func sprintf(format string, args ...any) string {
	return fmt.Sprintf(format, args...)
}

// itoa is strconv.Itoa.
func itoa(n int) string {
	return strconv.Itoa(n)
}
