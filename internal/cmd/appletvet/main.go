// Command appletvet checks that the applets keep the rules of D49 and D56
// (W81). It finds the calls that an applet never makes, such as os.Exit,
// os.Getenv and syscall.Setuid, and it refuses unsafe, go:linkname, a
// write to a variable of a package after init, an init function with side
// effects, a go statement outside applet.Go, and an import that is not on
// the allowed list. Each message names its rule and the decision that the
// rule comes from. exceptions.go holds every use that the rules allow.
//
// Usage:
//
//	go run ./internal/cmd/appletvet [-tags list] [packages]
//
// With no packages, appletvet checks ./applet/..., ./applets/... and ./cmd/.... It
// checks the files that the GOOS and the GOARCH of the environment build.
// It exits with status 1 when it finds a problem, and with status 2 when
// it cannot load the packages.
//
// appletvet is a tool, and not part of hail (AGENTS.md rule 13).
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/checker"
	"golang.org/x/tools/go/packages"
)

func main() {
	tags := flag.String("tags", "", "a comma-separated list of build tags")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "usage: appletvet [-tags list] [packages]")
		flag.PrintDefaults()
	}
	flag.Parse()
	n, err := run(*tags, flag.Args())
	if err != nil {
		fmt.Fprintln(os.Stderr, "appletvet:", err)
		os.Exit(2)
	}
	if n != 0 {
		fmt.Fprintf(os.Stderr, "appletvet: %d problems\n", n)
		os.Exit(1)
	}
}

// run checks the packages that patterns name, with the build tags tags.
// It prints each problem, and returns their count.
func run(tags string, patterns []string) (int, error) {
	if len(patterns) == 0 {
		patterns = []string{"./applet/...", "./applets/...", "./cmd/..."}
	}
	cfg := &packages.Config{Mode: packages.LoadAllSyntax}
	if tags != "" {
		cfg.BuildFlags = []string{"-tags", tags}
	}
	pkgs, err := packages.Load(cfg, patterns...)
	if err != nil {
		return 0, err
	}
	if packages.PrintErrors(pkgs) > 0 {
		return 0, fmt.Errorf("cannot load the packages")
	}
	graph, err := checker.Analyze([]*analysis.Analyzer{Analyzer}, pkgs, nil)
	if err != nil {
		return 0, err
	}
	wd, _ := os.Getwd()
	var lines []string
	for _, act := range graph.Roots {
		if act.Err != nil {
			return 0, fmt.Errorf("%s: %w", act.Package.PkgPath, act.Err)
		}
		for _, d := range act.Diagnostics {
			pos := act.Package.Fset.Position(d.Pos)
			if rel, err := filepath.Rel(wd, pos.Filename); err == nil {
				pos.Filename = rel
			}
			lines = append(lines, fmt.Sprintf("%s: %s", pos, d.Message))
		}
	}
	sort.Strings(lines)
	for _, line := range lines {
		fmt.Println(line)
	}
	return len(lines), nil
}
