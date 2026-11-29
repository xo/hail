# D4. hail builds with TinyGo

Status: Decided. Amended by D30.

The maintainer decided on 2026-11-28 that hail builds with TinyGo, as ox
does (ox's D2). CI tests both compilers.

TinyGo lacks some functions of Go. Where hail needs one, the code for Go goes
behind `//go:build !tinygo`, and the code for TinyGo behind
`//go:build tinygo`, in a file that names the reason. No other part of hail
branches on the compiler.

A platform that TinyGo builds for, such as WebAssembly with WASI, can lack a
feature, such as a process. hail then says that the feature is not there. It
does not pretend.

On 2026-11-28 TinyGo 0.44.0 built two examples of rline: the bash example and
the transit example, which links the bash grammar. Both ran with input from a
pipe. W2 proves a process, a pipe, a signal and the terminal before the
interpreter grows.
