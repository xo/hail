// Package mcookie is the applet mcookie, which follows mcookie of util-linux
// (D47, D51). It prints 128 random bits in hexadecimal, as a cookie for xauth.
// The bits come from the random numbers of the system. The contents of the
// files of -f are mixed with them, and cannot make them less random.
package mcookie

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"runtime"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/applets/internal/ulopt"
	"github.com/xo/ox"
)

// Mcookie is the applet mcookie.
var Mcookie = &applet.Command{Name: "mcookie", Run: run}

const (
	// defaultSize is the most bytes that mcookie reads from a file, without
	// -m.
	defaultSize = 4096
	// randomSize is the number of bytes from the system, and cookieSize the
	// number of bytes of a cookie.
	randomSize = 128
	cookieSize = 16
)

// run runs mcookie.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var files []string
	size, verbose := uint64(defaultSize), false
	// mcookie takes operands and does not use them, as the reference.
	_, res, ok := ulopt.Parse(inv, applet.Spec{
		Usage: "print a random cookie for xauth",
		Flags: ox.Flags().
			Var("file", "mix the contents of FILE into the cookie, where - is the standard input", ox.HookT, ox.Short("f"), ox.Spec("FILE"), ox.Default(func(_ *ox.Context, s string) error {
				files = append(files, s)
				return nil
			})).
			Var("max-size", "read at most NUM bytes from each file, 4096 by default", ox.HookT, ox.Short("m"), ox.Spec("NUM"), ox.Default(func(_ *ox.Context, s string) error {
				n, err := ulopt.Size(inv.Numbers().Swap(s))
				if err != nil {
					quotestyle.Errorf(inv, "failed to parse length: '%s': %s", s, applet.ErrorText(err))
					return &applet.Stop{Status: 1}
				}
				size = n
				if n == 0 {
					size = defaultSize
				}
				return nil
			})).
			Bool("verbose", "say how many bytes come from each source", ox.Short("v"), ox.Bind(&verbose)),
	})
	if !ok {
		return res
	}
	say := func(n int64, from string) {
		if verbose {
			_, _ = io.WriteString(inv.Stderr, quotestyle.Message(inv, "Got %d bytes from %s\n", n, from))
		}
	}
	sum := sha256.New()
	for _, name := range files {
		n, err := mix(inv, sum, name, size)
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		if err != nil {
			quotestyle.Errorf(inv, "cannot open %s: %s", name, applet.ErrorText(applet.Unwrap(err)))
			continue
		}
		say(n, name)
	}
	var b [randomSize]byte
	if _, err := rand.Read(b[:]); err != nil {
		inv.Errorf("no random numbers: %s", applet.ErrorText(err))
		return applet.Exit(1)
	}
	source := "the system"
	if runtime.GOOS == "linux" {
		source = "getrandom() function"
	}
	say(randomSize, source)
	sum.Write(b[:])
	if _, err := io.WriteString(inv.Stdout, hex.EncodeToString(sum.Sum(nil)[:cookieSize])+"\n"); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// mix writes at most size bytes of the file name to w, and returns their
// number.
func mix(inv *applet.Invocation, w io.Writer, name string, size uint64) (int64, error) {
	r := inv.Stdin
	if name != "-" {
		f, err := inv.Open(name)
		if err != nil {
			return 0, err //nolint:wrapcheck // the message names the file
		}
		defer f.Close()
		r = f
	}
	limit := int64(min(size, 1<<62))
	n, err := io.Copy(w, io.LimitReader(r, limit))
	if n > 0 {
		// What was read counts, as in the reference.
		err = nil
	}
	return n, err //nolint:wrapcheck // as above
}
