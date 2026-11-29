//go:build wasip1 || wasip2

package main

import "os"

// WASI gives a program no working directory. Go takes it from $PWD, which
// its runners set, and TinyGo starts every program in "/". So under WASI,
// $PWD names the working directory when it names a directory, under both
// compilers.
const pwdIsDir = true

// getwd returns the working directory that the system gives. Under
// wasip2, TinyGo gives one only when the runtime mounts the directory that
// $PWD names, and fails otherwise. hail then starts in "/", as TinyGo does
// under wasip1.
func getwd() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "/", nil
	}
	return wd, nil
}
