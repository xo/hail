//go:build !tinygo

package rar

// usualThreads is the most goroutines that pack without -mt.
const usualThreads = maxThreads
