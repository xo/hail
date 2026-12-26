//go:build !tinygo && !js && !wasip1 && !windows

package git

// hasExecutableBit is true where a file has a bit that lets it run, as on
// Unix.
const hasExecutableBit = true
