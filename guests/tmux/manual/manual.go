// Package manual holds the manual of tmux, which hail --manual=tmux shows. Only
// a build with the guest tmux holds it.
//
// The text is tmux.1 of C tmux, with two sections of hail: intro.mdoc and
// differences.mdoc. guests/tmux/internal/cmd/manual makes tmux.txt.gz from them
// ahead of time, so that hail needs no reader of mdoc. The file LICENSE holds
// the notice of tmux.1, and the text ends with it too.
package manual

import (
	"compress/gzip"
	_ "embed" // for tmux.txt.gz
	"fmt"
	"io"
	"strings"
)

// data holds the text, with escape sequences for bold and underline.
//
//go:embed tmux.txt.gz
var data string

// Text unpacks the manual. It is lines of ASCII, with the escape sequences of
// a terminal for bold and underline.
func Text() (string, error) {
	r, err := gzip.NewReader(strings.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("unpacking the manual of tmux: %w", err)
	}
	text, err := io.ReadAll(r)
	if err != nil {
		return "", fmt.Errorf("unpacking the manual of tmux: %w", err)
	}
	return string(text), nil
}
