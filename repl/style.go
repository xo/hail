package repl

// This file turns a style of transit into the styles of rline that color
// the line. A style gives a color and a font to each capture name of a
// highlight query. hail colors the line in onedark unless config.yaml names
// another style.

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/xo/rline"
	"github.com/xo/transit/styles"
)

// DefaultStyle is the name of the style that colors the line when
// config.yaml names none.
const DefaultStyle = "onedark"

// ErrNoStyle is the error of a name that no bundled style has.
var ErrNoStyle = errors.New("no style has this name")

// StyleNames returns the names of the bundled styles, sorted.
func StyleNames() []string {
	var names []string
	for line := range strings.Lines(bundledStyles) {
		name, _, _ := strings.Cut(line, "\t")
		names = append(names, name)
	}
	return names
}

// BundledStyle returns the bundled style of the name, such as "dracula".
// It returns false when hail has no style of that name.
//
// The style holds the entries of the capture names of the bash highlight
// query only. bundled.go holds those entries for each style of the module
// styles of transit, so that hail does not link the whole module, which
// holds 600 KB of JSON.
func BundledStyle(name string) (*styles.Style, bool) {
	var fields []string
	for line := range strings.Lines(bundledStyles) {
		if rest, ok := strings.CutPrefix(line, name+"\t"); ok {
			fields = strings.Split(strings.TrimSuffix(rest, "\n"), "\t")
			break
		}
	}
	if len(fields) != 2+len(bundledCaptures) {
		return nil, false
	}
	s := &styles.Style{Name: name, Source: fields[0], Captures: make(map[string]styles.Entry, len(bundledCaptures))}
	var err error
	if s.Default, err = styles.ParseEntry(fields[1]); err != nil {
		// TestBundledStyleLookup reads every entry of every style.
		panic(fmt.Sprintf("repl: reading the bundled style %s: %v", name, err))
	}
	for i, capture := range bundledCaptures {
		if s.Captures[capture], err = styles.ParseEntry(fields[2+i]); err != nil {
			panic(fmt.Sprintf("repl: reading the bundled style %s, the capture %s: %v", name, capture, err))
		}
	}
	return s, true
}

// IsStylePath reports whether the value of a style names a file and not a
// bundled style: it holds a slash or ends in ".json". The name of a bundled
// style has neither.
func IsStylePath(value string) bool {
	return strings.ContainsAny(value, `/\`) || strings.HasSuffix(value, ".json") || filepath.IsAbs(value)
}

// LoadStyle returns the style that value names: the style file at a path,
// when IsStylePath says so, or else the bundled style of a name. read reads
// the file at a path.
func LoadStyle(value string, read func(path string) ([]byte, error)) (*styles.Style, error) {
	if IsStylePath(value) {
		data, err := read(value)
		if err != nil {
			return nil, fmt.Errorf("reading the style file %s: %w", value, err)
		}
		s, err := styles.Parse(data)
		if err != nil {
			return nil, fmt.Errorf("reading the style file %s: %w", value, err)
		}
		return s, nil
	}
	if s, ok := BundledStyle(value); ok {
		return s, nil
	}
	return nil, fmt.Errorf("%q: %w (hail --list-styles lists them)", value, ErrNoStyle)
}

// defaultStyle returns the style DefaultStyle.
func defaultStyle() *styles.Style {
	s, ok := BundledStyle(DefaultStyle)
	if !ok {
		panic("repl: no bundled style " + DefaultStyle)
	}
	return s
}

// captureSpec returns the rline style of the capture name, or "" for a
// capture that has no color. An override wins over the style: the override
// of the whole name, or else of its longest prefix by dots, as Lookup of
// transit tries them. An override is a style string of transit, such as
// "bold #c678dd", or else the spec of a style of rline, such as
// "bold ansi-fuchsia". An empty override takes the color off.
func captureSpec(style *styles.Style, capture string, overrides map[string]string) string {
	name := capture
	for {
		if v, ok := overrides[name]; ok {
			if e, err := styles.ParseEntry(v); err == nil {
				return entrySpec(e)
			}
			return v
		}
		i := strings.LastIndexByte(name, '.')
		if i < 0 {
			break
		}
		name = name[:i]
	}
	return entrySpec(style.Lookup(capture))
}

// entrySpec returns the spec of the rline style that draws the entry e: the
// words bold, italic and underline, and the colors. An RGB color goes to
// rline as it is, and rline reduces it to the colors of the terminal: 256
// or 16 from $COLORTERM and $TERM, or what the terminal of a host page
// says. One of the 16 ANSI colors and one of the 256 colors keep their
// numbers.
func entrySpec(e styles.Entry) string {
	var words []string
	if e.Bold {
		words = append(words, "bold")
	}
	if e.Italic {
		words = append(words, "italic")
	}
	if e.Underline {
		words = append(words, "underline")
	}
	words = appendColor(words, "color", e.Fg)
	words = appendColor(words, "bgcolor", e.Bg)
	return strings.Join(words, " ")
}

// appendColor appends the property of rline that sets the color c, such as
// "color=#c678dd" or "ansi-color=5".
func appendColor(words []string, property string, c styles.Color) []string {
	switch c.Kind {
	case styles.ColorANSI, styles.Color256:
		return append(words, "ansi-"+property+"="+strconv.FormatUint(uint64(c.Value), 10))
	case styles.ColorRGB:
		return append(words, fmt.Sprintf("%s=#%06x", property, c.Value&0xffffff))
	}
	return words
}

// sample is the bash that Preview colors. It holds each kind of word that
// the bash highlight query of transit colors.
const sample = `# greet each user, and count them
greet() {
  for user in "$@"; do
    if [ -n "$user" ]; then
      printf 'hello, %s\n' "${user}" | tee -a greetings.txt >/dev/null
    fi
  done
}
export COUNT=$(greet alice bob 2>&1 | wc -l) && echo "$COUNT" <&0
`

// Preview writes the name of the style and a sample of bash in its colors
// to w, as the line editor draws the line. The overrides apply as they
// apply to the line. With color false, or when w is not a terminal, the
// sample has no colors. rline draws the colors, so a terminal of 256 or 16
// colors and NO_COLOR give what they give on the line.
func Preview(w io.Writer, style *styles.Style, overrides map[string]string, color bool) error {
	h, err := newHighlighter()
	if err != nil {
		return err
	}
	// The editor reads no key here. An empty input keeps it from the
	// terminal, which it only asks about.
	p, err := rline.New(
		rline.WithStdin(strings.NewReader("")),
		rline.WithStdout(w),
		rline.WithStderr(w),
		rline.WithColor(color),
		rline.WithHistory(false),
	)
	if err != nil {
		return fmt.Errorf("starting the line editor: %w", err)
	}
	defer func() { _ = p.Close() }()
	h.defineStyles(p, style, overrides)
	header := style.Name
	if style.Source != "" {
		header += ": " + style.Source
	}
	if _, err := fmt.Fprintln(w, header); err != nil {
		return fmt.Errorf("writing the preview: %w", err)
	}
	var b strings.Builder
	last := 0
	for _, s := range h.spans([]byte(sample)) {
		b.WriteString(escapeMarkup(sample[last:s.start]))
		// A tag ends before each new line, so that no tag goes past the
		// end of a line.
		for i, part := range strings.Split(sample[s.start:s.end], "\n") {
			if i > 0 {
				b.WriteString("\n")
			}
			if part != "" {
				b.WriteString("[" + s.style + "]" + escapeMarkup(part) + "[/]")
			}
		}
		last = s.end
	}
	b.WriteString(escapeMarkup(sample[last:]))
	// rline draws a line at a time.
	for line := range strings.Lines(b.String()) {
		if _, err := p.Markup().WriteString(line); err != nil {
			return fmt.Errorf("writing the preview: %w", err)
		}
	}
	return nil
}

// escapeMarkup puts a backslash before each "[" and "\" of s, so that the
// markup of rline shows them as they are.
func escapeMarkup(s string) string {
	return strings.NewReplacer(`\`, `\\`, `[`, `\[`).Replace(s)
}
