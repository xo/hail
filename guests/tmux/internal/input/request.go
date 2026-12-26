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

// This file translates the questions for a terminal of input.c of tmux (D107).

package input

import (
	"bytes"
	"slices"
	"time"

	"github.com/xo/hail/guests/tmux/internal/colour"
)

const (
	// requestTime is how long the program waits for a terminal.
	requestTime = 500 * time.Millisecond
	// requestCheck is the time between two looks at the requests.
	requestCheck = 100 * time.Millisecond
)

type requestKind uint8

const (
	requestPalette requestKind = iota
	requestClipboard
	// requestQueued is an answer that waits for the ones before it.
	requestQueued
)

// request is a place in the queue of answers of a parser.
type request struct {
	parser *Parser
	// client is nil when the answer is ready.
	client *Requests

	kind  requestKind
	at    time.Time
	bell  bool
	index int

	ready bool
	reply string
}

// Requests holds the questions that wait for the terminal of one client. Each
// client of the server has one. The zero value is empty.
type Requests struct{ list []*request }

// reply sends an answer to the program, or puts it behind the open questions.
func (p *Parser) reply(text string) {
	switch {
	case p.host == nil:
	case len(p.requests) > 0:
		p.requests = append(p.requests, &request{parser: p, kind: requestQueued, ready: true, reply: text})
	default:
		p.host.Reply(text)
	}
}

// request asks a terminal, if there is one.
func (p *Parser) request(kind requestKind, index int) {
	if p.host == nil {
		return
	}
	t := p.host.Terminal()
	if t == nil {
		return
	}
	r := &request{
		parser: p, client: t.Requests(),
		kind: kind, at: p.cfg.Timers.Now(), bell: p.bell, index: index,
	}
	p.requests = append(p.requests, r)
	r.client.list = append(r.client.list, r)
	p.startRequestTimer()
	if kind == requestPalette {
		t.AskPalette(index)
	} else {
		t.AskClipboard()
	}
}

func (p *Parser) startRequestTimer() {
	if !p.waiting {
		p.waiting = true
		p.cfg.Timers.StartTimer(TimerRequest, requestCheck)
	}
}

func without(list []*request, r *request) []*request {
	if i := slices.Index(list, r); i >= 0 {
		return slices.Delete(list, i, i+1)
	}
	return list
}

// remove takes the request from both queues.
func (r *request) remove() {
	if r.client != nil {
		r.client.list = without(r.client.list, r)
		r.client = nil
	}
	p := r.parser
	p.requests = without(p.requests, r)
	if len(p.requests) == 0 && p.waiting {
		p.waiting = false
		p.cfg.Timers.StopTimer(TimerRequest)
	}
}

// flush sends the answers that wait for no question.
func (p *Parser) flush() {
	for len(p.requests) > 0 && p.requests[0].ready {
		p.host.Reply(p.requests[0].reply)
		p.requests[0].remove()
	}
}

// dropRequests removes the questions that are too old.
func (p *Parser) dropRequests() {
	now := p.cfg.Timers.Now()
	for p.flush(); len(p.requests) > 0; p.flush() {
		if now.Sub(p.requests[0].at) < requestTime {
			p.startRequestTimer()
			return
		}
		p.requests[0].remove()
	}
}

// find returns the first question of this kind for which match is true. It
// removes the ones of the kind before it, because a terminal answers in order.
func (q *Requests) find(kind requestKind, match func(*request) bool) *request {
	for _, r := range slices.Clone(q.list) {
		if r.kind != kind {
			continue
		}
		if match(r) {
			return r
		}
		r.remove()
		r.parser.flush()
	}
	return nil
}

// answer gives the request its answer. An empty one removes it.
func (r *request) answer(text string) {
	if text == "" {
		r.remove()
	} else {
		r.client.list = without(r.client.list, r)
		r.client = nil
		r.ready, r.reply = true, text
	}
	r.parser.flush()
}

// Palette takes the answer of the terminal for the colour n
// (input_request_reply with INPUT_REQUEST_PALETTE).
func (q *Requests) Palette(n int, c colour.Colour) {
	if r := q.find(requestPalette, func(r *request) bool { return r.index == n }); r != nil {
		r.answer(colourReply(4, n, c, r.bell))
	}
}

// Clipboard takes the answer of the terminal for the clipboard clip, which is 0
// when the terminal gave no letter (input_request_reply with
// INPUT_REQUEST_CLIPBOARD).
func (q *Requests) Clipboard(clip byte, text []byte) {
	r := q.find(requestClipboard, func(*request) bool { return true })
	if r == nil {
		return
	}
	p, reply := r.parser, ""
	state := p.cfg.Server.Number("get-clipboard")
	if state == getClipboardRequest || state == getClipboardBoth {
		if state == getClipboardBoth && len(text) > 0 {
			p.host.AddBuffer(bytes.Clone(text))
		}
		if p.host.HasTerminal() {
			reply = clipboardReply(text, r.bell, clip)
		}
	}
	r.answer(reply)
}

// Cancel removes every question, because the client goes away
// (input_cancel_requests).
func (q *Requests) Cancel() {
	for _, r := range slices.Clone(q.list) {
		r.remove()
		r.parser.flush()
	}
}
