/*
 * Copyright (c) 2020 Anindya Mukherjee <anindya49@hotmail.com>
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

// This file translates the part of grid-reader.c of tmux that finds the output
// of a command with the marks of OSC 133 (D107).

package grid

// Range is a part of the text of a grid. The end is after the last character.
type Range struct {
	StartX, StartY, EndX, EndY int
}

// marks is the columns of the marks of OSC 133 in a line.
type marks struct {
	prompt, start, end          int
	hasPrompt, hasStart, hasEnd bool
}

func (g *Grid) marks(y int) marks {
	l := &g.lines[y]
	return marks{
		prompt:    int(l.OSC133.PromptCol),
		start:     int(l.OSC133.OutputStartCol),
		end:       int(l.OSC133.OutputEndCol),
		hasPrompt: l.Flags&LineStartPrompt != 0,
		hasStart:  l.Flags&LineStartOutput != 0,
		hasEnd:    l.Flags&LineEndOutput != 0,
	}
}

// lastUsed returns the end of the last used line.
func (g *Grid) lastUsed() (x, y int) {
	y = g.Rows() - 1
	for y > 0 && g.lines[y].used == 0 {
		y--
	}
	return g.lines[y].Used(), y
}

// previousOutput finds the last complete output before the cursor. It reads the
// marks from the top, because then the start of an output comes before its end.
func (r *Reader) previousOutput() (found Range, ok bool) {
	var now Range
	pending, prompted := false, false
	for y := 0; y < r.Grid.Rows() && y <= r.Y; y++ {
		m := r.Grid.marks(y)
		// Marks after the cursor do not count.
		hasStart := m.hasStart && (y != r.Y || m.start <= r.X)
		hasEnd := m.hasEnd && (y != r.Y || m.end <= r.X)
		endFirst := hasStart && hasEnd && m.end < m.start

		if hasStart && !endFirst {
			now.StartX, now.StartY = m.start, y
			pending = true
		}
		// The output can have erased the mark of its start.
		if !pending && !prompted && m.hasEnd && (!m.hasPrompt || m.end <= m.prompt) {
			now.StartX, now.StartY = 0, 0
			pending = true
		}
		if pending && hasEnd {
			now.EndX, now.EndY = m.end, y
			found, ok = now, true
			pending = false
		}
		if hasStart && endFirst {
			now.StartX, now.StartY = m.start, y
			pending = true
		}
		if m.hasPrompt {
			// A prompt ends an output that has no end.
			if !hasStart || m.start < m.prompt {
				pending = false
			}
			prompted = true
		}
	}
	return found, ok
}

// OutputRange returns the output of the command at the cursor. When its prompt
// has no output yet, it returns the output before. It reports false when there
// is none.
func (r *Reader) OutputRange() (Range, bool) {
	g := r.Grid
	rows := g.Rows()

	// The last prompt before the cursor. Without one, its mark can have left
	// the history.
	promptX, promptY := 0, -1
	for y := 0; y < rows && y <= r.Y; y++ {
		if m := g.marks(y); m.hasPrompt {
			if y == r.Y && m.prompt > r.X {
				break
			}
			promptX, promptY = m.prompt, y
		}
	}

	var out Range
	started := false
	y := max(promptY, 0)
	for ; y < rows; y++ {
		m := g.marks(y)
		next := y != promptY && m.hasPrompt
		if m.hasStart && (y != promptY || m.start >= promptX) && (!next || m.start < m.prompt) {
			out.StartX, out.StartY = m.start, y
			started = true
		}
		// Both the prompt and the start can have left the history.
		if !started && promptY < 0 && m.hasEnd && (!next || m.end <= m.prompt) {
			out.StartX, out.StartY = 0, 0
			started = true
		}
		// An output can end in the line of the next prompt.
		if started && m.hasEnd && (y != promptY || m.end >= promptX) && (y != out.StartY || m.end >= out.StartX) {
			out.EndX, out.EndY = m.end, y
			return out, true
		}
		if next {
			break
		}
	}
	if !started {
		return r.previousOutput()
	}
	if y != rows {
		// The next prompt came before the end.
		return Range{}, false
	}
	// The command still runs.
	out.EndX, out.EndY = g.lastUsed()
	return out, true
}
