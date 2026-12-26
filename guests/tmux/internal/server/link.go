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

package server

import (
	"math"
	"slices"
	"strconv"
)

// maxIndex is the largest number of a window in a session.
const maxIndex = math.MaxInt32

// linkFlags are the alerts of a window in one session.
type linkFlags uint8

const (
	linkBell linkFlags = 1 << iota
	linkActivity
	linkSilence

	alertFlags = linkBell | linkActivity | linkSilence
)

// link is a window in a session. One window can be in many sessions, and more
// than once in one.
type link struct {
	index   int
	session *session
	window  *window
	flags   linkFlags
}

// links are in the order of the index.
type links []*link

func (ls links) search(index int) (int, bool) {
	return slices.BinarySearchFunc(ls, index, func(l *link, index int) int { return l.index - index })
}

func (ls links) find(index int) *link {
	if i, ok := ls.search(index); ok {
		return ls[i]
	}
	return nil
}

func (ls links) findWindow(w *window) *link {
	if i := slices.IndexFunc(ls, func(l *link) bool { return l.window == w }); i >= 0 {
		return ls[i]
	}
	return nil
}

// add makes a link with a number. A negative number asks for the first free one
// from -index-1 on. It returns nil when the number is in use.
func (ls *links) add(index int) *link {
	if index < 0 {
		index = -index - 1
		at, taken := ls.search(index)
		for i := at; taken; {
			if index == maxIndex {
				index, i = 0, 0
			} else {
				index, i = index+1, i+1
			}
			taken = i < len(*ls) && (*ls)[i].index == index
		}
	}
	at, taken := ls.search(index)
	if taken {
		return nil
	}
	l := &link{index: index}
	*ls = slices.Insert(*ls, at, l)
	return l
}

// setWindow changes the window of a link.
func (l *link) setWindow(w *window) {
	old := l.window
	if old == w {
		return
	}
	l.window = w
	w.links = append(w.links, l)
	if old != nil {
		old.unlink(l)
	}
}

// remove removes a link. The window ends when this was its last link.
func (ls *links) remove(l *link) {
	if l.window != nil {
		l.window.unlink(l)
	}
	*ls = slices.DeleteFunc(*ls, func(o *link) bool { return o == l })
}

// step returns the link that is n places after l, around the end.
func (ls links) step(l *link, n int) *link {
	i := (slices.Index(ls, l) + n) % len(ls)
	return ls[(i+len(ls))%len(ls)]
}

// clearAlerts clears the alerts of the window in all sessions.
func (l *link) clearAlerts() {
	l.window.flags &^= windowAlertFlags
	for _, o := range l.window.links {
		if o.hasAlert() {
			o.flags &^= alertFlags
			o.session.srv.redrawStatusOfSession(o.session)
		}
	}
}

// shuffleUp moves windows up so that a number next to l is free, and returns the
// number. It returns false when there is no space.
func (ses *session) shuffleUp(l *link, before bool) (int, bool) {
	if l == nil || l.index == maxIndex {
		return 0, false
	}
	index := l.index
	if !before {
		index++
	}
	at, _ := ses.links.search(index)
	end := at
	last := index
	for ; end < len(ses.links) && ses.links[end].index == last; end++ {
		last++
	}
	if last >= maxIndex {
		return 0, false
	}
	for _, l := range ses.links[at:end] {
		l.index++
	}
	return index, true
}

// parseID parses the number of an object, such as @3 for a window.
func parseID(sign byte, text string) (uint32, bool) {
	if text == "" || text[0] != sign {
		return 0, false
	}
	return parseNumber(text[1:])
}

// parseNumber parses a number as strtonum does: spaces and a sign can come first.
func parseNumber(text string) (uint32, bool) {
	for text != "" && (text[0] == ' ' || text[0] >= '\t' && text[0] <= '\r') {
		text = text[1:]
	}
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil || n < 0 || n > math.MaxUint32 {
		return 0, false
	}
	return uint32(n), true
}
