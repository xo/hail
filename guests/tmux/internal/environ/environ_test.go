package environ

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/guests/tmux/internal/key/reftest"
	"github.com/xo/hail/guests/tmux/internal/oracletest"
)

func TestEnv(t *testing.T) {
	t.Parallel()
	var e Env
	e.Put("B=2=3", 0)
	e.Put("nothing", 0)
	e.Setf("A", Hidden, "%d", 1)
	e.Clear("C")
	e.Set("D", 0, "")
	e.Set("E", 0, "x")
	e.Unset("E")
	e.Unset("F")
	var got []string
	for v := range e.All() {
		got = append(got, fmt.Sprintf("%s:%s:%v:%d", v.Name, v.Value, v.Cleared, v.Flags))
	}
	if want := []string{"A:1:false:1", "B:2=3:false:0", "C::true:0", "D::false:0"}; !slices.Equal(got, want) {
		t.Errorf("expected %q, got: %q", want, got)
	}
	if want := []string{"B=2=3", "D="}; !slices.Equal(e.Environ(), want) {
		t.Errorf("expected %q, got: %q", want, e.Environ())
	}
	if v, ok := e.Find("B"); !ok || v.Value != "2=3" {
		t.Errorf("expected 2=3, got: %v, %v", v, ok)
	}
	if e.Len() != 4 {
		t.Errorf("expected 4 variables, got: %d", e.Len())
	}
	got = nil
	e.Log("env: ", func(s string) { got = append(got, s) })
	if want := []string{"env: A=1", "env: B=2=3", "env: D="}; !slices.Equal(got, want) {
		t.Errorf("expected %q, got: %q", want, got)
	}
}

func TestClearKeepsTheFlags(t *testing.T) {
	t.Parallel()
	var e Env
	e.Set("A", Hidden, "1")
	e.Clear("A")
	if v, _ := e.Find("A"); !v.Cleared || v.Flags != Hidden || v.Value != "" {
		t.Errorf("expected a hidden variable without a value, got: %+v", v)
	}
}

func TestUpdate(t *testing.T) {
	t.Parallel()
	var src, dst Env
	src.Put("SSH_A=1", Hidden)
	src.Put("SSH_B=2", 0)
	src.Put("OTHER=3", 0)
	dst.Put("DISPLAY=:0", 0)
	dst.Update(&src, []string{"SSH_*", "DISPLAY"})
	if want := []string{"SSH_A=1", "SSH_B=2"}; !slices.Equal(dst.Environ(), want) {
		t.Errorf("expected %q, got: %q", want, dst.Environ())
	}
	if v, ok := dst.Find("DISPLAY"); !ok || !v.Cleared {
		t.Errorf("expected DISPLAY without a value, got: %+v, %v", v, ok)
	}
}

func TestChildOfSystemd(t *testing.T) {
	t.Parallel()
	var global Env
	global.Put("LISTEN_PID=1", 0)
	global.Put("LISTEN_FDS=1", 0)
	c := Child{Global: &global, NoTerm: true, Systemd: true, Socket: "/s", PID: 7}
	if got, want := c.Env().Environ(), []string{"TMUX=/s,7,-1"}; !slices.Equal(got, want) {
		t.Errorf("expected %q, got: %q", want, got)
	}
}

// pair is the C program and the Go code with the same three environments.
type pair struct {
	ops []string
	env [3]*Env
}

func (p *pair) add(op string, i int, second any, a, b string) {
	p.ops = append(p.ops, fmt.Sprintf("%s,%d,%v,%s,%s", op, i, second, oracletest.Hex(a), oracletest.Hex(b)))
}

func (p *pair) step(r *rand.Rand) {
	names := []string{"A", "AB", "B", "a", "SSH_X", "SSH_Y", "TERM", "TMUX", "É", "", "X=Y", "_"}
	values := []string{"", "1", "two words", "%s%d", "a=b", "é", "\xff"}
	patterns := []string{"*", "SSH_*", "A", "?", "[A-B]*", "NOPE", "", "[", "SSH_[XY]", `\A`}
	name, value := names[r.IntN(len(names))], values[r.IntN(len(values))]
	i, j := r.IntN(3), r.IntN(3)
	flags := Flags(r.IntN(2))
	switch r.IntN(12) {
	default:
		p.add("s", i, flags, name, value)
		p.env[i].Set(name, flags, value)
	case 0:
		s := name + "=" + value
		if r.IntN(3) == 0 {
			s = name
		}
		p.add("p", i, flags, s, "")
		p.env[i].Put(s, flags)
	case 1, 2:
		p.add("c", i, 0, name, "")
		p.env[i].Clear(name)
	case 3:
		p.add("u", i, 0, name, "")
		p.env[i].Unset(name)
	case 4:
		if i != j {
			p.add("y", i, j, "", "")
			p.env[i].CopyTo(p.env[j])
		}
	case 5, 6:
		if i != j {
			a, b := patterns[r.IntN(len(patterns))], patterns[r.IntN(len(patterns))]
			p.add("d", i, j, a, b)
			p.env[j].Update(p.env[i], []string{a, b})
		}
	case 7:
		withSession, noTerm := r.IntN(2), r.IntN(2)
		p.add("f", withSession, noTerm, "", "")
		c := Child{
			Global: p.env[0], SessionID: 42, NoTerm: noTerm == 1,
			Term: "tmux-256color", Version: "test", Socket: "/tmp/socket", PID: 7,
		}
		if withSession == 1 {
			c.Session = p.env[1]
		}
		p.env[2] = c.Env()
	}
}

func (p *pair) answer() string {
	var b strings.Builder
	for _, e := range p.env {
		for v := range e.All() {
			value := "x"
			if !v.Cleared {
				value = oracletest.Hex(v.Value)
			}
			fmt.Fprintf(&b, "%s,%d,%s ", oracletest.Hex(v.Name), v.Flags, value)
		}
		b.WriteString("; ")
	}
	for _, e := range p.env {
		for _, s := range e.Environ() {
			b.WriteString(oracletest.Hex(s) + " ")
		}
		b.WriteString("; ")
	}
	return b.String()
}

func TestEnvAgreesWithC(t *testing.T) {
	t.Parallel()
	bin := reftest.Build(t, "key")
	r := rand.New(rand.NewPCG(1, 2))
	lines := make([]string, 20000)
	got := make([]string, len(lines))
	for i := range lines {
		p := pair{ops: []string{"env"}, env: [3]*Env{{}, {}, {}}}
		for range r.IntN(20) {
			p.step(r)
		}
		lines[i] = strings.Join(append(p.ops, ""), " ")
		got[i] = p.answer()
	}
	bad := 0
	for i, want := range oracletest.Ask(t, bin, nil, lines) {
		if got[i] != want {
			if bad++; bad <= 10 {
				t.Errorf("%s:\nexpected %s\ngot:     %s", lines[i], want, got[i])
			}
		}
	}
	t.Logf("%d of %d differ", bad, len(lines))
}
