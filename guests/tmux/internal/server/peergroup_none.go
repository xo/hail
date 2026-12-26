//go:build (!linux && !darwin && !freebsd && !dragonfly && !openbsd && !netbsd) || wasip2

package server

func socketGroup(int) int { return -1 }
