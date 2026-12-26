//go:build amd64 && !tinygo && !noasm

package applet

// cpuidCall runs the instruction CPUID.
//
//go:noescape
func cpuidCall(leaf, sub uint32) (a, b, c, d uint32)

// hostCPUID returns the function that runs CPUID.
func hostCPUID() cpuidFunc {
	return func(leaf, sub uint32) [4]uint32 {
		a, b, c, d := cpuidCall(leaf, sub)
		return [4]uint32{a, b, c, d}
	}
}
