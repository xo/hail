//go:build linux && !wasip2

package applet

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

// hostWatcher returns the watcher of inotify.
func hostWatcher() Watcher {
	return inotifyWatcher{}
}

// inotifyWatcher opens watches of inotify.
type inotifyWatcher struct{}

// OpenWatch opens an instance of inotify.
func (inotifyWatcher) OpenWatch() (FileWatch, error) {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, fmt.Errorf("inotify_init1: %w", err)
	}
	w, err := newWatchWaker()
	if err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	return &inotifyWatch{fd: fd, waker: w, buf: make([]byte, 64*1024)}, nil
}

// inotifyWatch is one instance of inotify.
type inotifyWatch struct {
	waker *watchWaker
	buf   []byte

	// mu guards fd against a Close during another call.
	mu sync.RWMutex
	fd int
}

func (w *inotifyWatch) Knows() WatchMask { return WatchAll }

func (w *inotifyWatch) Add(path string, mask WatchMask) (int, error) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.fd < 0 {
		return -1, errWatchGone
	}
	for {
		id, err := unix.InotifyAddWatch(w.fd, path, uint32(mask&(WatchAll|WatchUnmount|WatchNoFollow)))
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return -1, watchError(path, err, syscall.ENOSPC)
		}
		return id, nil
	}
}

// Moved does nothing, because inotify watches the file and not its name.
func (w *inotifyWatch) Moved(int, string) {}

func (w *inotifyWatch) Remove(id int) error {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.fd < 0 {
		return errWatchGone
	}
	_, err := unix.InotifyRmWatch(w.fd, uint32(id))
	return err
}

func (w *inotifyWatch) Wait(ctx context.Context) ([]WatchEvent, error) {
	stop := context.AfterFunc(ctx, w.waker.wake)
	defer stop()
	w.mu.RLock()
	defer w.mu.RUnlock()
	for {
		if w.fd < 0 {
			return nil, errWatchGone
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, err := unix.Read(w.fd, w.buf)
		switch {
		case err == nil && n > 0:
			return decodeInotify(w.buf[:n])
		case err == nil, errors.Is(err, syscall.EAGAIN), errors.Is(err, syscall.EINTR):
		default:
			return nil, fmt.Errorf("reading the events of inotify: %w", err)
		}
		p := []unix.PollFd{{Fd: int32(w.fd), Events: unix.POLLIN}, {Fd: int32(w.waker.r), Events: unix.POLLIN}}
		if _, err := unix.Poll(p, -1); err != nil && !errors.Is(err, syscall.EINTR) {
			return nil, fmt.Errorf("waiting for the events of inotify: %w", err)
		}
		if p[1].Revents != 0 {
			w.waker.drain()
		}
	}
}

func (w *inotifyWatch) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fd < 0 {
		return nil
	}
	err := unix.Close(w.fd)
	w.fd = -1
	w.waker.close()
	return err
}
