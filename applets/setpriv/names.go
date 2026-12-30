package setpriv

import (
	"fmt"

	"github.com/xo/hail/applets/internal/caps"
)

// capName returns the name of the capability n.
func capName(n int) string {
	if n >= 0 && n < len(caps.Names) {
		return caps.Names[n]
	}
	return fmt.Sprintf("<0x%02x>", n)
}
