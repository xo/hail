package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/xo/ox"
	"github.com/xo/ox/otx"
	_ "github.com/xo/ox/yaml"
	"github.com/xo/transit"
	"github.com/xo/transit/grammars/bash"
)

// probePipe runs echo and tr, joined by a pipe, as a shell runs echo | tr.
func probePipe(context.Context) error {
	r, w, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("making a pipe: %w", err)
	}
	echo := exec.Command("echo", "hello from a pipe")
	echo.Stdout = w
	tr := exec.Command("tr", "a-z", "A-Z")
	tr.Stdin = r
	var out bytes.Buffer
	tr.Stdout = &out
	if err := echo.Start(); err != nil {
		return fmt.Errorf("starting echo: %w", err)
	}
	if err := tr.Start(); err != nil {
		return fmt.Errorf("starting tr: %w", err)
	}
	// Each child holds its own end now. The parent closes its copies, so
	// that tr sees the end of its input when echo ends.
	_ = w.Close()
	_ = r.Close()
	if err := echo.Wait(); err != nil {
		return fmt.Errorf("waiting for echo: %w", err)
	}
	if err := tr.Wait(); err != nil {
		return fmt.Errorf("waiting for tr: %w", err)
	}
	if got, want := strings.TrimSpace(out.String()), "HELLO FROM A PIPE"; got != want {
		return fmt.Errorf("reading the pipe: got %q, want %q", got, want)
	}
	return nil
}

// colorLine is the line of bash that the color step colors.
const colorLine = `for f in *.go; do echo "$f" | wc -l; done # count`

// probeColor colors colorLine with the highlight query of the bash grammar
// of transit, and prints it with a color for each capture.
func probeColor(ctx context.Context) error {
	hl, err := newHighlighter()
	if err != nil {
		return err
	}
	spans, err := hl.spans(ctx, []byte(colorLine))
	if err != nil {
		return err
	}
	found := make(map[string]bool)
	var b strings.Builder
	last := 0
	for _, s := range spans {
		if s.start < last {
			continue
		}
		b.WriteString(colorLine[last:s.start])
		fmt.Fprintf(&b, "\x1b[%sm%s\x1b[0m", ansi(s.name), colorLine[s.start:s.end])
		last = s.end
		found[s.name+" "+colorLine[s.start:s.end]] = true
	}
	b.WriteString(colorLine[last:])
	fmt.Printf("         %s\n", b.String())
	for _, want := range []string{"keyword for", "keyword do", "keyword done", "comment # count"} {
		if !found[want] {
			return fmt.Errorf("coloring %q: no capture %q", colorLine, want)
		}
	}
	return nil
}

// highlighter colors bash with the bash grammar of transit.
type highlighter struct {
	parser *transit.Parser
	query  *transit.Query
	names  []string
}

// span is a stretch of a line, in bytes, and the name of its capture.
type span struct {
	start, end int
	name       string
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
	return &highlighter{parser: parser, query: query, names: query.CaptureNames()}, nil
}

// spans parses src and returns its captures, in the order of the text.
func (h *highlighter) spans(ctx context.Context, src []byte) ([]span, error) {
	tree, err := h.parser.Parse(ctx, src, nil)
	if err != nil {
		return nil, fmt.Errorf("parsing %q: %w", src, err)
	}
	var out []span
	cursor := transit.NewQueryCursor()
	for m, i := range cursor.Captures(ctx, h.query, tree.RootNode(), src) {
		c := m.Captures[i]
		out = append(out, span{
			start: int(c.Node.StartByte()),
			end:   int(c.Node.EndByte()),
			name:  h.names[c.Index],
		})
	}
	return out, nil
}

// ansi gives the SGR parameters for a capture name.
func ansi(name string) string {
	switch strings.SplitN(name, ".", 2)[0] {
	case "keyword":
		return "1;35"
	case "string":
		return "32"
	case "comment":
		return "90"
	case "variable", "property":
		return "31"
	case "function":
		return "1;34"
	case "operator", "punctuation":
		return "36"
	case "number", "constant":
		return "33"
	}
	return "0"
}

// configText is the YAML file that the config step loads.
const configText = `prompt: "hail$ "
history:
  size: 5000
`

// probeConfig parses a command line with ox, and reads two of its flags from
// a YAML file named on the command line.
func probeConfig(ctx context.Context) error {
	dir, err := os.MkdirTemp("", "hail-probe-")
	if err != nil {
		return fmt.Errorf("making a directory: %w", err)
	}
	defer os.RemoveAll(dir)
	name := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(name, []byte(configText), 0o600); err != nil {
		return fmt.Errorf("writing %s: %w", name, err)
	}
	var prompt string
	var size int
	var args []string
	err = ox.RunError(ctx,
		ox.Usage("hail", "a probe of the command line of hail"),
		ox.Args("--config", name, "-c", "echo hi", "script", "arg1"),
		ox.Flags().
			String("config", "config file", ox.ConfigFlag()).
			String("command", "run a command", ox.Short("c")).
			String("prompt", "the prompt", ox.Key("", "prompt")).
			Int("history-size", "the size of the history", ox.Key("", "history.size")),
		ox.Exec(func(ctx context.Context, rest []string) error {
			prompt = otx.String(ctx, "prompt")
			size = otx.Get[int](ctx, "history-size")
			args = rest
			if got := otx.String(ctx, "command"); got != "echo hi" {
				return fmt.Errorf("reading -c: got %q", got)
			}
			return nil
		}),
	)
	switch {
	case err != nil:
		return fmt.Errorf("running the command line: %w", err)
	case prompt != "hail$ ":
		return fmt.Errorf("reading prompt from %s: got %q", name, prompt)
	case size != 5000:
		return fmt.Errorf("reading history.size from %s: got %d", name, size)
	case strings.Join(args, " ") != "script arg1":
		return fmt.Errorf("reading the arguments: got %q", args)
	}
	return nil
}
