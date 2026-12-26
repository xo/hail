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
	"sync"

	"github.com/xo/hail/guests/tmux/internal/imsg"
	"github.com/xo/hail/guests/tmux/internal/proto"
)

// peer sends messages to a client, and the server never waits for it.
type peer struct {
	conn *proto.Peer

	mu     sync.Mutex
	more   *sync.Cond
	queue  []proto.Message
	closed bool
}

// newPeer reads the messages of a client and gives them to the server.
func (s *server) newPeer(c *client, conn *imsg.Conn) *peer {
	p := &peer{conn: proto.NewPeer(conn)}
	p.more = sync.NewCond(&p.mu)
	go p.write()
	go func() {
		for {
			m, err := p.conn.Receive()
			s.post(func() {
				switch {
				case c.peer != p:
					if m.File != nil {
						_ = m.File.Close()
					}
				case err != nil:
					c.logf("receiving: %v", err)
					c.lost()
				default:
					c.receive(m)
				}
			})
			if err != nil {
				return
			}
		}
	}()
	return p
}

func (p *peer) send(t proto.Type, data []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.queue = append(p.queue, proto.Message{Type: t, Data: data})
		p.more.Signal()
	}
}

// close closes the connection after the messages that wait.
func (p *peer) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	p.more.Signal()
}

func (p *peer) write() {
	defer func() { _ = p.conn.Close() }()
	for {
		p.mu.Lock()
		for len(p.queue) == 0 && !p.closed {
			p.more.Wait()
		}
		if len(p.queue) == 0 {
			p.mu.Unlock()
			return
		}
		m := p.queue[0]
		p.queue = p.queue[1:]
		p.mu.Unlock()
		if p.conn.Send(m.Type, m.Data, m.File) != nil {
			return // the reader finds out too
		}
	}
}
