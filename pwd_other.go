//go:build !wasip1

package main

// pwdIsDir is false: the system gives the working directory, and $PWD
// names it only when it is the same directory (pwd_wasip1.go).
const pwdIsDir = false
