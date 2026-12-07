//go:build !unix || wasip2

package vfs

// processGroups returns no groups: the platform has no supplementary
// groups that a [Mem] needs to know.
func processGroups() []int {
	return nil
}
