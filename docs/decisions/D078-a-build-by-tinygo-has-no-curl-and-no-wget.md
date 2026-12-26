# D78. A build by TinyGo has no curl and no wget

Status: Decided. Amends D50, D64 and D76 for a build by TinyGo. Amended by D80 for the browser build. Amended by D89 for the builds that lack an applet.

The maintainer decided on 2026-12-25 that hail waits for a TinyGo that has TLS
on a host. Until then, a build by TinyGo does not hold an applet that needs
HTTPS. W238 holds the work.

## The rules

- A row of `applets/manifest.yaml` with `tinygo: false` names such an applet.
  Today these are `curl` and `wget`. A guest, such as `python3` and `perl`,
  builds with Go only (D52), and needs no such field.
- D80 takes the browser build out of these rules. There the browser speaks TLS,
  so the build by TinyGo holds `curl` and `wget`.
- A build by TinyGo lists each of these names. The command writes
  `hail: curl: command not available in TinyGo build`, and ends with the
  status 126. The browser build does the same for the names that it lacks
  (W139, W142).
- TinyGo does not build the standalone binary of such an applet.
- The packages `applets/curl` and `applets/wget` still build and pass their
  tests under TinyGo, over HTTP. So they are ready for a TinyGo with TLS.

## Why

The package `crypto/tls` of TinyGo 0.45.0 leaves TLS to the network device of a
board. On a host it sends the data without TLS. An applet that has HTTP but no
HTTPS fails for nearly every address that a script uses.

The other way was a copy of `crypto/tls` of Go in the repository. It works, but
it has about 15,000 lines, and a person must update it after each fix of
security in Go. Two pull requests give TinyGo the package of Go:
tinygo-org/tinygo#5700 for Linux and macOS, and #6768 for each target with a
tag. On 2026-12-25 both were open.
