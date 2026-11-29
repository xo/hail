package repl

// This file colors the line as the user types it, with the highlight query
// of the bash grammar of transit. It follows highlighting.rs and styles.rs
// of brush-interactive, which color with the tokens of the parser of brush.
// transit runs nothing: it only colors (D5).

import (
	"context"
	"fmt"
	"strings"

	"github.com/xo/rline"
	"github.com/xo/transit"
	"github.com/xo/transit/grammars/bash"
)

// DefaultStyles maps the first part of the name of a capture of the
// highlight query, such as "keyword" for "keyword.conditional", to the rline
// style that draws it.
var DefaultStyles = map[string]string{
	"keyword":     "ansi-fuchsia",
	"string":      "ansi-green",
	"comment":     "ansi-gray",
	"variable":    "ansi-teal",
	"property":    "ansi-teal",
	"function":    "bold",
	"operator":    "ansi-olive",
	"punctuation": "ansi-olive",
	"number":      "ansi-blue",
	"constant":    "ansi-blue",
	"embedded":    "ansi-teal",
}

// stylePrefix starts the name of each style of hail in rline, so that it
// does not take the name of a style of rline.
const stylePrefix = "hail-"

// highlighter colors bash with the bash grammar of transit.
type highlighter struct {
	parser *transit.Parser
	query  *transit.Query
	names  []string
	// styles maps the name of each capture to the name of its rline style,
	// or to "" for a capture that has none.
	styles map[string]string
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
		names:  query.CaptureNames(),
		styles: make(map[string]string),
	}, nil
}

// defineStyles gives rline a style for each group of captures, from
// DefaultStyles and then from styles.
func (h *highlighter) defineStyles(p *rline.Prompt, styles map[string]string) {
	all := make(map[string]string, len(DefaultStyles)+len(styles))
	for k, v := range DefaultStyles {
		all[k] = v
	}
	for k, v := range styles {
		all[k] = v
	}
	for group, spec := range all {
		if spec == "" {
			continue
		}
		p.DefineStyle(stylePrefix+group, spec)
		h.styles[group] = stylePrefix + group
	}
}

// highlight marks up the line l with the captures of the query.
func (h *highlighter) highlight(l *rline.LineStyle) {
	src := []byte(l.Text())
	tree, err := h.parser.Parse(context.Background(), src, nil)
	if err != nil {
		return
	}
	cursor := transit.NewQueryCursor()
	last := 0
	for m, i := range cursor.Captures(context.Background(), h.query, tree.RootNode(), src) {
		c := m.Captures[i]
		start, end := int(c.Node.StartByte()), int(c.Node.EndByte())
		if start < last || end <= start {
			continue
		}
		group, _, _ := strings.Cut(h.names[c.Index], ".")
		if style := h.styles[group]; style != "" {
			l.Style(start, end-start, style)
			last = end
		}
	}
}
