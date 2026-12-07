//go:build linux && !wasip2

package signame

// rtRange returns the real-time signals that glibc gives a program: 34 to
// 64, since glibc keeps 32 and 33 for itself.
func rtRange() (int, int) {
	return 34, 64
}
