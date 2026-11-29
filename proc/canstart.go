//go:build !((tinygo && !linux) || wasip1 || js) && !wasip2

package proc

// CanStart reports whether this build can start a child. It is false where
// [Start] returns [ErrNotSupported].
const CanStart = true
