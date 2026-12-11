package app

import (
	"context"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// TestOptions checks that WithApplets adds a guest that wins over an
// applet of the build, and that WithFiles gives the files of the page.
func TestOptions(t *testing.T) {
	lookup, has, mem := lookupApplet, hasApplets, files
	t.Cleanup(func() { lookupApplet, hasApplets, files = lookup, has, mem })
	builtin := &applet.Command{Name: "cat"}
	lookupApplet = func(name string) *applet.Command {
		if name == "cat" {
			return builtin
		}
		return nil
	}
	hasApplets = func() bool { return false }
	run := func(context.Context, *applet.Invocation) applet.Result { return applet.Exit(0) }
	guest := &applet.Command{Name: "hail-test-guest", Run: run}
	cat := &applet.Command{Name: "cat", Run: run}
	ns := vfs.NewMem()
	apply([]Option{WithApplets(guest, cat), WithFiles(ns)})
	if got := lookupApplet("hail-test-guest"); got != guest {
		t.Errorf("lookup of the guest = %v", got)
	}
	if got := lookupApplet("cat"); got != cat {
		t.Errorf("lookup of cat = %v, want the command of WithApplets", got)
	}
	if !hasApplets() {
		t.Error("a build with a guest holds no applet")
	}
	if info := applet.Known("hail-test-guest"); !info.Process || info.Job != applet.JobAlways {
		t.Errorf("Known of the guest = %+v, want a job that runs as a process", info)
	}
	if info := applet.Known("cat"); info.Process {
		t.Errorf("Known of cat = %+v, want the applet of the project", info)
	}
	if files != vfs.Namespace(ns) {
		t.Error("WithFiles did not give the files of the page")
	}
}
