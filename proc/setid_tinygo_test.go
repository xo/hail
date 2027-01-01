//go:build tinygo && unix

package proc

// dropIDsHelper does nothing, because TinyGo has no syscall.Setreuid.
// TestPrivilegedAsBash in app checks a build by TinyGo.
func dropIDsHelper(string) int {
	return 0
}
