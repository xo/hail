//go:build !amd64 || tinygo || noasm

package applet

// hostCPUID returns nil, because only amd64 has the instruction CPUID, and a
// build by TinyGo or with the tag noasm has no assembly to run it.
func hostCPUID() cpuidFunc {
	return nil
}
