package char

import (
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/xo/hail/guests/tmux/internal/char/tmuxtest"
	"github.com/xo/hail/guests/tmux/internal/oracletest"
)

// question is a line for test/oracle/char.c and the answer of the port.
type question struct{ line, got string }

func compare(t *testing.T, list []question) {
	t.Helper()
	bin := tmuxtest.Build(t, "char")
	lines := make([]string, len(list))
	for i := range list {
		lines[i] = list[i].line
	}
	bad := 0
	for i, want := range oracletest.Ask(t, bin, nil, lines) {
		if list[i].got != want {
			if bad++; bad <= 10 {
				t.Errorf("%s: expected %s, got: %s", list[i].line, want, list[i].got)
			}
		}
	}
	t.Logf("%d of %d answers differ from C tmux", bad, len(list))
}

func flag(b bool) int {
	if b {
		return 1
	}
	return 0
}

// parts are the characters and the bytes from which the tests build a text.
var parts = []string{
	"a", " ", "~", "\t", "\n", "\x01", "\x7f", "$", "$x", "${", "\"", "\\", "*", "#", "[", "0", "7",
	"é", "ß", "漢", "가", "│", "€", "\u00a0", "\u3000", "\u0301", "\u0308", "\u200d", "\ufe0f", "\ufe0e", "\u3164", "\u200b",
	"\u1100", "\u1112", "\u115f", "\u1160", "\u1161", "\u11a7", "\u11a8", "\u11ff", "\ua960", "\ud7b0", "\ud7c6", "\ud7cb", "\ud7fb",
	"👍", "🏻", "🏿", "🇫", "🇷", "🇿", "❤", "👩", "🚀", "\u270a", "\u261d", "🫀",
	"क", "ष", "त", "\u094d", "\u093e", "\u093f", "\u0941", "\u0902", "ক", "\u09cd", "\u09be", "త", "\u0c4d", "മ", "\u0d4d", "\u0d3e", "\u0d02", "ଓ",
	"\ue0b0", "\U000f0001", "\ufffd", "\uffff", "\U0010ffff",
	"\x80", "\xbf", "\xc0", "\xc3", "\xe0", "\xe0\x80\x80", "\xe2\x82", "\xed\xa0\x80", "\xf0\x9f", "\xf4\x90\x80\x80", "\xf5", "\xff", "\xa0",
}

func randomText(r *rand.Rand, n int) string {
	var s strings.Builder
	for range n {
		if r.IntN(12) == 0 {
			s.WriteByte(byte(1 + r.IntN(255)))
			continue
		}
		s.WriteString(parts[r.IntN(len(parts))])
	}
	return s.String()
}

func appendAnswer(t *Table, s string) string {
	var d Data
	state := d.Open(s[0])
	out := fmt.Sprint(state)
	for i := 1; state == More && i < len(s); i++ {
		state = t.Append(&d, s[i])
		out += fmt.Sprint(state)
	}
	if state == Done {
		out += fmt.Sprintf(" %d %d", d.Size, d.Width)
	}
	return out
}

func textAnswer(t *Table, s string) string {
	list := t.Split(s)
	var cells strings.Builder
	for i := range list {
		fmt.Fprintf(&cells, "%d:%d:%d,", list[i].Size, list[i].Width, flag(list[i].HasSpace()))
	}
	return fmt.Sprintf("%d %d %d %d %s %s %s %s %s", flag(Valid(s)), t.Width(s), t.StringWidth(list), len(list), cells.String(),
		oracletest.Hex(t.Sanitize(s)), oracletest.Hex(t.PadRight(s, 9)), oracletest.Hex(t.PadLeft(s, 9)), oracletest.Hex(Merge(list)))
}

func pairAnswer(t *Table, a string, width int, b string) string {
	with := Data{Have: uint8(len(a)), Size: uint8(len(a)), Width: uint8(width)}
	copy(with.Bytes[:], a)
	add, n := t.Read(b)
	if n == 0 {
		add = OneByte(b[0])
	}
	w, joined := t.Join(&with, &add)
	out := fmt.Sprintf("%d %d %d %d %d%d%d%d %d %d %d ", flag(with.ShouldCombine(&add)), add.Jamo(&with), flag(joined), w,
		flag(with.HasJoiner()), flag(add.IsJoiner()), flag(add.IsVariation()), flag(add.IsHangulFiller()),
		flag(t.StartsCluster(&with)), flag(with.HasSpace()), flag(with.Has(b)))
	c, ok := t.Pack(&with)
	state := Done
	if !ok {
		state = Invalid
	}
	back := t.Unpack(c)
	one := -1
	if b, ok := c.Byte(); ok {
		one = int(b)
	}
	out += fmt.Sprintf("%d %d %d %d %d %s", state, back.Size, back.Width, one, flag(c.Is(a[0])), oracletest.Hex(back.String()))
	rest := t.JoinCluster(&with, b)
	return out + fmt.Sprintf(" %d %d %s", len(rest), with.Width, oracletest.Hex(with.String()))
}

func TestTextAgreesWithC(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(1, 2))
	table := NewTable()
	entries := []string{
		"é=2", "漢=1", "U+1F44D=1", "U+e9=0", "U+4E00-U+9FFF=1", "U+100-U+200=2", "U+150=0", "U+1f000-U+1ffff=1", "a=2",
		"U+", "U+0=1", "U+zz=1", "U+41-=1", "U+41-U+40=1", "U+41-41=1", "é=3", "é=-1", "é= 2", "é=+1", "é=1x", "éé=1", "=1", "é", "\xff=1",
		"\xe0\x80\x80=1", "U+0xe9=1", "U+ e9=1", "U+-e9=2", "U+-ffffffffffffff17=2", "U+fffffffffffffffff=1", "U+0x=1", "U+80000000=1", "U+e9 =1",
		"U+e8-U+ea=0", "U+0xe8-U+0xeax=0", "U+94d=1", "U+1f1e6-U+1f1ff=2", "u+e9=2", "U+e9=2=1",
	}
	var list []question
	for i := range 30000 {
		if i%500 == 0 && i > 0 {
			s := Settings{AmbiguousWide: r.IntN(2) == 0, Cluster: ClusterWidth(r.IntN(3))}
			for range r.IntN(9) {
				s.Widths = append(s.Widths, entries[r.IntN(len(entries))])
			}
			table.Configure(s)
			list = append(list, question{fmt.Sprintf("set %d %d %s", 1+flag(s.AmbiguousWide), s.Cluster, oracletest.Hex(strings.Join(s.Widths, ","))), "ok"})
		}
		if i%5000 == 1 {
			list = append(list, question{"widths", widthsAnswer(table)})
		}
		s := randomText(r, 1+r.IntN(8))
		b := randomText(r, 1+r.IntN(6))
		list = append(list, question{"append " + oracletest.Hex(s), appendAnswer(table, s)}, question{"text " + oracletest.Hex(s), textAnswer(table, s)})
		if len(s) <= Size {
			w := r.IntN(3)
			list = append(list, question{fmt.Sprintf("pair %s %d %s", oracletest.Hex(s), w, oracletest.Hex(b)), pairAnswer(table, s, w, b)})
		}
		vis := VisFlags(r.IntN(0x800))
		list = append(list, question{fmt.Sprintf("vis %d %s", vis, oracletest.Hex(s)), oracletest.Hex(Escape(s, vis))})
	}
	compare(t, list)
}

func widthsAnswer(t *Table) string {
	h := uint64(14695981039346656037)
	for r := rune(0); r <= 0x10ffff; r++ {
		w := uint64(9)
		if d, ok := t.FromRune(r); ok {
			w = uint64(d.Width)
		}
		h = (h ^ w) * 1099511628211
	}
	return fmt.Sprintf("%x", h)
}

func TestRunesAgreeWithC(t *testing.T) {
	t.Parallel()
	table := NewTable()
	var list []question
	for r := rune(-2); r <= 0x110010; r += 7 {
		d, ok := table.FromRune(r)
		state := Done
		if !ok {
			state = Invalid
		}
		text := "-"
		if d.Size > 0 {
			text = hex.EncodeToString(d.bytes())
		}
		list = append(list, question{fmt.Sprintf("rune %d", r), fmt.Sprintf("%d %s %d", state, text, d.Width)})
	}
	compare(t, list)
}
