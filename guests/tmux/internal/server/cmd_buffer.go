/*
 * Copyright (c) 2007 Nicholas Marriott <nicholas.marriott@gmail.com>
 * Copyright (c) 2009 Tiago Cunha <me@tiagocunha.org>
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

// This file translates cmd-set-buffer.c, cmd-save-buffer.c, cmd-load-buffer.c and cmd-paste-buffer.c of tmux (D107).

package server

import (
	"bytes"
	"slices"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// storeBuffer keeps a text under a name, or under a new one when the user named
// none.
func (s *server) storeBuffer(name string, named bool, data []byte) error {
	if !named {
		s.addBuffer("", data)
		return nil
	}
	return s.setBuffer(name, data)
}

// chosenBuffer returns the buffer of the flag -b, or the newest one. It returns
// nil when there is none.
func (it *item) chosenBuffer(args *cmdlang.Args) (b *pasteBuffer, name string, named bool) {
	name, named = args.Get('b')
	if named {
		return it.srv.findBuffer(name), name, true
	}
	return it.srv.topBuffer(), "", false
}

func (it *item) cmdDeleteBuffer(args *cmdlang.Args) result {
	b, name, named := it.chosenBuffer(args)
	switch {
	case b == nil && named:
		return it.fail("unknown buffer: %s", name)
	case b == nil:
		return it.fail("no buffer")
	}
	it.srv.deleteBuffer(b)
	return resultNormal
}

func (it *item) cmdSetBuffer(args *cmdlang.Args) result {
	s, tc := it.srv, it.targetClient
	b, name, named := it.chosenBuffer(args)
	if newName, ok := args.Get('n'); ok {
		switch {
		case b == nil && named:
			return it.fail("unknown buffer: %s", name)
		case b == nil:
			return it.fail("no buffer")
		}
		if err := s.renameBuffer(b.name, newName); err != nil {
			return it.fail("%v", err)
		}
		return resultNormal
	}
	text, ok := args.Text(0)
	if !ok {
		return it.fail("no data specified")
	}
	if text == "" {
		return resultNormal
	}
	data := []byte(text)
	if args.Has('a') && named && b != nil {
		data = slices.Concat(b.data, data)
	}
	if err := s.storeBuffer(name, named, data); err != nil {
		return it.fail("%v", err)
	}
	if args.Has('w') && tc != nil {
		tc.tty.setSelection("", data)
	}
	return resultNormal
}

func (it *item) cmdShowBuffer(args *cmdlang.Args) result {
	b, r := it.bufferToWrite(args)
	c := it.client
	switch {
	case b == nil:
		return r
	case c == nil:
		return resultNormal
	case c.session != nil || c.flags&clientControl != 0:
		it.write(b.data)
		return resultNormal
	}
	return it.saveBuffer(b, "-", false)
}

func (it *item) cmdSaveBuffer(args *cmdlang.Args) result {
	b, r := it.bufferToWrite(args)
	if b == nil {
		return r
	}
	path, _ := args.Text(0)
	return it.saveBuffer(b, it.expand(path), args.Has('a'))
}

func (it *item) bufferToWrite(args *cmdlang.Args) (*pasteBuffer, result) {
	b, name, named := it.chosenBuffer(args)
	switch {
	case b == nil && named:
		return nil, it.fail("no buffer %s", name)
	case b == nil:
		return nil, it.fail("no buffers")
	}
	return b, resultNormal
}

func (it *item) saveBuffer(b *pasteBuffer, path string, add bool) result {
	it.srv.writeFile(it.client, path, add, b.data, func(f *file, err error) {
		if err != nil {
			it.errorf("%s: %s", fileError(err), f.path)
		}
		it.proceed()
	})
	return resultWait
}

func (it *item) cmdLoadBuffer(args *cmdlang.Args) result {
	s, tc := it.srv, it.targetClient
	name, named := args.Get('b')
	path, _ := args.Text(0)
	s.readFile(it.client, it.expand(path), nil, func(f *file, err error) {
		switch {
		case err != nil:
			it.errorf("%s: %s", fileError(err), f.path)
		case len(f.data) == 0:
		default:
			if err := s.storeBuffer(name, named, f.data); err != nil {
				it.errorf("%v", err)
			} else if args.Has('w') && tc != nil && tc.session != nil && tc.flags&clientDead == 0 {
				tc.tty.setSelection("", f.data)
			}
		}
		it.proceed()
	})
	return resultWait
}

func (it *item) cmdPasteBuffer(args *cmdlang.Args) result {
	p := it.target.pane
	if p.exited() {
		return it.fail("target pane has exited")
	}
	b, name, named := it.chosenBuffer(args)
	if b == nil {
		if named {
			return it.fail("no buffer %s", name)
		}
		return resultNormal
	}
	if p.flags&paneInputOff == 0 {
		separator, ok := args.Get('s')
		if !ok {
			if separator = "\r"; args.Has('r') {
				separator = "\n"
			}
		}
		marks := args.Has('p') && p.view.Shown.Mode&screen.ModeBracketPaste != 0
		p.send(pasteText(b.data, separator, args.Has('S'), marks))
	}
	if args.Has('d') {
		it.srv.deleteBuffer(b)
	}
	return resultNormal
}

// pasteText returns what a program gets for a paste. A separator takes the place
// of each newline. Without raw, a control character cannot reach the program.
func pasteText(data []byte, separator string, raw, marks bool) []byte {
	var out []byte
	if marks {
		out = append(out, "\x1b[200~"...)
	}
	for line := range bytes.Lines(data) {
		line, ended := bytes.CutSuffix(line, []byte("\n"))
		if raw {
			out = append(out, line...)
		} else {
			out = append(out, char.Escape(string(line), char.VisSafe|char.VisNoSlash)...)
		}
		if ended {
			out = append(out, separator...)
		}
	}
	if marks {
		out = append(out, "\x1b[201~"...)
	}
	return out
}
