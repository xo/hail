// Package gpgv is the applet gpgv, which follows gpgv of GnuPG (D47, D51).
// It checks the signatures of a file against the keys of keyrings that the
// caller trusts. It never writes to a keyring, and it needs no agent and no
// other program.
//
// The applet decides what a caller trusts, so it is strict where gpgv
// repairs its input and goes on. It must never say that a signature is good
// where gpgv does not (D117). The reader of the packets and the check of a
// signature are in applets/internal/pgp.
package gpgv

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/xo/hail/applet"
)

// Gpgv is the applet gpgv.
var Gpgv = &applet.Command{Name: "gpgv", Run: run}

// The exit statuses. A bad signature gives 1, and any other fault gives 2.
const (
	statusBad   = 1
	statusFault = 2
)

// gpgv is the state of one run.
type gpgv struct {
	ctx  context.Context
	inv  *applet.Invocation
	opts options
	home string

	// log gets the messages, and status the status lines, or nothing when
	// it is nil. statusErr is the first error of a write to status.
	log       io.Writer
	status    io.Writer
	statusErr error
	// rings holds the paths of the keyrings.
	rings []string
	// weak holds the hashes that count for nothing, and noted those of them
	// that the run told about.
	weak, noted map[byte]bool
	// cache holds what each search for a key gave.
	cache map[string]lookup
	// fault is true after an error, and denied after a signature that
	// --assert-pubkey-algo refuses.
	fault, denied bool
	// verified is the number of the good signatures.
	verified int
}

// errStop is the error of a run that ends at once, after a bad signature.
var errStop = errors.New("stop")

// run runs gpgv.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	g := &gpgv{
		ctx: ctx, inv: inv, log: inv.Stderr,
		weak: map[byte]bool{1: true}, noted: map[byte]bool{}, cache: map[string]lookup{},
	}
	operands, res, ok := g.parse()
	if !ok {
		return res
	}
	done, res, ok := g.setup()
	defer done()
	if !ok {
		return res
	}
	err := g.verify(operands)
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case g.statusErr != nil:
		// A caller that reads the status lines must not take an answer that
		// is cut for a whole one.
		if g.opts.statusFD == 1 {
			return inv.WriteError(g.statusErr)
		}
		g.logf("error writing the status: %s", applet.ErrorText(g.statusErr))
		return applet.Exit(statusFault)
	case errors.Is(err, errStop), g.denied:
		return applet.Exit(statusBad)
	case err != nil || g.fault || g.verified == 0:
		// A run that checked no signature never ends with 0.
		return applet.Exit(statusFault)
	}
	return applet.Exit(0)
}

// logf writes a message. The caller cleans each text that comes from a file
// with text or userText.
func (g *gpgv) logf(format string, args ...any) {
	// A message that cannot be written changes no answer.
	_, _ = fmt.Fprintf(g.log, g.prefix()+format+"\n", args...)
}

// errorf writes a message, and makes the run end with a fault.
func (g *gpgv) errorf(format string, args ...any) {
	g.fault = true
	g.logf(format, args...)
}

// statusf writes a status line, when --status-fd asks for them.
func (g *gpgv) statusf(format string, args ...any) {
	if g.status == nil || g.statusErr != nil {
		return
	}
	_, g.statusErr = fmt.Fprintf(g.status, "[GNUPG:] "+format+"\n", args...)
}
