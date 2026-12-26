//go:build !darwin

package applet

import (
	"errors"
	"fmt"
)

// systemLogins returns a part that gives no logins. Linux and the BSD
// systems keep a file of them. Windows keeps them in its event log, which
// has no entry like that of a terminal.
func systemLogins() Logins { return noLogins{} }

// noLogins is the part Logins of a system without a log of logins for hail.
type noLogins struct{}

// EachLogin fails.
func (noLogins) EachLogin(func(Login) bool) error {
	return fmt.Errorf("the log of logins: %w", errors.ErrUnsupported)
}
