//go:build !unix || wasip2

package vfs

// noFollowErr returns err. The backend checks O_NOFOLLOW itself here.
func noFollowErr(err error, _ string) error {
	return err
}
