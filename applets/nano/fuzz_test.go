package nano

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// FuzzKeys runs the editor on random keys (D55). Each run must not panic,
// must not hang, must give the terminal back its mode, and must write no
// file but on a save that the keys ask for, or NAME.save after the hang up
// that ends each run. Each wait has a bound (rule 15 of AGENTS.md).
func FuzzKeys(f *testing.F) {
	for _, s := range []string{
		"abc\r\x0b\x15\x1bu\x1be",
		"\x17b\r\x1bw\x1c" + "b\rx\ra",
		"\x1e\x1b[C\x1b[C\x0b\x1b6\x1b[200~p\rq\x1b[201~",
		"\x1f2,3\r\x03\x07\x16\x18",
		"\x1b[B\x1b[6~\x1b[5~\x1b/\x1b\\\x05\x01\x7f\x04",
		"\x0f\rx\x13",
		"\x12f\r\x18n",
		"\x1b\x1b[\x1bO\x1b[1;",
		"\t中́\xff\x01",
	} {
		f.Add([]byte(s), uint8(3))
	}
	f.Fuzz(func(t *testing.T, keys []byte, parts uint8) {
		if len(keys) > 4096 {
			return
		}
		fuzzRun(t, keys, int(parts%8)+1)
	})
}

// fuzzRun runs the editor on f in a tree of two files, types keys in parts
// reads, hangs up, and checks the properties of the run.
func fuzzRun(t *testing.T, keys []byte, parts int) {
	mem := vfs.NewMem()
	if err := mem.Mkdir("w", 0o777); err != nil {
		t.Fatal(err)
	}
	files := []applettest.File{{Path: "f", Data: "one\ntwo\r\nthree"}, {Path: "g", Data: "g\n"}}
	if err := applettest.MakeTree(mem, "w", files, 0o022); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, mem)
	// ^O, ^S and ^X are the keys that save. ^X saves only after Y.
	all := string(keys)
	saves := bytes.ContainsAny(keys, "\x0f\x13\x18")
	tty := applettest.NewConsole(applet.WinSize{Rows: 8, Cols: 30})
	inv := &applet.Invocation{
		Args: []string{"nano", "f"}, Stdin: tty, Stdout: tty, Stderr: tty,
		FS: applettest.System(mem), Dir: applettest.Dir, Env: applet.Environ([]string{"TERM=xterm"}),
		Host: applet.SystemHost(), Applet: "nano",
	}
	inv.Host.Terms = tty.Terms
	done := make(chan any, 1)
	go func() {
		defer func() { done <- recover() }()
		Nano.Run(context.Background(), inv)
	}()
	if err := tty.WaitOpened(wait); err != nil {
		t.Fatal(err)
	}
	ended := false
	size := max(len(keys)/parts, 1)
	for len(keys) > 0 && !ended {
		n := min(size, len(keys))
		tty.Type(string(keys[:n]))
		keys = keys[n:]
		ended = idleOrDone(t, tty, done)
	}
	tty.Hangup()
	select {
	case v := <-done:
		if v != nil {
			t.Fatalf("panic: %v", v)
		}
	case <-time.After(wait):
		t.Fatal("the editor did not end after the hang up")
	}
	if _, raw := tty.Mode(); raw || tty.Opened() {
		t.Error("the editor did not give the terminal back its mode")
	}
	after := snapshot(t, mem)
	for _, name := range slices.Sorted(maps.Keys(after)) {
		if old, ok := before[name]; ok && old == after[name] {
			continue
		}
		if strings.HasPrefix(name, "w/f.save") || saves {
			continue
		}
		t.Errorf("the run wrote %s, and the keys %q ask for no save", name, all)
	}
	for name := range before {
		if _, ok := after[name]; !ok {
			t.Errorf("the run removed %s", name)
		}
	}
}

// snapshot returns the files under w of mem, by their paths.
func snapshot(t *testing.T, mem *vfs.Mem) map[string]string {
	t.Helper()
	m := map[string]string{}
	err := fs.WalkDir(mem, "w", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(mem, p)
		if err != nil {
			return fmt.Errorf("reading %s: %w", p, err)
		}
		m[p] = string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// idleOrDone waits until the editor waits for a key, or ends, for at most
// wait. It reports whether the editor ended, and fails when it does
// neither.
func idleOrDone(t *testing.T, tty *applettest.Console, done chan any) bool {
	t.Helper()
	for range int(wait / (20 * time.Millisecond)) {
		select {
		case v := <-done:
			done <- v
			return true
		default:
		}
		if tty.WaitIdle(20*time.Millisecond) == nil {
			return false
		}
		// A ^Z in the keys stops the editor. It goes on, as after fg.
		if tty.WaitStopped(0) == nil {
			if _, raw := tty.Mode(); raw {
				t.Fatal("the terminal kept the raw mode while the editor is stopped")
			}
			tty.Continue()
		}
	}
	t.Fatalf("the editor neither waits for a key nor ends in %v", wait)
	return false
}

// FuzzArgs runs the editor on random arguments, split at each NUL, and
// hangs up at once (D55). Each run must not panic, must end, must give the
// terminal back its mode, and must change no file, because no key edits
// the text.
func FuzzArgs(f *testing.F) {
	for _, s := range []string{
		"f", "+2,3\x00f", "-T\x000", "-T\x00999999999999999999", "--tabsize=-1",
		"-vR\x00g", "--\x00-f", "+\x00f", "a\x00b", "--help", "--version", "--applet=nano",
		"--finalnewline\x00-E\x00-x\x00-c\x00f", "-L\x00\xff\n", "dir", "\x00",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 1024 {
			return
		}
		mem := vfs.NewMem()
		if err := mem.Mkdir("w", 0o777); err != nil {
			t.Fatal(err)
		}
		files := []applettest.File{{Path: "f", Data: "one\ntwo"}, {Path: "g", Data: "g\r\n"}, {Path: "dir", Dir: true}, {Path: "dir/x", Data: "x"}}
		if err := applettest.MakeTree(mem, "w", files, 0o022); err != nil {
			t.Fatal(err)
		}
		before := snapshot(t, mem)
		tty := applettest.NewConsole(applet.WinSize{Rows: 6, Cols: 20})
		inv := &applet.Invocation{
			Args: append([]string{"nano"}, strings.Split(s, "\x00")...), Stdin: tty, Stdout: tty, Stderr: tty,
			FS: applettest.System(mem), Dir: applettest.Dir, Env: applet.Environ([]string{"TERM=xterm"}),
			Host: applet.SystemHost(), Applet: "nano",
		}
		inv.Host.Terms = tty.Terms
		done := make(chan any, 1)
		go func() {
			defer func() { done <- recover() }()
			Nano.Run(context.Background(), inv)
		}()
		// The editor opens its terminal, or ends on an error first.
		select {
		case v := <-done:
			done <- v
		case <-time.After(wait):
			t.Fatal("the editor did not end")
		case <-opened(tty):
		}
		tty.Hangup()
		select {
		case v := <-done:
			if v != nil {
				t.Fatalf("panic: %v", v)
			}
		case <-time.After(wait):
			t.Fatal("the editor did not end after the hang up")
		}
		if _, raw := tty.Mode(); raw || tty.Opened() {
			t.Error("the editor did not give the terminal back its mode")
		}
		after := snapshot(t, mem)
		if !maps.Equal(before, after) {
			t.Errorf("the arguments %q changed the files", s)
		}
	})
}

// opened returns a channel that closes when the editor waits for its first
// key, or after wait.
func opened(tty *applettest.Console) <-chan struct{} {
	ch := make(chan struct{})
	go func() {
		defer close(ch)
		_ = tty.WaitIdle(wait)
	}()
	return ch
}
