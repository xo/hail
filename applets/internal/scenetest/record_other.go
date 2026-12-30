//go:build !linux || tinygo

package scenetest

import "testing"

// record is false, because the reference runs on Linux only, and the recorder
// needs os/exec, which TinyGo lacks.
var record = new(bool)

// Record fails.
func (u *Suite) Record(t *testing.T, _ []string) {
	t.Helper()
	t.Fatal("the recorder needs Linux and the compiler of Go")
}
