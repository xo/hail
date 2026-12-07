//go:build unix && !linux && !wasip2

package signame

// rtRange returns 0: the applets name no real-time signals here.
func rtRange() (int, int) {
	return 0, 0
}
