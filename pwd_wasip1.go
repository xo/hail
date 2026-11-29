//go:build wasip1

package main

// WASI gives a program no working directory. Go takes it from $PWD, which
// its runners set, and TinyGo starts every program in "/". So under WASI,
// $PWD names the working directory when it names a directory, under both
// compilers.
const pwdIsDir = true
