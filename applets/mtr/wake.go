package mtr

import (
	"context"
	"net/netip"
	"sync"
	"time"

	"github.com/xo/hail/applet"
)

// waker ends a wait for an answer when a key or a name comes from a task.
type waker struct {
	mu     sync.Mutex
	cancel context.CancelFunc
}

// wait returns the context of the next wait. The caller looks for what the
// tasks gave after this call, so that it misses nothing.
func (w *waker) wait(ctx context.Context) context.Context {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cancel != nil {
		w.cancel()
	}
	wctx, cancel := context.WithCancel(ctx)
	w.cancel = cancel
	return wctx
}

// wake ends the wait.
func (w *waker) wake() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cancel != nil {
		w.cancel()
	}
}

const (
	// lookups is the number of the names that mtr looks for at the same
	// time.
	lookups = 8
	// nameWait is how long mtr waits for the name of a router.
	nameWait = 5 * time.Second
)

// names finds a text for each router, such as its name, in tasks of its own.
type names struct {
	wake *waker
	// look finds the text of an address, and limit is how long it can take.
	look  func(ctx context.Context, a netip.Addr) (string, error)
	limit time.Duration

	mu    sync.Mutex
	tasks []*applet.Task
	// found holds each address that mtr asked for, with its name, or with
	// no name.
	found map[netip.Addr]string
	// queue holds the addresses that no task took yet, and running counts
	// the tasks.
	queue   []netip.Addr
	running int
	// fresh is true after a name that changed did not report yet.
	fresh bool
}

// changed reports whether a name came since the last call.
func (n *names) changed() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	fresh := n.fresh
	n.fresh = false
	return fresh
}

// get returns the name of a, or "" when it has none.
func (n *names) get(a netip.Addr) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.found[a]
}

// ask looks for the name of a, once.
func (n *names) ask(ctx context.Context, a netip.Addr) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if _, ok := n.found[a]; ok {
		return
	}
	n.found[a] = ""
	n.queue = append(n.queue, a)
	if n.running < lookups {
		n.running++
		n.tasks = append(n.tasks, applet.Go(func() { n.work(ctx) }))
	}
}

// work looks for the names of the queue until it is empty.
func (n *names) work(ctx context.Context) {
	for {
		n.mu.Lock()
		if len(n.queue) == 0 || ctx.Err() != nil {
			n.running--
			n.mu.Unlock()
			return
		}
		a := n.queue[0]
		n.queue = n.queue[1:]
		n.mu.Unlock()
		lctx, cancel := context.WithTimeout(ctx, n.limit)
		name, err := n.look(lctx, a)
		cancel()
		if err != nil || name == "" {
			continue
		}
		n.mu.Lock()
		n.found[a], n.fresh = name, true
		n.mu.Unlock()
		n.wake.wake()
	}
}

// settle waits for the tasks. Each lookup has a limit of its own.
func (n *names) settle() {
	n.mu.Lock()
	tasks := n.tasks
	n.mu.Unlock()
	for _, t := range tasks {
		_ = t.Wait()
	}
}
