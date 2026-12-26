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

// This file translates the strings of input.c of tmux (D107).

package input

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// The values of the option get-clipboard.
const (
	getClipboardOff = iota
	getClipboardBuffer
	getClipboardRequest
	getClipboardBoth
)

// passthroughAll is the value of the option allow-passthrough for a pane that
// nobody sees.
const passthroughAll = 2

const (
	// maxProgramText and maxProgramMessage are the limits of OSC 7501.
	maxProgramText    = 32
	maxProgramMessage = 2048
	maxProgramEncoded = 2732
	// maxCommandLine is the limit of a command line of OSC 133.
	maxCommandLine = 16384
)

// device runs a device control string (DCS).
func (p *Parser) device() {
	if p.discard {
		return
	}
	data := p.data
	if p.host != nil && p.cfg.Images != nil && len(p.intermediate) == 0 && data[0] == 'q' {
		if !p.split() {
			return
		}
		p.cfg.Images.SIXEL(p.w, data, max(p.get(1, 0, 0), 0), p.cell.BG)
	}
	if string(p.intermediate) == "$" && data[0] == 'q' {
		p.replyStyle(data)
		return
	}
	allow := p.cfg.Pane.Number("allow-passthrough")
	if text, ok := bytes.CutPrefix(data, []byte("tmux;")); ok && allow != 0 {
		p.w.RawString(text, allow == passthroughAll)
	}
}

// replyStyle answers DECRQSS. The style of the cursor is the only one that it
// knows.
func (p *Parser) replyStyle(data []byte) {
	if !bytes.HasPrefix(data, []byte("q q")) {
		p.replyf("\x1bP0$r\x1b\\")
		return
	}
	s := p.w.Screen()
	var n int
	if s.CursorStyle != screen.CursorDefault {
		n = 2 * int(s.CursorStyle)
		if s.Mode&screen.ModeCursorBlinking != 0 {
			n--
		}
	} else if n = int(p.cfg.Pane.Number("cursor-style")); n < 0 || n > 6 {
		n = 0
	}
	p.replyf("\x1bP1$r q%d q\x1b\\", n)
}

// application runs an application program command (APC), which sets the title
// or draws an image.
func (p *Parser) application() {
	if p.discard || p.host == nil {
		return
	}
	if p.cfg.Images != nil && len(p.data) > 1 && p.data[0] == 'G' {
		if reply := p.cfg.Images.Kitty(p.w, p.data, p.cell.BG); reply != "" {
			p.reply(reply)
		}
		return
	}
	p.setTitle(string(p.data))
}

func (p *Parser) setTitle(title string) {
	if p.host == nil || p.cfg.Pane.Number("allow-set-title") == 0 || !p.w.Screen().SetTitle(title, true) {
		return
	}
	p.host.TitleChanged(title)
	p.host.InfoChanged()
}

// rename gives the window a name.
func (p *Parser) rename() {
	if p.host == nil || p.discard || p.cfg.Pane.Number("allow-rename") == 0 {
		return
	}
	name := string(p.data)
	if !char.Valid(name) {
		return
	}
	p.host.Rename(name)
	p.host.InfoChanged()
}

// command runs an operating system command (OSC).
func (p *Parser) command() {
	if p.discard {
		return
	}
	text := string(p.data)
	n, i := uint32(0), 0
	for ; i < len(text) && text[i] >= '0' && text[i] <= '9'; i++ {
		// A number that is too large starts again at 0, as in C tmux.
		n = n*10 + uint32(text[i]-'0')
	}
	if i == 0 {
		return
	}
	if text = text[i:]; text != "" {
		if text[0] != ';' {
			return
		}
		text = text[1:]
	}

	switch n {
	case 0, 2:
		p.setTitle(text)
	case 4:
		p.setPalette(text)
	case 7:
		p.setPath(text)
	case 8:
		p.setLink(text)
	case 9:
		p.setProgress(text)
	case 10, 11:
		p.defaultColour(n == 11, text)
	case 12:
		p.cursorColour(text)
	case 52:
		p.clipboard(text)
	case 104:
		p.resetPalette(text)
	case 110, 111:
		if text == "" {
			p.setDefaultColour(n == 111, colour.Default)
		}
	case 112:
		if text == "" {
			p.w.Screen().CursorColour = colour.None
		}
	case 133:
		p.mark(text)
	case 7501:
		if text == "?" {
			p.replyf("\x1b]7501;?\x1b\\")
		} else if p.host != nil {
			p.programStatus(text)
		}
	}
}

// programStatus runs OSC 7501.
func (p *Parser) programStatus(text string) {
	var st ProgramStatus
	for field := range strings.SplitSeq(text, ":") {
		key, value, hasValue := strings.Cut(field, "=")
		key, value = strings.Trim(key, spaces), strings.Trim(value, spaces)
		if key == "id" {
			// Only the program that owns the pane counts, and it has no ID.
			return
		}
		if !hasValue {
			continue
		}
		switch key {
		case "state":
			st.State = value
		case "kind":
			st.Kind = ""
			if len(value) <= maxProgramText {
				st.Kind, _ = clean(value)
			}
		case "app":
			if len(value) > maxProgramText {
				return
			}
			st.Name, _ = clean(value)
		case "msg":
			var ok bool
			if st.Message, ok = programMessage(value); !ok {
				return
			}
		}
	}
	switch st.State {
	case "clear":
		st = ProgramStatus{}
	case "blocked":
	case "idle", "working", "done", "error":
		st.Kind = ""
	default:
		return
	}
	if st != p.host.ProgramStatus() {
		p.host.SetProgramStatus(st)
		p.host.InfoChanged()
	}
}

// programMessage reads the message of OSC 7501, which is in base64 with or
// without the padding.
func programMessage(s string) (string, bool) {
	if len(s) > maxProgramEncoded {
		return "", false
	}
	if !strings.Contains(s, "=") {
		s += strings.Repeat("=", -len(s)&3)
	}
	b, ok := decode64(s)
	if !ok || len(b) > maxProgramMessage || bytes.IndexByte(b, 0) >= 0 {
		return "", false
	}
	return clean(string(b))
}

// setPath runs OSC 7.
func (p *Parser) setPath(path string) {
	if p.host != nil && p.w.Screen().SetPath(path, true) {
		p.host.InfoChanged()
	}
}

// setProgress runs OSC 9, which is a progress bar (OSC 9;4) or a path (OSC 9;9).
func (p *Parser) setProgress(text string) {
	if path, ok := strings.CutPrefix(text, "9;"); ok {
		p.setPlainPath(path)
		return
	}
	text, ok := strings.CutPrefix(text, "4;")
	if !ok || text == "" || text[0] < '0' || text[0] > '4' {
		return
	}
	state, percent := screen.ProgressState(text[0]-'0'), -1
	if text = text[1:]; text != "" && text != ";" {
		if text, ok = strings.CutPrefix(text, ";"); !ok {
			return
		}
		percent = 0
		for _, c := range []byte(text) {
			if c < '0' || c > '9' || percent > 100 {
				return
			}
			percent = percent*10 + int(c-'0')
		}
		if percent > 100 {
			return
		}
	}
	p.w.Screen().SetProgress(state, percent)
	if p.host != nil {
		p.host.InfoChanged()
	}
}

// setPlainPath makes the URI of OSC 7 from a path that can be in quotes.
func (p *Parser) setPlainPath(path string) {
	host, err := os.Hostname()
	if err != nil {
		return
	}
	if n := len(path); n >= 2 && path[0] == '"' && path[n-1] == '"' {
		path = path[1 : n-1]
	}
	if path == "" || path[0] != '/' {
		return
	}
	var uri strings.Builder
	uri.WriteString("file://" + host)
	for _, c := range []byte(path) {
		if isAlnum(c) || strings.IndexByte("-._~/", c) >= 0 {
			uri.WriteByte(c)
		} else {
			fmt.Fprintf(&uri, "%%%02X", c)
		}
	}
	p.setPath(uri.String())
}

// setLink runs OSC 8.
func (p *Parser) setLink(text string) {
	id := ""
	for {
		i := strings.IndexAny(text, ":;")
		if i < 0 {
			return
		}
		field, end := text[:i], text[i]
		text = text[i+1:]
		if v, ok := strings.CutPrefix(field, "id="); ok && v != "" {
			if id != "" {
				return
			}
			id = v
		}
		if end == ';' {
			break
		}
	}
	if text == "" {
		p.cell.Link = 0
		return
	}
	p.cell.Link = p.w.Screen().Links.Put(text, id)
}

// colourReply returns the answer to a question for a colour. n is the number of
// the OSC, and index the number of the colour for OSC 4. The answer is empty
// when c has no value.
func colourReply(n, index int, c colour.Colour, bell bool) string {
	if c != colour.None {
		c = c.ForceRGB()
	}
	if c == colour.None {
		return ""
	}
	place := ""
	if n == 4 {
		place = fmt.Sprintf("%d;", index)
	}
	r, g, b := c.Split()
	return fmt.Sprintf("\x1b]%d;%srgb:%02x%02x/%02x%02x/%02x%02x%s", n, place, r, r, g, g, b, b, terminator(bell))
}

// terminator returns the end of an answer, which is the one of the question.
func terminator(bell bool) string {
	if bell {
		return "\a"
	}
	return "\x1b\\"
}

// replyColour answers a question for a colour, when it has a value.
func (p *Parser) replyColour(n, index int, c colour.Colour) {
	if reply := colourReply(n, index, c, p.bell); reply != "" {
		p.reply(reply)
	}
}

// setPalette runs OSC 4, which sets colours and asks for them.
func (p *Parser) setPalette(text string) {
	redraw := false
	for text != "" {
		n, rest := integer(text)
		if rest == "" || rest[0] != ';' || n < 0 || n > 255 {
			break
		}
		var value string
		value, text, _ = strings.Cut(rest[1:], ";")
		if value == "?" {
			if c := p.cfg.Palette.Get(colour.Colour(n) | colour.Flag256); c != colour.None {
				p.replyColour(4, int(n), c)
			} else {
				p.request(requestPalette, int(n))
			}
		} else if c, ok := colour.ParseX11(value); ok && p.cfg.Palette.Set(int(n), c) {
			redraw = true
		}
	}
	if redraw {
		p.w.FullRedraw()
	}
}

// resetPalette runs OSC 104, which removes colours of OSC 4.
func (p *Parser) resetPalette(text string) {
	if text == "" {
		p.cfg.Palette.Clear()
		p.w.FullRedraw()
		return
	}
	redraw := false
	for text != "" {
		n, rest := integer(text)
		if rest != "" && rest[0] != ';' || n < 0 || n > 255 {
			break
		}
		if p.cfg.Palette.Set(int(n), colour.None) {
			redraw = true
		}
		text = strings.TrimPrefix(rest, ";")
	}
	if redraw {
		p.w.FullRedraw()
	}
}

// defaultColour runs OSC 10 and OSC 11, which set a default colour or ask for
// it.
func (p *Parser) defaultColour(background bool, text string) {
	if text == "?" {
		switch {
		case p.host == nil:
		case background:
			p.replyColour(11, 0, p.host.Background())
		default:
			p.replyColour(10, 0, p.host.Foreground())
		}
		return
	}
	if c, ok := colour.ParseX11(text); ok {
		p.setDefaultColour(background, c)
	}
}

func (p *Parser) setDefaultColour(background bool, c colour.Colour) {
	palette := p.cfg.Palette
	if palette == nil {
		return
	}
	if background {
		palette.BG = c
	} else {
		palette.FG = c
	}
	if p.host != nil {
		p.host.ColoursChanged(background)
	}
	p.w.FullRedraw()
}

// cursorColour runs OSC 12.
func (p *Parser) cursorColour(text string) {
	s := p.w.Screen()
	if text == "?" {
		if p.host != nil {
			c := s.CursorColour
			if c == colour.None {
				c = s.DefaultCursorColour
			}
			p.replyColour(12, 0, c)
		}
		return
	}
	if c, ok := colour.ParseX11(text); ok {
		s.CursorColour = c
	}
}

// replyTheme answers the question for the theme.
func (p *Parser) replyTheme() {
	if p.host == nil {
		return
	}
	switch p.host.TellTheme() {
	case colour.ThemeDark:
		p.replyf("\x1b[?997;1n")
	case colour.ThemeLight:
		p.replyf("\x1b[?997;2n")
	}
}

// mark runs OSC 133, with which a shell marks its prompts and commands.
func (p *Parser) mark(text string) {
	if text == "" {
		return
	}
	s := p.w.Screen()
	l := s.Grid.Line(s.Grid.HSize + s.Y)
	switch text[0] {
	case 'A', 'N':
		markPrompt(l, s.X, text)
		if p.host == nil {
			break
		}
		if st := p.host.ProgramStatus().State; text[0] == 'A' && st != "" {
			// A status that says how the work ended stays.
			if st != "done" && st != "error" {
				p.host.SetProgramStatus(ProgramStatus{})
			}
			p.host.InfoChanged()
		}
		p.host.PromptShown()
	case 'P':
		markPrompt(l, s.X, text)
	case 'B', 'I':
		if l != nil && l.Flags&grid.LineStartCommand == 0 {
			l.Flags |= grid.LineStartCommand
			l.OSC133.CommandCol = uint16(s.X)
		}
	case 'C':
		if l != nil && l.Flags&grid.LineStartOutput == 0 {
			l.Flags |= grid.LineStartOutput
			l.OSC133.OutputStartCol = uint16(s.X)
		}
		if p.host != nil {
			p.host.CommandStarted(commandLine(text[1:]))
		}
	case 'D':
		status, known := exitStatus(text[1:])
		if p.host != nil {
			p.host.CommandFinished(status)
		}
		if l == nil {
			break
		}
		l.Flags |= grid.LineEndOutput
		l.Flags &^= grid.LineEndOutputStatus
		if known {
			l.Flags |= grid.LineEndOutputStatus
		}
		l.OSC133.OutputEndCol = uint16(s.X)
		l.OSC133.ExitStatus = uint8(status)
	}
}

// markPrompt keeps the first prompt of a line.
func markPrompt(l *grid.Line, x int, text string) {
	if l == nil || l.Flags&(grid.LineStartPrompt|grid.LineSecondPrompt) != 0 {
		return
	}
	flag := grid.LineStartPrompt
	for {
		_, rest, ok := strings.Cut(text, ";k=")
		if !ok {
			break
		}
		if text = rest; text != "" && (text[0] == 's' || text[0] == 'c') && (len(text) == 1 || text[1] == ';') {
			flag = grid.LineSecondPrompt
			break
		}
	}
	l.Flags |= flag
	l.OSC133.PromptCol = uint16(x)
}

// exitStatus reads the exit status of OSC 133;D from the text after the D. A
// wrong number is 255.
func exitStatus(text string) (status int, known bool) {
	text, ok := strings.CutPrefix(text, ";")
	text, _, _ = strings.Cut(text, ";")
	if !ok || text == "" || strings.Contains(text, "=") {
		return 0, false
	}
	n, rest := integer(text)
	if len(rest) != 0 || n < 0 || n > 255 {
		return 255, true
	}
	return int(n), true
}

// commandLine reads the command line of OSC 133;C from the text after the C.
func commandLine(text string) (line string, known bool) {
	text, ok := strings.CutPrefix(text, ";")
	if !ok {
		return "", false
	}
	for field := range strings.SplitSeq(text, ";") {
		value, ok := strings.CutPrefix(field, "cmdline_url=")
		if !ok {
			continue
		}
		b := make([]byte, 0, min(len(value), maxCommandLine))
		for i := 0; i < len(value); i++ {
			if len(b) == maxCommandLine {
				return "", false
			}
			c := value[i]
			if c == '%' {
				if len(value)-i < 3 {
					return "", false
				}
				high, low := hexDigit(value[i+1]), hexDigit(value[i+2])
				if high < 0 || low < 0 || high+low == 0 {
					return "", false
				}
				c = byte(high<<4 | low)
				i += 2
			}
			b = append(b, c)
		}
		return clean(string(b))
	}
	return "", false
}

// clipboardReply returns the answer to a question for a clipboard. clip is its
// letter, or 0.
func clipboardReply(text []byte, bell bool, clip byte) string {
	name := ""
	if clip != 0 {
		name = string(rune(clip))
	}
	return "\x1b]52;" + name + ";" + base64.StdEncoding.EncodeToString(text) + terminator(bell)
}

// clipboard runs OSC 52, which sets a clipboard or asks for it.
func (p *Parser) clipboard(text string) {
	if p.host == nil || p.cfg.Server.Number("set-clipboard") != clipboardOn {
		return
	}
	names, data, ok := strings.Cut(text, ";")
	if !ok || data == "" {
		return
	}
	var clips []byte
	for _, c := range []byte(names) {
		if strings.IndexByte("cpqs01234567", c) >= 0 && bytes.IndexByte(clips, c) < 0 {
			clips = append(clips, c)
		}
	}
	if data == "?" {
		clip := byte(0)
		if len(clips) > 0 {
			clip = clips[0]
		}
		p.askClipboard(clip)
		return
	}
	b, ok := decode64(data)
	if !ok {
		return
	}
	w := p.cfg.View.Writer(nil)
	w.SetSelection(string(clips), b)
	w.Stop()
	p.host.ClipboardSet()
	p.host.AddBuffer(b)
}

func (p *Parser) askClipboard(clip byte) {
	switch p.cfg.Server.Number("get-clipboard") {
	case getClipboardOff:
	case getClipboardBuffer:
		if !p.host.HasTerminal() {
			return
		}
		if b, ok := p.host.NewestBuffer(); ok {
			p.reply(clipboardReply(b, p.bell, clip))
		}
	default:
		p.request(requestClipboard, 0)
	}
}
