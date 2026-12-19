// Package sponge is the applet sponge, which follows sponge of moreutils
// (D47, D51). It reads the whole standard input, and then writes it to a
// file, so that a pipeline can read and write the same file.
package sponge

import (
	"context"
	"fmt"
	"io"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Sponge is the applet sponge.
var Sponge = &applet.Command{Name: "sponge", Run: run}

// usage is the line that -h prints, as sponge prints it.
const usage = "sponge [-a] <file>: soak up all input from stdin and write it to <file>\n"

// run runs sponge.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	// sponge reads its flags with getopt(3) and the string "ha". It warns
	// of any other flag and goes on. --help and --version are the texts
	// of hail (D53).
	if len(inv.Args) == 2 && (inv.Args[1] == "--help" || inv.Args[1] == "--version") {
		_, res, _ := inv.Parse(applet.Spec{
			Usage:    "read the whole standard input, and then write it to a file",
			Operands: "[FILE]",
			Flags: ox.Flags().
				Bool("a", "add to the file, and keep what it holds", ox.Short("a"), ox.ShortOnly()).
				Bool("h", "show a line of usage and exit", ox.Short("h"), ox.ShortOnly()),
		})
		return res
	}
	appendTo := false
	var names []string
	args := inv.Args[1:]
	_, posix := inv.Env.Lookup("POSIXLY_CORRECT")
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			names = append(names, args[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' {
			if posix {
				names = append(names, args[i:]...)
				break
			}
			names = append(names, a)
			continue
		}
		for _, c := range []byte(a[1:]) {
			switch c {
			case 'a':
				appendTo = true
			case 'h':
				if _, err := io.WriteString(inv.Stdout, usage); err != nil {
					return inv.WriteError(err)
				}
				return applet.Exit(0)
			default:
				fmt.Fprintf(inv.Stderr, "%s: invalid option -- '%c'\n", inv.Name(), c)
			}
		}
	}
	data, err := readAll(ctx, inv.Stdin)
	if err != nil {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		fmt.Fprintf(inv.Stderr, "read: %s\n", applet.ErrorText(err))
		return applet.Exit(1)
	}
	// sponge writes to the first file and leaves out the others.
	if len(names) == 0 {
		if _, err := inv.Stdout.Write(data); err != nil {
			return inv.WriteError(err)
		}
		return applet.Exit(0)
	}
	flag := vfs.O_WRONLY | vfs.O_CREATE | vfs.O_TRUNC
	if appendTo {
		flag = vfs.O_WRONLY | vfs.O_CREATE | vfs.O_APPEND
	}
	f, err := inv.OpenFile(names[0], flag, 0o666)
	if err != nil {
		fmt.Fprintf(inv.Stderr, "error opening output file: %s\n", applet.ErrorText(err))
		return applet.Exit(1)
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr == nil {
		werr = cerr
	}
	if werr != nil {
		fmt.Fprintf(inv.Stderr, "error writing buffer to output file: %s\n", applet.ErrorText(werr))
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// readAll reads r to its end, and stops when ctx ends.
func readAll(ctx context.Context, r io.Reader) ([]byte, error) {
	var data []byte
	buf := make([]byte, 64*1024)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, err := r.Read(buf)
		data = append(data, buf[:n]...)
		if err == io.EOF {
			return data, nil
		}
		if err != nil {
			return nil, err
		}
	}
}
