// Package proc is a stub of the package proc of hail, for the tests of
// appletvet.
package proc

// Attr holds the settings of a child.
type Attr struct {
	Dir string
}

// SettingRoot names a setting.
const SettingRoot = 1

// Start starts a child.
func Start(attr *Attr) error {
	return nil
}
