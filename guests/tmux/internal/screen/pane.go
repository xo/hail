/*
 * Copyright (c) 2007 Nicholas Marriott <nicholas.marriott@gmail.com>
 *
 * Permission to use, copy, modify, and distribute this software for any
 * purpose with or without fee is hereby granted, provided that the above
 * copyright notice and this permission notice appear in all copies.
 *
 * THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
 * WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
 * MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
 * ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
 * WHATSOEVER RESULTING FROM LOSS OF MIND, USE, DATA OR PROFITS, WHETHER
 * IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING
 * OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
 */

// This file translates the parts of screen-write.c of tmux that belong to a
// pane: synchronized updates and the time in which output is held back (D107).

package screen

import "time"

// The times of a pane.
const (
	batchTime = 5 * time.Millisecond
	syncTime  = time.Second
)

// Pane is a pane that shows a screen. The methods can send commands to its
// Host.
type Pane struct {
	// Base is the screen to which the program in the pane writes.
	Base *Screen
	// Shown is the screen that the pane shows. It is Base, or the screen of a
	// mode.
	Shown *Screen

	host Host
	// batching says that TimerBatch runs.
	batching bool
	// syncSeen says that the program used a synchronized update in the
	// alternate screen (PANE_SYNCSEEN).
	syncSeen bool
}

// NewPane returns a pane that shows its base screen.
func NewPane(base *Screen, host Host) *Pane {
	return &Pane{Base: base, Shown: base, host: host}
}

// Writer returns a writer to a screen of the pane, which is Shown when s is nil
// (screen_write_start_pane).
func (p *Pane) Writer(s *Screen) *Writer {
	if s == nil {
		s = p.Shown
	}
	w := NewWriter(s)
	w.pane, w.host = p, p.host
	return w
}

// HasPending reports whether the base screen has changes that no client shows
// yet, or waits for the end of a synchronized update.
func (p *Pane) HasPending() bool {
	return p.Base.Mode&ModeSync != 0 || p.Base.HasPending()
}

// canBatch reports whether the output of the program can wait for a short time.
func (p *Pane) canBatch() bool {
	if images := p.Base.images(); images != nil && (p.host.IsDamaged() || images.HasImages()) {
		return false
	}
	return !p.Base.IsAlternate() || !p.syncSeen
}

// flushPending sends the changes of the base screen, or drops them when the
// pane shows another one.
func (p *Pane) flushPending() {
	if p.Shown != p.Base {
		p.ClearPending()
		return
	}
	if p.Base.HasPending() {
		w := p.Writer(p.Base)
		w.collectRedraws = true
		w.Stop()
	}
}

// ClearPending drops the changes of the base screen that no client shows yet.
// The server calls it before it draws the whole pane, and when the pane closes.
func (p *Pane) ClearPending() { p.Base.dropPending() }

// FlushBatch sends the output that is held back. The server calls it before it
// changes the size of the pane.
func (p *Pane) FlushBatch() {
	if p.batching {
		p.batching = false
		p.host.StopTimer(TimerBatch)
	}
	if p.Shown != p.Base {
		p.ClearPending()
	} else if p.Base.Mode&ModeSync == 0 {
		p.flushPending()
	}
}

func (p *Pane) startBatch() {
	if !p.batching {
		p.batching = true
		p.host.StartTimer(TimerBatch, batchTime)
	}
}

// StartSync starts a synchronized update: the changes wait for its end.
func (p *Pane) StartSync() {
	p.FlushBatch()
	if p.Base.IsAlternate() {
		p.syncSeen = true
	}
	p.Base.Mode |= ModeSync
	p.host.StartTimer(TimerSync, syncTime)
}

// StopSync ends a synchronized update and sends the changes.
func (p *Pane) StopSync() {
	if p.Base.Mode&ModeSync == 0 {
		return
	}
	p.host.StopTimer(TimerSync)
	p.Base.Mode &^= ModeSync
	p.flushPending()
}

// Expire is what the server calls when a timer of the pane ends.
func (p *Pane) Expire(t Timer) {
	switch t {
	case TimerSync:
		if p.Base.Mode&ModeSync != 0 {
			p.Base.Mode &^= ModeSync
			p.flushPending()
		}
	case TimerBatch:
		p.batching = false
		pending := p.Base.HasPending()
		p.FlushBatch()
		// More output can come soon.
		if pending && p.Base.Mode&ModeSync == 0 && p.canBatch() {
			p.startBatch()
		}
	}
}

// Close stops the timers and drops the changes. The pane is not in use after
// that.
func (p *Pane) Close() {
	p.batching = false
	p.host.StopTimer(TimerBatch)
	p.host.StopTimer(TimerSync)
	p.ClearPending()
}
