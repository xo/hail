// Package ox is a stub of github.com/xo/ox, for the tests of appletvet.
package ox

// Option is an option of a command.
type Option any

// Run runs a command on the arguments of the process.
func Run(opts ...Option) {}

// Bind binds a flag to the variable that p points to.
func Bind(p any) Option {
	return p
}
