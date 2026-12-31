package rsync

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"sync"
	"sync/atomic"
)

// This file holds the connection to the other side: the frames that carry
// data and messages in one stream, and the numbers in them.
//
// A read or a write that fails panics with a value of type stop, so that the
// code of the protocol stays readable. Each goroutine that uses a conn runs
// inside guard, which turns the panic into an error.

// stop is the panic of a fault that ends a goroutine of the protocol.
type stop struct{ err error }

// guard runs f, and returns the error of a stop in it.
func guard(f func()) (err error) {
	defer func() {
		switch r := recover().(type) {
		case nil:
		case stop:
			err = r.err
		default:
			panic(r)
		}
	}()
	f()
	return nil
}

// fail ends the goroutine with err.
func fail(err error) { panic(stop{err}) }

// failf ends the goroutine with the exit status code and a message.
func failf(code int, format string, args ...any) {
	fail(&exitError{code: code, text: fmt.Sprintf(format, args...)})
}

// The kinds of a frame.
const (
	msgData       = 0
	msgErrorXfer  = 1
	msgInfo       = 2
	msgError      = 3
	msgWarning    = 4
	msgErrorSock  = 5
	msgLog        = 6
	msgClient     = 7
	msgErrorUTF8  = 8
	msgRedo       = 9
	msgStats      = 10
	msgIOError    = 22
	msgIOTimeout  = 33
	msgNoop       = 42
	msgErrorExit  = 86
	msgSuccess    = 100
	msgDeleted    = 101
	msgNoSend     = 102
	msgBase       = 7
	maxFrame      = 1<<24 - 1
	maxMessage    = 64 << 10
	frameData     = 32 << 10
	readerBuffer  = 256 << 10
	maxQueuedMsgs = 1 << 20
	// maxOldMessage is the size of a message that openrsync can read.
	maxOldMessage = 1000
)

// The indexes that name no file.
const (
	ndxDone     = -1
	ndxFlistEOF = -2
	ndxDelStats = -3
	// ndxFlist minus the index of a directory announces the list of its
	// files.
	ndxFlist = -101
)

// conn is the connection to the other side. One goroutine reads it, and one
// writes data. Every goroutine can post a message.
type conn struct {
	r *bufio.Reader
	w io.Writer

	// in is the data that the reader can take without a call of fill. It
	// is a part of the buffer of r, of which held bytes are not discarded.
	in    []byte
	held  int
	muxIn bool
	// left is the rest of the frame of data that is open.
	left int
	// message takes each message of the other side.
	message func(tag int, p []byte)
	// idle runs before a read that has to wait.
	idle func()

	// mu guards the output that waits, and wmu the writes to the stream.
	// Nothing holds mu for long.
	mu, wmu sync.Mutex
	// out holds the output that waits. open is the start of the frame of
	// data that is open in it, or -1, and from is the start of its data.
	out        []byte
	open, from int
	muxOut     bool
	// old is true for a protocol before 30, whose numbers have a fixed
	// size. silent is true when such an other side takes no messages.
	old, silent bool
	// oldest is true for a protocol before 29. most is the size of the
	// largest message. A longer one goes out in parts.
	oldest bool
	most   int
	// early holds the messages from before the frames, and messages is the
	// size of those that wait.
	early    []byte
	messages int
	// spare is the buffer of the last flush.
	spare      []byte
	scratchOut [1]byte

	nread, nwritten atomic.Int64
	// filled and sent count the data without the heads of the frames. Only
	// the goroutine that reads or writes the data uses them.
	filled, sent int64
	// limit waits before n bytes go out, for --bwlimit.
	limit func(n int)

	readPos, readNeg   int32
	writePos, writeNeg int32
	scratch            [16]byte
}

func newConn(r io.Reader, w io.Writer) *conn {
	c := &conn{
		w: w, message: func(int, []byte) {}, idle: func() {}, limit: func(int) {},
		open: -1, readPos: -1, readNeg: 1, writePos: -1, writeNeg: 1, most: maxMessage,
	}
	c.r = bufio.NewReaderSize(&countReader{r: r, n: &c.nread}, readerBuffer)
	return c
}

// countReader counts the bytes of r.
type countReader struct {
	r io.Reader
	n *atomic.Int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n.Add(int64(n))
	return n, err
}

// readError ends the reader with the error err of the stream.
func readError(err error) {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		fail(&exitError{code: exitStream, text: "connection unexpectedly closed", closed: true})
	}
	fail(&exitError{code: exitStream, text: "reading from the other side: " + reason(err), err: err})
}

// startMuxIn says that frames follow from here on.
func (c *conn) startMuxIn() {
	c.drop()
	c.muxIn = true
}

// drop gives the bytes that the reader took back to the buffer.
func (c *conn) drop() {
	_, _ = c.r.Discard(c.held - len(c.in))
	c.in, c.held = nil, 0
}

// fill waits for data, and hands on the messages before it.
func (c *conn) fill() {
	c.drop()
	n := maxFrame
	if c.muxIn {
		for c.left == 0 {
			c.frame()
		}
		n = c.left
	}
	c.wait(1)
	n = min(n, c.r.Buffered())
	c.in, _ = c.r.Peek(n)
	c.held = n
	c.filled += int64(n)
	if c.muxIn {
		c.left -= n
	}
}

// wait waits until n bytes are in the buffer.
func (c *conn) wait(n int) []byte {
	if c.r.Buffered() < n {
		c.idle()
	}
	b, err := c.r.Peek(n)
	if err != nil {
		readError(err)
	}
	return b
}

// frame reads the head of a frame, and a message whole.
func (c *conn) frame() {
	head := binary.LittleEndian.Uint32(c.wait(4))
	_, _ = c.r.Discard(4)
	tag, n := int(head>>24)-msgBase, int(head&maxFrame)
	switch {
	case tag == msgData:
		c.left = n
		return
	case tag < 0:
		failf(exitStream, "unexpected tag %d", tag)
	case n > maxMessage:
		failf(exitStream, "a message of %d bytes is too long", n)
	}
	p := make([]byte, n)
	copy(p, c.wait(min(n, readerBuffer/2)))
	_, _ = c.r.Discard(n)
	c.message(tag, p)
}

// drain reads the messages that are left until the end of the stream.
func (c *conn) drain() {
	for {
		c.fill()
		c.in = nil
	}
}

// ended waits for more data, and reports whether the stream ended instead.
func (c *conn) ended() bool {
	if len(c.in) > 0 {
		return false
	}
	err := guard(func() {
		for len(c.in) == 0 {
			c.fill()
		}
	})
	if err == nil {
		return false
	}
	if asExit(err).closed && c.left == 0 && c.r.Buffered() == 0 {
		return true
	}
	fail(err)
	return false
}

// skipDone reads one more end of a turn, when it is in the buffer already as
// the only number of its frame.
func (c *conn) skipDone() bool {
	if len(c.in) > 0 || c.left > 0 || c.r.Buffered()-c.held < 8 {
		return false
	}
	c.drop()
	b, err := c.r.Peek(8)
	if err != nil || binary.LittleEndian.Uint32(b) != msgBase<<24|4 || binary.LittleEndian.Uint32(b[4:]) != math.MaxUint32 {
		return false
	}
	return c.readInt() == ndxDone
}

// taken returns how much data the reader took.
func (c *conn) taken() int64 { return c.filled - int64(len(c.in)) }

// given returns how much data was written.
func (c *conn) given() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := c.sent
	if c.open >= 0 {
		n += int64(len(c.out) - c.from)
	}
	return n
}

// readByte returns the next byte.
func (c *conn) readByte() byte {
	for len(c.in) == 0 {
		c.fill()
	}
	b := c.in[0]
	c.in = c.in[1:]
	return b
}

// readFull fills p.
func (c *conn) readFull(p []byte) {
	for len(p) > 0 {
		for len(c.in) == 0 {
			c.fill()
		}
		n := copy(p, c.in)
		c.in, p = c.in[n:], p[n:]
	}
}

// some returns up to n of the next bytes, which stay good until the next
// read.
func (c *conn) some(n int) []byte {
	for len(c.in) == 0 {
		c.fill()
	}
	n = min(n, len(c.in))
	p := c.in[:n]
	c.in = c.in[n:]
	return p
}

// readString reads a string of n bytes.
func (c *conn) readString(n int) string {
	if n <= len(c.in) {
		s := string(c.in[:n])
		c.in = c.in[n:]
		return s
	}
	p := make([]byte, n)
	c.readFull(p)
	return string(p)
}

func (c *conn) readShort() int {
	c.readFull(c.scratch[:2])
	return int(binary.LittleEndian.Uint16(c.scratch[:2]))
}

func (c *conn) readInt() int32 {
	c.readFull(c.scratch[:4])
	return int32(binary.LittleEndian.Uint32(c.scratch[:4]))
}

// readVarint reads a number of 32 bits. The first byte holds the high bits,
// and says with the ones at its start how many bytes follow.
func (c *conn) readVarint() int32 {
	if c.old {
		return c.readInt()
	}
	b := c.readByte()
	more := bits.LeadingZeros8(^b)
	if more == 0 {
		return int32(b)
	}
	if more > 4 {
		failf(exitStream, "overflow of a number")
	}
	var p [4]byte
	c.readFull(p[:more])
	v := binary.LittleEndian.Uint32(p[:])
	if more < 4 {
		v |= uint32(b&(1<<(7-more)-1)) << (8 * more)
	} else if b&7 != 0 {
		failf(exitStream, "overflow of a number")
	}
	return int32(v)
}

// readVarlong reads a number of 64 bits that has least bytes or more.
func (c *conn) readVarlong(least int) int64 {
	if !c.old {
		return c.readPacked(least)
	}
	if n := c.readInt(); n != -1 {
		return int64(n)
	}
	c.readFull(c.scratch[:8])
	return int64(binary.LittleEndian.Uint64(c.scratch[:8]))
}

// readPacked reads such a number in the form of the protocol 30.
func (c *conn) readPacked(least int) int64 {
	b := c.readByte()
	var p [8]byte
	c.readFull(p[:least-1])
	more := bits.LeadingZeros8(^b)
	n := least - 1 + more
	if n > 8 {
		failf(exitStream, "overflow of a number")
	}
	c.readFull(p[least-1 : n])
	high := b
	if more > 0 {
		high = b & (1<<max(7-more, 0) - 1)
	}
	if n < 8 {
		p[n] = high
	} else if high != 0 {
		failf(exitStream, "overflow of a number")
	}
	return int64(binary.LittleEndian.Uint64(p[:]))
}

// readCount reads a number from 0 to most. what names it in the message of
// another one.
func (c *conn) readCount(what string, most int) int {
	n := c.readVarint()
	if n < 0 || int(n) > most {
		failf(exitStream, "wrong %s %d", what, n)
	}
	return int(n)
}

// readVstring reads a string with its length before it.
func (c *conn) readVstring(most int) string {
	n := int(c.readByte())
	if n&0x80 != 0 {
		n = n&0x7f<<8 | int(c.readByte())
	}
	if n > most {
		failf(exitStream, "a string of %d bytes is too long", n)
	}
	return c.readString(n)
}

// readNdx reads the index of a file, which counts from the one before it.
func (c *conn) readNdx() int32 {
	if c.old {
		n := c.readInt()
		if n < 0 && n != ndxDone {
			failf(exitStream, "Invalid file index: %d", n)
		}
		return n
	}
	b := c.readByte()
	prev, negative := &c.readPos, false
	switch b {
	case 0:
		return ndxDone
	case 0xff:
		negative, prev = true, &c.readNeg
		b = c.readByte()
	}
	var n int32
	if b == 0xfe {
		c.readFull(c.scratch[:2])
		if s := c.scratch[:4]; s[0]&0x80 != 0 {
			c.readFull(s[2:4])
			n = int32(s[0]&0x7f)<<24 | int32(s[1]) | int32(s[2])<<8 | int32(s[3])<<16
		} else {
			n = int32(s[0])<<8 + int32(s[1]) + *prev
		}
	} else {
		n = int32(b) + *prev
	}
	if n < 0 {
		failf(exitStream, "overflow of a number")
	}
	*prev = n
	if negative {
		return -n
	}
	return n
}

// The writers add to the output, in the order of their calls. Only write and
// flush wait for the other side.

func (c *conn) write(p []byte) {
	for len(p) > 0 {
		c.mu.Lock()
		if c.open < 0 {
			c.open = len(c.out)
			if c.muxOut {
				c.out = append(c.out, 0, 0, 0, 0)
			}
			c.from = len(c.out)
		}
		n := min(len(p), frameData-(len(c.out)-c.from))
		c.out = append(c.out, p[:n]...)
		full := len(c.out)-c.from >= frameData
		c.mu.Unlock()
		if p = p[n:]; full {
			c.flush()
		}
	}
}

// closeFrame ends the frame of data that is open. The caller holds mu.
func (c *conn) closeFrame() {
	if c.open < 0 {
		return
	}
	n := len(c.out) - c.from
	if c.muxOut {
		binary.LittleEndian.PutUint32(c.out[c.open:], uint32(msgBase)<<24|uint32(n))
	}
	c.sent += int64(n)
	c.open = -1
}

// flush sends what waits.
func (c *conn) flush() {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.mu.Lock()
	c.closeFrame()
	p := c.out
	c.out, c.messages = c.spare[:0], 0
	c.mu.Unlock()
	if c.spare = p; len(p) > 0 {
		c.raw(p)
	}
}

// raw writes p to the stream.
func (c *conn) raw(p []byte) {
	c.limit(len(p))
	n, err := c.w.Write(p)
	c.nwritten.Add(int64(n))
	if err != nil {
		if isPipe(err) && c.nread.Load() == 0 {
			// The other side ended before it sent a byte. The status is then
			// the same as when a read sees the end first.
			readError(io.EOF)
		}
		fail(&exitError{code: exitSocket, text: "writing to the other side: " + reason(err), err: err, closed: isPipe(err)})
	}
}

// startMuxOut says that frames follow from here on, and sends what waits.
func (c *conn) startMuxOut() {
	c.mu.Lock()
	c.closeFrame()
	c.muxOut = true
	c.out = append(c.out, c.early...)
	c.early = nil
	c.mu.Unlock()
	c.flush()
}

// post adds a message to the output. It never waits for the other side. It
// returns false when too many messages wait.
func (c *conn) post(tag int, p []byte) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.silent:
		return true
	case c.messages > maxQueuedMsgs:
		return false
	}
	p = p[:min(len(p), maxMessage)]
	to := &c.early
	if c.muxOut {
		c.closeFrame()
		to = &c.out
	}
	for more := true; more; more = len(p) > 0 {
		n := min(len(p), c.most)
		c.messages += 4 + n
		*to = append(binary.LittleEndian.AppendUint32(*to, uint32(tag+msgBase)<<24|uint32(n)), p[:n]...)
		p = p[n:]
	}
	return true
}

// alive sends something that says nothing, so that the other side does not take
// a long pause for the end. Before version 29, that is a frame of data without
// data.
func (c *conn) alive() {
	tag := msgNoop
	if c.oldest {
		tag = msgData
	}
	c.post(tag, nil)
	c.flush()
}

func (c *conn) writeByte(b byte) {
	c.scratchOut[0] = b
	c.write(c.scratchOut[:1])
}

func (c *conn) writeString(s string) { c.write([]byte(s)) }

func (c *conn) writeShort(n int) {
	c.write(binary.LittleEndian.AppendUint16(nil, uint16(n)))
}

func (c *conn) writeInt(n int32) {
	c.write(binary.LittleEndian.AppendUint32(nil, uint32(n)))
}

func (c *conn) writeVarint(n int32) { c.write(c.appendNumber(nil, n)) }

func (c *conn) writeVarlong(n int64, least int) { c.write(c.appendLong(nil, n, least)) }

// appendNumber adds the number n as readVarint reads it.
func (c *conn) appendNumber(p []byte, n int32) []byte {
	if c.old {
		return binary.LittleEndian.AppendUint32(p, uint32(n))
	}
	return appendVarint(p, n)
}

// appendLong adds the number n as readVarlong reads it.
func (c *conn) appendLong(p []byte, n int64, least int) []byte {
	switch {
	case !c.old:
		return appendVarlong(p, n, least)
	case n >= 0 && n <= math.MaxInt32:
		return binary.LittleEndian.AppendUint32(p, uint32(n))
	}
	return binary.LittleEndian.AppendUint64(append(p, 0xff, 0xff, 0xff, 0xff), uint64(n))
}

func (c *conn) writeVstring(s string) {
	if len(s) > 0x7fff {
		failf(exitProtocol, "a string of %d bytes is too long to send", len(s))
	}
	if len(s) > 0x7f {
		c.writeByte(byte(len(s)>>8) | 0x80)
	}
	c.writeByte(byte(len(s)))
	c.writeString(s)
}

// writeNdx writes the index n.
func (c *conn) writeNdx(n int32) {
	if c.old {
		c.writeInt(n)
		return
	}
	if n == ndxDone {
		c.writeByte(0)
		return
	}
	var b [6]byte
	p := b[:0]
	prev := &c.writePos
	if n < 0 {
		p = append(p, 0xff)
		prev, n = &c.writeNeg, -n
	}
	d := n - *prev
	*prev = n
	switch {
	case d > 0 && d < 0xfe:
		p = append(p, byte(d))
	case d >= 0 && d <= 0x7fff:
		p = append(p, 0xfe, byte(d>>8), byte(d))
	default:
		p = append(p, 0xfe, byte(n>>24)|0x80, byte(n), byte(n>>8), byte(n>>16))
	}
	c.write(p)
}

// appendVarint adds the number n in the form of the protocol 30.
func appendVarint(p []byte, n int32) []byte {
	var b [5]byte
	binary.LittleEndian.PutUint32(b[1:], uint32(n))
	k := 4
	for k > 1 && b[k] == 0 {
		k--
	}
	bit := byte(1) << (8 - k)
	switch {
	case b[k] >= bit:
		k++
		b[0] = ^(bit - 1)
	case k > 1:
		b[0] = b[k] | ^(bit*2 - 1)
	default:
		b[0] = b[k]
	}
	return append(p, b[:k]...)
}

// appendVarlong adds the number n in the same form, with least bytes or more.
func appendVarlong(p []byte, n int64, least int) []byte {
	var b [9]byte
	binary.LittleEndian.PutUint64(b[1:], uint64(n))
	k := 8
	for k > least && b[k] == 0 {
		k--
	}
	bit := byte(1) << (7 - k + least)
	switch {
	case b[k] >= bit:
		k++
		b[0] = ^(bit - 1)
	case k > least:
		b[0] = b[k] | ^(bit*2 - 1)
	default:
		b[0] = b[k]
	}
	return append(p, b[:k]...)
}
