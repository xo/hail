# D22. Both compilers build the browser build, and the page ships TinyGo

Status: Decided.

The maintainer decided on 2026-11-28 that Go and TinyGo both build hail for
the browser, as D4 asks of every build. The page that a person tries ships the
build of TinyGo, because its file is smaller.

TinyGo does not send the calls of the `os` package to `globalThis.fs` in the
browser, so the build of TinyGo reaches files through the interface of D23.
