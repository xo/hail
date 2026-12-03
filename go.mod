module github.com/xo/hail

go 1.27.4

require (
	github.com/goccy/go-yaml v1.19.2
	github.com/xo/hail/pattern v0.0.0
	github.com/xo/inputrc v0.11.3
	github.com/xo/ox v0.7.1
	github.com/xo/ox/yaml v0.2.0
	github.com/xo/rline v0.18.0
	github.com/xo/transit v0.7.8
	github.com/xo/transit/grammars/bash v0.7.8
	github.com/xo/transit/styles v0.7.9
	golang.org/x/sys v0.50.0
)

require (
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/mattn/go-runewidth v0.0.31 // indirect
	github.com/xo/terminfo v1.3.0 // indirect
)

// pattern is a module of its own in this repository (D40). Until it has a
// tag, hail builds it from its directory.
replace github.com/xo/hail/pattern => ./pattern
