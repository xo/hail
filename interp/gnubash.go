//go:build gnubash

package interp

// A build with the tag gnubash needs gnu_texts.go, which holds the texts of
// GNU bash (D38). git does not keep it. Write it with
// go run ./internal/cmd/gnutexts, as CONTRIBUTING.md says.
var _ = gnuTextsGenerated
