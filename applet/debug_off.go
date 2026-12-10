//go:build !appletdebug

package applet

// debugBuild is false in a build without the tag appletdebug: a panic in an
// applet prints one line and no stack (D56).
const debugBuild = false

// debugStack returns nil.
func debugStack() []byte {
	return nil
}
