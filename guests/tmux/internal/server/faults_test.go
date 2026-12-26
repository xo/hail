//go:build unix

package server

import (
	"fmt"
	"testing"
)

// These tests hold what TestSameInput found. C tmux gave each answer.

func (p *copyPane) wantCursor(x, y int) {
	p.t.Helper()
	if p.base.X != x || p.base.Y != y {
		p.t.Errorf("the cursor is at %d,%d, want %d,%d", p.base.X, p.base.Y, x, y)
	}
}

func (p *copyPane) resize(width, height int) {
	p.t.Helper()
	p.run(copyStep{1, "@resize", []string{fmt.Sprint(width), fmt.Sprint(height)}})
}

// A line with an image keeps its cursor when the pane gets narrower. An image
// at such a cursor moves it as any other.
func TestImagePastTheLastColumn(t *testing.T) {
	const sixel = "\x1bPq#1;2;50;50;50!5A\x1b\\"
	p := newCopyPane(t, 40, 12, "\x1b_Ga=T,f=24,s=1,v=1,C=1;AAAA\x1b\\qqqxxx")
	p.resize(1, 12)
	p.wantCursor(6, 0)
	p.received([]byte(sixel))
	p.wantCursor(0, 1)
}

// A window that starts again gives its pane its whole size, and then takes the
// columns of the scrollbar away. The program and the hooks see both sizes.
func TestRespawnWindowResizesTwice(t *testing.T) {
	_, c := coreServer(t)
	coreRun(t, c, c.queue, "set-option -w pane-scrollbars on")
	p := c.session.current.window.active
	before := p.base.Grid.ScrollGeneration
	coreRun(t, c, c.queue, "respawn-window -k -E")
	if n := p.base.Grid.ScrollGeneration - before; n != 2 || p.width != 79 {
		t.Errorf("%d reflows to the width %d, want 2 to 79", n, p.width)
	}
}

// The sessions of a group lose a window one after the other. A client whose
// session already has its new links hears that the window is not linked.
func TestNotesOfAGroup(t *testing.T) {
	s, c := coreServer(t)
	s.startNotifications()
	coreRun(t, c, c.queue, "new-window -d -t :5 '' ; new-session -d -s group -t one")
	ct := attachControlTest(t, c.session, c.session.current.window.active)
	coreRun(t, c, c.queue, "kill-window -t group:5")
	const want = "%window-close @1\n%window-add @0\n%unlinked-window-close @1\n"
	if got := ct.finish(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
