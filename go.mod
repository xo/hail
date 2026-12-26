module github.com/xo/hail

go 1.27.4

// curl and wget of GNU accept a certificate with a negative serial number, as
// some old servers of private networks have, and Go does not by default. hail
// reads SSL_CERT_FILE and SSL_CERT_DIR itself (D83).
godebug (
	x509negativeserial=1
	x509sslcertoverrideplatform=0
)

require (
	codeberg.org/miekg/dns v0.6.158
	github.com/andybalholm/brotli v1.3.0
	github.com/goccy/go-perl v0.4.0
	github.com/goccy/go-python v0.4.0
	github.com/goccy/go-yaml v1.19.2
	github.com/itchyny/gojq v0.12.21
	github.com/itchyny/timefmt-go v0.1.9
	github.com/klauspost/compress v1.21.0
	github.com/mattn/go-runewidth v0.0.34
	github.com/ulikunitz/xz v0.5.18
	github.com/xo/hail/pattern v0.1.0
	github.com/xo/hail/regex v0.1.0
	github.com/xo/inputrc v0.11.6
	github.com/xo/magic v0.13.0
	github.com/xo/magic/compress/xz v0.10.1
	github.com/xo/magic/compress/zstd v0.6.0
	github.com/xo/ox v0.10.4
	github.com/xo/ox/yaml v0.2.0
	github.com/xo/rline v0.19.4
	github.com/xo/terminfo v1.3.2
	github.com/xo/tmux v0.1.0
	github.com/xo/transit v0.14.0
	github.com/xo/transit/grammars/bash v0.14.0
	github.com/xo/transit/styles v0.14.0
	golang.org/x/crypto v0.62.0
	golang.org/x/crypto/x509roots/fallback v0.0.0-20261222204925-9fdfd382df7f
	golang.org/x/net v0.65.0
	golang.org/x/sys v0.51.0
	golang.org/x/tools v0.54.0
)

require (
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/goccy/perlwasm2go v0.3.2 // indirect
	github.com/goccy/pythonwasm2go v0.4.0 // indirect
	golang.org/x/mod v0.44.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/text v0.45.0 // indirect
)
