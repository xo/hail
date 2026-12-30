package entr

import (
	"context"
	"errors"
	"slices"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/vfs"
)

// change holds the events of one file in a group.
type change struct {
	f *file
	// mask holds the events, one after another without those of another file.
	mask applet.WatchMask
}

// group is what one wait gave.
type group struct {
	changes []change
	// run is true after the space key, or when the system lost events.
	run bool
	// done is true when the command of -z ended.
	done bool
}

// The events that say that a file is gone from its name, and those that say
// that a file or a directory changed.
const (
	goneMask  = applet.WatchDeleteSelf | applet.WatchMoveSelf | applet.WatchMovedFrom | applet.WatchMovedTo
	writeMask = applet.WatchCloseWrite | applet.WatchModify | applet.WatchCreate | applet.WatchDelete | goneMask
)

// loop runs the command, and runs it again after each group of changes, until
// something ends entr.
func (r *runner) loop(ctx context.Context) error {
	if !r.o.postpone {
		if err := r.runCommand(ctx); err != nil {
			return err
		}
	}
	// after is true for the wait just after the command ended. Its changes
	// come from the command itself or from the time while it ran, and entr
	// only opens the files again. more is true after a file got another name,
	// when more changes are likely.
	after, more := !r.o.aggressive, false
	run, leadingSet, altered := false, false, false
	for {
		var limit time.Duration
		if after || more {
			limit = settle
		} else {
			altered = false
		}
		g, err := r.gather(ctx, limit)
		if err != nil {
			return err
		}
		if g.done {
			return r.finished()
		}
		run = run || g.run
		for _, c := range g.changes {
			if c.f.dir {
				same, err := r.dirSame(ctx, c.f)
				if err != nil {
					return err
				}
				altered = altered || !same
			}
		}
		more = false
		for _, c := range g.changes {
			if c.mask&goneMask == 0 || c.f.dir && c.mask&(applet.WatchDeleteSelf|applet.WatchMoveSelf) == 0 {
				continue
			}
			if r.byID[c.f.id] == c.f {
				// The name can belong to another file now.
				delete(r.byID, c.f.id)
				_ = r.fw.Remove(c.f.id)
			}
			if err := r.watch(ctx, c.f); err != nil {
				return err
			}
			more = true
		}
		if after {
			after = false
			continue
		}
		for _, c := range g.changes {
			if c.f.dir && !altered {
				continue
			}
			if c.mask&writeMask != 0 {
				if altered && r.o.restart {
					continue
				}
				run = true
			}
			if c.mask&applet.WatchAttrib != 0 && r.modeChanged(c.f) {
				run = true
			}
			if run && !leadingSet && !c.f.dir {
				r.leading, leadingSet = c.f, true
			}
		}
		if more {
			continue
		}
		if run {
			run, leadingSet = false, false
			if err := r.runCommand(ctx); err != nil {
				return err
			}
			after = !r.o.aggressive
		}
		if altered {
			r.endChild(0)
			quotestyle.Errorf(r.inv, "directory altered")
			return &stopError{applet.Exit(statusAltered)}
		}
	}
}

// modeChanged reports whether the file f has another mode, or whether another
// file has its name.
func (r *runner) modeChanged(f *file) bool {
	if !f.info.Mode().IsRegular() {
		return false
	}
	fi, err := r.stat(f.name)
	if err != nil {
		return false
	}
	changed := fi.Mode() != f.info.Mode() || !vfs.SameFile(fi, f.info)
	f.info = fi
	return changed
}

// dirSame waits a moment until the directory f has as many entries as at the
// start, because an editor makes and deletes files next to the one that it
// writes.
func (r *runner) dirSame(ctx context.Context, f *file) (bool, error) {
	for range dirTries {
		if n, err := r.entries(f.name); err != nil {
			return false, r.stopped("unable to open directory: '%s'", f.name)
		} else if n == f.count {
			return true, nil
		}
		if err := r.pause(ctx, reopenPause); err != nil {
			return false, err
		}
	}
	return false, nil
}

// gather waits for a change, a key, a signal or the end of the command of -z,
// for at most limit when it is not 0. After the first change it takes the
// changes that follow without a pause.
func (r *runner) gather(ctx context.Context, limit time.Duration) (group, error) {
	var g group
	if err := r.rawKeys(true); err != nil {
		return g, err
	}
	for {
		list, key, err := r.next(ctx, limit)
		if err != nil {
			return g, err
		}
		for _, e := range list {
			r.take(&g, e)
		}
		for _, c := range key {
			switch c {
			case ' ':
				g.run = true
			case 'q':
				return g, r.ended(applet.SIGINT)
			}
		}
		if r.child.done() && r.o.oneshot {
			g.done = true
			return g, nil
		}
		if len(list) == 0 && (limit > 0 || g.run) {
			return g, r.rawKeys(false)
		}
		if len(g.changes) > 0 {
			limit = quiet
		}
	}
}

// take adds the event e to the group g.
func (r *runner) take(g *group, e applet.WatchEvent) {
	if e.Mask&applet.WatchOverflow != 0 {
		// The lost events can be those of any file, so the command runs, and
		// entr watches the file of each name again.
		quotestyle.Errorf(r.inv, "the queue of events was full, and events were lost")
		g.run = true
		for _, f := range r.files {
			g.changes = append(g.changes, change{f, applet.WatchMoveSelf})
		}
		return
	}
	f := r.byID[e.ID]
	mask := e.Mask & (writeMask | applet.WatchAttrib)
	if f == nil || mask == 0 {
		return
	}
	if n := len(g.changes); n > 0 && g.changes[n-1].f == f {
		g.changes[n-1].mask |= mask
		return
	}
	g.changes = append(g.changes, change{f, mask})
}

// next waits for events, keys, a signal or the end of the command, for at most
// limit when it is not 0.
func (r *runner) next(ctx context.Context, limit time.Duration) (list []applet.WatchEvent, key []byte, err error) {
	wctx, cancel := context.WithCancel(ctx)
	var tasks []*applet.Task
	start := func(f func()) <-chan struct{} {
		t := applet.Go(f)
		tasks = append(tasks, t)
		return t.Done()
	}
	var watchErr, keyErr error
	events := start(func() { list, watchErr = r.fw.Wait(wctx) })
	var keys, timer <-chan struct{}
	if r.keys != nil {
		keys = start(func() { key, keyErr = r.nextKey(wctx) })
	}
	if limit > 0 {
		timer = start(func() { _ = r.inv.Sleep(wctx, limit) })
	}
	sig, awk := syscall.Signal(0), false
	select {
	case <-events:
	case <-keys:
	case <-timer:
	case <-r.child.ended():
	case <-r.status.ended():
		awk = true
	case sig = <-r.signals:
	}
	cancel()
	for _, t := range tasks {
		if perr := t.Wait(); perr != nil {
			return nil, nil, perr
		}
	}
	switch {
	case sig != 0:
		return nil, nil, r.ended(sig)
	case awk:
		r.inv.Errorf("%s", errStatusEnded)
		return nil, nil, r.ended(applet.SIGINT)
	case ctx.Err() != nil:
		return nil, nil, r.ended(<-r.signals)
	case watchErr != nil && !errors.Is(watchErr, context.Canceled):
		return nil, nil, watchErr
	case errors.Is(keyErr, errHangup):
		return nil, nil, r.ended(applet.SIGHUP)
	case keyErr != nil && !errors.Is(keyErr, context.Canceled):
		return nil, nil, keyErr
	}
	return list, key, nil
}

// errHangup says that the terminal is gone.
var errHangup = errors.New("the terminal hung up")

// nextKey waits for keys of the terminal.
func (r *runner) nextKey(ctx context.Context) ([]byte, error) {
	for {
		ev, err := r.keys.Next(ctx, -1)
		if err != nil {
			return nil, err
		}
		switch ev.Kind {
		case applet.EventInput:
			return slices.Clone(ev.Input), nil
		case applet.EventHangup:
			return nil, errHangup
		}
	}
}

// rawKeys makes the terminal give each key at once with on, and gives it back
// its own mode for the command without it.
func (r *runner) rawKeys(on bool) error {
	if r.keys == nil {
		return nil
	}
	m := applet.Mode{Signals: true, Newline: true, Flow: true, Echo: !on, Lines: !on}
	if err := r.keys.SetMode(m); err != nil {
		return r.stopped("unable to set the mode of the terminal: %s", applet.ErrorText(err))
	}
	return nil
}
