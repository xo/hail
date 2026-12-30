package getconf

import (
	"bytes"
	"errors"
	"io"
	"strings"
)

// triplets holds the names that Debian gives the folders of the libraries, by
// architecture.
var triplets = map[string]string{
	"386":     "i386-linux-gnu",
	"amd64":   "x86_64-linux-gnu",
	"arm":     "arm-linux-gnueabihf",
	"arm64":   "aarch64-linux-gnu",
	"loong64": "loongarch64-linux-gnu",
	"ppc64le": "powerpc64le-linux-gnu",
	"riscv64": "riscv64-linux-gnu",
	"s390x":   "s390x-linux-gnu",
}

// maxLibrary is the most that libc reads of the file of the library.
const maxLibrary = 64 << 20

// libc returns the release of the GNU C library of the system, such as
// "2.44". The library holds a text such as "GNU C Library (GNU libc) stable
// release version 2.44.", which it prints when it runs as a program.
func (g *getter) libc() (string, error) {
	var dirs []string
	if t := triplets[g.goarch]; t != "" {
		dirs = append(dirs, "/lib/"+t, "/usr/lib/"+t)
	}
	dirs = append(dirs, "/lib64", "/usr/lib64", "/lib", "/usr/lib")
	for _, dir := range dirs {
		f, err := g.inv.Open(dir + "/libc.so.6")
		if err != nil {
			continue
		}
		v, err := g.findRelease(io.LimitReader(f, maxLibrary))
		_ = f.Close()
		if err == nil {
			return v, nil
		}
		if g.ctx.Err() != nil {
			return "", g.ctx.Err()
		}
	}
	return "", errNoLibrary
}

// findRelease finds the release in the file r of the library.
func (g *getter) findRelease(r io.Reader) (string, error) {
	const (
		mark = "GNU C Library"
		word = " version "
		// span is more than the length of the whole text.
		span = 256
	)
	buf := make([]byte, 0, 256<<10)
	for {
		if err := g.ctx.Err(); err != nil {
			return "", err
		}
		n, err := io.ReadFull(r, buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		last := err != nil
		for rest := buf; ; {
			i := bytes.Index(rest, []byte(mark))
			if i < 0 || !last && len(rest)-i < span {
				break
			}
			rest = rest[i:]
			text := string(rest[:min(len(rest), span)])
			text, _, _ = strings.Cut(text, "\n")
			if _, v, ok := strings.Cut(text, word); ok {
				end := strings.IndexFunc(v, func(c rune) bool { return c != '.' && (c < '0' || c > '9') })
				if end >= 0 {
					v = v[:end]
				}
				if v = strings.Trim(v, "."); v != "" {
					return v, nil
				}
			}
			rest = rest[len(mark):]
		}
		switch {
		case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
			return "", errNoLibrary
		case err != nil:
			return "", err
		}
		// Keep the end, where the text can start.
		buf = buf[:copy(buf, buf[len(buf)-span:])]
	}
}
