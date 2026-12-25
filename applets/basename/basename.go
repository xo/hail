// Package basename holds the applets basename and dirname, which follow
// basename and dirname of GNU coreutils (D47, D51). Both take the flags
// before the first operand only, as the GNU programs do.
package basename

import (
	"bufio"
	"context"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/ox"
)

// Basename is the applet basename.
var Basename = &applet.Command{Name: "basename", Run: runBasename}

// Dirname is the applet dirname.
var Dirname = &applet.Command{Name: "dirname", Run: runDirname}

// runBasename runs basename.
func runBasename(ctx context.Context, inv *applet.Invocation) applet.Result {
	var multiple, zero, suffixSet bool
	var suffix string
	names, res, ok := inv.Parse(applet.Spec{
		Usage:         "print each NAME without its leading directories, and without SUFFIX",
		Operands:      "NAME [SUFFIX]",
		StopAtOperand: true,
		Flags: ox.Flags().
			Bool("multiple", "take every operand as a NAME", ox.Short("a"), ox.Bind(&multiple)).
			String("suffix", "remove SUFFIX from the end of each NAME, and imply -a", ox.Short("s"), ox.Spec("SUFFIX"), ox.BindSet(&suffix, &suffixSet)).
			Bool("zero", "end each line with NUL, not a newline", ox.Short("z"), ox.Bind(&zero)),
	})
	if !ok {
		return res
	}
	if suffixSet {
		multiple = true
	}
	switch {
	case len(names) == 0:
		return inv.Usage(1, "missing operand")
	case !multiple && len(names) > 2:
		return inv.Usage(1, "extra operand %s", inv.Quote(names[2]))
	case !multiple && len(names) == 2:
		suffix, names = names[1], names[:1]
	}
	out := bufio.NewWriter(inv.Stdout)
	end := byte('\n')
	if zero {
		end = 0
	}
	q := quotestyle.Output(inv, zero)
	for _, name := range names {
		if ctx.Err() != nil {
			break
		}
		_, _ = out.WriteString(q.Name(Base(name, suffix)))
		_ = out.WriteByte(end)
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// Base returns the last element of the path name, as basename prints it:
// without the slashes at its end, and without suffix when suffix is a
// proper end of the element. A name of slashes only gives "/", and an empty
// name gives "".
func Base(name, suffix string) string {
	trimmed := strings.TrimRight(name, "/")
	if trimmed == "" {
		if name == "" {
			return ""
		}
		return "/"
	}
	base := trimmed[strings.LastIndexByte(trimmed, '/')+1:]
	if suffix != "" && len(suffix) < len(base) {
		base = strings.TrimSuffix(base, suffix)
	}
	return base
}

// runDirname runs dirname.
func runDirname(ctx context.Context, inv *applet.Invocation) applet.Result {
	var zero bool
	names, res, ok := inv.Parse(applet.Spec{
		Usage:    "print each NAME without its last element",
		Operands: "NAME...",
		Flags: ox.Flags().
			Bool("zero", "end each line with NUL, not a newline", ox.Short("z"), ox.Bind(&zero)),
	})
	if !ok {
		return res
	}
	if len(names) == 0 {
		return inv.Usage(1, "missing operand")
	}
	out := bufio.NewWriter(inv.Stdout)
	end := byte('\n')
	if zero {
		end = 0
	}
	q := quotestyle.Output(inv, zero)
	for _, name := range names {
		if ctx.Err() != nil {
			break
		}
		_, _ = out.WriteString(q.Name(Dir(name)))
		_ = out.WriteByte(end)
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// Dir returns the path name without its last element, as dirname prints
// it. A name without a slash gives ".", and a name under the root gives
// "/".
func Dir(name string) string {
	end := len(name)
	// Drop the slashes at the end, and then the last element.
	for end > 0 && name[end-1] == '/' {
		end--
	}
	for end > 0 && name[end-1] != '/' {
		end--
	}
	if end == 0 {
		if strings.HasPrefix(name, "/") {
			return "/"
		}
		return "."
	}
	// Drop the slashes between the directory and the last element.
	for end > 1 && name[end-1] == '/' {
		end--
	}
	return name[:end]
}
