package server

import (
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/options"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// FuzzPrompt types any keys into a prompt of any width and draws it.
func FuzzPrompt(f *testing.F) {
	for i, text := range []string{"split\t\t\r", "a\u4e2d b\x17\x19", "\x1bbxe0$", "\x16\x01\x02"} {
		f.Add(text, uint16(i), uint8(10*i))
	}
	s, err := newServer(Config{Dir: "/", Home: "/nonexistent", Shell: "/bin/sh", Name: "tmux"})
	if err != nil {
		f.Fatal(err)
	}
	special := []key.Code{
		key.Left, key.Right, key.Home, key.End, key.BackTab, key.Delete, key.Up, key.Down, 'b' | key.Meta,
		'f' | key.Meta, 'w' | key.Ctrl, 'y' | key.Ctrl, 't' | key.Ctrl, 'v' | key.Ctrl, 'k' | key.Ctrl, 'u' | key.Ctrl,
	}
	f.Fuzz(func(t *testing.T, text string, flags uint16, width uint8) {
		if len(text) > 200 {
			return
		}
		o := s.sessionOptions.NewChild()
		o.SetNumber("status-keys", int64(width%2))
		q := s.newPrompt(promptConfig{
			label: "x", input: "in put", options: o, flags: promptFlags(flags) &^ promptOneKey,
			answer: func(*client, promptAnswer) bool { return true },
		})
		scr := s.screens.New(max(int(width), 1), 1, 0)
		defer scr.Free()
		for i, r := range text {
			switch {
			case r >= 0xe000 && r < 0xf000:
				q.key(special[int(r)%len(special)])
			case r > 0x7f:
				d, n := s.chars.Read(string(r))
				if n == 0 {
					continue
				}
				c, _ := s.chars.Pack(&d)
				q.key(key.Code(c))
			default:
				q.key(key.Code(r))
			}
			if i%7 == 0 {
				q.mouse(i%max(int(width), 1), 0, int(width))
			}
			if q.cursor < 0 || q.cursor > len(q.text) {
				t.Fatalf("the cursor is at %d of %d", q.cursor, len(q.text))
			}
			w := screen.NewWriter(scr)
			if x := q.draw(w, 0, int(width), 0); x < 0 || x > int(width) {
				t.Fatalf("the cursor is in column %d of %d", x, width)
			}
			w.Stop()
		}
	})
}

// FuzzHistory reads any line of a history file. The file that comes from it
// gives the same history again.
func FuzzHistory(f *testing.F) {
	f.Add("command:a\nsearch:b\nc:d")
	f.Fuzz(func(t *testing.T, text string) {
		var h, again promptHistory
		for line := range strings.SplitSeq(text, "\n") {
			h.addTyped(line, 5)
		}
		for k := range promptType(promptTypes) {
			for _, line := range h[k] {
				again.addTyped(k.String()+":"+line, 5)
			}
			if len(h[k]) > 5 || !slices.Equal(h[k], again[k]) {
				t.Fatalf("got %q, then %q", h[k], again[k])
			}
		}
	})
}

func TestLeadingNumber(t *testing.T) {
	for text, want := range map[string]int64{
		"": 0, "12": 12, "\t-5x": -5, "+7": 7, "+-7": 0, "x": 0, "99999999999999999999": 1<<63 - 1, "4294967295": 4294967295,
	} {
		if got := leadingNumber(text); got != want {
			t.Errorf("%q gives %d, want %d", text, got, want)
		}
	}
}

func TestPopupRemain(t *testing.T) {
	d := options.Lookup("remain-on-exit")
	for name, want := range map[string]int64{
		"off": remainOff, "on": remainOn, "failed": remainFailed, "key": remainKey, "failed-key": remainKeyFailed,
	} {
		if got, err := d.Choice(name); err != nil || got != want {
			t.Errorf("%s is %d, %v, want %d", name, got, err, want)
		}
	}
}
