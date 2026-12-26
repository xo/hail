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
	"strings"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/layout"
	"github.com/xo/hail/guests/tmux/internal/tty"
)

func (it *item) cmdRefreshClient(args *cmdlang.Args) result {
	c := it.targetClient
	if args.Has('c') || args.Has('L') || args.Has('R') || args.Has('U') || args.Has('D') {
		return it.panClient(args)
	}
	switch {
	case args.Has('l'):
		c.tty.queryClipboard()
		return resultNormal
	case args.Has('q'):
		c.tty.querySize()
		return resultNormal
	}
	for _, flag := range []byte("Ff") { // -F is another name of -f
		if names, ok := args.Get(flag); ok {
			c.setFlags(names)
		}
	}
	if report, ok := args.Get('r'); ok {
		c.reportColour(report)
	}
	control := c.flags&clientControl != 0 && c.control != nil
	switch {
	case (args.Has('A') || args.Has('B') || args.Has('C')) && !control:
		return it.fail("not a control client")
	case args.Has('A'):
		for _, v := range args.FlagValues('A') {
			c.setPaneOutput(v.Text)
		}
		return resultNormal
	case args.Has('B'):
		for _, v := range args.FlagValues('B') {
			c.control.subscribe(v.Text)
		}
		return resultNormal
	case args.Has('C'):
		size, _ := args.Get('C')
		return it.resizeControl(size)
	}
	c.flags |= clientStatusForce
	if args.Has('S') {
		c.redrawStatusLater()
	} else {
		c.redraw()
	}
	return resultNormal
}

// panClient moves the part of a large window that the client shows.
func (it *item) panClient(args *cmdlang.Args) result {
	c := it.targetClient
	adjust := uint32(1)
	if text, ok := args.Text(0); ok {
		n, err := cmdlang.ParseNumber(text, 1, math.MaxInt32)
		if err != nil {
			return it.fail("adjustment %v", err)
		}
		adjust = uint32(n)
	}
	switch {
	case args.Has('c'):
		c.pan.window = nil
	case c.session != nil:
		w, o := c.session.current.window, c.windowOffset()
		if c.pan.window != w {
			c.pan = pan{window: w, x: o.x, y: o.y}
		}
		switch {
		case args.Has('L'):
			c.pan.x = panBack(c.pan.x, adjust)
		case args.Has('R'):
			c.pan.x = panForward(c.pan.x, adjust, w.width-o.width)
		case args.Has('U'):
			c.pan.y = panBack(c.pan.y, adjust)
		default:
			c.pan.y = panForward(c.pan.y, adjust, w.height-o.height)
		}
	}
	c.updateOffset()
	c.redraw()
	return resultNormal
}

func panBack(at int, by uint32) int { return max(at-int(by), 0) }

// panForward counts without a sign, as C does. So there is no limit when the
// window is smaller than the terminal.
func panForward(at int, by uint32, limit int) int {
	return int(min(uint32(at)+by, uint32(limit)))
}

// paneArgument splits %PANE:TEXT. The pane is nil when there is no such pane.
func (s *server) paneArgument(text string) (p *pane, rest string) {
	id, rest, ok := strings.Cut(text, ":")
	if !ok {
		return nil, ""
	}
	return s.paneByID(id), rest
}

func (c *client) setPaneOutput(text string) {
	p, state := c.srv.paneArgument(text)
	if p == nil {
		return
	}
	switch state {
	case "on":
		c.control.setPaneOn(p)
	case "off":
		c.control.setPaneOff(p)
	case "continue":
		c.control.continuePane(p)
	case "pause":
		c.control.pausePane(p)
	}
}

// reportColour takes a color of the terminal behind a client in control mode.
func (c *client) reportColour(text string) {
	p, report := c.srv.paneArgument(text)
	if p == nil {
		return
	}
	which, colour, ok := c.tty.tty.ParseColour(report)
	switch {
	case !ok:
	case which == tty.Foreground:
		p.controlFG = colour
	case p.controlBG != colour:
		p.controlBG = colour
		p.flags |= paneThemeChanged
	}
}

// subscribe adds a subscription, or removes the one with the name text when the
// text is no subscription.
func (k *control) subscribe(text string) {
	sub, ok := parseSubscription(text)
	if !ok {
		k.monitors.remove(text)
		return
	}
	sub.initial = true
	k.monitors.add(sub)
}

func sizeFits(width, height uint32) bool {
	return width >= layout.WindowMinimum && width <= layout.WindowMaximum &&
		height >= layout.WindowMinimum && height <= layout.WindowMaximum
}

// resizeControl sets the size of the client, or the one of a window for it.
func (it *item) resizeControl(text string) result {
	c, s := it.targetClient, it.srv
	const badSize = "size too small or too big"
	if n := scanNumbers(text, "@%:%x%"); len(n) == 3 {
		if !sizeFits(n[1], n[2]) {
			return it.fail(badSize)
		}
		c.control.windows[n[0]] = windowSize{width: int(n[1]), height: int(n[2])}
		c.flags |= clientWindowSizeChanged
		s.recalculateSizesNow(true)
		return resultNormal
	} else if len(n) > 0 {
		// Any text can follow the number of the window, also a bad size.
		delete(c.control.windows, n[0])
		s.recalculateSizesNow(true)
		return resultNormal
	}
	n := scanNumbers(text, "%,%")
	if len(n) != 2 {
		n = scanNumbers(text, "%x%")
	}
	if len(n) != 2 {
		return it.fail("bad size argument")
	}
	if !sizeFits(n[0], n[1]) {
		return it.fail(badSize)
	}
	c.tty.setSize(int(n[0]), int(n[1]))
	c.flags |= clientSizeChanged
	s.recalculateSizesNow(true)
	return resultNormal
}

// scanNumbers reads numbers as sscanf does. Each % in the format is a number
// (%u of C). It returns the numbers up to the first place where the text does
// not match. More text can follow.
func scanNumbers(text, format string) []uint32 {
	var list []uint32
	for _, f := range []byte(format) {
		if f != '%' {
			if text == "" || text[0] != f {
				return list
			}
			text = text[1:]
			continue
		}
		text = strings.TrimLeft(text, " \t\n\v\f\r")
		minus := strings.HasPrefix(text, "-")
		if minus || strings.HasPrefix(text, "+") {
			text = text[1:]
		}
		end := 0
		var n uint64
		for ; end < len(text) && text[end] >= '0' && text[end] <= '9'; end++ {
			d := uint64(text[end] - '0')
			if n > (math.MaxUint64-d)/10 {
				n, minus = math.MaxUint64, false // strtoul stops there
				for end < len(text) && text[end] >= '0' && text[end] <= '9' {
					end++
				}
				break
			}
			n = n*10 + d
		}
		if end == 0 {
			return list
		}
		if minus {
			n = -n
		}
		list = append(list, uint32(n))
		text = text[end:]
	}
	return list
}
