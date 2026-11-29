//go:build !wasip1 && !wasip2

package main

import "os"

// pwdIsDir is false: the system gives the working directory, and $PWD
// names it only when it is the same directory (pwd_wasi.go).
const pwdIsDir = false

// getwd returns the working directory that the system gives.
func getwd() (string, error) {
	return os.Getwd()
}
