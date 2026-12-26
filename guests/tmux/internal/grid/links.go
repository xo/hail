/*
 * Copyright (c) 2021 Will <author@will.party>
 * Copyright (c) 2022 Jeff Chiang <pobomp@gmail.com>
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

// This file translates hyperlinks.c of tmux (D107).

package grid

import (
	"container/list"
	"fmt"

	"github.com/xo/hail/guests/tmux/internal/char"
)

const (
	// maxLinks is one more than the number of hyperlinks of a server.
	maxLinks = 5000
	// maxLinkText is the longest URI and the longest ID, in bytes.
	maxLinkText = 4096
)

// LinkPool is what the hyperlinks of one server share: their numbers and the
// limit. A cell keeps the number of its hyperlink. The number is of one screen
// only, and the server does not use it again.
type LinkPool struct {
	next uint32
	// all holds the hyperlinks of every screen, with the oldest one first.
	all *list.List
}

// NewLinkPool returns the pool of a server.
func NewLinkPool() *LinkPool {
	return &LinkPool{next: 1, all: list.New()}
}

// Link is a hyperlink of OSC 8.
type Link struct {
	URI string
	// ID is the ID that the program in the pane gave, or empty.
	ID string
	// ExternalID is the ID that tmux gives to the terminal.
	ExternalID string
}

type linkKey struct{ id, uri string }

// link is an element of LinkPool.all.
type link struct {
	Link
	number uint32
	owner  *Links
}

// Links holds the hyperlinks of a screen. Two screens can share it.
type Links struct {
	pool     *LinkPool
	byNumber map[uint32]*list.Element
	// byKey holds the hyperlinks with an ID. Each of the others is one of its
	// own, also when another one has the same URI.
	byKey map[linkKey]*list.Element
	users int
}

// NewLinks returns an empty set with one user.
func (p *LinkPool) NewLinks() *Links {
	return &Links{pool: p, byNumber: make(map[uint32]*list.Element), byKey: make(map[linkKey]*list.Element), users: 1}
}

// Put stores a hyperlink and returns its number. The result is 0 when a text is
// too long. When the server has too many, the oldest one goes away.
func (l *Links) Put(uri, id string) uint32 {
	const flags = char.VisOctal | char.VisCStyle
	key := linkKey{id: char.Escape(id, flags), uri: char.Escape(uri, flags)}
	if len(key.uri) > maxLinkText || len(key.id) > maxLinkText {
		return 0
	}
	if e, ok := l.byKey[key]; ok {
		return elementLink(e).number
	}
	n := l.pool.next
	if n == 0 {
		return 0
	}
	l.pool.next++
	e := l.pool.all.PushBack(&link{
		Link:   Link{URI: key.uri, ID: key.id, ExternalID: fmt.Sprintf("tmux%X", n)},
		number: n,
		owner:  l,
	})
	l.byNumber[n] = e
	if id != "" {
		l.byKey[key] = e
	}
	if l.pool.all.Len() == maxLinks {
		l.pool.remove(l.pool.all.Front())
	}
	return n
}

func elementLink(e *list.Element) *link {
	return e.Value.(*link) //nolint:errcheck,revive // the list holds nothing else
}

func (p *LinkPool) remove(e *list.Element) {
	old := elementLink(e)
	p.all.Remove(e)
	delete(old.owner.byNumber, old.number)
	if old.ID != "" {
		delete(old.owner.byKey, linkKey{id: old.ID, uri: old.URI})
	}
}

// Get returns the hyperlink with this number.
func (l *Links) Get(number uint32) (Link, bool) {
	e, ok := l.byNumber[number]
	if !ok {
		return Link{}, false
	}
	return elementLink(e).Link, true
}

// Share adds a user and returns l.
func (l *Links) Share() *Links {
	l.users++
	return l
}

// Reset removes every hyperlink.
func (l *Links) Reset() {
	for _, e := range l.byNumber {
		l.pool.remove(e)
	}
}

// Free removes a user. The hyperlinks go away with the last one, which matters
// for the limit of the server.
func (l *Links) Free() {
	if l.users--; l.users == 0 {
		l.Reset()
	}
}
