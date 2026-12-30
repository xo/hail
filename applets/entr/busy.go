//go:build !js

package entr

import (
	"errors"
	"syscall"
)

// isBusy reports whether err says that another program still writes the file
// of the command, as just after an editor or a compiler wrote it.
func isBusy(err error) bool { return errors.Is(err, syscall.ETXTBSY) }
