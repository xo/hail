package app

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/console"
)

// TestConsoleSessionResizeFirst checks that a session on the console gives
// a resize before the keys that came after it. The keys and the resize can
// both wait when Next starts, and the session must not give the keys
// first. Each pass changes the size, so that each pass has a resize.
func TestConsoleSessionResizeFirst(t *testing.T) {
	c := console.New(io.Discard, 80, 24)
	terms := newConsoleTerms(c)
	ts, err := terms.OpenSession(c, c, applet.SessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer ts.Close()
	if err := ts.SetMode(applet.Mode{}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for i := range 100 {
		cols := 81 + i%2
		c.Resize(cols, 24)
		c.Input([]byte("x"))
		ev, err := ts.Next(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if ev.Kind != applet.EventResize || int(ev.Size.Cols) != cols {
			t.Fatalf("pass %d: the first event is %+v, want a resize to %d columns", i, ev, cols)
		}
		ev, err = ts.Next(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if ev.Kind != applet.EventInput || string(ev.Input) != "x" {
			t.Fatalf("pass %d: the second event is %+v, want the key x", i, ev)
		}
	}
}
