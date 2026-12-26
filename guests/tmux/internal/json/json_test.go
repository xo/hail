package json

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"github.com/xo/hail/guests/tmux/internal/key/reftest"
	"github.com/xo/hail/guests/tmux/internal/oracletest"
)

var samples = []struct {
	input, want, err string
}{
	{input: `{}`, want: `{}`},
	{input: ` { "b" : 1 , "a" : "x\n\u00e9" , "c":[ {} , {"d":true} ] } `, want: `{"a":"x\n\u00e9","b":1,"c":[{},{"d":true}]}`},
	{input: `{"a":-0}`, want: `{"a":0}`},
	{input: `{"a":-9223372036854775808}`, want: `{"a":-9223372036854775808}`},
	{input: `{"a":9223372036854775808}`, err: `invalid number: 92233720...`},
	{input: `{"a":01}`, err: `invalid number: 01}`},
	{input: `{"a":-01}`, err: `invalid number: -01}`},
	{input: `{"a":1.5}`, err: `invalid number: 1.5}`},
	{input: `{"a":null}`, err: `invalid boolean: null}`},
	{input: `{"a":""}`, err: `invalid string: ""}`},
	{input: `{"a":1,"a":2}`, err: `duplicate key: :2}`},
	{input: `{"a":1,}`, err: `invalid object: ,}`},
	{input: `{"a":[1]}`, err: `tokenization error: 1]}`},
	{input: `{"a":[[]]}`, err: `invalid array member: []]}`},
	{input: `{"a" 1}`, err: `tokenization error: 1}`},
	{input: `{"a","b"}`, err: `missing colon: ,"b"}`},
	{input: `{"a":}`, err: `unexpected value when parsing object: }`},
	{input: `{} {}`, err: `unexpected trailing data: {}`},
	{input: `[]`, err: `expected object: []`},
	{input: ``, err: `empty input`},
	{input: `  `, err: `expected object:  `},
	{input: `{`, err: `invalid key: {`},
	{input: `{"a":"\x"}`, err: `tokenization error: \x"}`},
}

func TestParse(t *testing.T) {
	t.Parallel()
	for _, s := range samples {
		got, cause := "", ""
		if n, err := Parse(s.input); err != nil {
			cause = err.Error()
		} else {
			got = n.String()
		}
		if got != s.want || cause != s.err {
			t.Errorf("%s: expected %q and the error %q, got: %q and %q", s.input, s.want, s.err, got, cause)
		}
	}
}

// deep returns n objects inside each other.
func deep(n int) string {
	return strings.Repeat(`{"a":`, n-1) + "{}" + strings.Repeat("}", n-1)
}

func TestDepth(t *testing.T) {
	t.Parallel()
	if _, err := Parse(deep(maxDepth)); err != nil {
		t.Errorf("expected no error, got: %v", err)
	}
	if _, err := Parse(deep(maxDepth + 1)); err == nil || err.Error() != "parse depth exceeded: {}}}}}}}..." {
		t.Errorf("expected an error of the depth, got: %v", err)
	}
}

func TestFind(t *testing.T) {
	t.Parallel()
	n, err := Parse(`{"s":"x","n":5,"b":true,"o":{"k":1},"a":[{"k":1},{"k":2}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if s, err := n.FindText("s"); s != "x" || err != nil {
		t.Errorf("expected x, got: %q, %v", s, err)
	}
	if i, err := n.FindInt("n"); i != 5 || err != nil {
		t.Errorf("expected 5, got: %d, %v", i, err)
	}
	if b, err := n.FindBool("b"); !b || err != nil {
		t.Errorf("expected true, got: %v, %v", b, err)
	}
	if o, err := n.FindObject("o"); err != nil || o.String() != `{"k":1}` {
		t.Errorf("expected an object, got: %v, %v", o, err)
	}
	a, err := n.FindArray("a")
	if err != nil || len(a.Members()) != 2 {
		t.Fatalf("expected an array of 2, got: %v, %v", a, err)
	}
	if i, ok := a.Members()[1].Find("k").Int(); i != 2 || !ok {
		t.Errorf("expected 2, got: %d, %v", i, ok)
	}
	if _, ok := a.Text(); ok || a.Find("k") != nil || a.Kind() != Array {
		t.Errorf("expected only an array, got: %v", a)
	}
	if _, err := n.FindText("n"); err == nil || err.Error() != `key "n" expected a string` {
		t.Errorf("expected an error of the kind, got: %v", err)
	}
	if _, err := n.FindArray("z"); err == nil || err.Error() != `key "z" not found` {
		t.Errorf("expected an error of the key, got: %v", err)
	}
}

// random writes a value, which is not always valid.
func random(r *rand.Rand, b *strings.Builder, depth int) {
	pick := func(from ...string) string { return from[r.IntN(len(from))] }
	space := func() {
		if r.IntN(6) == 0 {
			b.WriteString(pick(" ", "\n", "\t", "\r", "  ", "\v"))
		}
	}
	object := func() {
		b.WriteByte('{')
		n := r.IntN(4)
		for i := range n {
			space()
			b.WriteString(`"` + pick("a", "b", "c", "dd", "e", "é", `\u0061`, "Z", "a b", "0", "{", "f", "g", "h") + `"`)
			space()
			b.WriteByte(':')
			space()
			random(r, b, depth+1)
			space()
			if i < n-1 {
				b.WriteByte(',')
			}
		}
		b.WriteByte('}')
	}
	kind := r.IntN(6)
	if depth == 0 {
		kind = 0
	}
	switch {
	case kind == 0 && depth < 6:
		object()
	case kind == 1 && depth < 6:
		b.WriteByte('[')
		n := r.IntN(4)
		for i := range n {
			space()
			object()
			space()
			if i < n-1 {
				b.WriteByte(',')
			}
		}
		b.WriteByte(']')
	case kind == 2:
		b.WriteString(pick("true", "false", "true", "false", "true", "false", "True", "tru", "truex", "null", "nan", "t"))
	case kind <= 4:
		b.WriteString(pick("0", "-0", "1", "-1", "9223372036854775807", "-9223372036854775808", "42", "7", "1234567", "00", "1x", "1.0", "1e5", "-", "+1", "9223372036854775808", "-9223372036854775809", "1\v"))
	default:
		b.WriteString(`"` + pick("x", "é", `\n`, `\"`, `\u00e9`, "a,b]}", "long text here", `\\`, `\/`, "", `\x`, `\u12`, `\u12g4`, "\x01", "\xff", "tab\t") + `"`)
	}
}

func answer(n *Node, err error) string {
	if err != nil {
		return "error " + oracletest.Hex(err.Error())
	}
	return "ok " + oracletest.Hex(n.String())
}

func TestParseAgreesWithC(t *testing.T) {
	t.Parallel()
	bin := reftest.Build(t, "jsonread")
	r := rand.New(rand.NewPCG(1, 2))
	all := make([]string, 0, 160000)
	for _, s := range samples {
		all = append(all, s.input)
	}
	for _, n := range []int{2, maxDepth - 1, maxDepth, maxDepth + 1, 5000} {
		all = append(all, deep(n), `{"a":[`+deep(n)+`,`+deep(n)+`]}`)
	}
	var many strings.Builder
	for i := range 5000 {
		fmt.Fprintf(&many, `,"%d":%d`, i*7919%5000, i)
	}
	all = append(all, "{"+many.String()[1:]+"}")
	for range 100000 {
		var b strings.Builder
		random(r, &b, 0)
		s := b.String()
		// Half of the texts get a small fault.
		if r.IntN(2) == 0 {
			i := r.IntN(len(s))
			switch r.IntN(3) {
			case 0:
				s = s[:i] + s[i+1:]
			case 1:
				s = s[:i]
			case 2:
				s = s[:i] + string("{}[],:\"\\ x1-"[r.IntN(12)]) + s[i:]
			}
		}
		all = append(all, s)
	}
	for range 50000 {
		b := make([]byte, r.IntN(12))
		for i := range b {
			b[i] = "{}[],:\"\"\"a1 \\"[r.IntN(13)]
		}
		all = append(all, "{"+string(b))
	}
	lines := make([]string, len(all))
	for i, s := range all {
		lines[i] = "parse " + oracletest.Hex(s)
	}
	bad, valid := 0, 0
	for i, want := range oracletest.Ask(t, bin, nil, lines) {
		got := answer(Parse(all[i]))
		if strings.HasPrefix(want, "ok") {
			valid++
		}
		if got != want {
			if bad++; bad <= 20 {
				t.Errorf("%q: expected %s, got: %s", all[i], want, got)
			}
		}
	}
	t.Logf("%d of %d differ, and %d are valid", bad, len(all), valid)
}

func TestFindAgreesWithC(t *testing.T) {
	t.Parallel()
	bin := reftest.Build(t, "jsonread")
	const input = `{"s":"x\n","n":-5,"b":true,"o":{"k":1},"a":[{"k":1}],"%s\"":false}`
	n, err := Parse(input)
	if err != nil {
		t.Fatal(err)
	}
	var lines, got []string
	for _, key := range []string{"s", "n", "b", "o", "a", `%s\"`, "", "none", "é"} {
		for kind := String; kind <= Array; kind++ {
			lines = append(lines, fmt.Sprintf("find %d %s %s", kind, oracletest.Hex(key), oracletest.Hex(input)))
			var g string
			var err error
			switch kind {
			case String:
				g, err = n.FindText(key)
				g = oracletest.Hex(g)
			case Number:
				var i int64
				i, err = n.FindInt(key)
				g = strconv.FormatInt(i, 10)
			case Boolean:
				var b bool
				b, err = n.FindBool(key)
				g = "0"
				if b {
					g = "1"
				}
			case Object, Array:
				find := n.FindObject
				if kind == Array {
					find = n.FindArray
				}
				var v *Node
				if v, err = find(key); err == nil {
					g = oracletest.Hex(v.String())
				}
			}
			if err != nil {
				got = append(got, "error "+oracletest.Hex(err.Error()))
			} else {
				got = append(got, "ok "+g)
			}
		}
	}
	for i, want := range oracletest.Ask(t, bin, nil, lines) {
		if got[i] != want {
			t.Errorf("%s: expected %s, got: %s", lines[i], want, got[i])
		}
	}
	t.Logf("%d questions", len(lines))
}

func FuzzParse(f *testing.F) {
	for _, s := range samples {
		f.Add(s.input)
	}
	f.Fuzz(func(t *testing.T, s string) {
		n, err := Parse(s)
		if err != nil {
			return
		}
		out := n.String()
		again, err := Parse(out)
		if err != nil {
			t.Fatalf("%q gave %q, which has the error %v", s, out, err)
		}
		if again.String() != out {
			t.Errorf("%q gave %q and then %q", s, out, again)
		}
	})
}
