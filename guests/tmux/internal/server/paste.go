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
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/xo/hail/guests/tmux/internal/char"
)

// pasteBuffer is a text that the user copied. The data does not change. A new
// text gets a new slice.
type pasteBuffer struct {
	name    string
	data    []byte
	order   uint
	created time.Time
	// automatic is set for a buffer that no user gave a name. The oldest of
	// these go away when there are too many.
	automatic bool
}

type pasteBuffers struct {
	// list has the newest first.
	list      []*pasteBuffer
	nextIndex uint32
	nextOrder uint
}

func (s *server) fireBuffer(event, name string) {
	p := &payload{}
	p.setString("paste_buffer", name)
	s.fire(event, p)
}

// topBuffer returns the newest buffer without a name of the user, or nil.
func (s *server) topBuffer() *pasteBuffer {
	if i := slices.IndexFunc(s.buffers.list, func(b *pasteBuffer) bool { return b.automatic }); i >= 0 {
		return s.buffers.list[i]
	}
	return nil
}

func (s *server) findBuffer(name string) *pasteBuffer {
	if i := slices.IndexFunc(s.buffers.list, func(b *pasteBuffer) bool { return b.name == name }); i >= 0 && name != "" {
		return s.buffers.list[i]
	}
	return nil
}

func (s *server) deleteBuffer(b *pasteBuffer) {
	s.fireBuffer("paste-buffer-deleted", b.name)
	s.buffers.list = slices.DeleteFunc(s.buffers.list, func(o *pasteBuffer) bool { return o == b })
}

func (s *server) insertBuffer(b *pasteBuffer) {
	b.order, b.created = s.buffers.nextOrder, time.Now()
	s.buffers.nextOrder++
	s.buffers.list = slices.Insert(s.buffers.list, 0, b)
	s.fireBuffer("paste-buffer-changed", b.name)
}

// addBuffer keeps a text under a new name. An empty prefix is "buffer".
func (s *server) addBuffer(prefix string, data []byte) {
	if len(data) == 0 {
		return
	}
	if prefix == "" {
		prefix = "buffer"
	}
	limit := int(s.options.Number("buffer-limit"))
	n := 0
	for _, b := range s.buffers.list {
		if b.automatic {
			n++
		}
	}
	for _, b := range slices.Backward(slices.Clone(s.buffers.list)) {
		if n < limit {
			break
		}
		if b.automatic {
			s.deleteBuffer(b)
			n--
		}
	}
	b := &pasteBuffer{data: data, automatic: true}
	for b.name == "" || s.findBuffer(b.name) != nil {
		b.name = prefix + strconv.FormatUint(uint64(s.buffers.nextIndex), 10)
		s.buffers.nextIndex++
	}
	s.insertBuffer(b)
}

func (s *server) renameBuffer(oldName, newName string) error {
	switch {
	case oldName == "":
		return errors.New("no buffer")
	case newName == "":
		return errors.New("new name is empty")
	}
	name, ok := cleanName(newName, cleanFlags{noSlash: true})
	if !ok {
		return fmt.Errorf("invalid buffer name: %s", newName)
	}
	b := s.findBuffer(oldName)
	if b == nil {
		return fmt.Errorf("no buffer %s", oldName)
	}
	if o := s.findBuffer(name); o == b {
		return nil
	} else if o != nil {
		s.deleteBuffer(o)
	}
	b.name, b.automatic = name, false
	s.fireBuffer("paste-buffer-deleted", oldName)
	s.fireBuffer("paste-buffer-changed", b.name)
	return nil
}

// setBuffer keeps a text under a name, in place of the one that has the name.
func (s *server) setBuffer(name string, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	if name == "" {
		return errors.New("empty buffer name")
	}
	clean, ok := cleanName(name, cleanFlags{noSlash: true})
	if !ok {
		return fmt.Errorf("invalid buffer name: %s", name)
	}
	if o := s.findBuffer(clean); o != nil {
		s.deleteBuffer(o)
	}
	s.insertBuffer(&pasteBuffer{name: clean, data: data})
	return nil
}

func (s *server) replaceBuffer(b *pasteBuffer, data []byte) {
	b.data = data
	s.fireBuffer("paste-buffer-changed", b.name)
}

type cleanFlags struct{ untrusted, noSlash bool }

// cleanName replaces what a terminal could take as a command. With untrusted, a
// format cannot run a command from the name either. It returns false for a name
// that is not UTF-8.
func cleanName(name string, f cleanFlags) (string, bool) {
	if !char.Valid(name) {
		return "", false
	}
	if f.untrusted {
		b := []byte(name)
		for i := range len(b) - 1 {
			if b[i] == '#' && b[i+1] == '(' {
				b[i] = '_'
			}
		}
		name = string(b)
	}
	flags := char.VisOctal | char.VisCStyle | char.VisTab | char.VisNewline
	if f.noSlash {
		flags |= char.VisNoSlash
	}
	return char.Escape(name, flags), true
}
