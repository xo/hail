// Package moretest runs the cases of the applets of moreutils in memory. Only
// tests import it.
package moretest

import (
	"context"
	"io"
	"io/fs"
	"path"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/cat"
	"github.com/xo/hail/applets/head"
	"github.com/xo/hail/applets/rm"
	"github.com/xo/hail/applets/seq"
	"github.com/xo/hail/applets/tr"
	"github.com/xo/hail/applets/truefalse"
	"github.com/xo/hail/applets/yes"
	"github.com/xo/hail/interp"
	"github.com/xo/hail/vfs"
)

// Runner runs a program of the files of a case. sh and a file that starts
// with "#!/bin/sh" run in the shell of hail, and a name that Extra or the
// applets below have runs as that applet. Any other name is not found.
type Runner struct {
	Extra applettest.Programs
}

// programs are the applets that a script can use.
var programs = applettest.Programs{
	"cat": cat.Cat, "head": head.Head, "rm": rm.Rm, "seq": seq.Seq, "tr": tr.Tr,
	"true": truefalse.True, "false": truefalse.False, "yes": yes.Yes,
	"killed": &applet.Command{Name: "killed", Run: func(context.Context, *applet.Invocation) applet.Result {
		return applet.Killed(syscall.SIGTERM)
	}},
	// wait ends with its context, as a program that a signal ends.
	"wait": &applet.Command{Name: "wait", Run: func(ctx context.Context, _ *applet.Invocation) applet.Result {
		<-ctx.Done()
		return applet.Killed(syscall.SIGKILL)
	}},
}

// Run runs the program argv[0].
func (r Runner) Run(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	name := argv[0]
	if name == "sh" || name == "/bin/sh" {
		args := argv[1:]
		if len(args) > 0 && args[0] == "-c" {
			args = args[1:]
		}
		if len(args) > 0 && args[0] == "--" {
			args = args[1:]
		}
		if len(args) == 0 {
			return applet.Result{}, &fs.PathError{Op: "exec", Path: name, Err: syscall.EINVAL}
		}
		return r.shell(inv, "sh", args[0], args[1:]), nil
	}
	if strings.Contains(name, "/") {
		text, err := script(inv, name)
		if err != nil {
			return applet.Result{}, &fs.PathError{Op: "exec", Path: name, Err: err}
		}
		return r.shell(inv, name, text, argv[1:]), nil
	}
	if cmd := r.find(name); cmd != nil {
		return applettest.Programs{name: cmd}.Run(ctx, inv, argv)
	}
	return applet.Result{}, &fs.PathError{Op: "exec", Path: name, Err: syscall.ENOENT}
}

// find returns the applet of the name name, or nil.
func (r Runner) find(name string) *applet.Command {
	if cmd := r.Extra[name]; cmd != nil {
		return cmd
	}
	return programs[name]
}

// script returns the text of the script name.
func script(inv *applet.Invocation, name string) (string, error) {
	fsys, rel, err := inv.Resolve(name)
	if err != nil {
		return "", err
	}
	fi, err := fs.Stat(fsys, rel)
	switch {
	case err != nil:
		return "", syscall.ENOENT
	case fi.IsDir(), fi.Mode()&0o111 == 0:
		return "", syscall.EACCES
	}
	buf, err := fs.ReadFile(fsys, rel)
	return string(buf), err
}

// shell runs the script text with the arguments args in the shell of hail.
func (r Runner) shell(inv *applet.Invocation, name, text string, args []string) applet.Result {
	sh := interp.New(interp.Config{
		Name: path.Base(name), Args: args, Env: inv.Env, Dir: inv.Dir,
		Stdin: inv.Stdin, Stdout: inv.Stdout, Stderr: inv.Stderr,
		Namespace: inv.FS, Umask: inv.Umask, AsHail: true,
		Applets: r.find,
	})
	return applet.Exit(sh.RunString(text))
}

// Tree returns an invocation in the folder /w of a new file system in memory
// that holds files, with the folder tmp for temporary files.
func Tree(t *testing.T, files ...applettest.File) *applet.Invocation {
	t.Helper()
	mem := vfs.NewMem()
	if err := vfs.Mkdir(mem, "w", 0o755); err != nil {
		t.Fatal(err)
	}
	files = append([]applettest.File{{Path: "tmp", Dir: true}}, files...)
	if err := applettest.MakeTree(mem, "w", files, 0o022); err != nil {
		t.Fatal(err)
	}
	return &applet.Invocation{FS: mem, Dir: "/w", Umask: 0o022, Env: applet.Environ{"TMPDIR=/w/tmp"}, Runner: Runner{}}
}

// Names returns the files of inv as text: each name with "/" for a folder,
// "->" and the target for a link, and "=" and the data for a file.
func Names(t *testing.T, inv *applet.Invocation) string {
	t.Helper()
	fsys, rel, err := inv.Resolve("/w")
	if err != nil {
		t.Fatal(err)
	}
	files, err := applettest.ReadTree(fsys, rel, true)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range files {
		switch {
		case f.Path == "tmp":
		case f.Dir:
			names = append(names, f.Path+"/")
		case f.Link != "":
			names = append(names, f.Path+"->"+f.Link)
		default:
			names = append(names, f.Path+"="+f.Data)
		}
	}
	return strings.Join(names, " ")
}

// Run runs the applet cmd with the arguments args and the files of inv, and
// returns its result and what it wrote.
func Run(ctx context.Context, cmd *applet.Command, inv *applet.Invocation, args ...string) (res applet.Result, stdout, stderr string) {
	var out, errOut strings.Builder
	inv.Args, inv.Applet = append([]string{cmd.Name}, args...), cmd.Name
	if inv.Stdin == nil {
		inv.Stdin = strings.NewReader("")
	}
	inv.Stdout, inv.Stderr = io.Writer(&out), io.Writer(&errOut)
	res = cmd.Run(ctx, inv)
	return res, out.String(), errOut.String()
}
