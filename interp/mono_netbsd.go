package interp

// clockMonotonic is the clock that monoSeconds reads. golang.org/x/sys/unix
// does not name it for NetBSD, whose sys/time.h gives it this value.
const clockMonotonic = 3
