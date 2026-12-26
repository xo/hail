// Package tmux is a port of tmux, the terminal multiplexer, to pure Go.
//
// A Program is one start of tmux. The command cmd/tmux runs one, and a shell
// that holds tmux as a guest can do the same (D106). docs/TMUX-PLAN.md holds the
// plan, and docs/TMUX.md holds the design.
package tmux
