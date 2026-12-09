package good

import (
	"os"
	"testing"
)

// TestExit is in a test, which appletvet does not check.
func TestExit(t *testing.T) {
	if len(os.Args) == 0 {
		os.Exit(1)
	}
}
