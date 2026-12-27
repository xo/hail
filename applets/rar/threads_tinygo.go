//go:build tinygo

package rar

// usualThreads is the most goroutines that pack without -mt. More of them wait
// for each other in the memory manager of TinyGo. On 2026-12-27, 16 goroutines
// packed 24 files of 1 MB in more time than one.
const usualThreads = 2
