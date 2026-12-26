/*
 * Copyright (c) 2008 Nicholas Marriott <nicholas.marriott@gmail.com>
 * Copyright (c) 2016 Avi Halachmi <avihpit@yahoo.com>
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

// This file translates the palettes of colour.c of tmux (D107).

package colour

// Palette holds the colours that a pane puts in the place of the default ones
// and of the 256.
type Palette struct {
	// FG and BG are the default colours of the text and the background.
	FG, BG Colour

	// colours come from the program in the pane, and defaults from the option
	// pane-colours. None means that there is no other colour.
	colours, defaults *[256]Colour
}

// NewPalette returns a palette that changes nothing.
func NewPalette() *Palette {
	return &Palette{FG: Default, BG: Default}
}

// Clear removes every colour but the ones of the option.
func (p *Palette) Clear() {
	if p != nil {
		p.FG, p.BG, p.colours = Default, Default, nil
	}
}

// Get returns the colour in the place of c, or None.
func (p *Palette) Get(c Colour) Colour {
	if p == nil {
		return None
	}
	switch {
	case c >= 90 && c <= 97:
		c = c - 90 + 8
	case c&Flag256 != 0:
		c &^= Flag256
	case c >= 8:
		return None
	}
	if c < 0 || c > 255 {
		return None
	}
	if p.colours != nil && p.colours[c] != None {
		return p.colours[c]
	}
	if p.defaults != nil {
		return p.defaults[c]
	}
	return None
}

// Set puts c in the place of the colour with the number n. None removes it. It
// reports whether the palette changed.
func (p *Palette) Set(n int, c Colour) bool {
	if p == nil || n < 0 || n > 255 || c == None && p.colours == nil {
		return false
	}
	if p.colours == nil {
		p.colours = noColours()
	}
	p.colours[n] = c
	return true
}

// SetDefaults takes the value of the option pane-colours, which has a colour
// for some of the numbers from 0 to 255.
func (p *Palette) SetDefaults(option map[int]Colour) {
	if p == nil {
		return
	}
	if len(option) == 0 {
		p.defaults = nil
		return
	}
	p.defaults = noColours()
	for n, c := range option {
		if n >= 0 && n <= 255 {
			p.defaults[n] = c
		}
	}
}

func noColours() *[256]Colour {
	var list [256]Colour
	for i := range list {
		list[i] = None
	}
	return &list
}
