//go:build !js

package interp

// yieldToHost does nothing. Only a web page runs hail on the thread of its
// own event loop (yield_js.go).
func yieldToHost() {}
