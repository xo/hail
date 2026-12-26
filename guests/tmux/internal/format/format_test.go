package format

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
)

type table struct{ NoSource }

func (table) Names() []string { return []string{"b_table", "a_table", "none", "zero"} }

func (table) Variable(name string) (Value, bool) {
	switch name {
	case "b_table":
		return Text("b"), true
	case "a_table":
		return Time(time.Unix(12, 0)), true
	case "zero":
		return Time(time.Unix(0, 0)), true
	case "none":
		return Value{}, true
	}
	return Value{}, false
}

func TestVariables(t *testing.T) {
	t.Parallel()
	e := &Engine{Chars: char.NewTable()}
	reads := 0
	from := e.New(nil, 0)
	from.Add("text", "from")
	from.AddTime("time", time.Unix(5, 0))
	from.AddFunc("read", func() Value { reads++; return Number(reads) })
	from.AddFunc("unread", func() Value { return Text("x") })
	from.AddFunc("nothing", func() Value { return Value{} })
	if got := from.Expand("#{read}#{read}#{text}#{time}#{t/f/%s:time}[#{nothing}]"); got != "11from55[]" {
		t.Errorf("got %q", got)
	}

	to := e.New(table{}, 0)
	to.Add("text", "old")
	to.Add("a_table", "hidden")
	to.Merge(from)
	var got []string
	to.Each(func(name, value string) { got = append(got, name+"="+value) })
	want := []string{"b_table=b", "a_table=12", "zero=0", "a_table=hidden", "nothing=", "read=1", "text=from"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := to.Expand("#{a_table}#{none}#{zero}#{time}#{unread}"); got != "12" {
		t.Errorf("got %q, want the value of the table", got)
	}
}

func TestTimeLimit(t *testing.T) {
	t.Parallel()
	now := time.Unix(100, 0)
	var steps []string
	e := &Engine{Chars: char.NewTable(), Now: func() time.Time {
		now = now.Add(time.Millisecond)
		return now
	}}
	tree := e.New(nil, Verbose)
	tree.Print = func(line string) { steps = append(steps, line) }
	if got := tree.Expand(strings.Repeat("a#{l:b}", 200)); !strings.HasPrefix(got, "abab") || len(got) > 200 {
		t.Errorf("got %q", got)
	}
	if !slices.Contains(steps, "# reached time limit (100)") {
		t.Errorf("no step tells of the limit: %q", steps[max(0, len(steps)-5):])
	}
}

// TestRegexLimit checks that a search that takes too many steps gives a line
// for the log, that m/r gives 0 and that s leaves the text as it is (D120).
func TestRegexLimit(t *testing.T) {
	t.Parallel()
	const slow = `^(.*)(.*)(.*)(.*)(.*)(.*)\6\5\4\3\2\1$`
	text := strings.Repeat("a", 120) + "b"
	const msg = "': the regular expression takes too many steps"
	for _, tt := range []struct{ format, want, step string }{
		{"#{m/r:" + slow + "," + text + "}", "0", "# matching '" + slow + msg},
		{"#{s/" + slow + "/x/:#{l:" + text + "}}", text, "# replacing '" + slow + msg},
	} {
		var steps []string
		now := time.Unix(100, 0)
		e := &Engine{Chars: char.NewTable(), Now: func() time.Time { return now }}
		tree := e.New(nil, Verbose)
		tree.Print = func(line string) { steps = append(steps, line) }
		if got := tree.Expand(tt.format); got != tt.want {
			t.Errorf("%s = %q, want %q", tt.format, got, tt.want)
		}
		if !slices.Contains(steps, tt.step) {
			t.Errorf("%s: no step %q in %q", tt.format, tt.step, steps)
		}
	}
}

func TestAnimation(t *testing.T) {
	t.Parallel()
	now := time.UnixMilli(1200)
	e := &Engine{Chars: char.NewTable(), Now: func() time.Time { return now }}
	tree := e.New(nil, Status)
	redraws := 0
	tree.Animate = func() { redraws++ }
	for _, test := range []struct {
		format, want string
		redraws      int
	}{
		{"#{A:a,b,c}", "a", 1},
		{"#{A:a,b,c,d,e}", "c", 1},
		{"#{A/4:a,b}", "b", 1},
		{"#{A/0:a,b,c,d,e}", "c", 1},
		{"#{A:one}", "one", 0},
		{"#{A:}", "", 0},
	} {
		redraws = 0
		if got := tree.Expand(test.format); got != test.want || redraws != test.redraws {
			t.Errorf("%s: got %q and %d redraws, want %q and %d", test.format, got, redraws, test.want, test.redraws)
		}
	}
	if got := e.New(nil, 0).Expand("#{A:a,b}"); got != "" {
		t.Errorf("outside a status line: got %q", got)
	}
}

// runner stands for the programs of the jobs.
type runner struct {
	fail     bool
	commands []string
	outputs  []*Output
	stopped  int
}

func (r *runner) run(command string, out *Output) (func(), bool) {
	r.commands = append(r.commands, command)
	r.outputs = append(r.outputs, out)
	return func() { r.stopped++ }, !r.fail
}

func write(t *testing.T, o *Output, s string) {
	t.Helper()
	if n, err := o.Write([]byte(s)); n != len(s) || err != nil {
		t.Errorf("writing %q: %d, %v", s, n, err)
	}
}

func TestJobs(t *testing.T) {
	t.Parallel()
	now := time.Unix(1000, 0)
	e := &Engine{Chars: char.NewTable(), Now: func() time.Time { return now }}
	r := &runner{}
	redraws := 0
	jobs := NewJobs(r.run, func() { redraws++ })
	value := "1"
	expand := func(flags Flags) string {
		t.Helper()
		tree := e.New(nil, flags)
		tree.Jobs = jobs
		tree.Add("value", value)
		return tree.ExpandTime("<#(echo #{value} #(no) %%H)>")
	}
	expect := func(got, want string, commands int) {
		t.Helper()
		if got != want || len(r.commands) != commands {
			t.Errorf("got %q after %d commands, want %q after %d", got, len(r.commands), want, commands)
		}
	}

	expect(expand(NoJobs), "<>", 0)
	expect(expand(0), "<>", 1)
	if r.commands[0] != "echo 1  %H" {
		t.Errorf("ran %q", r.commands[0])
	}
	expect(expand(0), "<>", 1)
	now = now.Add(2 * time.Second)
	expect(expand(0), "<<'echo 1  %H' not ready>>", 1)

	write(t, r.outputs[0], "one\ntw")
	expect(expand(0), "<one>", 1)
	write(t, r.outputs[0], "o #{value}\r\n\nrest")
	expect(expand(0), "<two 1>", 1)
	if redraws != 0 {
		t.Errorf("%d redraws without a status line", redraws)
	}
	expect(expand(Status|Force), "<two 1>", 1)
	write(t, r.outputs[0], "\n\x00x\n")
	expect(expand(Status), "<>", 1)
	if redraws != 1 {
		t.Errorf("%d redraws, want 1", redraws)
	}
	write(t, r.outputs[0], "last #(no) %H")
	if err := r.outputs[0].Close(); err != nil || redraws != 2 {
		t.Errorf("closing: %v, %d redraws", err, redraws)
	}
	expect(expand(0), "<last  %H>", 1)
	write(t, r.outputs[0], "late\n")
	expect(expand(0), "<last  %H>", 1)

	// The job runs again in the next second, with force, or when its command
	// changes, which stops the old one.
	now = now.Add(time.Second)
	expect(expand(0), "<last  %H>", 2)
	if err := r.outputs[1].Close(); err != nil {
		t.Error(err)
	}
	expect(expand(0), "<>", 2)
	expect(expand(Force), "<>", 3)
	value = "2"
	expect(expand(0), "<>", 4)
	if r.stopped != 1 {
		t.Errorf("%d commands stopped, want 1", r.stopped)
	}
	write(t, r.outputs[2], "old\n")
	expect(expand(0), "<>", 4)

	jobs.Tidy(now.Add(59 * time.Minute))
	expect(expand(0), "<>", 4)
	jobs.Tidy(now.Add(time.Hour))
	if r.stopped != 2 {
		t.Errorf("%d commands stopped, want 2", r.stopped)
	}
	r.fail = true
	expect(expand(0), "<<'echo 2  %H' didn't start>>", 5)
	jobs.Close()
	if r.stopped != 2 {
		t.Errorf("stopped a command that did not run")
	}
}

func TestGridText(t *testing.T) {
	t.Parallel()
	chars := char.NewTable()
	g := grid.NewPool(chars, time.Unix(0, 0)).New(10, 3, 100)
	put := func(x, y int, text string, link uint32) {
		for _, d := range chars.Split(text) {
			c := grid.DefaultCell()
			c.Data, c.Link = d, link
			g.SetCell(x, y, &c)
			for i := 1; i < int(d.Width); i++ {
				g.SetPadding(x+i, y, colour.Default)
			}
			x += int(d.Width)
		}
	}
	links := grid.NewLinkPool().NewLinks()
	put(0, 0, "ab, 中文de", links.Put("http://x", ""))
	put(0, 1, "fg hi", 0)
	g.Line(0).Flags |= grid.LineWrapped

	for _, test := range []struct {
		x, y int
		want string
	}{{0, 0, "ab"}, {1, 0, "ab"}, {4, 0, "中文defg"}, {5, 0, "中文defg"}, {1, 1, "中文defg"}, {4, 1, "hi"}, {3, 2, ""}} {
		if got := Word(g, test.x, test.y, ","); got != test.want {
			t.Errorf("the word at %d,%d: got %q, want %q", test.x, test.y, got, test.want)
		}
	}
	if got := Line(g, 0); got != "ab, 中文de" {
		t.Errorf("the line: got %q", got)
	}
	if got := Hyperlink(g, 5, 0, links); got != "http://x" {
		t.Errorf("the link: got %q", got)
	}
	if got := Hyperlink(g, 0, 1, links) + Hyperlink(g, 5, 0, nil); got != "" {
		t.Errorf("no link: got %q", got)
	}
}

func FuzzExpand(f *testing.F) {
	for _, text := range fixedFormats()[:120] {
		f.Add(text, uint8(0))
	}
	f.Fuzz(func(t *testing.T, text string, flags uint8) {
		w := newWorld(t)
		for _, o := range userOptions {
			w.globals.Session.SetText(o[0], o[1], false)
		}
		start := time.Now()
		w.engine.Now = time.Now
		tree := w.engine.New(w, Flags(flags)|Verbose)
		tree.Print = func(string) {}
		tree.Jobs = NewJobs(func(string, *Output) (func(), bool) { return nil, false }, nil)
		out := tree.ExpandTime(text)
		if strings.Contains(out, "\x00") {
			t.Errorf("%q has a zero byte", out)
		}
		if spent := time.Since(start); spent > 5*time.Second {
			t.Errorf("took %v", spent)
		}
	})
}
