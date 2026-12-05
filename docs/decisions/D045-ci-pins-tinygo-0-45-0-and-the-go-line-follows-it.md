# D45. CI pins TinyGo 0.45.0, and the go line follows it

Status: Decided. Supersedes D16.

The maintainer decided on 2026-12-05 that CI pins TinyGo 0.45.0 in place of
0.44.0. The rule of D16 for the go line stays. The go line of `go.mod`
stays at 1.27.4, and it moves only when a release of TinyGo that CI pins
can build the new release of Go. TinyGo 0.45.0 builds with Go 1.27.4.

TinyGo 0.45.0 could not compile ox v0.7.1. It stopped with "verification
error after compiling package github.com/xo/ox", on the calls to
`cmp.Less` that a map flag of ox made when it sorted its keys. ox v0.7.2
sorts the keys with its own compare, and hail moved to it with the pin.

A build with 0.45.0 passed at first on the host of the maintainer, because
the cache of TinyGo still held ox as an earlier build compiled it. CI
starts with an empty cache. So before CI pins a new release of TinyGo,
build hail with that release and an empty cache, for example with
`XDG_CACHE_HOME` set to a new directory.
