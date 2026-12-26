package options

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
)

func TestInheritance(t *testing.T) {
	t.Parallel()
	g := NewGlobals(nil)
	window := g.Window.NewChild()
	pane := window.NewChild()
	if o := pane.Get("cursor-color"); o == nil || o.Owner() != g.Window || o.Name() != "cursor-colour" {
		t.Fatalf("expected the global option by its old name, got: %+v", o)
	}
	window.SetText("cursor-colour", "red", false)
	if v := pane.Text("cursor-colour"); v != "red" {
		t.Errorf("expected red from the window, got: %q", v)
	}
	other := g.Window.NewChild()
	pane.SetParent(other)
	if v := pane.Text("cursor-colour"); v != "" || pane.Parent() != other {
		t.Errorf("expected the value of the other window, got: %q", v)
	}
	if err := window.Local("cursor-colour").Remove(""); err != nil || window.Local("cursor-colour") != nil {
		t.Errorf("expected no option after the change, got: %v", err)
	}
	g.Window.SetText("cursor-colour", "blue", false)
	if err := g.Window.Local("cursor-colour").Remove(""); err != nil || g.Window.Text("cursor-colour") != "" {
		t.Errorf("expected the default after the change, got: %v", err)
	}
}

func TestInvalidTextLeavesTheValueOfTheParent(t *testing.T) {
	t.Parallel()
	g := NewGlobals(nil)
	s := g.Session.NewChild()
	err := s.Parse(Lookup("status-style"), "status-style", "bg=nothing", true, false)
	if err == nil || err.Error() != "invalid style: bg=nothing" {
		t.Errorf("expected an invalid style, got: %v", err)
	}
	if o := s.Local("status-style"); o == nil || o.Text() != g.Session.Text("status-style") {
		t.Errorf("expected the value of the parent, got: %+v", o)
	}
}

type monitor struct{ stopped int }

func (m *monitor) Stop() { m.stopped++ }

func TestMonitorsStop(t *testing.T) {
	t.Parallel()
	g := NewGlobals(nil)
	s := g.Session.NewChild()
	var list [4]monitor
	for i, name := range []string{"@a", "@b", "@c", "@d"} {
		s.SetText(name, "", false).SetMonitor(&list[i])
	}
	if err := s.Local("@a").Remove(""); err != nil {
		t.Errorf("expected no error, got: %v", err)
	}
	s.Local("@b").SetMonitor(nil)
	s.SetText("@c", "x", false)
	if s.Local("@c").Monitor() != &list[2] {
		t.Error("expected the monitor after a change of the value")
	}
	s.StopMonitors()
	s.StopMonitors()
	if list != [4]monitor{{1}, {0}, {1}, {1}} {
		t.Errorf("expected each monitor to stop one time, got: %v", list)
	}
}

func TestFired(t *testing.T) {
	t.Parallel()
	o := NewGlobals(nil).Session.Get("alert-bell")
	if n, at := o.Fired(); n != 0 || !at.IsZero() {
		t.Errorf("expected no run, got: %d at %v", n, at)
	}
	now := time.Unix(5, 0)
	o.Fire(now)
	o.Fire(now)
	if n, at := o.Fired(); n != 2 || !at.Equal(now) {
		t.Errorf("expected two runs, got: %d at %v", n, at)
	}
}

func TestChanged(t *testing.T) {
	t.Parallel()
	g := NewGlobals(nil)
	for def := range Definitions() {
		for _, s := range []*Set{g.Server, g.Session, g.Window} {
			if o := s.Local(def.Name); o != nil && o.Changed("") {
				t.Errorf("%s: expected the default", def.Name)
			}
		}
	}
	o := g.Session.Local("update-environment")
	if o.Changed("0") || o.Changed("99") {
		t.Error("expected the default items")
	}
	if err := errors.Join(o.SetItem("0", "X", false), o.SetItem("99", "Y", false), o.RemoveItem("1")); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]bool{"": true, "0": true, "1": true, "2": false, "99": true} {
		if got := o.Changed(key); got != want {
			t.Errorf("%q: expected %t, got: %t", key, want, got)
		}
	}
	if !g.Session.SetText("@a", "", false).Changed("") {
		t.Error("expected a change for an option of the user")
	}
}

func TestStyles(t *testing.T) {
	t.Parallel()
	g := NewGlobals(nil)
	calls := 0
	expand := func(s string) string {
		calls++
		return strings.ReplaceAll(s, "#{x}", "red")
	}
	s := g.Window.NewChild()
	s.SetText("window-style", "fg=#{x},bold", false)
	for range 2 {
		if c := s.StyleCell("window-style", expand); c.FG != 1 || c.Attr != colour.AttrBright {
			t.Errorf("expected bold red, got: %+v", c)
		}
	}
	if calls != 2 {
		t.Errorf("expected a format to expand each time, got: %d", calls)
	}
	s.SetText("window-style", "fg=blue", false)
	c := grid.DefaultCell()
	c.BG = 3
	if sy := s.AddStyle(&c, "window-style", expand); c.FG != 4 || c.BG != 3 || sy.String() != "fg=blue" || calls != 2 {
		t.Errorf("expected blue on yellow without a format, got: %+v and %s", c, sy)
	}
	if s.Style("nothing", nil) != nil || s.Style("pane-colours", nil) != nil || s.Style("mode-keys", nil) != nil {
		t.Error("expected no style for an option that is not a text")
	}
	if sy := s.ScrollbarStyle(expand); sy.Width != 1 || sy.Pad != 0 || sy.Cell.FG == colour.Default {
		t.Errorf("expected the default scrollbar, got: %s", &sy)
	}
}

func TestArrays(t *testing.T) {
	t.Parallel()
	g := NewGlobals(nil)
	if got := g.Server.Texts("command-alias"); len(got) != 7 || got[0] != "split-pane=split-window" {
		t.Errorf("expected the default aliases, got: %q", got)
	}
	if g.Window.Colours("pane-colours") != nil {
		t.Error("expected no colours")
	}
	o := g.Window.Local("pane-colours")
	if err := o.Assign("red,blue"); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(o.SetItem("300", "red", false), o.SetItem("x", "red", false), o.SetItem("255", "terminal", false)); err != nil {
		t.Fatal(err)
	}
	got := g.Window.Colours("pane-colours")
	if len(got) != 3 || got[0] != 1 || got[1] != 4 || got[255] != colour.Terminal {
		t.Errorf("expected three colours, got: %v", got)
	}
	if o.FreeKey() != "2" || o.Len() != 5 {
		t.Errorf("expected the free key 2, got: %s", o.FreeKey())
	}
}

// TestEffectsAgreeWithC reads the names in options_push_changes, so that a new
// one in a later version of C tmux makes the test fail.
func TestEffectsAgreeWithC(t *testing.T) {
	t.Parallel()
	source, err := os.ReadFile(filepath.Join("..", "..", "test", ".oracle", "current", "options.c"))
	if err != nil {
		t.Skipf("no reference, test/oracle/build.sh makes it: %v", err)
	}
	_, body, _ := strings.Cut(string(source), "\noptions_push_changes(")
	body, _, _ = strings.Cut(body, "\n}\n")
	var want, got []string
	for _, m := range regexp.MustCompile(`strcmp\(name, "([^"]+)"\)`).FindAllStringSubmatch(body, -1) {
		want = append(want, m[1])
	}
	slices.Sort(want)
	want = slices.Compact(want)
	for def := range Definitions() {
		if EffectsOf(def.Name) != 0 && !strings.Contains(def.Name, "-theme-") {
			got = append(got, def.Name)
		}
	}
	slices.Sort(got)
	if len(want) == 0 || !slices.Equal(got, want) {
		t.Errorf("expected effects for %q, got: %q", want, got)
	}
	for name, want := range map[string]Effects{
		"@x": ChangeStyle, "dark-theme-red": UpdateTheme, "light-theme-red": UpdateTheme, "status": StartStatusTimers | InvalidateScenes, "prefix": 0,
	} {
		if got := EffectsOf(name); got != want {
			t.Errorf("%s: expected %b, got: %b", name, want, got)
		}
	}
}

func TestNameError(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		"status-l": "ambiguous option: status-l", "nothing": "invalid option: nothing", "user-keys[]": "invalid option: user-keys[]", "": "invalid option: ",
	} {
		_, _, err := Match(text)
		if e := (*NameError)(nil); !errors.As(err, &e) || err.Error() != want {
			t.Errorf("expected %q, got: %v", want, err)
		}
	}
}

func FuzzMatch(f *testing.F) {
	for _, s := range []string{"status-format[1]", "@a[b]", "[", "x[]", "status", "command-alias[99999999999]"} {
		f.Add(s, "a,b c")
	}
	f.Fuzz(func(t *testing.T, text, value string) {
		name, key, err := Match(text)
		if err != nil || strings.HasPrefix(name, "@") {
			return
		}
		def := Lookup(name)
		if def == nil {
			t.Fatalf("%q: expected an option of the table, got: %q", text, name)
		}
		s := New(nil)
		o := s.AddDefault(def)
		before := o.Format("", false)
		if def.Flags&IsArray == 0 {
			if err := s.Parse(def, name, value, true, false); err != nil && s.Get(name).Format("", false) != before {
				t.Errorf("%q: expected no change with the error %v", value, err)
			}
			return
		}
		if key != "" && o.SetItem(key, value, false) == nil {
			if _, ok := o.Item(key); !ok {
				t.Errorf("%q: expected the item", text)
			}
		}
		_ = o.Assign(value)
		if !slices.IsSortedFunc(o.items, func(a, b item) int { return a.key.compare(b.key) }) {
			t.Errorf("%q: expected the keys in order", value)
		}
	})
}
