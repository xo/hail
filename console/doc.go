// Package console is the terminal of the browser build of hail (D20, W19).
// A host page, which draws the terminal with xterm.js, gives hail the
// bytes that the user types, the size of the terminal and the interrupt,
// and shows what hail writes. A [Console] holds them for the shell and for
// rline, which takes it through rline.WithTerminal (rline's D79).
//
// A terminal of Unix has a line discipline in the kernel, which echoes the
// keys, keeps the line until Enter, and turns Ctrl-C into SIGINT, while no
// program reads the keys in raw mode. A web page has no kernel, so a
// [Console] does this work itself. It has no build constraint, so that
// every build compiles it and its tests run under Go and TinyGo on Linux.
//
// The plumbing of the browser build goes to a repository that hail and
// usql share (D21). This package holds the part that hail needs until that
// repository exists.
package console
