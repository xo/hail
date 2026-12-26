package server

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// TestTreeOracle opens the modes with a list in both programs, types the same
// random keys and compares the pane.
func TestTreeOracle(t *testing.T) {
	const windows = `set -g automatic-rename off
set -g allow-rename off
set -g window-size manual
set -g default-command "exec sleep 1000"
rename-window -t 0:0 main
new-window -d -t 0: -n one "exec sleep 1000"
new-window -d -t 0: -n two "exec sleep 1000"
resize-window -t 0:0 -x 80 -y 23
resize-window -t 0:1 -x 80 -y 23
resize-window -t 0:2 -x 80 -y 23
new-session -d -s other -n three -x 80 -y 23 "exec sleep 1000"
set-buffer -b first "some text"
set-buffer -b second "two\nlines"
set-buffer -b third "third"
set -g @user "value of the user"
set-window-option -t 0:0 @own yes
`
	// The keys can rename the session, so the commands use its number.
	common := strings.Fields(`Up Down Down Down j k g G Home End PPage NPage Left Right Right h l - + M-- M-+ t t T C-t O r v v C-h
		0 1 2 M-a`)
	tests := []struct {
		name, keys, typed string
		commands          []string
	}{
		{"tree", "s R x X : / f < > H m M S-Up S-Down", "zz", []string{
			"choose-tree -t '$0:0' -F '#{window_name}'", "choose-tree -t '$0:0' -s -F x", "choose-tree -t '$0:0' -wr -F '#{window_index}'", "choose-tree -t '$0:0' -f '#{m:*o*,#{window_name}}' -F '#{window_name}'",
			"choose-tree -t '$0:0' -NN -O name -F '#{session_name}'",
		}},
		{"buffer", "d D / f", "ir", []string{"choose-buffer -t '$0:0' -F '#{buffer_name}'", "choose-buffer -t '$0:0' -N -O size -F x"}},
		{"options", "C d D u U a s w S Enter Enter / H", "5n", []string{
			"customize-mode -t '$0:0' -f '#{m:mess*,#{option_name}}'", "customize-mode -t '$0:0' -f '#{m:@*,#{option_name}}'",
			"customize-mode -t '$0:0' -f '#{m:visual*,#{option_name}}'", "customize-mode -t '$0:0' -f '#{m:update*,#{option_name}}'",
		}},
	}
	for n, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			o := newOracle(t)
			_, c := newTestServer(t)
			c.session.current.window.active.base.Mode |= screen.ModeCursor // the pane is empty
			o.both(c, windows)
			for i := range colour.ThemeCount {
				for _, theme := range []colour.Theme{colour.ThemeLight, colour.ThemeDark} {
					o.both(c, "set -s "+colour.ThemeOption(i, theme)+" "+colour.ThemeTerminal(i).String())
				}
			}
			r := rand.New(rand.NewPCG(uint64(n), testSeed()))
			keys := append(strings.Fields(tt.keys), common...)
			steps := 0
			for i := range 12 {
				command := tt.commands[i%len(tt.commands)]
				o.both(c, "switch-client -t '$0:0'")
				o.both(c, command)
				var typed []string
				o.about = func() string { return fmt.Sprintf("%s, keys %q", command, typed) }
				for range 15 {
					p := c.session.current.window.active
					if len(p.modes) == 0 {
						break
					}
					scr := p.view.Shown
					area := shownArea{}
					for y := range scr.SY() {
						area.rows = append(area.rows, screenLooks(scr, y))
					}
					steps++
					if !o.expect(o.about(), area, scr.X, scr.Y) {
						return
					}
					k := keys[r.IntN(len(keys))]
					if treeAsks(p.modes[0]) {
						// No answer is y, so that the first session stays.
						k = []string{"Enter", "Escape", "C-u", string(tt.typed[0]), string(tt.typed[1])}[r.IntN(5)]
					}
					typed = append(typed, k)
					o.send(c, k)
				}
				for len(c.session.current.window.active.modes) > 0 {
					o.send(c, "Escape")
				}
			}
			t.Logf("compared %d states", steps)
		})
	}
}

// treeAsks reports whether a prompt is open in a mode with a list.
func treeAsks(m mode) bool {
	switch m := m.(type) {
	case *treeMode:
		return m.tree.prompt != nil
	case *bufferMode:
		return m.tree.prompt != nil
	case *customizeMode:
		return m.tree.prompt != nil
	}
	return false
}

func TestTreeStrip(t *testing.T) {
	for _, tt := range []struct {
		offset, total, current, width int
		want                          treeStrip
		rest                          int
	}{
		{0, 3, 0, 90, treeStrip{left: -1, right: -1, end: 3, each: 30}, 0},
		{0, 9, 0, 80, treeStrip{left: -1, right: 77, end: 3, each: 25}, 2},
		{0, 9, 4, 80, treeStrip{left: 2, right: 77, start: 3, end: 6, each: 24}, 2},
		{0, 9, 8, 80, treeStrip{left: 2, right: -1, start: 6, end: 9, each: 25}, 2},
		{-9, 9, 4, 80, treeStrip{offset: -3, left: -1, right: 77, end: 3, each: 25}, 2},
		{9, 9, 4, 80, treeStrip{offset: 3, left: 2, right: -1, start: 6, end: 9, each: 25}, 2},
	} {
		st := treeStrip{offset: tt.offset}
		if rest := st.place(tt.total, tt.current, tt.width); st != tt.want || rest != tt.rest {
			t.Errorf("%d of %d in %d: got %+v and %d, want %+v and %d", tt.current, tt.total, tt.width, st, rest, tt.want, tt.rest)
		}
	}
}

func TestCustomizeText(t *testing.T) {
	if got := choiceText([]string{"off", "on"}); got != "off, on" {
		t.Errorf("choices: %q", got)
	}
	if got := choiceText([]string{strings.Repeat("a", 300)}); got != strings.Repeat("a", 253) {
		t.Errorf("long choices: %d bytes", len(got))
	}
	for _, tt := range []struct {
		text, word, rest string
		ok               bool
	}{{"a b c", "a", "b c", true}, {"a\t  b", "a", "b", true}, {"a", "", "", false}, {" a", "", "", false}, {"a ", "a", "", false}} {
		if word, rest, ok := cutWord(tt.text); word != tt.word || rest != tt.rest || ok != tt.ok {
			t.Errorf("%q: got %q %q %v", tt.text, word, rest, ok)
		}
	}
}
