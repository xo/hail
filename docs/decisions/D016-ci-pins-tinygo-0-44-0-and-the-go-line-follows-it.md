# D16. CI pins TinyGo 0.44.0, and the go line follows it

Status: Decided. Superseded by D45.

The maintainer decided on 2026-11-28 that CI pins TinyGo 0.44.0. The go line
of `go.mod` stays at 1.27.4. It moves only when a release of TinyGo that CI
pins can build the new release of Go. ox follows the same rule, as its D17.

TinyGo 0.44.0 builds with Go 1.27.4, and transit needs Go 1.27.1 or later.
