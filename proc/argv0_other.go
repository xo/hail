//go:build (linux || (!tinygo && unix)) && !freebsd && !dragonfly && !wasip2

package proc

// argv0Lost reports false: os/exec gives the child argv[0] as it is here.
func argv0Lost(string, []string) bool {
	return false
}
