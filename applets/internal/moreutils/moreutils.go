// Package moreutils holds what the applets of moreutils share: how they run
// a program or a command line, the temporary files, the editor of vipe and
// vidir, and the options in the style of Perl.
package moreutils

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"runtime"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/xo/hail/applet"
)

// ErrNoRunner is the error of a build that cannot run a program.
var ErrNoRunner = fmt.Errorf("this build cannot run a program: %w", errors.ErrUnsupported)

// Run runs the program argv with the files of inv, as the applets that run
// a program do. The error says that the program did not start.
func Run(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	if inv.Runner == nil {
		return applet.Result{}, ErrNoRunner
	}
	return inv.Runner.Run(ctx, inv, argv)
}

// Shell runs the command line line with the files of inv, as popen(3) and
// system(3) run it: with /bin/sh. Windows has no such file, so there it is
// the sh of PATH, and hail itself where PATH has none, as for a script
// (D110).
func Shell(ctx context.Context, inv *applet.Invocation, line string) (applet.Result, error) {
	args := []string{"-c", "--", line}
	if runtime.GOOS != "windows" {
		return runShell(ctx, inv, "/bin/sh", args)
	}
	res, err := Run(ctx, inv, append([]string{"sh"}, args...))
	if hail := inv.Hail(); hail != "" && errors.Is(err, fs.ErrNotExist) {
		return runShell(ctx, inv, hail, args)
	}
	return res, err
}

// runShell runs the shell path with the arguments args. Its $0 is sh, as for
// popen(3).
func runShell(ctx context.Context, inv *applet.Invocation, path string, args []string) (applet.Result, error) {
	argv := append([]string{path}, args...)
	if r, ok := inv.Runner.(applet.AttrRunner); ok {
		return r.RunAttr(ctx, inv, argv, applet.ProcAttr{Arg0: "sh"})
	}
	return Run(ctx, inv, argv)
}

// RunErrorText returns the text of the error err of a program that did not
// start, without its name.
func RunErrorText(err error) string {
	if errors.Is(err, ErrNoRunner) {
		return ErrNoRunner.Error()
	}
	return applet.ErrorText(err)
}

// ShareWriter returns a writer that several programs can write to at once.
// A program gets a file of the system as it is, and the kernel then orders
// the writes. Any other writer gets a lock.
func ShareWriter(w io.Writer) io.Writer {
	switch w.(type) {
	case nil, *os.File, applet.ProgramFiler:
		return w
	}
	return &lockedWriter{w: w}
}

// lockedWriter is a writer with a lock.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

// Write satisfies [io.Writer].
func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// Shown returns the text s, such as a name of a file, for the descriptor fd
// of inv. On a terminal, each control character and each byte that is not
// UTF-8 becomes an escape such as \033 (D82). Anywhere else, s stays as it
// is, as the programs of moreutils write it.
func Shown(inv *applet.Invocation, fd int, s string) string {
	plain := true
	for i := range len(s) {
		plain = plain && s[i] >= ' ' && s[i] < 0x7f
	}
	if plain || !inv.IsTerminal(fd) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r < ' ' || r >= 0x7f && r < 0xa0 || r == utf8.RuneError && n == 1 {
			for _, c := range []byte(s[i : i+n]) {
				fmt.Fprintf(&b, "\\%03o", c)
			}
		} else {
			b.WriteString(s[i : i+n])
		}
		i += n
	}
	return b.String()
}

// Help writes the help or the version of hail when the only argument of inv
// asks for it, and reports whether it did. The programs of moreutils have
// neither.
func Help(inv *applet.Invocation, spec applet.Spec) (applet.Result, bool) {
	if len(inv.Args) != 2 || inv.Args[1] != "--help" && inv.Args[1] != "--version" {
		return applet.Result{}, false
	}
	_, res, _ := inv.Parse(spec)
	return res, true
}
