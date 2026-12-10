package nano

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

// model is the plain text that the piece table must hold, with its own
// undo, for the random tests.
type model struct {
	states [][]byte
	done   int
}

// TestTextRandom makes random edits, undos and redos on a piece table and
// on a plain slice of bytes, and checks after each step that the two hold
// the same text and the same lines.
func TestTextRandom(t *testing.T) {
	for seed := range uint64(40) {
		rng := rand.New(rand.NewPCG(seed, 7))
		var start []byte
		for range rng.IntN(300) {
			start = append(start, "ab\n\r\xffé"[rng.IntN(7)])
		}
		sep := byte('\n')
		if seed%5 == 4 {
			sep = '\r'
		}
		txt := newText(append([]byte(nil), start...), sep)
		m := &model{states: [][]byte{start}}
		for step := range 300 {
			cur := m.states[m.done]
			switch op := rng.IntN(10); {
			case op < 6:
				off := rng.IntN(len(cur) + 1)
				del := rng.IntN(min(4, len(cur)-off) + 1)
				ins := []byte("xy\nz\r\n"[:rng.IntN(7)])
				merge := rng.IntN(2) == 0
				txt.Replace(off, del, ins, merge, 0, 0)
				next := append(append(append([]byte(nil), cur[:off]...), ins...), cur[off+del:]...)
				if del == 0 && len(ins) == 0 {
					break
				}
				if merge && m.done > 0 && txt.done == m.done {
					// The change joined the last one.
					m.states = append(m.states[:m.done], next)
				} else {
					m.states = append(m.states[:m.done+1], next)
					m.done++
				}
			case op < 8:
				if _, ok := txt.Undo(); ok != (m.done > 0) {
					t.Fatalf("seed %d step %d: undo gave %v", seed, step, ok)
				}
				if m.done > 0 {
					m.done--
				}
			default:
				if _, ok := txt.Redo(); ok != (m.done < len(m.states)-1) {
					t.Fatalf("seed %d step %d: redo gave %v", seed, step, ok)
				}
				if m.done < len(m.states)-1 {
					m.done++
				}
			}
			checkText(t, txt, m.states[m.done], sep, seed, step)
		}
	}
}

// checkText fails when the piece table txt does not hold want.
func checkText(t *testing.T, txt *text, want []byte, sep byte, seed uint64, step int) {
	t.Helper()
	if got := txt.Bytes(); !bytes.Equal(got, want) {
		t.Fatalf("seed %d step %d: text %q, want %q", seed, step, got, want)
	}
	lines := bytes.Split(want, []byte{sep})
	if txt.Lines() != len(lines) {
		t.Fatalf("seed %d step %d: %d lines, want %d", seed, step, txt.Lines(), len(lines))
	}
	off := 0
	for i, l := range lines {
		if got := txt.LineStart(i); got != off {
			t.Fatalf("seed %d step %d: line %d starts at %d, want %d", seed, step, i, got, off)
		}
		for j := range len(l) + 1 {
			if off+j > len(want) {
				break
			}
			if got := txt.LineOf(off + j); got != i {
				t.Fatalf("seed %d step %d: offset %d is on line %d, want %d", seed, step, off+j, got, i)
			}
		}
		b, _ := txt.Line(i)
		wantLine := l
		if sep == '\n' && i < len(lines)-1 && bytes.HasSuffix(l, []byte{'\r'}) {
			wantLine = l[:len(l)-1]
		}
		if !bytes.Equal(b, wantLine) {
			t.Fatalf("seed %d step %d: line %d is %q, want %q", seed, step, i, b, wantLine)
		}
		off += len(l) + 1
	}
}

// TestTextChunks checks a text larger than one piece of the file.
func TestTextChunks(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789abcde\n"), 3*chunkSize/16+5)
	txt := newText(data, '\n')
	if len(txt.pieces) != 4 {
		t.Errorf("%d pieces, want 4", len(txt.pieces))
	}
	n := len(data) / 16
	if txt.Lines() != n+1 {
		t.Errorf("%d lines, want %d", txt.Lines(), n+1)
	}
	if got := txt.LineStart(n - 1); got != len(data)-16 {
		t.Errorf("the last line starts at %d, want %d", got, len(data)-16)
	}
	txt.Replace(chunkSize, 0, []byte("!"), false, 0, 0)
	if b, _ := txt.Line(chunkSize / 16); string(b) != "!0123456789abcde" {
		t.Errorf("line %d is %q", chunkSize/16, b)
	}
}

// TestTextMergeTyping checks that a run of typed keys makes one change and
// one piece.
func TestTextMergeTyping(t *testing.T) {
	txt := newText([]byte("ab"), '\n')
	for i, c := range []byte("xyz") {
		txt.Replace(1+i, 0, []byte{c}, i > 0, 1+i, 2+i)
	}
	if got := string(txt.Bytes()); got != "axyzb" {
		t.Fatalf("text %q", got)
	}
	if len(txt.undo) != 1 || len(txt.pieces) != 3 {
		t.Errorf("%d changes and %d pieces, want 1 and 3", len(txt.undo), len(txt.pieces))
	}
	off, _ := txt.Undo()
	if got := string(txt.Bytes()); got != "ab" || off != 1 {
		t.Errorf("after the undo: %q, cursor %d", got, off)
	}
}

// TestTextState checks the state of the text after changes and undos, as
// the editor compares it with the state that it saved.
func TestTextState(t *testing.T) {
	txt := newText([]byte("a"), '\n')
	if txt.State() != 0 {
		t.Fatal("a new text has a state")
	}
	txt.Replace(0, 0, []byte("x"), false, 0, 1)
	s1 := txt.State()
	txt.Replace(1, 0, []byte("y"), true, 1, 2)
	if txt.State() == s1 {
		t.Error("a merged change keeps the state of the change before it")
	}
	txt.Undo()
	if txt.State() != 0 {
		t.Error("the undo of every change does not give the first state")
	}
}

// TestTextBudget checks that the undo drops its oldest changes past its
// budget, and that the first state then differs from the text read.
func TestTextBudget(t *testing.T) {
	txt := newText([]byte("a"), '\n')
	txt.budget = 3 * (changeCost + 2*pieceCost)
	for i := range 10 {
		txt.Replace(i, 0, []byte("\n"), false, 0, 0)
	}
	if len(txt.undo) > 3 {
		t.Errorf("the undo holds %d changes", len(txt.undo))
	}
	for {
		if _, ok := txt.Undo(); !ok {
			break
		}
	}
	if txt.State() == 0 {
		t.Error("after a drop, the first state of the undo is the text read")
	}
	if got := txt.Bytes(); bytes.Equal(got, []byte("a")) {
		t.Error("the undo went past its budget")
	}
}

// FuzzText checks the piece table against a slice of bytes on edits that
// the fuzzer chooses (D55).
func FuzzText(f *testing.F) {
	f.Add([]byte("a\nb\n"), []byte{1, 2, 3, 4, 5})
	f.Add([]byte("\r\n\r\n"), []byte{9, 0, 0, 200, 7})
	f.Fuzz(func(t *testing.T, start, ops []byte) {
		if len(start) > 1<<12 || len(ops) > 1<<10 {
			return
		}
		txt := newText(append([]byte(nil), start...), '\n')
		cur := append([]byte(nil), start...)
		for i := 0; i+2 < len(ops); i += 3 {
			off := int(ops[i]) % (len(cur) + 1)
			del := int(ops[i+1]) % 3
			del = min(del, len(cur)-off)
			ins := []byte("q\n")[:int(ops[i+2])%3]
			txt.Replace(off, del, ins, ops[i+2]&4 != 0, 0, 0)
			cur = append(append(append([]byte(nil), cur[:off]...), ins...), cur[off+del:]...)
			if !bytes.Equal(txt.Bytes(), cur) {
				t.Fatalf("text %q, want %q", txt.Bytes(), cur)
			}
		}
		for {
			if _, ok := txt.Undo(); !ok {
				break
			}
		}
		if !bytes.Equal(txt.Bytes(), start) {
			t.Fatalf("after every undo: %q, want %q", txt.Bytes(), start)
		}
	})
}
