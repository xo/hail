package layout

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// newModel returns a window of 80 by 24 with a number of tiled panes.
func newModel(t testing.TB, panes int) (*server, *window) {
	t.Helper()
	s := &server{settings: Settings{
		MainPaneWidth: "80", MainPaneHeight: "24", OtherPaneWidth: "0", OtherPaneHeight: "0", TiledMinColumns: 1,
	}, scrollbar: [2]int{1, 0}}
	w := s.newWindow(s.newPane(), 80, 24)
	w.l.Init(w.panes[0])
	for range panes - 1 {
		if err := s.newPaneCommand(w, w.active, args{}, false); err != nil {
			t.Fatal(err)
		}
	}
	return s, w
}

func sum(body string) string { return fmt.Sprintf("%04x,%s", checksum(body), body) }

func TestPreset(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name string
		want int
	}{
		{"even-horizontal", 0},
		{"even-v", 1},
		{"main-horizontal", 2},
		{"main-vertical-m", 5},
		{"t", 6},
		{"main-", -1},
		{"", -1},
		{"other", -1},
	} {
		if got, ok := Preset(test.name); got != test.want || ok != (test.want >= 0) {
			t.Errorf("Preset(%q): expected %d, got: %d, %t", test.name, test.want, got, ok)
		}
	}
}

func TestParseErrors(t *testing.T) {
	t.Parallel()
	deep := func(n int) string {
		return sum(strings.Repeat("80x24,0,0{", n) + "80x24,0,0" + strings.Repeat("}", n))
	}
	leaf := `{"t":"p","w":80,"h":24,"x":0,"y":0,"i":0}`
	node := func(cells string) string {
		return `{"V":2,"L":{"t":"v","w":80,"h":24,"x":0,"y":0,"c":[` + cells + `]}}`
	}
	for _, test := range []struct{ text, want string }{
		{"", "malformed layout header"},
		{"12345,80x24,0,0", "malformed layout header"},
		{"0000,80x24,0,0", "invalid layout checksum"},
		{sum("80x24,0"), "invalid layout"},
		{sum("0x24,0,0"), "invalid layout"},
		{sum("10001x24,0,0"), "invalid layout"},
		{sum("80x24,0,0,1]"), "trailing data"},
		{deep(maxDepth + 1), "invalid layout"},
		{sum("80x24,0,0,1"), "have 2 panes but need 1"},
		{sum("80x24,0,0[80x12,0,0,80x3,0,13]"), ""},
		{sum("80x24,0,0[80x12,0,0,70x11,0,13]"), "size mismatch after applying layout"},
		{`{"V":2,"L":` + leaf + `}`, "have 2 panes but need 1"},
		{node(leaf), "nodes must have more than one child"},
		{node(leaf + "," + leaf), "duplicate pane index"},
		{node(strings.Replace(leaf, `"p"`, `"q"`, 1)), "nodes must have more than one child"},
		{`{"V":2,"L":{"t":"q"}}`, `unknown cell type "q"`},
		{`{"V":2,"L":{"t":"p","w":0,"h":24,"x":0,"y":0,"i":0}}`, "invalid width 0"},
		{`{"V":3,"L":` + leaf + `}`, "version mismatch"},
	} {
		_, w := newModel(t, 2)
		_, err := w.l.Parse(test.text)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != test.want {
			t.Errorf("Parse(%.60q): expected %q, got: %q", test.text, test.want, got)
		}
	}
}

// TestSmallWindow has the commands for which C tmux dies.
func TestSmallWindow(t *testing.T) {
	t.Parallel()
	t.Run("tiled", func(t *testing.T) {
		t.Parallel()
		_, w := newModel(t, 4)
		w.l.Select(1)
		w.l.Resize(2, 2)
		w.l.Select(6)
		if sx, sy := w.l.Size(); sx > 20 || sy > 20 {
			t.Errorf("expected a small window, got: %dx%d", sx, sy)
		}
	})
	t.Run("floating split", func(t *testing.T) {
		t.Parallel()
		s, w := newModel(t, 1)
		if err := s.newPaneCommand(w, w.active, args{'x': "70", 'y': "20"}, true); err != nil {
			t.Fatal(err)
		}
		w.l.Resize(4, 24)
		err := s.newPaneCommand(w, w.active, args{'h': ""}, false)
		if err == nil || err.Error() != "no space for a new pane" {
			t.Errorf("expected no space, got: %v", err)
		}
	})
	t.Run("floating row", func(t *testing.T) {
		t.Parallel()
		s, w := newModel(t, 2)
		p := w.active
		if err := s.newPaneCommand(w, p, args{'h': ""}, false); err != nil {
			t.Fatal(err)
		}
		for _, o := range []*pane{p, w.active} {
			if err := s.float(w, o, args{}); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.newPaneCommand(w, w.panes[0], args{'h': "", 'f': ""}, false); err != nil {
			t.Errorf("expected no error, got: %v", err)
		}
		if err := w.check(); err != nil {
			t.Error(err)
		}
	})
}

func TestBorderAt(t *testing.T) {
	t.Parallel()
	_, w := newModel(t, 2)
	if c := w.l.BorderAt(10, 12); c == nil || c.Pane() != w.panes[0] {
		t.Errorf("expected the border of the first pane, got: %v", c)
	}
	for _, y := range []int{0, 11, 13, 23, 99, -1} {
		if c := w.l.BorderAt(10, y); c != nil {
			t.Errorf("expected no border in line %d, got: %v", y, c.Geometry())
		}
	}
}

// FuzzParse applies each text that Parse takes to a window with a floating
// pane, and reads the text of the result again.
func FuzzParse(f *testing.F) {
	_, w := newModel(f, 4)
	for _, s := range []string{
		w.l.Dump(w.l.Root(), false), w.l.Dump(w.l.Root(), true),
		sum("80x24,0,0{40x24,0,0,1,39x24,41,0[39x12,41,0,39x11,41,13]}"),
		`{"V":2,"L":{"t":"p","w":80,"h":24,"x":0,"y":0,"i":0}}`,
	} {
		f.Add(s)
		f.Add(strings.ReplaceAll(s, "24", "9"))
	}
	f.Fuzz(func(t *testing.T, text string) {
		if len(text) > 1024 {
			return
		}
		// A loop without an end does not fail a fuzz target by itself.
		watch := time.AfterFunc(5*time.Second, func() { panic(fmt.Sprintf("no end for %q", text)) })
		defer watch.Stop()
		s, w := newModel(t, 3)
		if err := s.newPaneCommand(w, w.active, args{}, true); err != nil {
			t.Fatal(err)
		}
		if i := strings.IndexByte(text, ','); i >= 0 && !strings.HasPrefix(text, "{") {
			text = sum(text[i+1:])
		}
		parsed, err := w.l.Parse(text)
		if err != nil {
			return
		}
		s.apply(w, parsed)
		if err := w.check(); err != nil {
			t.Fatal(err)
		}
		dump := w.l.Dump(w.l.Root(), false)
		if _, err := w.l.Parse(dump); err != nil {
			t.Fatalf("expected no error, got: %v for %s", err, dump)
		}
	})
}
