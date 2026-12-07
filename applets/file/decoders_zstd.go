//go:build !tinygo || noasm

package file

// The decoder of zstd for -z. It builds with TinyGo only with the tag
// noasm, so a build of TinyGo without that tag leaves it out, and -z then
// names zstd data as libmagic does without a decoder.
import _ "github.com/xo/magic/compress/zstd"
