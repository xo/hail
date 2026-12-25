package ip

import (
	"bufio"
	"fmt"
	"strconv"
	"strings"
)

// out writes the objects as text or as JSON. Each value names its key in
// the JSON and its format in the text, as ip does: a call writes only one
// of them. An empty key leaves the value out of the JSON, and an empty
// format leaves it out of the text.
type out struct {
	w      *bufio.Writer
	json   bool
	pretty bool
	// oneline writes "\" in place of each newline of a record, for -o.
	oneline bool
	// rec holds the text of the record that is open.
	rec strings.Builder
	// stack holds the JSON objects and arrays that are open. The bottom
	// one is the array of the records.
	stack []*node
	// colors holds the escapes of the colors of the text, or nil when
	// ip writes no colors.
	colors *[colorCount]string
}

// color is a kind of value that ip -c colors.
type color int

// The kinds of values that ip -c colors.
const (
	colorIfname color = iota
	colorMac
	colorInet
	colorInet6
	colorUp
	colorDown
	colorCount
	colorNone = colorCount
)

// The escapes of the colors, for a dark background and for a light one, as
// ip of iproute2 7.4.0 writes them.
var (
	darkColors  = [colorCount]string{"\x1b[1;36m", "\x1b[1;33m", "\x1b[1;35m", "\x1b[1;94m", "\x1b[1;32m", "\x1b[1;31m"}
	lightColors = [colorCount]string{"\x1b[36m", "\x1b[33m", "\x1b[35m", "\x1b[34m", "\x1b[32m", "\x1b[31m"}
)

// familyColor returns the color of an address of the family f.
func familyColor(f int) color {
	switch f {
	case afInet:
		return colorInet
	case afInet6:
		return colorInet6
	}
	return colorNone
}

// stateColor returns the color of the operational state s.
func stateColor(s uint8) color {
	switch s {
	case 6:
		return colorUp
	case 2:
		return colorDown
	}
	return colorNone
}

// paint writes the text s in the color k.
func (o *out) paint(k color, s string) {
	if o.json {
		return
	}
	if o.colors != nil && k != colorNone {
		s = o.colors[k] + s + "\x1b[0m"
	}
	o.text(s)
}

// cstr writes the string v as str does. In the text it writes lead, and
// then format with v in the color k.
func (o *out) cstr(k color, key, lead, format, v string) {
	if o.json {
		if key != "" {
			o.add(key, v)
		}
		return
	}
	o.text(lead)
	o.paint(k, fmt.Sprintf(format, v))
}

// node is an object or an array of JSON.
type node struct {
	array bool
	keys  []string
	vals  []any
}

// null is the JSON value null, which ip writes for a flag such as "not".
type null struct{}

// rawJSON is a number of JSON that ip writes as it is, such as 0.00.
type rawJSON string

// newOut returns an out that writes to w.
func newOut(w *bufio.Writer, json, pretty, oneline bool) *out {
	o := &out{w: w, json: json, pretty: pretty, oneline: oneline}
	if json {
		o.stack = []*node{{array: true}}
	}
	return o
}

// top returns the object or the array that is open.
func (o *out) top() *node {
	return o.stack[len(o.stack)-1]
}

// add adds the value v under the key key to the open object or array.
func (o *out) add(key string, v any) {
	n := o.top()
	n.keys = append(n.keys, key)
	n.vals = append(n.vals, v)
}

// open opens an object, or an array when array is true, under key.
func (o *out) open(key string, array bool) {
	if !o.json {
		return
	}
	n := &node{array: array}
	o.add(key, n)
	o.stack = append(o.stack, n)
}

// close closes the object or the array that is open.
func (o *out) close() {
	if o.json {
		o.stack = o.stack[:len(o.stack)-1]
	}
}

// text writes s to the text. A newline inside a record of -o is a "\".
func (o *out) text(s string) {
	if o.json {
		return
	}
	if o.oneline {
		s = strings.ReplaceAll(s, "\n", "\\")
	}
	o.rec.WriteString(s)
}

// trimRight removes the spaces at the end of the text of the record.
func (o *out) trimRight() {
	if o.json {
		return
	}
	s := strings.TrimRight(o.rec.String(), " ")
	o.rec.Reset()
	o.rec.WriteString(s)
}

// endRecord ends a record of the text with a newline, and writes it.
func (o *out) endRecord() {
	if !o.json {
		o.rec.WriteByte('\n')
		_, _ = o.w.WriteString(o.rec.String())
		o.rec.Reset()
	}
}

// textf writes the text of format with args.
func (o *out) textf(format string, args ...any) {
	if !o.json && format != "" {
		o.text(fmt.Sprintf(format, args...))
	}
}

// str writes the string v.
func (o *out) str(key, format, v string) {
	if o.json {
		if key != "" {
			o.add(key, v)
		}
		return
	}
	o.textf(format, v)
}

// uint writes the number v.
func (o *out) uint(key, format string, v uint64) {
	if o.json {
		if key != "" {
			o.add(key, v)
		}
		return
	}
	o.textf(format, v)
}

// int writes the signed number v.
func (o *out) int(key, format string, v int64) {
	if o.json {
		if key != "" {
			o.add(key, v)
		}
		return
	}
	o.textf(format, v)
}

// flag writes the flag key: true in the JSON, and the format in the text.
func (o *out) flag(key, format string) {
	if o.json {
		if key != "" {
			o.add(key, true)
		}
		return
	}
	o.textf("%s", format)
}

// either writes v under key in the JSON, and the text s in the text. An
// empty key leaves the value out of the JSON.
func (o *out) either(key string, v any, s string) {
	if o.json {
		if key != "" {
			o.add(key, v)
		}
		return
	}
	o.text(s)
}

// nullf writes the key with the value null in the JSON, and the format in
// the text.
func (o *out) nullf(key, format string) {
	if o.json {
		o.add(key, null{})
		return
	}
	o.textf("%s", format)
}

// finish writes the JSON of the records, after the last one.
func (o *out) finish() {
	if !o.json {
		return
	}
	var b strings.Builder
	o.write(&b, o.stack[0], 0)
	b.WriteByte('\n')
	_, _ = o.w.WriteString(b.String())
}

// newline starts a line of the pretty form at the depth depth.
func (o *out) newline(b *strings.Builder, depth int) {
	if o.pretty {
		b.WriteByte('\n')
		b.WriteString(strings.Repeat("    ", depth))
	}
}

// write writes the value v at the depth depth. The pretty form has each
// value of an array and each key of an object on a line of its own, as
// iproute2 7.4.0 writes them.
func (o *out) write(b *strings.Builder, v any, depth int) {
	switch v := v.(type) {
	case *node:
		first, last := byte('{'), byte('}')
		if v.array {
			first, last = '[', ']'
		}
		b.WriteByte(first)
		for i, e := range v.vals {
			if i > 0 {
				b.WriteByte(',')
			}
			o.newline(b, depth+1)
			if !v.array {
				b.WriteString(quote(v.keys[i]))
				b.WriteByte(':')
				if o.pretty {
					b.WriteByte(' ')
				}
			}
			o.write(b, e, depth+1)
		}
		if len(v.vals) > 0 {
			o.newline(b, depth)
		}
		b.WriteByte(last)
	case string:
		b.WriteString(quote(v))
	case uint64:
		b.WriteString(strconv.FormatUint(v, 10))
	case int64:
		b.WriteString(strconv.FormatInt(v, 10))
	case bool:
		b.WriteString(strconv.FormatBool(v))
	case null:
		b.WriteString("null")
	case rawJSON:
		b.WriteString(string(v))
	}
}

// quote returns s as a string of JSON.
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
