//go:build !windows

package vfs

import "io/fs"

// withID returns info: StatOf gives the key of the file on these systems.
func withID(info fs.FileInfo, _ string, _ bool) fs.FileInfo {
	return info
}

// withFileID returns info, as withID.
func withFileID(info fs.FileInfo, _ File) fs.FileInfo { return info }

// plainInfo returns info.
func plainInfo(info fs.FileInfo) fs.FileInfo {
	return info
}

// withIDs returns entries.
func withIDs(entries []fs.DirEntry, _ string) []fs.DirEntry {
	return entries
}
