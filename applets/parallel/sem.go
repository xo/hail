package parallel

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// A counter of sem is a folder. A command that runs holds a lock on a file of
// its own in it, and the name of the file is a number. The system drops the
// lock when the process ends, whatever ends it, so a command that dies never
// blocks the counter.
//
// Two files stand for each slot: N and N.gate. A slot is taken while a lock
// is on either of them. sem takes both, and a command in the background gets
// the slot in this way: sem drops the lock on N, the copy of hail that runs
// the command takes it and removes the file N.ticket, and then sem drops the
// lock on N.gate. The slot is never free in between. The lock on the file
// "lock" orders the programs that look for a slot.

// slotOption is the option that gives a slot to the copy of hail that runs a
// command in the background. It is not for users, and so the help leaves it
// out.
const slotOption = "hail-semaphore-slot"

// The waits of sem between two looks at the counter.
const (
	shortWait = 2 * time.Millisecond
	longWait  = 100 * time.Millisecond
)

// ticketWait is how long sem waits until the copy of hail in the background
// has its slot.
const ticketWait = time.Minute

// semaphore is a counter.
type semaphore struct {
	p   *run
	dir string
}

// semSlot is a slot that this process holds.
type semSlot struct {
	n          int
	slot, gate vfs.File
}

// openSemaphore opens the counter that the options name.
func (p *run) openSemaphore() (*semaphore, error) {
	if p.inv.Host.Locks == nil {
		return nil, fmt.Errorf("--semaphore: %w", errors.ErrUnsupported)
	}
	name := p.o.semName
	if name == "" {
		name = p.terminalName()
	}
	s := &semaphore{p: p, dir: parallelHome(p.inv) + "/semaphores/id-" + resultName(name)}
	return s, makeDirs(p.inv, s.dir)
}

// terminalName returns the name of the terminal, which is the name of the
// counter without --id.
func (p *run) terminalName() string {
	if p.inv.Host.Procs != nil {
		for fd := range 3 {
			if !p.inv.IsTerminal(fd) {
				continue
			}
			if s, err := p.inv.Host.Procs.ReadLink(p.inv.PID(), "fd/"+strconv.Itoa(fd)); err == nil {
				return s
			}
		}
	}
	return "unknown"
}

// open opens the file name of the counter.
func (s *semaphore) open(name string) (vfs.File, error) {
	name = s.dir + "/" + name
	f, err := s.p.inv.OpenFile(name, vfs.O_RDWR|vfs.O_CREATE, 0o600)
	if err != nil {
		return nil, cannotOpen(name, err)
	}
	return f, nil
}

// try takes the lock on f when it is free.
func (s *semaphore) try(f vfs.File) (bool, error) {
	ok, err := s.p.inv.Host.Locks.TryLock(f, applet.Lock{Kind: applet.LockExclusive})
	if err != nil {
		return false, fmt.Errorf("locking a file of --semaphore: %w", plainError{err})
	}
	return ok, nil
}

// drop drops the lock on f.
func (s *semaphore) drop(f vfs.File) {
	_, _ = s.p.inv.Host.Locks.TryLock(f, applet.Lock{Kind: applet.LockUnlock})
}

// wait calls ready until it returns true, or an error, or the time end
// passes. It returns false after end.
func (s *semaphore) wait(end time.Time, ready func() (bool, error)) (bool, error) {
	for d := shortWait; ; d = min(d*2, longWait) {
		if ok, err := ready(); ok || err != nil {
			return ok, err
		}
		if !end.IsZero() && !s.p.inv.Now().Before(end) {
			return false, nil
		}
		if err := s.p.inv.Sleep(s.p.ctx, d); err != nil {
			return false, err
		}
	}
}

// locked calls f while this process holds the lock of the counter.
func (s *semaphore) locked(f func() error) error {
	l, err := s.open("lock")
	if err != nil {
		return err
	}
	defer l.Close()
	if _, err := s.wait(time.Time{}, func() (bool, error) { return s.try(l) }); err != nil {
		return err
	}
	return f()
}

// numbers returns the numbers of the slots that have a file.
func (s *semaphore) numbers() ([]int, error) {
	fsys, name, err := s.p.inv.Resolve(s.dir)
	if err != nil {
		return nil, err
	}
	list, err := fs.ReadDir(fsys, name)
	if err != nil {
		return nil, fmt.Errorf("reading %q: %w", s.dir, plainError{err})
	}
	var out []int
	for _, e := range list {
		if n, err := strconv.Atoi(strings.TrimSuffix(e.Name(), ".gate")); err == nil && n > 0 && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out, nil
}

// take takes the slot n, or returns nil when another process holds it.
func (s *semaphore) take(n int) (_ *semSlot, err error) {
	h := &semSlot{n: n}
	if h.gate, err = s.open(strconv.Itoa(n) + ".gate"); err != nil {
		return nil, err
	}
	ok, err := s.try(h.gate)
	if ok && err == nil {
		if h.slot, err = s.open(strconv.Itoa(n)); err == nil {
			ok, err = s.try(h.slot)
		}
	}
	if !ok || err != nil {
		h.close()
		return nil, err
	}
	return h, nil
}

// close closes the files of the slot.
func (h *semSlot) close() {
	for _, f := range []vfs.File{h.slot, h.gate} {
		if f != nil {
			_ = f.Close()
		}
	}
}

// acquire takes a free slot when fewer than most are taken, or when force is
// true. It returns nil when it takes none.
func (s *semaphore) acquire(most int, force bool) (got *semSlot, err error) {
	err = s.locked(func() error {
		list, err := s.numbers()
		if err != nil {
			return err
		}
		busy := 0
		for _, n := range list {
			h, err := s.take(n)
			switch {
			case err != nil:
				return err
			case h == nil:
				busy++
			case got == nil:
				got = h
			default:
				s.remove(h)
			}
		}
		if busy >= most && !force {
			if got != nil {
				s.remove(got)
				got = nil
			}
			return nil
		}
		if got == nil {
			next := 1
			for slices.Contains(list, next) {
				next++
			}
			got, err = s.take(next)
		}
		return err
	})
	return got, err
}

// remove removes the files of the slot h and closes them. The process holds
// the lock of the counter.
func (s *semaphore) remove(h *semSlot) {
	name := s.dir + "/" + strconv.Itoa(h.n)
	_ = removeFile(s.p.inv, name)
	_ = removeFile(s.p.inv, name+".gate")
	h.close()
}

// release gives the slot h back.
func (s *semaphore) release(h *semSlot) {
	if s.locked(func() error { s.remove(h); return nil }) != nil {
		h.close()
	}
}

// waitAll waits until no command holds a slot.
func (s *semaphore) waitAll() error {
	_, err := s.wait(time.Time{}, func() (bool, error) {
		free := true
		err := s.locked(func() error {
			list, err := s.numbers()
			for _, n := range list {
				h, terr := s.take(n)
				if terr != nil {
					return terr
				}
				if h == nil {
					free = false
					break
				}
				s.remove(h)
			}
			return err
		})
		return free, err
	})
	return err
}

// semaphore runs sem.
func (p *run) semaphore(operands []string) applet.Result {
	fail := func(err error) applet.Result {
		if p.ctx.Err() != nil {
			return applet.Canceled(p.ctx)
		}
		var ue *usageError
		if errors.As(err, &ue) {
			return p.inv.Usage(statusError, "%s", ue.text)
		}
		p.message("Error: %s", err)
		return applet.Exit(statusError)
	}
	s, err := p.openSemaphore()
	if err != nil {
		return fail(err)
	}
	if p.o.semSlot != "" {
		return p.background(s, operands)
	}
	if p.o.wait {
		if err := s.waitAll(); err != nil {
			return fail(err)
		}
		return applet.Exit(0)
	}
	if err := p.setSlots(); err != nil {
		return fail(err)
	}
	if len(operands) == 0 {
		return applet.Exit(0)
	}
	var limit time.Duration
	if p.o.semTimeout != "" {
		text, less := strings.CutPrefix(p.o.semTimeout, "-")
		if limit, err = durationValue("--semaphore-timeout", text); err != nil {
			return fail(err)
		}
		if less {
			limit = -limit
		}
	}
	var end time.Time
	if limit != 0 {
		end = p.inv.Now().Add(limit.Abs())
	}
	var h *semSlot
	ok, err := s.wait(end, func() (bool, error) {
		var err error
		h, err = s.acquire(p.maxJobs, false)
		return h != nil, err
	})
	if err != nil {
		return fail(err)
	}
	if !ok {
		if limit < 0 {
			p.warn("Semaphore timed out. Exiting.")
			return applet.Exit(1)
		}
		p.warn("Semaphore timed out. Stealing the semaphore.")
		if h, err = s.acquire(p.maxJobs, true); err != nil {
			return fail(err)
		}
	}
	if p.o.foreground || p.o.dryRun {
		defer s.release(h)
		return p.one(operands)
	}
	if err := p.hand(s, h); err != nil {
		return fail(err)
	}
	return applet.Exit(0)
}

// one runs the command of sem.
func (p *run) one(operands []string) applet.Result {
	// The status of the command is the status of sem.
	p.o.jobs, p.o.jobsSet = "1", true
	p.o.halt = "now,fail=1"
	p.single = true
	return p.main(operands)
}

// hand starts a copy of hail in the background that runs the command, and
// gives it the slot h.
func (p *run) hand(s *semaphore, h *semSlot) error {
	r, ok := p.inv.Runner.(applet.AttrRunner)
	self := p.inv.SelfOf("sem")
	if self == nil {
		self = p.inv.Self
	}
	if !ok || len(self) == 0 {
		return fmt.Errorf("running a command in the background: %w. Use --fg", errors.ErrUnsupported)
	}
	n := strconv.Itoa(h.n)
	ticket, err := s.open(n + ".ticket")
	if err != nil {
		h.close()
		return err
	}
	_ = ticket.Close()
	s.drop(h.slot)
	argv := append(slices.Clone(self), "--"+slotOption+"="+n)
	argv = append(argv, p.inv.Args[1:]...)
	res, err := r.RunAttr(p.ctx, p.inv, argv, applet.ProcAttr{Setsid: true, Fork: true, Detach: true})
	if err == nil && res.Status != 0 {
		err = fmt.Errorf("it ended with the status %d", res.Status)
	}
	if err != nil {
		s.release(h)
		return fmt.Errorf("starting hail in the background: %w", plainError{err})
	}
	defer h.close()
	ok, err = s.wait(p.inv.Now().Add(ticketWait), func() (bool, error) {
		_, err := p.inv.Stat(s.dir + "/" + n + ".ticket")
		return errors.Is(err, fs.ErrNotExist), nil
	})
	if err == nil && !ok {
		err = errors.New("the copy of hail in the background did not start its command")
	}
	return err
}

// background runs the command of sem in the copy of hail that hand started.
func (p *run) background(s *semaphore, operands []string) applet.Result {
	n, err := strconv.Atoi(p.o.semSlot)
	if err != nil || n < 1 {
		return p.inv.Usage(statusError, "the option --%s is not for users", slotOption)
	}
	f, err := s.open(strconv.Itoa(n))
	if err == nil {
		_, err = s.wait(time.Time{}, func() (bool, error) { return s.try(f) })
	}
	if err != nil {
		p.message("Error: %s", err)
		return applet.Exit(statusError)
	}
	_ = removeFile(p.inv, s.dir+"/"+strconv.Itoa(n)+".ticket")
	res := p.one(operands)
	// The end of the process drops the lock. The files go away with it when
	// no other sem looks at the counter now.
	p.ctx = context.WithoutCancel(p.ctx)
	s.release(&semSlot{n: n, slot: f})
	return res
}
