//go:build unix && !wasip2

package server

import "strconv"

// accountNumber returns the number of a user or a group from its text.
func accountNumber(id string) (int, bool) {
	n, err := strconv.Atoi(id)
	return n, err == nil
}
