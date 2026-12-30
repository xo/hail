package entr

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"runtime"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// statusScript is the script of -x that entr writes when there is none. It
// gives the lines that the manual of entr shows.
const statusScript = `# The fields are the kind, the number and the name of the command.
$1 == "signal" { print $3, "terminated by signal", $2 }
$1 == "exit" { print $3, "returned exit code", $2 }
`

// statusWait is how long entr waits at its end for the script to write its
// last lines.
const statusWait = 2 * time.Second

// statusFilter is the program awk that shows the statuses of -x.
type statusFilter struct {
	inv    *applet.Invocation
	in     *io.PipeWriter
	task   *applet.Task
	cancel context.CancelFunc
}

// startStatus starts awk with the script of ENTR_STATUS_SCRIPT, or with
// .entr/status.awk in the home directory.
func startStatus(ctx context.Context, r *runner) (*statusFilter, error) {
	inv := r.inv
	script := inv.Env.Get("ENTR_STATUS_SCRIPT")
	if script == "" {
		home := inv.Env.Get("HOME")
		if home == "" {
			return nil, r.stopped("HOME is not set, so there is no script for -x")
		}
		script = home + "/.entr/status.awk"
	}
	if _, err := inv.Stat(script); errors.Is(err, fs.ErrNotExist) {
		if err := writeScript(inv, script); err != nil {
			return nil, r.stopped("%s: %s", script, applet.ErrorText(rootCause(err)))
		}
		r.say("entr: created '" + inv.QuoteEscape(script) + "'\n")
	}
	argv := []string{"awk", "-F", "|", "-f", script}
	if r.o.status == 1 {
		// The option keeps system() and the pipes from the script.
		// The awk of macOS and of the BSD systems spells it another way.
		switch runtime.GOOS {
		case "darwin", "freebsd", "netbsd", "openbsd", "dragonfly":
			argv = append(argv, "-safe")
		default:
			argv = append(argv, "-S")
		}
	}
	pr, pw := io.Pipe()
	actx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	s := &statusFilter{inv: inv, in: pw, cancel: cancel}
	sub := *inv
	sub.Stdin = pr
	s.task = applet.Go(func() {
		_, err := inv.Runner.Run(actx, &sub, argv)
		if err != nil {
			inv.Errorf("could not exec awk: %s", applet.ErrorText(rootCause(execCause(err))))
		}
		_ = pr.CloseWithError(errStatusEnded)
	})
	return s, nil
}

// errStatusEnded says that awk ended.
var errStatusEnded = errors.New("status process terminated")

// writeScript writes the first script, and its directory.
func writeScript(inv *applet.Invocation, script string) error {
	fsys, rel, err := inv.Resolve(path.Dir(script))
	if err != nil {
		return err
	}
	if err := vfs.Mkdir(fsys, rel, 0o750); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	f, err := inv.OpenFile(script, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0o640)
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, statusScript)
	return errors.Join(err, f.Close())
}

// ended returns a channel that closes when awk ends, or nil.
func (s *statusFilter) ended() <-chan struct{} {
	if s == nil {
		return nil
	}
	return s.task.Done()
}

// write gives the script the result res of the command name.
func (s *statusFilter) write(res applet.Result, name string) error {
	if s == nil {
		return nil
	}
	kind, n := "exit", res.Status
	if res.Signal != 0 {
		kind, n = "signal", int(res.Signal)
	}
	if _, err := fmt.Fprintf(s.in, "%s|%d|%s\n", kind, n, name); err != nil {
		s.inv.Errorf("%s", errStatusEnded)
		return &stopError{applet.Exit(0)}
	}
	return nil
}

// close ends the input of awk, and waits for its last lines.
func (s *statusFilter) close() {
	if s == nil {
		return
	}
	_ = s.in.Close()
	timer := applet.Go(func() {
		wctx, stop := context.WithTimeout(context.Background(), statusWait)
		defer stop()
		select {
		case <-s.task.Done():
		case <-wctx.Done():
			s.cancel()
		}
	})
	_ = s.task.Wait()
	_ = timer.Wait()
	s.cancel()
}
