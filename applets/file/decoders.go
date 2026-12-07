package file

// The decoders that -z uses to look inside compressed data. Each registers
// itself with magic, as libmagic links zlib, bzlib and xzlib.
import (
	_ "github.com/xo/magic/compress/bzip2"
	_ "github.com/xo/magic/compress/xz"
	_ "github.com/xo/magic/compress/zlib"
)
