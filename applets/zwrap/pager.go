package zwrap

import (
	"context"
	"io"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mempipe"
	"github.com/xo/hail/applets/less"
	"github.com/xo/hail/applets/more"
)

// lessThrough runs less on what the decompressor t writes for each file, as
// zless and xzless do.
func lessThrough(ctx context.Context, inv *applet.Invocation, t tool) applet.Result {
	args := inv.Args[1:]
	if len(args) > 0 {
		switch args[0] {
		case "--help":
			return help(inv, "show files that can be compressed, one screen at a time", "[FILE]...", "less")
		case "--version":
			return version(inv)
		}
	}
	child := *inv
	child.Args = append([]string{"less"}, args...)
	child.Applet = less.Less.Name
	return less.Run(ctx, &child, func(name string) less.Filtered {
		s := start(ctx, inv, inv.Stdin, t.with(name), false)
		s.late = true
		return s
	})
}

// moreHelp writes the help of the wrappers of more.
func moreHelp(inv *applet.Invocation) applet.Result {
	return help(inv, "show files that can be compressed, one screen at a time", "[FILE]...", "")
}

// pager returns more, or the command of the variable PAGER. With empty
// true, an empty variable counts, and then the shell runs nothing.
func pager(inv *applet.Invocation, empty bool) tool {
	v, ok := inv.Env.Lookup("PAGER")
	if !ok || v == "" && !empty {
		return use(more.More)
	}
	if v == "" {
		v = ":"
	}
	return tool{shell: v, argv: []string{"sh"}}
}

// page shows what t writes for in in the pager p, and returns the status of
// the pager.
func page(ctx context.Context, inv *applet.Invocation, p tool, t tool) int {
	src := start(ctx, inv, inv.Stdin, t, false)
	child := *inv
	child.Stdin = src
	status := p.run(ctx, &child)
	src.Close()
	return status
}

// zmore runs zmore of gzip. All files go to one run of the pager, with the
// messages of gzip among them.
func zmore(ctx context.Context, inv *applet.Invocation) applet.Result {
	files := inv.Args[1:]
	if len(files) > 0 {
		switch a := files[0]; {
		case strings.HasPrefix(a, "--h"):
			return moreHelp(inv)
		case strings.HasPrefix(a, "--v"):
			return version(inv)
		case a == "--":
			files = files[1:]
		case len(a) > 1 && a[0] == '-':
			return failf(inv, 1, "%s: unknown option; try '%s --help' for help", a, inv.Args[0])
		}
	}
	if len(files) == 0 {
		if inv.IsTerminal(0) {
			return failf(inv, 1, "missing operands; try '%s --help' for help", inv.Args[0])
		}
		files = []string{"-"}
	}
	pw := mempipe.New()
	task := applet.Go(func() {
		defer pw.Finish()
		child := *inv
		child.Stdout, child.Stderr = pw, pw
		for _, name := range files {
			if len(files) > 1 {
				const line = "::::::::::::::\n"
				if _, err := io.WriteString(pw, line+name+"\n"+line); err != nil {
					return
				}
			}
			if gzipPass.with(name).run(ctx, &child) >= 128 || ctx.Err() != nil {
				return
			}
		}
	})
	child := *inv
	child.Stdin = pw
	status := pager(inv, true).run(ctx, &child)
	pw.Close()
	if err := task.Wait(); err != nil {
		panic(err)
	}
	return result(ctx, status)
}

// answer asks for a key before the next file name, with the prompt of the
// scripts. It returns the key, or 0 at the end of the input. A terminal
// gives the key at once and without an echo.
func answer(ctx context.Context, inv *applet.Invocation, name string) (byte, error) {
	if _, err := io.WriteString(inv.Stdout, "--More--(Next file: "+name+")"); err != nil {
		return 0, err
	}
	key := readKey(ctx, inv)
	_, err := io.WriteString(inv.Stdout, " \n")
	return key, err
}

// readKey reads one byte of the standard input, and returns 0 at its end.
func readKey(ctx context.Context, inv *applet.Invocation) byte {
	if inv.IsTerminal(0) {
		if sess, err := inv.OpenSession(inv.Stdin, nil); err == nil {
			defer sess.Close()
			_ = sess.SetMode(applet.Mode{Signals: true, Newline: true, Flow: true})
			for {
				ev, err := sess.Next(ctx, -1)
				switch {
				case err != nil || ev.Kind == applet.EventHangup:
					return 0
				case ev.Kind == applet.EventInput && len(ev.Input) > 0:
					return ev.Input[0]
				}
			}
		}
	}
	key := make([]byte, 1)
	if _, err := io.ReadFull(inv.Stdin, key); err != nil {
		return 0
	}
	return key[0]
}

// eachFile shows each of the files in a pager of its own, after a line with
// its name, as bzmore and xzmore do. ask says whether a question comes
// before the second file and the files after it: s skips a file, and e and q
// end the applet. open says whether the shell can read a file.
func eachFile(ctx context.Context, inv *applet.Invocation, p, t tool, files []string, ask bool, open func(string) bool) applet.Result {
	status, first := 0, true
	for _, name := range files {
		if !open(name) {
			// The script goes on with the status 0.
			status = 0
			continue
		}
		var c byte
		if !first {
			var err error
			if c, err = answer(ctx, inv, name); err != nil {
				return inv.WriteError(err)
			}
			if c == 'e' || c == 'q' {
				return applet.Exit(0)
			}
		}
		if c != 's' {
			if res, ok := printf(inv, "------> %s <------\n", name); !ok {
				return res
			}
			status = page(ctx, inv, p, t.with(name))
		}
		first = !ask
		if ctx.Err() != nil {
			break
		}
	}
	return result(ctx, status)
}

// bzmore runs bzmore of bzip2, and bzless with isLess. It does not read the
// variable PAGER.
func bzmore(ctx context.Context, inv *applet.Invocation, isLess bool) applet.Result {
	files := inv.Args[1:]
	if len(files) == 1 && files[0] == "--help" {
		return moreHelp(inv)
	}
	if len(files) == 1 && files[0] == "--version" {
		return version(inv)
	}
	p := use(more.More)
	if isLess {
		p = use(less.Less)
	}
	if len(files) > 0 {
		return eachFile(ctx, inv, p, bzip2Pass, files, true, func(string) bool { return true })
	}
	if inv.IsTerminal(0) {
		res, _ := printf(inv, "usage: %s files...\n", inv.ShortName())
		return res
	}
	return result(ctx, page(ctx, inv, p, bzip2Pass))
}

// xzmore runs xzmore of XZ Utils.
func xzmore(ctx context.Context, inv *applet.Invocation) applet.Result {
	files := inv.Args[1:]
	if len(files) > 0 {
		switch files[0] {
		case "--help":
			return moreHelp(inv)
		case "--version":
			return version(inv)
		}
	}
	p := pager(inv, false)
	if len(files) > 0 {
		return eachFile(ctx, inv, p, xzPass, files, inv.IsTerminal(1), func(name string) bool { return readable(inv, name) })
	}
	if inv.IsTerminal(0) {
		moreHelp(inv)
		return applet.Exit(1)
	}
	return result(ctx, page(ctx, inv, p, xzPass.with("-")))
}
