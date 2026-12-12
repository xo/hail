package applet

import (
	"runtime/debug"
	"testing"
)

// TestModuleVersion checks that the version of hail comes from the module of
// hail, both when hail is the main module and when a program embeds it.
func TestModuleVersion(t *testing.T) {
	dep := func(path, version string) *debug.Module {
		return &debug.Module{Path: path, Version: version}
	}
	replaced := dep(modulePath, "v0.1.0")
	replaced.Replace = dep("example.com/fork/hail", "v0.1.1-fork")
	local := dep(modulePath, "v0.1.0")
	local.Replace = &debug.Module{Path: "../hail"}
	for _, c := range []struct {
		name string
		info debug.BuildInfo
		want string
	}{
		{"main", debug.BuildInfo{Main: *dep(modulePath, "v0.1.1")}, "v0.1.1"},
		{"main without a version", debug.BuildInfo{Main: *dep(modulePath, "")}, "(devel)"},
		{"embedded", debug.BuildInfo{
			Main: *dep("github.com/xo/usql", "v0.0.0-20261212012827-56aa371734bc+dirty"),
			Deps: []*debug.Module{dep("github.com/xo/ox", "v0.0.1"), dep(modulePath, "v0.1.1")},
		}, "v0.1.1"},
		{"embedded and replaced", debug.BuildInfo{
			Main: *dep("github.com/xo/usql", "v1.0.0"),
			Deps: []*debug.Module{replaced},
		}, "v0.1.1-fork"},
		{"embedded and replaced by a directory", debug.BuildInfo{
			Main: *dep("github.com/xo/usql", "v1.0.0"),
			Deps: []*debug.Module{local},
		}, "(devel)"},
		{"not a dependency", debug.BuildInfo{Main: *dep("github.com/xo/usql", "v1.0.0")}, "(devel)"},
	} {
		if got := moduleVersion(&c.info); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
