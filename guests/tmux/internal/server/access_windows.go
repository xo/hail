package server

import "golang.org/x/sys/windows"

// accountNumber returns the number of a user or a group from its text, which is
// a security identifier.
func accountNumber(id string) (int, bool) {
	sid, err := windows.StringToSid(id)
	if err != nil {
		return 0, false
	}
	return userNumber(sid), true
}
