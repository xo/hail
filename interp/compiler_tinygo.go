//go:build tinygo

package interp

// tinygoBuild is true in a build by TinyGo. Its os/signal catches only the
// signals below 32.
const tinygoBuild = true
