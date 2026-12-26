package cmdlang

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestFile(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ name, in, want string }{
		{"empty", "", ""},
		{"alias and prefix", "splitw\nresize-p -D", "split-window ;; resize-pane -D --"},
		{"sequences", "set -g a b; set c d\ndisplay x", "set-option -g a b ; set-option c d ;; display-message x"},
		{"continued line", "display \\\n x", "display-message x"},
		{"quotes", `send "a $X" 'b $X' c\ d`, `send-keys "a value" "b \$X" "c d"`},
		{"escapes", `display \u00e9\101\e`, `display-message éA\033`},
		{"comment", "display a # b\n# c", "display-message a"},
		{"comment in quotes", "display \"a\n  # b\n  c\"", `display-message a\n\nc`},
		{"home", "send ~/a ~alice b~", "send-keys /home/me/a /home/alice b~"},
		{"assignment", "A=1 display $A", "display-message 1"},
		{"braces", "if -F 1 { display a\n display b }", "if-shell -F 1 { display-message a ;; display-message b }"},
		{"if", "%if 0\ndisplay a\n%elif 1\ndisplay b\n%else\ndisplay c\n%endif", "display-message b"},
		{"if on a line", "%if #{ZERO} display a %else display b %endif ; display c", "display-message b ; display-message c"},
		{"inactive assignment", "%if 0\nX=1\n%endif\ndisplay $X", "display-message value"},
		{"semicolon", `bind x display a \; display b`, `bind-key x display a \; display b`},
		{"command alias", "two z", "set-option -g a b ; set-option -g c z"},

		{"syntax", "display a\ndisplay }", "conf:2: syntax error"},
		{"empty branch", "%if 1\n%endif", "conf:2: syntax error"},
		{"unknown command", "\nnothing", "conf:2: unknown command: nothing"},
		{"ambiguous command", "swap", "conf:1: ambiguous command: swap, could be: swap-pane, swap-window"},
		{"usage", "swapw -?", "conf:1: usage: swap-window [-d] [-s src-window] [-t dst-window]"},
		{"unknown flag", "swapw -x", "conf:1: command swap-window: unknown flag -x"},
		{"no value", "swapw -t", "conf:1: command swap-window: -t expects an argument"},
		{"too many", "swapw a", "conf:1: command swap-window: too many arguments (need at most 0)"},
		{"too few", "if a", "conf:1: command if-shell: too few arguments (need at least 2)"},
		{"commands for a string", "display {}", `conf:1: command display-message: argument 1 must be "string"`},
		{"octal", `display \8\400`, "conf:1: invalid octal escape"},
		{"unicode", `display \ud800`, `conf:1: invalid \u argument`},
		{"variable", "display ${a-}", "conf:1: invalid environment variable"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			h := newHost()
			l, err := h.parser().File(&Input{File: "conf", Line: 1}, []byte(test.in))
			got := ""
			if err != nil {
				got = err.Error()
			} else {
				got = l.String()
			}
			if got != test.want {
				t.Errorf("%q\nexpected: %s\ngot:      %s", test.in, test.want, got)
			}
		})
	}
}

func TestTheZeroParserWorks(t *testing.T) {
	t.Parallel()
	p := new(Parser)
	l, err := p.String(nil, "A=1; display $A; %if 1 display x %endif")
	if err != nil {
		t.Fatal(err)
	}
	if got := l.String(); got != "display-message '' ; display-message x" {
		t.Errorf("got: %s", got)
	}
	if _, err := p.String(nil, "display ~"); err == nil || err.Error() != "syntax error" {
		t.Errorf("expected a syntax error, got: %v", err)
	}
}

func TestErrorHasItsPlace(t *testing.T) {
	t.Parallel()
	_, err := new(Parser).Buffer(&Input{File: "conf", Line: 3}, []byte("\nnothing"))
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("expected an Error, got: %v", err)
	}
	if e.File != "conf" || e.Line != 4 || e.Message != "unknown command: nothing" {
		t.Errorf("got: %+v", e)
	}
}

func TestArguments(t *testing.T) {
	t.Parallel()
	l, err := new(Parser).Arguments(nil, StringValues([]string{"display", "a;", "display", `b\;`, ";", "display", ";"}))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := l.String(), `display-message a ; display-message "b;" ; display-message`; got != want {
		t.Errorf("expected %s, got: %s", want, got)
	}
}

func TestCopyLeavesTheOriginal(t *testing.T) {
	t.Parallel()
	l, err := new(Parser).String(nil, "if -F 1 { display %1 } 'display %1'")
	if err != nil {
		t.Fatal(err)
	}
	before := l.String()
	if got, want := l.Copy([]string{"v"}).String(), `if-shell -F 1 { display-message v } "display v"`; got != want {
		t.Errorf("expected %s, got: %s", want, got)
	}
	if got := l.String(); got != before {
		t.Errorf("expected %s, got: %s", before, got)
	}
	args := l.Commands()[0].Args()
	if got, want := args.Vector(), []string{"1", "display-message \"%1\"", "display %1"}; !slices.Equal(got, want) || args.Len() != 3 {
		t.Errorf("expected %q, got: %q", want, got)
	}
}

func TestVector(t *testing.T) {
	t.Parallel()
	argv := []string{"a", "", "b c"}
	b, err := PackVector(argv, 7)
	if err != nil {
		t.Fatal(err)
	}
	got, err := UnpackVector(b, 3)
	if err != nil || !slices.Equal(got, argv) {
		t.Errorf("expected %q, got: %q %v", argv, got, err)
	}
	if _, err := PackVector(argv, 6); err == nil {
		t.Error("expected an error from a small buffer")
	}
	if _, err := UnpackVector(b, 4); err == nil {
		t.Error("expected an error from a short vector")
	}
}

// FuzzParser looks for a panic, and for a text that parses in one way and
// prints in another.
func FuzzParser(f *testing.F) {
	for _, s := range []string{
		"", "display a ; display b", "%if 1\nx\n%elif 0\ny\n%else\nz\n%endif", "if -F 1 { splitw } { neww }",
		"A=1 set \"$A\n # x\n\" '~' ~alice \\u00e9", "%hidden A=1\nmenu a b { two } '' c d 'x'", "resizep -D -L 5 \\\n -x1",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, parse := range []func(*Parser, *Input, []byte) (*List, error){(*Parser).File, (*Parser).Buffer} {
			h := newHost()
			p := h.parser()
			l, err := parse(p, &Input{File: "f", Line: 1, Flags: ParseVerbose}, data)
			if err != nil {
				if err.Error() == "" {
					t.Error("an error without a text")
				}
				continue
			}
			l.Copy([]string{"a", "b"})
			l.Print(PrintEscaped | PrintOneSequence)
		}

		s, _, _ := strings.Cut(string(data), "\x00")
		if strings.Contains(s, `"`) {
			// Escape keeps a fault of C for some of these.
			return
		}
		text := "display -- " + Escape(s)
		l, err := new(Parser).String(nil, text)
		if err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		if got, _ := l.Commands()[0].Args().Text(0); got != s {
			t.Errorf("%s: expected %q, got: %q", text, s, got)
		}
	})
}
