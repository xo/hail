package gpgv

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/pgp"
	"github.com/xo/hail/vfs"
)

// The default keyrings. gpgv takes the first one that is there.
var defaultRings = []string{"trustedkeys.kbx", "trustedkeys.gpg"}

// openRings finds the keyrings of the run. A keyring that is not there is a
// fault, and the run goes on with the others, as in gpgv.
func (g *gpgv) openRings() {
	names := g.rings
	g.rings = nil
	if len(names) == 0 {
		for _, n := range defaultRings {
			p := g.home + "/" + n
			if _, err := g.inv.Stat(p); err == nil {
				g.rings = append(g.rings, p)
				return
			}
		}
		p := g.home + "/" + defaultRings[0]
		g.errorf("unknown type of key resource '%s'", defaultRings[0])
		g.errorf("keyblock resource '%s': General error", g.text(p))
		g.statusf("ERROR add_keyblock_resource %d", errSource|errGeneral)
		return
	}
	for _, n := range names {
		p, ok := g.ringPath(n)
		if !ok {
			g.errorf("keyblock resource '%s': Invalid argument", g.text(n))
			g.statusf("ERROR add_keyblock_resource %d", errorCode(syscall.EINVAL))
			continue
		}
		f, err := g.inv.Open(p)
		if err != nil {
			g.errorf("keyblock resource '%s': %s", g.text(p), applet.ErrorText(err))
			g.statusf("ERROR add_keyblock_resource %d", errorCode(err))
			continue
		}
		_ = f.Close()
		g.rings = append(g.rings, p)
	}
}

// ringPath returns the path of the keyring name. A name without a slash is a
// file of the home folder.
func (g *gpgv) ringPath(name string) (string, bool) {
	kind := false
	for _, k := range []string{"gnupg-ring:", "gnupg-kbx:"} {
		if n, ok := strings.CutPrefix(name, k); ok && !kind {
			name, kind = n, true
		}
	}
	if !kind && strings.Contains(name, ":") && !strings.HasPrefix(name, "/") && !strings.HasPrefix(name, ".") {
		// Another word before a colon names a kind of keyring that gpgv
		// does not have. A path of Windows, such as C:/keys.gpg, has a
		// single letter there.
		if i := strings.Index(name, ":"); i != 1 {
			return "", false
		}
		return name, true
	}
	switch {
	case name == "":
		return "", false
	case strings.HasPrefix(name, "~/"):
		return g.tilde(name), true
	case strings.Contains(name, "/"), strings.Contains(name, `\`) && vfs.IsAbs(`C:\`):
		// On Windows, where C:\ is a whole path, a backslash is a slash too.
		return name, true
	}
	return g.home + "/" + name, true
}

// The numbers of libgpg-error that the status lines hold.
const (
	// errSource says that the error comes from gpgv.
	errSource = 2 << 24
	// errGeneral is an error with no better name, and errNoRing the one of a
	// search without a keyring.
	errGeneral = 1
	errNoRing  = 13
)

// errorCode returns the number of the error err of the system, as
// libgpg-error gives it for the source gpgv.
func errorCode(err error) int {
	const system, unknown = 1 << 15, 16382
	// A file system in memory gives an error that is not one of a system.
	switch {
	case errors.Is(err, fs.ErrNotExist):
		err = syscall.ENOENT
	case errors.Is(err, fs.ErrPermission) && !errors.Is(err, syscall.EPERM):
		err = syscall.EACCES
	}
	// The numbers of the errors that opening a keyring can give.
	for _, c := range []struct {
		err  error
		code int
	}{
		{syscall.EACCES, 1}, {syscall.EINVAL, 48}, {syscall.EIO, 49}, {syscall.EISDIR, 51},
		{syscall.ELOOP, 63}, {syscall.EMFILE, 65}, {syscall.ENAMETOOLONG, 69}, {syscall.ENFILE, 75},
		{syscall.ENOENT, 81}, {syscall.ENOTDIR, 97}, {syscall.EPERM, 107},
	} {
		if errors.Is(err, c.err) {
			return errSource | system | c.code
		}
	}
	return errSource | unknown
}

// blocks calls fn with each block of each keyring that holds a key for which
// match is true, in the order of the files, until fn returns false. An error
// in a keyring ends the search, also in the keyrings after it, as in gpgv.
// Then whole is false.
func (g *gpgv) blocks(match func(*pgp.Key) bool, fn func(*pgp.Block) bool) (whole bool) {
	if len(g.rings) == 0 {
		g.statusf("ERROR keydb_search %d", errSource|errNoRing)
	}
	for _, name := range g.rings {
		more, err := g.ringBlocks(name, match, fn)
		if err != nil {
			var header *pgp.HeaderError
			if errors.As(err, &header) {
				g.logf("[don't know]: %s", header)
				err = io.ErrUnexpectedEOF
			}
			g.errorf("keydb_search failed: %s", g.text(errorText(err)))
			return false
		}
		if !more {
			break
		}
	}
	return true
}

// ringBlocks is blocks for the keyring name.
func (g *gpgv) ringBlocks(name string, match func(*pgp.Key) bool, fn func(*pgp.Block) bool) (more bool, err error) {
	f, err := g.inv.Open(name)
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	r := bufio.NewReaderSize(&input{g: g, r: f}, 64<<10)
	start, err := r.Peek(12)
	if err != nil && err != io.EOF {
		return false, err
	}
	if !pgp.IsKeybox(start) {
		return ringMatches(pgp.NewRing(r), match, fn)
	}
	for k := pgp.NewKeybox(r); ; {
		blob, err := k.Next()
		if err == io.EOF {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		listed := func(k *pgp.Key) bool { return match(k) && blob.Lists(k.Fingerprint) }
		if more, err := ringMatches(pgp.NewRing(bytes.NewReader(blob.Packets)), listed, fn); !more || err != nil {
			return more, err
		}
	}
}

// ringMatches is blocks for the packets of ring.
func ringMatches(ring *pgp.Ring, match func(*pgp.Key) bool, fn func(*pgp.Block) bool) (more bool, err error) {
	for {
		b, err := ring.Next()
		if err == io.EOF {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		if !b.Has(match) {
			continue
		}
		if b.Broken {
			return false, pgp.ErrBroken
		}
		if !fn(b) {
			return false, nil
		}
	}
}

// input reads r until the context of the run ends.
type input struct {
	g *gpgv
	r io.Reader
}

// Read reads from the file.
func (i *input) Read(p []byte) (int, error) {
	if err := i.g.ctx.Err(); err != nil {
		return 0, err
	}
	return i.r.Read(p)
}

// errorText returns the text of the error err for a message.
func errorText(err error) string {
	var (
		header *pgp.HeaderError
		errno  syscall.Errno
	)
	switch {
	case errors.As(err, &header):
		return header.Error()
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "Invalid packet"
	case errors.As(err, &errno):
		return applet.ErrorText(err)
	}
	return err.Error()
}
