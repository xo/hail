package proto

import (
	"errors"
	"fmt"
	"os"

	"github.com/xo/hail/guests/tmux/internal/imsg"
)

// ErrVersion is the error of a peer that speaks another version.
var ErrVersion = errors.New("protocol version mismatch")

// noPID is the process ID that tmux writes in each frame, which is -1.
const noPID = ^uint32(0)

// Message is a message from a peer. The receiver closes File, which is nil
// for most messages.
type Message struct {
	Type Type
	Data []byte
	File *os.File
}

// Peer is the other end of a connection.
type Peer struct {
	conn *imsg.Conn
	// version is the version that the peer speaks. It is 0 before the first
	// message.
	version int
	last    int
}

// NewPeer returns the peer at the other end of c.
func NewPeer(c *imsg.Conn) *Peer { return &Peer{conn: c} }

// Version returns the version of the last message that arrived, or 0.
func (p *Peer) Version() int { return p.last }

// Send sends a message. It does not close f, which can be nil.
func (p *Peer) Send(t Type, data []byte, f *os.File) error {
	m := imsg.Message{Type: uint32(t), ID: Version, PID: noPID, Data: data, File: f}
	if err := p.conn.Write(m); err != nil {
		return fmt.Errorf("sending %v: %w", t, err)
	}
	return nil
}

// Receive returns the next message. When the peer speaks another version, it
// tells the peer and returns ErrVersion. The caller then closes the peer.
func (p *Peer) Receive() (Message, error) {
	f, err := p.conn.Read()
	if err != nil {
		return Message{}, err
	}
	m := Message{Type: Type(f.Type), Data: f.Data, File: f.File}
	version := int(f.ID & 0xff)
	p.last = version
	first := p.version == 0
	if first {
		p.version = version
	}
	switch {
	case first && m.Type == TypeHello && version >= 8:
		// A later version can start with HELLO, and then find another way
		// to talk to this one.
	case m.Type != TypeVersion && version != Version:
		if m.File != nil {
			_ = m.File.Close()
		}
		err := fmt.Errorf("receiving %v of version %d: %w", m.Type, version, ErrVersion)
		return Message{}, errors.Join(err, p.Send(TypeVersion, nil, nil))
	}
	return m, nil
}

// Close closes the connection.
func (p *Peer) Close() error { return p.conn.Close() }
