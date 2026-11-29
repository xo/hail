package repl

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/xo/hail/interp"
	"github.com/xo/rline"
)

// TestKeyError checks that each fault of rline becomes the fault of interp
// that the shell prints as bash does, and keeps the error of rline.
func TestKeyError(t *testing.T) {
	for _, tt := range []struct{ rline, interp error }{
		{rline.ErrUnknownCommand, interp.ErrUnknownFunction},
		{rline.ErrUnknownKeymap, interp.ErrUnknownKeymap},
		{rline.ErrUnknownVariable, interp.ErrUnknownVariable},
		{rline.ErrInvalidSequence, interp.ErrInvalidSequence},
		{rline.ErrInvalidValue, interp.ErrInvalidValue},
	} {
		err := keyError(fmt.Errorf("binding x: %w", tt.rline))
		if !errors.Is(err, tt.interp) || !errors.Is(err, tt.rline) {
			t.Errorf("keyError(%v) = %v, want it to wrap %v", tt.rline, err, tt.interp)
		}
	}
	if err := keyError(nil); err != nil {
		t.Errorf("keyError(nil) = %v", err)
	}
	if err := keyError(rline.ErrClosed); !errors.Is(err, rline.ErrClosed) {
		t.Errorf("keyError(ErrClosed) = %v", err)
	}
}

// TestShellWords moves over shell words as shell-forward-word and
// shell-backward-word of bash 5.3 do. A quoted string is one word, and a
// blank or a metacharacter in quotes or after a backslash is part of it.
func TestShellWords(t *testing.T) {
	const line = `echo "one two" a\ b;c 'x|y'`
	for _, tt := range []struct {
		from, count int
		forward     int
		bell        bool
		backward    int
	}{
		{0, 1, 4, false, 0},
		{4, 1, 14, false, 0},
		{5, 1, 14, false, 0},
		{8, 1, 14, false, 5},
		{14, 1, 19, false, 5},
		{14, 2, 21, false, 0},
		{19, 1, 21, false, 15},
		{21, 1, 27, false, 20},
		{27, 1, 27, false, 22},
		{27, 3, 27, false, 15},
		{0, -1, 0, false, 4},
	} {
		got, bell := forwardShellWord(line, tt.from, tt.count)
		if got != tt.forward || bell != tt.bell {
			t.Errorf("forwardShellWord(%d, %d) = %d, %t, want %d, %t", tt.from, tt.count, got, bell, tt.forward, tt.bell)
		}
		if got := backwardShellWord(line, tt.from, tt.count); got != tt.backward {
			t.Errorf("backwardShellWord(%d, %d) = %d, want %d", tt.from, tt.count, got, tt.backward)
		}
	}
	// Blanks at the end hold no word, and the bell rings.
	if got, bell := forwardShellWord("ls   ", 2, 1); got != 5 || !bell {
		t.Errorf("forwardShellWord over blanks = %d, %t, want 5, true", got, bell)
	}
}

// TestCharIsQuoted finds the bytes that a quote or a backslash protects.
func TestCharIsQuoted(t *testing.T) {
	const line = `a "b c" d\ e $'f g' 'h'`
	var got []int
	for i := range len(line) {
		if charIsQuoted(line, i) {
			got = append(got, i)
		}
	}
	want := []int{2, 3, 4, 5, 6, 10, 13, 14, 15, 16, 17, 18, 20, 21, 22}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("quoted bytes = %v, want %v", got, want)
	}
}

// TestHistoryWords takes the shell words of the history, from the newest
// line, each one once.
func TestHistoryWords(t *testing.T) {
	got := historyWords([]string{`echo one`, `ls "a b"|wc -l`, `echo one`})
	want := []string{"echo", "one", "ls", `"a b"`, "wc", "-l"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("historyWords = %q, want %q", got, want)
	}
}

// TestDabbrevWords checks the words that dabbrev-expand offers: the newest
// line first, the words of a line in their order, and a word that repeats
// the word before it dropped, as bash does without sorting.
func TestDabbrevWords(t *testing.T) {
	got := dabbrevWords([]string{`echo alpha1`, `echo "al pha" alpha2 alpha2`, `echo alpha1`}, "al")
	want := []string{"alpha1", "alpha2", "alpha1"}
	if !slices.Equal(got, want) {
		t.Errorf("dabbrevWords = %q, want %q", got, want)
	}
}
