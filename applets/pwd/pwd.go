// Package pwd is the applet pwd, which follows pwd of GNU coreutils (D47,
// D51). The shell keeps its builtin pwd, which follows bash. This applet
// runs for a link to hail or as a standalone binary.
//
// GNU pwd prints the physical directory by default, and the logical one,
// $PWD, with -L or with POSIXLY_CORRECT, when $PWD names the working
// directory.
package pwd

import (
	"bufio"
	"context"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Pwd is the applet pwd.
var Pwd = &applet.Command{Name: "pwd", Run: run}

// run runs pwd.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	_, logical := inv.Env.Lookup("POSIXLY_CORRECT")
	operands, res, ok := inv.Parse(applet.Spec{
		Usage: "print the name of the working directory",
		Flags: ox.Flags().
			Hook("logical", "print $PWD when it names the working directory, with its symbolic links", func(*ox.Context) { logical = true }, ox.Short("L")).
			Hook("physical", "print the directory with each symbolic link followed", func(*ox.Context) { logical = false }, ox.Short("P")),
	})
	if !ok {
		return res
	}
	if len(operands) > 0 {
		inv.Errorf("ignoring non-option arguments")
	}
	dir := ""
	if logical {
		dir = logicalDir(inv)
	}
	if dir == "" {
		p, err := inv.PhysicalPath(".", true)
		if err != nil {
			inv.Error(err)
			return applet.Exit(1)
		}
		dir = p
	}
	out := bufio.NewWriter(inv.Stdout)
	out.WriteString(quotestyle.Output(inv, false).Name(dir))
	out.WriteByte('\n')
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// logicalDir returns $PWD when it is absolute, has no element "." or "..",
// and names the working directory. Otherwise it returns "".
func logicalDir(inv *applet.Invocation) string {
	p, ok := inv.Env.Lookup("PWD")
	if !ok || !strings.HasPrefix(p, "/") {
		return ""
	}
	for _, e := range strings.Split(p, "/") {
		if e == "." || e == ".." {
			return ""
		}
	}
	a, err1 := inv.Stat(p)
	b, err2 := inv.Stat(".")
	if err1 != nil || err2 != nil {
		return ""
	}
	ka, _, ok1 := vfs.FileID(a)
	kb, _, ok2 := vfs.FileID(b)
	if !ok1 || !ok2 {
		// Without the identity of the files, $PWD must be the directory
		// itself.
		if real, err := inv.PhysicalPath(p, true); err == nil && real == inv.Abs(".") || p == inv.Dir {
			return p
		}
		return ""
	}
	if ka != kb {
		return ""
	}
	return p
}
