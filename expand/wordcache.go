package expand

import (
	"sync"

	"github.com/xo/hail/syntax"
)

// Expansion parses each word when it expands it (D26). A loop expands the
// same words each time it runs, so parseWord keeps the pieces of the words
// that it parsed, by their text and the options. Expansion only reads the
// pieces, so the subshells, which run in goroutines (D6), share them.

// wordKey is a word, how it was read, and the options of the parser that
// read it, without the aliases, which the parser of words ignores. kind is
// 0 for a word, and 1 more than the kind of double-quoted text for such a
// text.
type wordKey struct {
	text                          string
	kind                          int
	extglob, posix, sh            bool
	tildeAtStart, tildeAfterColon bool
	noDollarQuotes                bool
}

// The limits of the cache. When it holds wordCacheSize words, it starts
// again empty. A longer word than wordCacheMaxLen is not kept.
const (
	wordCacheSize   = 4096
	wordCacheMaxLen = 4096
)

// wordCache holds the pieces of the words that parseWord parsed.
var wordCache struct {
	sync.Mutex
	m map[wordKey][]syntax.WordPieceWithSource
}

// parseWord returns the pieces of word, as syntax.ParseWord does, from the
// cache when it holds them.
func parseWord(word string, opts syntax.ParserOptions) ([]syntax.WordPieceWithSource, error) {
	return cachedPieces(word, 0, opts)
}

// parseDoubleQuotedText returns the pieces of text, as
// syntax.ParseDoubleQuotedText does, from the cache when it holds them.
func parseDoubleQuotedText(text string, kind syntax.DoubleQuotedTextKind, opts syntax.ParserOptions) ([]syntax.WordPieceWithSource, error) {
	return cachedPieces(text, int(kind)+1, opts)
}

// cachedPieces returns the pieces of text, read as kind says, from the
// cache, or from the parser when the cache does not hold them. A text that
// does not parse is not kept.
func cachedPieces(text string, kind int, opts syntax.ParserOptions) ([]syntax.WordPieceWithSource, error) {
	parse := func() ([]syntax.WordPieceWithSource, error) {
		if kind == 0 {
			return syntax.ParseWord(text, opts)
		}
		return syntax.ParseDoubleQuotedText(text, syntax.DoubleQuotedTextKind(kind-1), opts)
	}
	if len(text) > wordCacheMaxLen {
		return parse()
	}
	k := wordKey{
		text:            text,
		kind:            kind,
		extglob:         opts.EnableExtendedGlobbing,
		posix:           opts.PosixMode,
		sh:              opts.ShMode,
		tildeAtStart:    opts.TildeExpansionAtWordStart,
		tildeAfterColon: opts.TildeExpansionAfterColon,
		noDollarQuotes:  opts.NoDollarQuotes,
	}
	wordCache.Lock()
	pieces, ok := wordCache.m[k]
	wordCache.Unlock()
	if ok {
		return pieces, nil
	}
	pieces, err := parse()
	if err != nil {
		return nil, err
	}
	wordCache.Lock()
	if wordCache.m == nil || len(wordCache.m) >= wordCacheSize {
		wordCache.m = make(map[wordKey][]syntax.WordPieceWithSource)
	}
	wordCache.m[k] = pieces
	wordCache.Unlock()
	return pieces, nil
}
