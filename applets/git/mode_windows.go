//go:build !tinygo

package git

// hasExecutableBit is false on Windows, where no bit of a file says that it
// can run.
const hasExecutableBit = false
