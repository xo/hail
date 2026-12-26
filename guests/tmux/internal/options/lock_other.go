//go:build !linux || wasip2

package options

// lockCommand is the default of lock-command, as configure.ac of tmux sets it.
const lockCommand = "lock -np"
