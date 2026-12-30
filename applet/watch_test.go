//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly || windows

package applet

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// watchBound is the longest wait of a test for events. A test ends as soon as
// its events are there.
const watchBound = 20 * time.Second

// watchTest is a watch of the system in a test.
type watchTest struct {
	t *testing.T
	FileWatch
	names map[int]string
	seen  []string
}

// newWatchTest opens a watch.
func newWatchTest(t *testing.T) *watchTest {
	t.Helper()
	w, err := hostWatcher().OpenWatch()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return &watchTest{t: t, FileWatch: w, names: map[int]string{-1: "-"}}
}

// add watches the file path, whose events have the name name.
func (w *watchTest) add(name, path string, mask WatchMask) int {
	w.t.Helper()
	id, err := w.Add(path, mask)
	if err != nil {
		w.t.Fatal(err)
	}
	w.names[id] = name
	return id
}

// want waits until the events want came in their order. Other events can come
// in between.
func (w *watchTest) want(want ...string) {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), watchBound)
	defer cancel()
	for {
		i := 0
		for n, s := range w.seen {
			if s == want[i] {
				i++
			}
			if i == len(want) {
				w.seen = w.seen[n+1:]
				return
			}
		}
		events, err := w.Wait(ctx)
		if err != nil {
			w.t.Fatalf("waiting for %q: %v, got %q", want, err, w.seen)
		}
		for _, e := range events {
			w.seen = append(w.seen, fmt.Sprintf("%s/%s %s", w.names[e.ID], e.Name, watchName(e.Mask)))
		}
	}
}

// watchName returns the letters of the events mask.
func watchName(mask WatchMask) string {
	var s []string
	for _, e := range []struct {
		mask WatchMask
		name string
	}{
		{WatchAccess, "access"}, {WatchModify, "modify"}, {WatchAttrib, "attrib"}, {WatchCloseWrite, "close-write"},
		{WatchCloseNoWrite, "close"}, {WatchOpen, "open"}, {WatchMovedFrom, "from"}, {WatchMovedTo, "to"},
		{WatchCreate, "create"}, {WatchDelete, "delete"}, {WatchDeleteSelf, "delete-self"}, {WatchMoveSelf, "move-self"},
		{WatchUnmount, "unmount"}, {WatchOverflow, "overflow"}, {WatchIgnored, "ignored"}, {WatchIsDir, "dir"},
	} {
		if mask&e.mask != 0 {
			s = append(s, e.name)
		}
	}
	return strings.Join(s, "+")
}

// write writes data to the file p.
func writeWatched(t *testing.T, p, data string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// must ends the test after an error.
func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// TestWatchDir changes a watched directory, and waits for the event of each
// change.
func TestWatchDir(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "old")
	writeWatched(t, old, "1")
	w := newWatchTest(t)
	w.add("d", dir, w.Knows())

	writeWatched(t, old, "22")
	w.want("d/old modify")
	if w.Knows()&WatchCloseWrite != 0 {
		writeWatched(t, old, "333")
		w.want("d/old open", "d/old modify", "d/old close-write")
	}
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	writeWatched(t, a, "1")
	w.want("d/a create")
	writeWatched(t, a, "new text")
	w.want("d/a modify")
	must(t, os.Rename(a, b))
	w.want("d/a from", "d/b to")
	writeWatched(t, b, "other text")
	w.want("d/b modify")
	must(t, os.Mkdir(filepath.Join(dir, "sub"), 0o700))
	w.want("d/sub create+dir")
	must(t, os.Remove(b))
	w.want("d/b delete")
	if runtime.GOOS != "windows" {
		must(t, os.Chmod(old, 0o400))
		w.want("d/old attrib")
	}
}

// TestWatchMove moves files between two watched directories, and out of them.
func TestWatchMove(t *testing.T) {
	top := t.TempDir()
	one, two := filepath.Join(top, "one"), filepath.Join(top, "two")
	must(t, os.Mkdir(one, 0o700))
	must(t, os.Mkdir(two, 0o700))
	writeWatched(t, filepath.Join(one, "f"), "1")
	writeWatched(t, filepath.Join(one, "out"), "1")
	w := newWatchTest(t)
	w.add("1", one, WatchAll)
	w.add("2", two, WatchAll)
	must(t, os.Rename(filepath.Join(one, "f"), filepath.Join(two, "g")))
	if runtime.GOOS == "windows" {
		// Windows tells a move between directories as a delete and a create.
		w.want("1/f delete")
		return
	}
	w.want("1/f from", "2/g to")
	writeWatched(t, filepath.Join(two, "g"), "text")
	w.want("2/g modify")
	must(t, os.Rename(filepath.Join(one, "out"), filepath.Join(top, "out")))
	w.want("1/out from")
}

// TestWatchFile watches a file while an editor replaces it, and while it is
// deleted.
func TestWatchFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	writeWatched(t, p, "1")
	w := newWatchTest(t)
	id := w.add("f", p, WatchModify|WatchAttrib|WatchDeleteSelf|WatchMoveSelf)
	if again, err := w.Add(p, WatchModify|WatchAttrib|WatchDeleteSelf|WatchMoveSelf); err != nil || again != id {
		t.Errorf("a second Add = %d, %v, want %d", again, err, id)
	}
	writeWatched(t, p, "22")
	w.want("f/ modify")
	// Another file in the directory gives no event.
	writeWatched(t, filepath.Join(dir, "other"), "1")
	must(t, os.Rename(filepath.Join(dir, "other"), p))
	w.want("f/ delete-self", "f/ ignored")
	w.add("f", p, WatchModify|WatchDeleteSelf|WatchMoveSelf)
	must(t, os.Rename(p, p+"~"))
	w.want("f/ move-self")
	writeWatched(t, p, "new")
	id = w.add("new", p, WatchModify|WatchDeleteSelf)
	must(t, w.Remove(id))
	w.want("new/ ignored")
	w.add("last", p, WatchDeleteSelf)
	must(t, os.Remove(p))
	w.want("last/ delete-self", "last/ ignored")
}

// TestWatchSelf deletes a watched directory.
func TestWatchSelf(t *testing.T) {
	p := filepath.Join(t.TempDir(), "d")
	must(t, os.Mkdir(p, 0o700))
	writeWatched(t, filepath.Join(p, "f"), "1")
	w := newWatchTest(t)
	w.add("d", p, WatchAll)
	must(t, os.RemoveAll(p))
	w.want("d/f delete", "d/ ignored")
}

// TestWatchErrors checks a missing file, the end of a wait, and a watch that is
// closed.
func TestWatchErrors(t *testing.T) {
	dir := t.TempDir()
	w, err := hostWatcher().OpenWatch()
	must(t, err)
	if _, err := w.Add(filepath.Join(dir, "none"), WatchAll); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing file gives %v", err)
	}
	if err := w.Remove(99); err == nil {
		t.Error("Remove of no watch gives no error")
	}
	if _, err := w.Add(dir, WatchAll); err != nil {
		t.Error(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := w.Wait(ctx)
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Wait = %v after the end of its context", err)
		}
	case <-time.After(watchBound):
		t.Fatal("Wait goes on after the end of its context")
	}
	must(t, w.Close())
	must(t, w.Close())
	if _, err := w.Add(dir, WatchAll); err == nil {
		t.Error("Add to a closed watch gives no error")
	}
	if _, err := w.Wait(context.Background()); err == nil {
		t.Error("Wait of a closed watch gives no error")
	}
}
