//go:build (!linux && !darwin && !freebsd && !dragonfly && !openbsd && !netbsd && !windows) || wasip2

package server

func socketUser(int) int { return -1 }
