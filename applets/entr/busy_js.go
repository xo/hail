//go:build js

package entr

// isBusy returns false. The package syscall has no ETXTBSY here, and no
// program starts here.
func isBusy(error) bool { return false }
