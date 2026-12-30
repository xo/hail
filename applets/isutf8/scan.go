package isutf8

import (
	"bufio"
	"bytes"
	"context"
	"io"
)

// dumpBytes is the most bytes before the place of a fault that -v shows, and
// the most from it on.
const dumpBytes = 8

// fault is the first place of a file that is not UTF-8.
type fault struct {
	// line counts the lines from 1, column the bytes of the line before the
	// fault, and offset those of the file.
	line, column, offset int64
	// text says what is wrong.
	text string
	// around holds the bytes around the fault, which starts at the index at
	// and is length bytes long.
	around     []byte
	at, length int
}

// class describes the characters that start with the bytes from first to
// last: the range of each byte after that, and the texts of isutf8 for a
// character that the file cuts off and for each byte out of its range. The
// texts are those of the reference as they are, with their differences.
type class struct {
	first, last byte
	ranges      [][2]byte
	short       string
	wrong       []string
}

// classes holds the characters of more than one byte, as table 3-7 of the
// Unicode Standard has them.
var classes = []class{
	{
		0xc2, 0xdf,
		[][2]byte{{0x80, 0xbf}},
		"After a first byte between C2 and DF, expecting a 2nd byte.",
		[]string{"After a first byte between C2 and DF, expecting a 2nd byte between 80 and BF"},
	},
	{
		0xe0, 0xe0,
		[][2]byte{{0xa0, 0xbf}, {0x80, 0xbf}},
		"After a first byte of E0, expecting two following bytes.",
		[]string{
			"After a first byte of E0, expecting a 2nd byte between A0 and BF.",
			"After a first byte of E0, expecting a 3nd byte between 80 and BF.",
		},
	},
	{
		0xe1, 0xec,
		[][2]byte{{0x80, 0xbf}, {0x80, 0xbf}},
		"After a first byte between E1 and EC, expecting two following bytes.",
		[]string{
			"After a first byte between E1 and EC, expecting the 2nd byte between 80 and BF.",
			"After a first byte between E1 and EC, expecting the 3rd byte between 80 and BF.",
		},
	},
	{
		0xed, 0xed,
		[][2]byte{{0x80, 0x9f}, {0x80, 0xbf}},
		"After a first byte of ED, expecting two following bytes.",
		[]string{
			"After a first byte of ED, expecting 2nd byte between 80 and 9F.",
			"After a first byte of ED, expecting 3rd byte between 80 and BF.",
		},
	},
	{
		0xee, 0xef,
		[][2]byte{{0x80, 0xbf}, {0x80, 0xbf}},
		"After a first byte between EE and EF, two following bytes.",
		[]string{
			"After a first byte between EE and EF, expecting 2nd byte between 80 and BF.",
			"After a first byte between EE and EF, expecting 3rd byte between 80 and BF.",
		},
	},
	{
		0xf0, 0xf0,
		[][2]byte{{0x90, 0xbf}, {0x80, 0xbf}, {0x80, 0xbf}},
		"After a first byte of F0, expecting three following bytes.",
		[]string{
			"After a first byte of F0, expecting 2nd byte between 90 and BF.",
			"After a first byte of F0, expecting 3rd byte between 80 and BF.",
			"After a first byte of F0, expecting 4th byte between 80 and BF.",
		},
	},
	{
		0xf1, 0xf3,
		[][2]byte{{0x80, 0xbf}, {0x80, 0xbf}, {0x80, 0xbf}},
		"After a first byte of F1, F2, or F3, expecting three following bytes.",
		[]string{
			"After a first byte of F1, F2, or F3, expecting a 2nd byte between 80 and BF.",
			"After a first byte of F1, F2, or F3, expecting a 3rd byte between 80 and BF.",
			"After a first byte of F1, F2, or F3, expecting a 4th byte between 80 and BF.",
		},
	},
	{
		0xf4, 0xf4,
		[][2]byte{{0x80, 0x8f}, {0x80, 0xbf}, {0x80, 0xbf}},
		"After a first byte of F4, expecting three following bytes.",
		[]string{
			"After a first byte of F4, expecting 2nd byte between 80 and 8F.",
			"After a first byte of F4, expecting 3rd byte between 80 and BF.",
			"After a first byte of F4, expecting 4th byte between 80 and BF.",
		},
	},
}

// firstText is the text for a byte that starts no character.
const firstText = "Expecting bytes in the following ranges: 00..7F C2..F4."

// decode checks the character at the start of p, which holds four bytes, or
// all that the file has left. It returns the length of the character. For a
// fault, it returns the text, and the length of the wrong bytes.
func decode(p []byte) (length int, text string) {
	if p[0] < 0x80 {
		return 1, ""
	}
	for i := range classes {
		c := &classes[i]
		if p[0] < c.first || p[0] > c.last {
			continue
		}
		if len(p) <= len(c.ranges) {
			return 1, c.short
		}
		for j, r := range c.ranges {
			if p[j+1] < r[0] || p[j+1] > r[1] {
				return j + 2, c.wrong[j]
			}
		}
		return len(c.ranges) + 1, ""
	}
	return 1, firstText
}

// scan returns the first fault of r, or nil. It holds no more than one
// buffer in memory. With acrossLines, a character and the bytes around the
// fault can cross the end of a line. Without it, scan sees one line at a time,
// as the reference does for a stream.
func scan(ctx context.Context, r io.Reader, acrossLines bool) (*fault, error) {
	br := bufio.NewReaderSize(r, 64*1024)
	f := &fault{line: 1}
	// before holds the last bytes that -v can show.
	var before []byte
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// A character has at most four bytes. Fewer are there only at the
		// end of the file.
		p, err := br.Peek(4)
		if err != nil && err != io.EOF {
			return nil, err
		}
		if len(p) == 0 {
			return nil, nil
		}
		atEnd := err == io.EOF
		if !atEnd {
			// Peek of what the buffer holds does not fail.
			p, _ = br.Peek(br.Buffered())
		}
		i, start := 0, 0
		for i < len(p) && (atEnd || len(p)-i >= 4) {
			next := p[i:min(i+4, len(p))]
			if !acrossLines {
				next = firstLine(next)
			}
			n, text := decode(next)
			if text != "" {
				f.text, f.length = text, n
				before = tail(before, p[start:i])
				if _, err := br.Discard(i); err != nil {
					return nil, err
				}
				// Fewer bytes come at the end of the file.
				rest, _ := br.Peek(dumpBytes)
				if !acrossLines {
					rest = firstLine(rest)
				}
				f.at = len(before)
				f.around = append(before, rest...)
				return f, nil
			}
			if p[i] == '\n' {
				f.line++
				f.column = -1
				if !acrossLines {
					before, start = before[:0], i+1
				}
			}
			i += n
			f.offset += int64(n)
			f.column += int64(n)
		}
		before = tail(before, p[start:i])
		if _, err := br.Discard(i); err != nil {
			return nil, err
		}
	}
}

// firstLine returns the bytes of p to its first newline, with it, or all of p.
func firstLine(p []byte) []byte {
	if i := bytes.IndexByte(p, '\n'); i >= 0 {
		return p[:i+1]
	}
	return p
}

// tail returns the last dumpBytes bytes of before and p.
func tail(before, p []byte) []byte {
	before = append(before, p[max(0, len(p)-dumpBytes):]...)
	return append([]byte(nil), before[max(0, len(before)-dumpBytes):]...)
}
