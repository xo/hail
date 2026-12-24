# D17. CI tests Linux, macOS, Windows and TinyGo on Linux

Status: Decided. Amended by D32 and D75.

The maintainer decided on 2026-11-28 that CI tests hail with Go on Linux on
amd64 and arm64, on macOS and on Windows, as usql does. CI also runs
`tinygo test` on Linux with TinyGo 0.44.0 (D16), as ox does.

CI does not test WebAssembly. hail builds for `wasip1` and `wasip2` (W13), and
a person tests those builds by hand.
