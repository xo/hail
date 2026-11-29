//go:build !(linux || (!tinygo && unix)) || wasip2

package proc

import "os"

// startKeeper fails: this build cannot start a keeper. A job then has no
// process of its own.
func startKeeper(*Attr) (*Keeper, error) {
	return nil, ErrNotSupported
}

// runKeeper ends at once, because this build has no keeper.
func runKeeper([]string) {
	os.Exit(127)
}
