//go:build unix

package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// out is the step of a scenario in which the program of a pane writes a text.
func out(pane, text string) []string { return []string{"", pane, text} }

// scenarios are the commands after which the terminal of a client is compared.
// The window has 80 columns and 24 lines at the start.
var scenarios = map[string][][]string{ //nolint:gochecknoglobals // a table of a test
	"one pane": {
		out("0", strings.Repeat("some text\r\n", 30)),
		out("0", "\x1b[5;10Hx\x1b[2L\x1b[3P\x1b[4@y\x1b[3;8r\x1b[8;1H\n\n\x1bM\x1b[r"),
		out("0", "\x1b[41m\x1b[12;1H\x1b[K\x1b[2L\x1b[M\x1b[0m\x1b[3S\x1b[2T"),
		out("0", "\x1b[?1049halt"), out("0", "\x1b[?1049l"),
		out("0", "\x1b[2J\x1b[H日本語 é 👍🏽 x\x1b[1;3Hz"),
		out("0", "\x1b[1;3;4:3;38;5;200;48;2;1;2;3mc\x1b[0m\x1b[?25l"),
		out("0", "\x1b[?25h\x1b#8"), out("0", "\x1b]10;#ff0000\a\x1b]11;#00ff00\a"), out("0", "\x1bc"),
		{"resize", "60", "20"}, {"resize", "90", "30"},
	},
	"borders": {
		{"split-window", "-h"}, {"split-window", "-v"}, {"select-pane", "-t", ":.0"}, {"split-window", "-v"},
		{"set", "-g", "pane-border-lines", "heavy"}, {"set", "-g", "pane-border-lines", "double"},
		{"set", "-g", "pane-border-lines", "number"}, {"set", "-g", "pane-border-indicators", "both"},
		{"set", "-g", "pane-active-border-style", "fg=red,bg=blue,bold"}, {"select-pane", "-m"},
		{"set", "-g", "pane-border-status", "top"}, {"select-pane", "-U"},
		{"set", "-g", "pane-border-format", "#{pane_index}#[align=right]x#[fg=green]yy"},
		{"set", "-g", "pane-border-status", "bottom"}, {"set", "-g", "window-style", "bg=red"},
		{"set", "-g", "window-active-style", "bg=default,fg=yellow"}, {"resize-pane", "-Z"}, {"resize-pane", "-Z"},
		{"kill-pane"}, {"resize", "50", "16"}, {"resize", "100", "30"},
	},
	"floating panes": {
		out("0", strings.Repeat("under ", 400)),
		{"new-pane", "-x", "30", "-y", "8", "-X", "-5", "-Y", "-3"},
		{"new-pane", "-x", "30", "-y", "8", "-X", "60", "-Y", "18"},
		{"new-pane", "-x", "30", "-y", "8", "-X", "20", "-Y", "4", "-S", "fg=red", "-s", "bg=blue"},
		out("3", strings.Repeat("日本語", 30)), {"select-pane", "-t", ":.0"},
		out("0", "\x1b[5;2H\x1b[4P\x1b[5@\x1b[3L\x1b[M\x1b[10;1H\x1b[1J"),
		{"move-pane", "-X", "22", "-Y", "5", "-t", ":.3"}, {"set", "-g", "pane-scrollbars", "on"},
		{"resize", "45", "12"}, {"resize", "100", "30"},
	},
	"scrollbars": {
		{"set", "-g", "pane-scrollbars", "on"}, out("0", strings.Repeat("line\r\n", 100)), {"split-window", "-h"},
		{"set", "-g", "pane-scrollbars-position", "left"},
		{"set", "-g", "pane-scrollbars-style", "bg=red,fg=blue,width=2,pad=1"}, {"set", "-g", "pane-scrollbars", "off"},
	},
	"a larger window": {
		{"set", "-g", "window-size", "manual"}, {"resize-window", "-x", "120", "-y", "40"},
		out("0", strings.Repeat(strings.Repeat("0123456789", 11)+"\r\n", 60)), out("0", "\x1b[1;1Hx"), out("0", "\x1b[40;110Hx"),
		{"split-window", "-h"}, {"resize-window", "-x", "60", "-y", "15"}, {"set", "-g", "fill-character", "."},
	},
}

// TestTerminal attaches a client of C tmux and one of this tmux, each in a pane
// of an outer C tmux, and compares what the two panes show.
func TestTerminal(t *testing.T) {
	t.Parallel()
	oracle, err := filepath.Abs(filepath.Join("..", "..", "test", ".oracle", "current", "tmux"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(oracle); err != nil {
		t.Skip("C tmux is not built, see test/oracle/build.sh")
	}
	port := build(t)
	for name, steps := range scenarios {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			outer := newTmux(t, oracle)
			both := [2]*oneTmux{newTmux(t, oracle), newTmux(t, port)}
			run := func(o *oneTmux, args ...string) {
				t.Helper()
				if text := o.run(t, args...); text != "" {
					t.Fatalf("%s: %q: %s", o.path, args, text)
				}
			}
			show := func(i int) string {
				target := "outer:" + strconv.Itoa(i)
				return outer.run(t, "display", "-p", "-t", target, "#{cursor_x},#{cursor_y} #{cursor_flag} #{mouse_any_flag}") +
					outer.run(t, "capture-pane", "-e", "-p", "-t", target)
			}
			// The program of each pane reads names of files and shows them.
			const program = "stty -echo -opost; while read f; do cat $f; done"
			for i, o := range both {
				run(o, "start-server", ";", "set", "-g", "status", "off", ";", "set", "-g", "default-command", program, ";",
					"new-session", "-d", "-s", "inner", "-x", "80", "-y", "24")
				attach := fmt.Sprintf("TMUX= TMUX_TMPDIR=%s exec %s -Lformats attach", o.dir, o.path)
				if i == 0 {
					run(outer, "start-server", ";", "set", "-g", "status", "off", ";", "set", "-g", "window-size", "manual", ";",
						"new-session", "-d", "-s", "outer", "-x", "80", "-y", "24", attach)
				} else {
					run(outer, "new-window", "-d", attach)
				}
			}
			for n, step := range append([][]string{{"set", "-g", "@none", ""}}, steps...) {
				for i, o := range both {
					switch step[0] {
					case "":
						file := filepath.Join(o.dir, strconv.Itoa(n))
						if err := os.WriteFile(file, []byte(step[2]), 0o600); err != nil {
							t.Fatal(err)
						}
						run(o, "send-keys", "-t", ":."+step[1], file, "Enter")
					case "resize":
						run(outer, "resize-window", "-t", "outer:"+strconv.Itoa(i), "-x", step[1], "-y", step[2])
					default:
						run(o, step...)
					}
				}
				// The two are equal when nothing changes any more.
				var want, got string
				for tries, same := 0, 0; tries < 60 && same < 3; tries++ {
					time.Sleep(50 * time.Millisecond)
					oldWant, oldGot := want, got
					want, got = show(0), show(1)
					if same++; want != got || want != oldWant || got != oldGot {
						same = 0
					}
				}
				if want != got {
					t.Fatalf("after %q\nC tmux shows\n%s\nthis tmux shows\n%s", step, want, got)
				}
			}
		})
	}
}
