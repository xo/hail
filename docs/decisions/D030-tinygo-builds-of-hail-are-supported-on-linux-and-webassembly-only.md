# D30. TinyGo builds of hail are supported on Linux and WebAssembly only

Status: Decided. Amends D4 and D24. Amended by D75.

The maintainer decided on 2026-11-29 that a build of hail by TinyGo needs
to work only on Linux and on WebAssembly. The WebAssembly builds are the
WASI build for `wasip1` and the browser build for `js` (D20, D22). TinyGo on
macOS, Windows, FreeBSD and NetBSD is not supported. A build of Go works on
every one of these systems.

The maintainer also decided on the same day that CI tests Windows, macOS
and Linux. D17 already holds that.

## What it changes

D4 says that hail builds with TinyGo, and that CI tests both compilers. With
this decision, D4 holds on Linux and on WebAssembly only. On the other
systems, hail builds with Go, and CI builds and tests it with Go.

D24 says that each platform needs a spawner of its own for TinyGo: raw
system calls on Linux, the C library on macOS and the BSDs, and
`CreateProcess` on Windows. With this decision, only the spawner of Linux is
needed. The WebAssembly builds start no process. Nobody writes a spawner
for macOS, Windows or a BSD.

The rules of D4 for the code stay. Code for one compiler goes behind
`//go:build tinygo` or `//go:build !tinygo`, in a file that names the
reason. Every build and test by TinyGo passes `-stack-size=8MB` (D28).

## Why

W12 found on 2026-11-29 that a build of TinyGo 0.44.0 for Windows compiles
and cannot run. It panics at the first call into a DLL, and its scheduler
runs every goroutine on one thread, so a pipeline stops at its first stage.
On macOS and the BSDs, `os/exec` of TinyGo cannot start a child, and a
spawner there was never tried (D24).

## What CI does

The workflow `.github/workflows/test.yml` tests hail with Go on Linux on
amd64 and arm64, on macOS and on Windows. It tests hail with TinyGo 0.44.0
on Linux only (D16). It builds both WebAssembly builds with each compiler.
The workflow `.github/workflows/release.yml` builds hail with Go for each
system that it ships, and with TinyGo for `wasip1` and `js` only.
