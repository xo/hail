package formatdraw

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/char/tmuxtest"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/oracletest"
	"github.com/xo/hail/guests/tmux/internal/screen"
	"github.com/xo/hail/guests/tmux/internal/style"
)

const rows = 6

// picture is a question about a text and how to draw it.
type picture struct {
	flags                    Flags
	columns, x, width, lines int
	fg, bg                   colour.Colour
	text                     string
}

func (p picture) question() string {
	return fmt.Sprintf("draw %d %d %d %d %d %d %d %s", p.flags, p.columns, p.x, p.width, p.lines, p.fg, p.bg, oracletest.Hex(p.text))
}

// draw returns the screen and the ranges in the form of test/oracle/format.c.
func (p picture) draw() string {
	shared := &screen.Shared{Pool: grid.NewPool(char.NewTable(), time.Unix(0, 0)), Links: grid.NewLinkPool()}
	s := shared.New(p.columns, rows, 0)
	w := screen.NewWriter(s)
	base := grid.DefaultCell()
	base.FG, base.BG = p.fg, p.bg
	w.MoveCursor(p.x, 1, false)
	used, ranges := 0, style.Ranges(nil)
	if p.lines == 0 {
		ranges = Draw(w, &base, p.width, p.text, p.flags)
	} else {
		used, ranges = DrawLines(w, &base, Area{X: p.x, Width: p.width, Height: p.lines}, p.text, p.flags)
	}
	w.Stop()

	var out strings.Builder
	fmt.Fprintf(&out, "%d:%d,%d", used, s.X, s.Y)
	for y := range rows {
		out.WriteByte('\\')
		for x := range p.columns {
			c := s.Grid.View().Cell(x, y)
			link, _ := s.Links.Get(c.Link)
			fmt.Fprintf(&out, "%s,%d,%d,%d,%d,%d,%s;", c.Data.String(), c.Attr, c.Flags, c.FG, c.BG, c.US, link.URI)
		}
	}
	for _, r := range ranges {
		fmt.Fprintf(&out, "|%d,%d,%s,%d,%d,%d", r.Type, r.Argument, r.String, r.Start, r.End, r.Row)
	}
	return out.String()
}

func randomText(r *rand.Rand, lines bool) string {
	parts := []string{
		"a", "bc", "def", "0123456789", "ghi jkl", "中", "中文", "é", "e\u0301", "👍🏽", "👩‍👧", "🇩🇪", "\x01", "\xff", "#", "##", "###", "##[", "###[bold]", "####[x", "]", "[", "#{", "#,",
		"#[fg=red]", "#[bg=blue]", "#[bold]", "#[default]", "#[fill=green]", "#[fill=default]", "#[push-default]", "#[pop-default]", "#[set-default]", "#[bad]", "#[ignore]", "#[noignore]",
		"#[align=left]", "#[align=centre]", "#[align=right]", "#[align=absolute-centre]", "#[noalign]",
		"#[list=on]", "#[list=on]", "#[list=focus]", "#[nolist]", "#[list=left-marker]<", "#[list=right-marker]>", "#[list=on align=centre]", "#[list=on align=right]", "#[list=on align=absolute-centre]",
		"#[range=left]", "#[range=right]", "#[range=window|1]", "#[range=window|2]", "#[range=pane|%3]", "#[range=session|$4]", "#[range=user|abc]", "#[range=user|d]", "#[range=control|1]", "#[norange]",
		"#[link=http://a]", "#[link=http://b]", "#[nolink]",
	}
	if lines {
		parts = append(parts, "\n", "\n", "\n", "\n", "#[nl]", "#[nl]", "#[nl norange]", "#[list=on]x\n", "#[list=focus]y\n", "#[list=left-marker]<<\n", "#[list=right-marker]>>\n")
	}
	var out strings.Builder
	for range 1 + r.IntN(20) {
		out.WriteString(parts[r.IntN(len(parts))])
	}
	if r.IntN(50) == 0 {
		out.WriteString("#[fg=red")
	}
	return out.String()
}

func TestDrawAgreesWithC(t *testing.T) {
	t.Parallel()
	bin := tmuxtest.Build(t, "format")
	r := rand.New(rand.NewPCG(7, 8))
	count := 20000
	if testing.Short() {
		count = 4000
	}
	pictures := make([]picture, 0, count)
	pictures = append(pictures, picture{columns: 10, width: 10, fg: 8, bg: 8}, picture{columns: 10, width: 10, lines: 3, fg: 8, bg: 8})
	for len(pictures) < count {
		p := picture{flags: Flags(r.IntN(8) / 7), columns: 1 + r.IntN(40), fg: colour.Default, bg: colour.Default}
		p.x = r.IntN(p.columns)
		if r.IntN(2) == 0 {
			p.x = 0
		}
		p.width = 1 + r.IntN(p.columns-p.x)
		if r.IntN(3) == 0 {
			p.lines = 1 + r.IntN(rows-1)
		}
		if r.IntN(4) == 0 {
			p.fg, p.bg = 1, colour.Flag256|200
		}
		p.text = randomText(r, p.lines != 0)
		pictures = append(pictures, p)
	}
	questions := make([]string, len(pictures))
	for i, p := range pictures {
		questions[i] = p.question()
	}
	wrong := 0
	for i, want := range oracletest.Ask(t, bin, nil, questions) {
		if got := pictures[i].draw(); got != want {
			g, w := strings.Split(got, "\\"), strings.Split(want, "\\")
			for y := range min(len(g), len(w)) {
				if g[y] != w[y] {
					t.Errorf("%+v, row %d:\n got %q\nwant %q", pictures[i], y-1, g[y], w[y])
				}
			}
			if wrong++; wrong == 6 {
				break
			}
		}
	}
	t.Logf("compared %d pictures", len(pictures))
}

func FuzzDraw(f *testing.F) {
	r := rand.New(rand.NewPCG(9, 10))
	for i := range 50 {
		f.Add(randomText(r, i%2 == 0), uint8(i), uint8(20), uint8(i%4))
	}
	f.Fuzz(func(_ *testing.T, text string, flags, columns, lines uint8) {
		p := picture{flags: Flags(flags & 1), columns: int(columns) + 1, width: int(columns) + 1, lines: int(lines) % rows, text: text}
		p.draw()
	})
}
