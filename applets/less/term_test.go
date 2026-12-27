package less

import (
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// TestNoDatabase loads the strings of a terminal on a system without a database
// of terminals. One that acts as xterm must move the cursor.
func TestNoDatabase(t *testing.T) {
	for term, want := range map[string]bool{
		"xterm": true, "xterm-256color": true, "screen": true, "tmux-256color": true, "vt100": false, "dumb": false, "xtermite": false,
	} {
		inv := &applet.Invocation{FS: vfs.NewMem(), Dir: "/", Env: applet.Environ{"TERM=" + term}}
		if c := loadCaps(inv); (c.cup != "") != want {
			t.Errorf("TERM=%s moves the cursor: %t, want %t", term, !want, want)
		}
	}
	if !likeXterm("", "windows") || likeXterm("", "linux") {
		t.Error("only on Windows, a terminal without a name is an xterm")
	}
}
