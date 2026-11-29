//go:build !linux

package compat

// ptySupported is true where the harness can run a case on a
// pseudo-terminal. The harness opens one through /dev/ptmx as Linux gives
// it.
const ptySupported = false
