package repl

// This file colors the line as the user types it, with the highlight query
// of the bash grammar of transit. It follows highlighting.rs and styles.rs
// of brush-interactive, which color with the tokens of the parser of brush.
// transit runs nothing: it only colors (D5). The colors come from a style
// of transit (style.go).

import (
	"context"
	"fmt"
	"strings"

	"github.com/xo/rline"
	"github.com/xo/transit"
	"github.com/xo/transit/grammars/bash"
	"github.com/xo/transit/styles"
)

// stylePrefix starts the name of each style of hail in rline, so that it
// does not take the name of a style of rline.
const stylePrefix = "hail-"

// highlighter colors bash with the bash grammar of transit.
type highlighter struct {
	parser *transit.Parser
	query  *transit.Query
	// styles holds the name of the rline style of each capture of the
	// query, by its index, or "" for a capture that has no color.
	styles []string
}

// newHighlighter loads the bash grammar and its highlight query.
func newHighlighter() (*highlighter, error) {
	parser := transit.NewParser()
	if err := parser.SetLanguage(bash.Language()); err != nil {
		return nil, fmt.Errorf("loading the bash grammar: %w", err)
	}
	text, err := bash.Queries.ReadFile("queries/highlights.scm")
	if err != nil {
		return nil, fmt.Errorf("reading the bash highlight query: %w", err)
	}
	query, err := transit.NewQuery(bash.Language(), string(text))
	if err != nil {
		return nil, fmt.Errorf("compiling the bash highlight query: %w", err)
	}
	return &highlighter{
		parser: parser,
		query:  query,
		styles: make([]string, len(query.CaptureNames())),
	}, nil
}

// styleDefiner gives a name to the spec of a style, as rline.Prompt does.
type styleDefiner interface {
	DefineStyle(name, spec string)
}

// defineStyles gives p an rline style for each capture name of the query,
// from the style and then from the overrides, as captureSpec says. A name
// that starts with an underscore belongs to a predicate, and has no color.
func (h *highlighter) defineStyles(p styleDefiner, style *styles.Style, overrides map[string]string) {
	if style == nil {
		style = defaultStyle()
	}
	for i, capture := range h.query.CaptureNames() {
		h.styles[i] = ""
		if strings.HasPrefix(capture, "_") {
			continue
		}
		spec := captureSpec(style, capture, overrides)
		if spec == "" {
			continue
		}
		name := stylePrefix + strings.ReplaceAll(capture, ".", "-")
		p.DefineStyle(name, spec)
		h.styles[i] = name
	}
}

// span is a part of the text, from the byte start to the byte end, that
// the rline style named style draws.
type span struct {
	start, end int
	style      string
}

// spans returns the parts of src that the captures of the query color, in
// order. A capture inside a part that is colored already keeps the color of
// that part.
func (h *highlighter) spans(src []byte) []span {
	tree, err := h.parser.Parse(context.Background(), src, nil)
	if err != nil {
		return nil
	}
	var spans []span
	cursor := transit.NewQueryCursor()
	last := 0
	for m, i := range cursor.Captures(context.Background(), h.query, tree.RootNode(), src) {
		c := m.Captures[i]
		start, end := int(c.Node.StartByte()), int(c.Node.EndByte())
		if start < last || end <= start {
			continue
		}
		if style := h.styles[c.Index]; style != "" {
			spans = append(spans, span{start: start, end: end, style: style})
			last = end
		}
	}
	return spans
}

// highlight marks up the line l with the captures of the query.
func (h *highlighter) highlight(l *rline.LineStyle) {
	for _, s := range h.spans([]byte(l.Text())) {
		l.Style(s.start, s.end-s.start, s.style)
	}
}
