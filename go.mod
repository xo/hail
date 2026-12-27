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
	github.com/go-git/gcfg/v2 v2.0.3
	github.com/go-git/go-billy/v6 v6.0.0-beta.1
	github.com/go-git/go-git/v6 v6.0.0-beta.2
	github.com/goccy/go-perl v0.4.0
	github.com/goccy/go-python v0.4.0
	github.com/goccy/go-yaml v1.19.2
	github.com/itchyny/gojq v0.12.21
	github.com/itchyny/timefmt-go v0.1.9
	github.com/klauspost/compress v1.21.0
	github.com/mattn/go-runewidth v0.0.34
	github.com/sergi/go-diff v1.4.5
	github.com/ulikunitz/xz v0.5.18
	github.com/xo/hail/pattern v0.1.0
	github.com/xo/hail/regex v0.2.1
	github.com/xo/inputrc v0.11.6
	github.com/xo/magic v0.13.1
	github.com/xo/magic/compress/xz v0.10.1
	github.com/xo/magic/compress/zstd v0.6.0
	github.com/xo/ox v0.10.4
	github.com/xo/ox/yaml v0.2.0
	github.com/xo/rline v0.19.4
	github.com/xo/terminfo v1.4.0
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
	github.com/Microsoft/go-winio v0.6.4 // indirect
	github.com/ProtonMail/go-crypto v1.5.2 // indirect
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/cloudflare/circl v1.6.3 // indirect
	github.com/emirpasic/gods v1.18.1 // indirect
	github.com/goccy/perlwasm2go v0.3.2 // indirect
	github.com/goccy/pythonwasm2go v0.4.0 // indirect
	github.com/kevinburke/ssh_config v1.6.0 // indirect
	github.com/pjbgf/sha1cd v0.8.0 // indirect
	golang.org/x/mod v0.44.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/text v0.45.0 // indirect
)
