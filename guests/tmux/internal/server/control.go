/*
 * Copyright (c) 2012 Nicholas Marriott <nicholas.marriott@gmail.com>
 * Copyright (c) 2012 George Nachman <tmux@georgester.com>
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
	"bytes"
	"container/list"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// controlLow and controlHigh are the marks of the output that a client has
	// not taken. Below the first the server writes more, up to the second.
	controlLow  = 512
	controlHigh = 8192
	// controlMinimum is the least that a pane writes in its turn.
	controlMinimum = 32
	// controlMaxAge is how late the output of a pane can be for a client
	// without the flag pause-after.
	controlMaxAge = 5 * time.Minute
	// controlMaxReplies is the most text that waits for a client.
	controlMaxReplies = 64 << 20
	// controlMaxLine is the longest command. C has no limit here.
	controlMaxLine = 64 << 20

	// controlStart comes first for a client that started with -CC.
	controlStart = "\x1bP1000p"
)

// control is the state of a client in control mode. A nil control does nothing.
//
// The output of the panes and the other lines wait in one queue, so that they
// reach the client in their order. A line behind the output of a pane waits
// until the client took all of that output.
type control struct {
	client *client
	// in and out can be the same file.
	in, out controlFile
	reader  *source
	writer  *stream
	// input is the start of a line that has no end yet.
	input []byte

	panes map[uint32]*controlPane
	// waiting holds the panes with output, in the order in which they write.
	waiting []*controlPane
	windows map[uint32]windowSize

	// blocks holds each *controlBlock that waits, the oldest first.
	blocks *list.List
	// replies is the size of the lines in blocks.
	replies int
	woken   bool
	// deaf is set when the client gives no more commands, and stuck when it
	// takes no more output because of an error.
	deaf, stuck, stopped bool

	monitors *monitorSet

	// guards is how many replies are open. No notification can be inside a
	// reply, so deferred holds them until its end.
	guards   int
	deferred []string
}

// controlBlock is a part of the output of a pane, or one other line.
type controlBlock struct {
	// size is how much of the output is left. It is 0 for a line.
	size int
	line string
	at   time.Time
	// place is the element of the queue with the block.
	place *list.Element
}

// controlPane is how far a client is in the output of a pane.
type controlPane struct {
	id uint32
	// written is the place up to which the client got the output, and queued
	// the one up to which there are blocks.
	written, queued uint64
	off, paused     bool
	waiting         bool
	blocks          []*controlBlock
}

// startControl starts the control mode of a client.
func (c *client) startControl() {
	k := &control{
		client: c, panes: map[uint32]*controlPane{}, windows: map[uint32]windowSize{}, blocks: list.New(),
	}
	c.control = k
	c.stdin = c.ownFile(c.stdin)
	if c.flags&clientControlControl != 0 {
		if c.stdout != nil {
			_ = c.stdout.Close() // the terminal is the input
			c.stdout = nil
		}
		k.in = controlFileOf(c.stdin)
		k.out = k.in
	} else {
		c.stdout = c.ownFile(c.stdout)
		k.in, k.out = controlFileOf(c.stdin), controlFileOf(c.stdout)
	}
	k.monitors = c.srv.newMonitorSet(c, nil, k.changed)
	if k.in == nil || k.out == nil {
		c.flags |= clientExit
		return
	}
	k.writer = c.srv.newStream(k.out, k.flush, func(err error) {
		k.stuck = true
		k.failed("writing", err)
	})
	if c.flags&clientControlControl != 0 {
		k.write(controlStart)
	}
}

// ownFile returns the file in a form in which the server can end a read or a
// write that waits.
func (c *client) ownFile(f *os.File) *os.File {
	if f == nil {
		return nil
	}
	own, err := pollable(f)
	if err != nil {
		c.logf("taking a file: %v", err)
		return f
	}
	return own
}

// controlFile is a file of a control client. Its deadlines end a read or a
// write that waits.
type controlFile interface {
	io.ReadWriter
	SetReadDeadline(t time.Time) error
	SetWriteDeadline(t time.Time) error
}

func (k *control) failed(what string, err error) {
	if !k.stopped {
		k.client.logf("%s: %v", what, err)
		k.client.flags |= clientExit
	}
}

// ready starts to read the commands of the client.
func (k *control) ready() {
	if k == nil || k.reader != nil || k.in == nil || k.deaf || k.stopped {
		return
	}
	k.reader = k.client.srv.newSource(k.in, k.received, func(err error) { k.failed("reading", err) })
}

// stop ends the control mode.
func (k *control) stop() {
	if k == nil {
		return
	}
	k.stopped = true
	k.monitors.stop()
	k.endInput()
	k.endOutput()
	k.resetOffsets()
	k.dropBlocks()
	k.windows, k.deferred, k.input = nil, nil, nil
	k.client.control = nil
}

// The input.

func (k *control) received(b []byte) {
	c, s := k.client, k.client.srv
	k.input = append(k.input, b...)
	for {
		line, rest, ok := bytes.Cut(k.input, []byte("\n"))
		if !ok {
			break
		}
		k.input = rest
		// C ends the text at a zero byte.
		line, _, _ = bytes.Cut(line, []byte("\x00"))
		c.logf("control: %s", line)
		if len(line) == 0 {
			c.flags |= clientExit
			return
		}
		st := newState(noTarget(0), noEvent(), stateControl)
		commands, err := s.parser(c).String(nil, string(line))
		if err != nil {
			c.queue.append(controlError(s, st, err))
			continue
		}
		c.queue.append(s.commandItems(commands, st))
	}
	if len(k.input) > controlMaxLine {
		k.failed("reading", errors.New("the line is too long"))
		return
	}
	if len(k.input) == 0 {
		k.input = nil
	}
	k.reader.resume()
}

// controlError returns an item that replies with an error of the parser.
func controlError(s *server, st *state, err error) []*item {
	items := s.callback("control-error", func(it *item) result {
		it.writeGuard("begin")
		it.client.control.writeLine("parse error: " + err.Error())
		it.writeGuard("error")
		return resultNormal
	})
	items[0].state = st
	return items
}

// The other lines.

func (k *control) write(text string) { k.writer.Write([]byte(text)) } //nolint:errcheck // a stream takes all

// tooFar ends a client that does not read its output.
func (k *control) tooFar() {
	k.client.exitMessage = "too far behind"
	k.client.flags |= clientExit
	k.discardOutput()
}

// hasRoom reports whether the client can get n more bytes of lines. When it
// cannot, the client ends.
func (k *control) hasRoom(n int) bool {
	c := k.client
	if c.flags&clientControlDiscard != 0 {
		return false
	}
	n += k.writer.pending() + k.replies
	if n < controlMaxReplies {
		return true
	}
	c.logf("%d bytes of replies wait", n)
	if c.flags&clientExit == 0 {
		k.tooFar()
	}
	c.flags |= clientControlDiscard
	return false
}

// writeLine writes a line of the output of a command. The text can hold
// anything, so nothing here looks at it.
func (k *control) writeLine(line string) {
	if k == nil || k.stopped || !k.hasRoom(len(line)+1) {
		return
	}
	if k.blocks.Len() == 0 {
		k.write(line + "\n")
		return
	}
	k.push(&controlBlock{line: line, at: time.Now()})
	k.replies += len(line) + 1
	k.wake()
}

// writeGuard writes the line that starts or ends the reply to a command. The
// notifications that came during the outermost reply follow it.
func (k *control) writeGuard(word string, at time.Time, number uint32, fromControl bool) {
	if k == nil {
		return
	}
	begin := word == "begin"
	if begin {
		k.guards++
	}
	flag := 0
	if fromControl {
		flag = 1
	}
	k.writeLine(fmt.Sprintf("%%%s %d %d %d", word, at.Unix(), number, flag))
	if begin || k.guards == 0 {
		return
	}
	if k.guards--; k.guards == 0 {
		lines := k.deferred
		k.deferred = nil
		for _, line := range lines {
			k.writeLine(line)
		}
	}
}

// notify writes a notification.
func (k *control) notify(line string) {
	switch {
	case k == nil || k.stopped:
	case k.guards == 0:
		k.writeLine(line)
	default:
		k.deferred = append(k.deferred, line)
	}
}

// The queue.

func (k *control) push(b *controlBlock) { b.place = k.blocks.PushBack(b) }

func (k *control) drop(b *controlBlock) {
	if b.size == 0 {
		k.replies -= len(b.line) + 1
	}
	k.blocks.Remove(b.place)
}

func (k *control) dropBlocks() {
	k.blocks.Init()
	k.replies = 0
}

// firstLine returns the line at the head of the queue, or nil when the queue is
// empty or starts with the output of a pane.
func (k *control) firstLine() *controlBlock {
	if e := k.blocks.Front(); e != nil {
		if b, _ := e.Value.(*controlBlock); b.size == 0 {
			return b
		}
	}
	return nil
}

// writeLines writes the lines before the next output of a pane, and returns how
// many bytes it wrote.
func (k *control) writeLines() int {
	n := 0
	for b := k.firstLine(); b != nil; b = k.firstLine() {
		k.write(b.line + "\n")
		n += len(b.line) + 1
		k.drop(b)
	}
	return n
}

// wake writes what waits in the next turn of the loop. When the client still
// has much to take, the writer calls flush after that.
func (k *control) wake() {
	if k.woken || k.writer.pending() > controlLow {
		return
	}
	k.woken = true
	k.client.srv.post(func() {
		k.woken = false
		k.flush()
	})
}

// flush writes the output of the panes in turns, up to controlHigh.
func (k *control) flush() {
	used := k.writer.pending()
	if k.stopped || used > controlLow {
		return
	}
	used += k.writeLines()
	for used < controlHigh && len(k.waiting) > 0 {
		// One byte can take four, and C counts three.
		limit := max((controlHigh-used)/len(k.waiting)/3, controlMinimum)
		for _, cp := range slices.Clone(k.waiting) {
			if used >= controlHigh {
				break
			}
			n, more := k.writePane(cp, limit)
			used += n
			if !more {
				cp.waiting = false
				k.waiting = slices.DeleteFunc(k.waiting, func(o *controlPane) bool { return o == cp })
			}
		}
	}
}

// The output of the panes.

// pane returns the pane when the session of the client has it.
func (k *control) pane(id uint32) *pane {
	c := k.client
	if c.session == nil {
		return nil
	}
	if p := c.srv.findPane(id); p != nil && c.session.has(p.window) {
		return p
	}
	return nil
}

func (k *control) addPane(p *pane) *controlPane {
	cp := k.panes[p.id]
	if cp == nil {
		cp = &controlPane{id: p.id, written: p.parsed, queued: p.parsed}
		k.panes[p.id] = cp
	}
	return cp
}

// restart lets the client go on from the output that the pane has shown.
func (cp *controlPane) restart(p *pane) { cp.written, cp.queued = p.parsed, p.parsed }

func (k *control) discardPane(cp *controlPane) {
	for _, b := range cp.blocks {
		k.drop(b)
	}
	cp.blocks = nil
}

// resetOffsets forgets each pane.
func (k *control) resetOffsets() {
	if k == nil {
		return
	}
	for _, cp := range k.panes { // the order does not show
		k.discardPane(cp)
	}
	clear(k.panes)
	k.waiting = nil
}

// resetPane is for a pane that got a new program, whose output starts again.
func (k *control) resetPane(p *pane) {
	if k == nil {
		return
	}
	if cp := k.panes[p.id]; cp != nil {
		k.discardPane(cp)
		cp.restart(p)
	}
}

// paneOffset returns the place up to which the client needs no output of the
// pane any more. known is false when the client does not hold any back, and
// stopped is true when the client takes no more now.
func (k *control) paneOffset(p *pane) (offset uint64, known, stopped bool) {
	if k == nil || k.client.flags&clientNoOutput != 0 {
		return 0, false, false
	}
	cp := k.panes[p.id]
	switch {
	case cp == nil || cp.paused:
		return 0, false, false
	case cp.off:
		return 0, false, true
	}
	return cp.written, true, k.writer.pending() >= controlLow
}

func (k *control) setPaneOn(p *pane) {
	if cp := k.panes[p.id]; cp != nil && cp.off {
		cp.off = false
		cp.restart(p)
	}
}

func (k *control) setPaneOff(p *pane) {
	cp := k.addPane(p)
	k.discardPane(cp)
	cp.restart(p)
	cp.off = true
}

func (k *control) continuePane(p *pane) {
	if cp := k.panes[p.id]; cp != nil && cp.paused {
		cp.paused = false
		cp.restart(p)
		k.notify("%continue %" + strconv.FormatUint(uint64(p.id), 10))
	}
}

func (k *control) pausePane(p *pane) {
	if cp := k.addPane(p); !cp.paused {
		k.pause(cp)
	}
}

func (k *control) pause(cp *controlPane) {
	cp.paused = true
	k.discardPane(cp)
	k.notify("%pause %" + strconv.FormatUint(uint64(cp.id), 10))
}

// age returns how long the block waits, in whole milliseconds as C counts it.
func (b *controlBlock) age(now time.Time) time.Duration {
	return max(now.Sub(b.at).Truncate(time.Millisecond), 0)
}

// tooOld pauses the pane, or ends the client, when the output waits for too
// long.
func (k *control) tooOld(cp *controlPane) bool {
	if len(cp.blocks) == 0 {
		return false
	}
	age := cp.blocks[0].age(time.Now())
	c := k.client
	switch {
	case age == 0:
		return false
	case c.flags&clientPauseAfter != 0:
		if age < c.pauseAfter {
			return false
		}
		k.pause(cp)
	default:
		if age < controlMaxAge {
			return false
		}
		k.tooFar()
	}
	return true
}

// paneOutput takes note of new output of a pane.
func (k *control) paneOutput(p *pane) {
	if k == nil {
		return
	}
	c := k.client
	if !c.session.has(p.window) {
		return
	}
	cp := k.panes[p.id]
	ignored := c.flags&(clientNoOutput|clientUnattached) != 0
	if cp == nil {
		if ignored {
			return
		}
		cp = k.addPane(p)
	}
	if ignored || cp.off || cp.paused {
		k.discardPane(cp)
		cp.written, cp.queued = p.inputEnd(), p.inputEnd()
		return
	}
	if k.tooOld(cp) {
		return
	}
	n := p.inputEnd() - cp.queued
	if n == 0 {
		return
	}
	cp.queued += n
	b := &controlBlock{size: int(n), at: time.Now()}
	k.push(b)
	cp.blocks = append(cp.blocks, b)
	if !cp.waiting {
		cp.waiting = true
		k.waiting = append(k.waiting, cp)
	}
	// The program can end before the next turn of the loop, and the output of a
	// pane that is gone does not go out.
	k.flush()
}

// writePane writes up to limit bytes of the output of a pane. It returns how
// much it wrote with all that the client reads, and whether more waits.
func (k *control) writePane(cp *controlPane, limit int) (written int, more bool) {
	p := k.pane(cp.id)
	if p == nil || p.terminal == nil {
		k.discardPane(cp)
		return k.writeLines(), false
	}
	var line []byte
	end := func() {
		if line != nil {
			line = append(line, '\n')
			k.writer.Write(line) //nolint:errcheck // a stream takes all
			written += len(line)
			line = nil
		}
	}
	now := time.Now()
	for used := 0; used != limit && len(cp.blocks) > 0; {
		if k.tooOld(cp) {
			line = nil // C drops it too
			break
		}
		b := cp.blocks[0]
		if line == nil {
			line = k.outputStart(cp, b.age(now))
		}
		n := min(b.size, limit-used)
		used += n
		line = appendOutput(line, p.newInput(cp.written)[:n])
		cp.written += uint64(n)
		if n < b.size {
			b.size -= n
			break
		}
		k.drop(b)
		cp.blocks = cp.blocks[1:]
		if k.firstLine() != nil {
			end()
			written += k.writeLines()
		}
	}
	end()
	return written, len(cp.blocks) > 0
}

func (k *control) outputStart(cp *controlPane, age time.Duration) []byte {
	if k.client.flags&clientPauseAfter != 0 {
		return fmt.Appendf(nil, "%%extended-output %%%d %d : ", cp.id, age.Milliseconds())
	}
	return fmt.Appendf(nil, "%%output %%%d ", cp.id)
}

// appendOutput adds b to a line, with the control characters and the backslash
// in octal.
func appendOutput(line, b []byte) []byte {
	for _, ch := range b {
		if ch < ' ' || ch == '\\' {
			line = append(line, '\\', '0'+ch>>6, '0'+ch>>3&7, '0'+ch&7)
		} else {
			line = append(line, ch)
		}
	}
	return line
}

// The end.

// discardOutput drops the output of the panes, and reads no more commands.
func (k *control) discardOutput() {
	for _, cp := range k.panes { // the order does not show
		k.discardPane(cp)
	}
	k.endInput()
}

// endInput reads no more commands. The client itself can read the rest of the
// input (wait-exit), and so can the next program that opens the same named pipe.
func (k *control) endInput() {
	if k == nil || k.deaf {
		return
	}
	k.deaf = true
	k.reader.close()
	if k.in != nil {
		_ = k.in.SetReadDeadline(time.Unix(1, 0)) // a file on a disk does not wait
	}
}

func (k *control) endOutput() {
	k.writer.close()
	if k.out != nil {
		_ = k.out.SetWriteDeadline(time.Unix(1, 0)) // as for the input
	}
}

// discard drops the output of the panes for a client that ends. It returns true
// when the client has all other lines. With force, it drops those too.
func (k *control) discard(force bool) bool {
	k.discardOutput()
	if force {
		k.dropBlocks()
		k.endOutput()
		return true
	}
	if k.blocks.Len() > 0 {
		k.wake()
		return false
	}
	// As in C, output that an error stopped still waits. So a client whose
	// output is closed ends after exitTimeout.
	return !k.stuck && k.writer.pending() == 0
}

// The sizes of the windows.

// windowSize returns the size that the client gave a window.
func (k *control) windowSize(id uint32) (width, height int, ok bool) {
	if k == nil {
		return 0, 0, false
	}
	size, ok := k.windows[id]
	return size.width, size.height, ok
}

// The subscriptions.

func (k *control) changed(ch *change) {
	var b strings.Builder
	fmt.Fprintf(&b, "%%subscription-changed %s $%d ", ch.name, ch.session.id)
	switch {
	case ch.pane != nil:
		fmt.Fprintf(&b, "@%d %d %%%d", ch.pane.window.id, ch.link.index, ch.pane.id)
	case ch.link != nil:
		fmt.Fprintf(&b, "@%d %d -", ch.link.window.id, ch.link.index)
	default:
		b.WriteString("- - -")
	}
	b.WriteString(" : " + ch.value)
	k.notify(b.String())
}
