package applettest

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/xo/hail/applet"
)

// Watches is a watcher of files for the tests of entr and inotifywait. It
// gives the events that a test sends, and no other. It holds one watch of
// files at a time.
type Watches struct {
	// Tells holds the events that the system of the test tells.
	Tells applet.WatchMask

	mu     sync.Mutex
	paths  []string
	masks  []applet.WatchMask
	gone   map[int]bool
	queue  []applet.WatchEvent
	waits  int
	change chan struct{}
}

// NewWatches returns a watcher that tells the events tells.
func NewWatches(tells applet.WatchMask) *Watches {
	return &Watches{Tells: tells, gone: map[int]bool{}, change: make(chan struct{})}
}

// changed wakes each wait. The caller holds the lock.
func (w *Watches) changed() {
	close(w.change)
	w.change = make(chan struct{})
}

// OpenWatch returns w.
func (w *Watches) OpenWatch() (applet.FileWatch, error) { return w, nil }

// Add adds the watch of path.
func (w *Watches) Add(path string, mask applet.WatchMask) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i, p := range w.paths {
		if p == path && !w.gone[i] {
			w.masks[i] = mask
			return i, nil
		}
	}
	w.paths, w.masks = append(w.paths, path), append(w.masks, mask)
	w.changed()
	return len(w.paths) - 1, nil
}

// Moved gives the watch id another path.
func (w *Watches) Moved(id int, path string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.paths[id] = path
}

// Remove ends the watch id.
func (w *Watches) Remove(id int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if id < 0 || id >= len(w.paths) || w.gone[id] {
		return fs.ErrNotExist
	}
	w.gone[id] = true
	return nil
}

// Wait returns the events that the test sent.
func (w *Watches) Wait(ctx context.Context) ([]applet.WatchEvent, error) {
	w.mu.Lock()
	w.waits++
	w.changed()
	w.mu.Unlock()
	for {
		w.mu.Lock()
		list, change := w.queue, w.change
		w.queue = nil
		w.mu.Unlock()
		if len(list) > 0 {
			return list, nil
		}
		select {
		case <-change:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// Waits returns how many times the applet waited for events.
func (w *Watches) Waits() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.waits
}

// WaitWaits waits until the applet waits for events for the n-th time, for at
// most d.
func (w *Watches) WaitWaits(n int, d time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	for {
		w.mu.Lock()
		waits, change := w.waits, w.change
		w.mu.Unlock()
		if waits >= n {
			return nil
		}
		select {
		case <-change:
		case <-ctx.Done():
			return fmt.Errorf("the applet waited %d times in %v, want %d", waits, d, n)
		}
	}
}

// Knows returns the events that the system of the test tells.
func (w *Watches) Knows() applet.WatchMask { return w.Tells }

// Close does nothing.
func (*Watches) Close() error { return nil }

// Send gives events to the applet.
func (w *Watches) Send(events ...applet.WatchEvent) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.queue = append(w.queue, events...)
	w.changed()
}

// WaitWatch waits until the applet watches a file whose name ends with the
// path name for the n-th time, for at most d. It returns the number of the
// watch and its mask.
func (w *Watches) WaitWatch(name string, n int, d time.Duration) (int, applet.WatchMask, error) {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	for {
		w.mu.Lock()
		seen, change := 0, w.change
		for i, p := range w.paths {
			if p = strings.ReplaceAll(p, `\`, "/"); strings.HasSuffix(path.Clean(p), "/"+name) {
				if seen++; seen == n {
					mask := w.masks[i]
					w.mu.Unlock()
					return i, mask, nil
				}
			}
		}
		all := fmt.Sprintf("%q", w.paths)
		w.mu.Unlock()
		select {
		case <-change:
		case <-ctx.Done():
			return 0, 0, fmt.Errorf("no watch %d of %s in %v: %s", n, name, d, all)
		}
	}
}

// Output is a writer whose text a test can wait for while an applet runs.
type Output struct {
	mu     sync.Mutex
	b      bytes.Buffer
	change chan struct{}
}

// Write adds p to the text.
func (o *Output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.b.Write(p)
	if o.change != nil {
		close(o.change)
		o.change = nil
	}
	return len(p), nil
}

// String returns the text so far.
func (o *Output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.String()
}

// Wait waits until the text holds want n times, for at most d.
func (o *Output) Wait(want string, n int, d time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	for {
		o.mu.Lock()
		got := o.b.String()
		if o.change == nil {
			o.change = make(chan struct{})
		}
		change := o.change
		o.mu.Unlock()
		if strings.Count(got, want) >= n {
			return nil
		}
		select {
		case <-change:
		case <-ctx.Done():
			return fmt.Errorf("the output does not hold %q %d times in %v: %q", want, n, d, got)
		}
	}
}
