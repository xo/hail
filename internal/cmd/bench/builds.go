//go:build unix

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// hailBuild is one build of hail that --sizes and --suite measure.
type hailBuild struct {
	// name names the build in the tables, such as "Go, applets".
	name string
	// compiler is "Go" or "TinyGo".
	compiler string
	// applets is set for a build with every applet.
	applets bool
	// packer is "" for the build as the compiler wrote it, or the flag of
	// upx that packed the build without symbols: "--best" or "--lzma".
	packer string
	// path is the absolute path of the program.
	path string
	// stripped is the path of a copy without symbols, for a build that is
	// not packed.
	stripped string
	// links is a folder with a link to path for each applet, for a build
	// with applets. A shell with that folder first on PATH runs the
	// applets in its own process (D48).
	links string
}

// short returns the name of the build in the column of a wide table.
func (b hailBuild) short() string {
	s := b.compiler
	if b.applets {
		s += "+a"
	}
	switch b.packer {
	case "--best":
		s += " upx"
	case "--lzma":
		s += " lzma"
	}
	return s
}

// hailVariants are the four builds of hail before upx: Go and TinyGo,
// each without applets and with them. TinyGo builds the applets with the
// tag noasm (W121), as appletgolden does.
var hailVariants = []struct {
	file, compiler string
	applets        bool
}{
	{"hail-go", "Go", false},
	{"hail-go-applets", "Go", true},
	{"hail-tinygo", "TinyGo", false},
	{"hail-tinygo-applets", "TinyGo", true},
}

// packers are the flags of upx that pack a build.
var packers = []string{"--best", "--lzma"}

// buildHail builds hail from the repository into the folder dir: each of
// hailVariants, a copy of each without symbols, and, with upx, a copy of
// each copy without symbols packed by each of packers. It skips TinyGo
// when tinygo is not set. With reuse, it keeps a file that is there
// already. It also makes a folder of links for each build with applets.
// TinyGo builds run one at a time, as a build of hail with every applet
// can take several GB.
func buildHail(dir string, tinygo, upx, reuse bool) ([]hailBuild, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("making %s: %w", dir, err)
	}
	names, err := appletNames()
	if err != nil {
		return nil, err
	}
	var builds []hailBuild
	for _, v := range hailVariants {
		if v.compiler == "TinyGo" && !tinygo {
			continue
		}
		path := filepath.Join(dir, v.file)
		if !exists(path) || !reuse {
			fmt.Fprintf(os.Stderr, "building %s\n", v.file)
			if err := compileHail(v.compiler, v.applets, path); err != nil {
				return nil, err
			}
		}
		stripped := path + ".strip"
		if !exists(stripped) || !reuse {
			if err := strip(path, stripped); err != nil {
				return nil, err
			}
		}
		name := v.compiler
		if v.applets {
			name += ", applets"
		}
		b := hailBuild{name: name, compiler: v.compiler, applets: v.applets, path: path, stripped: stripped}
		builds = append(builds, b)
		if !upx {
			continue
		}
		for _, p := range packers {
			packed := path + ".upx" + p[1:]
			if !exists(packed) || !reuse {
				fmt.Fprintf(os.Stderr, "packing %s with upx %s\n", v.file, p)
				if err := pack(p, stripped, packed); err != nil {
					return nil, err
				}
			}
			pb := b
			pb.name, pb.packer, pb.path, pb.stripped = name+", upx "+p, p, packed, ""
			builds = append(builds, pb)
		}
	}
	for i, b := range builds {
		if !b.applets {
			continue
		}
		links := b.path + ".links"
		if err := makeLinks(links, b.path, names); err != nil {
			return nil, err
		}
		builds[i].links = links
	}
	return builds, nil
}

// compileHail builds hail with the compiler, "Go" or "TinyGo", into out,
// with cgo off (rule 2), and with the tag no_applets when applets is not
// set.
func compileHail(compiler string, applets bool, out string) error {
	var args []string
	switch compiler {
	case "Go":
		args = []string{"go", "build"}
		if !applets {
			args = append(args, "-tags", "no_applets")
		}
	case "TinyGo":
		args = []string{"tinygo", "build", "-stack-size=8MB"}
		if applets {
			args = append(args, "-tags", "noasm")
		} else {
			args = append(args, "-tags", "no_applets")
		}
	default:
		return fmt.Errorf("building hail: unknown compiler %q", compiler)
	}
	return command(append(args, "-o", out, ".")...)
}

// strip writes a copy of the program in to out without its symbols, with
// strip of binutils. A file that strip does not take, such as a script, is
// copied as it is.
func strip(in, out string) error {
	if err := command("strip", "-o", out, in); err == nil {
		return nil
	}
	return command("cp", in, out)
}

// pack writes a copy of the program in to out, packed by upx with the flag
// flag.
func pack(flag, in, out string) error {
	_ = os.Remove(out)
	return command("upx", "-q", flag, "-o", out, in)
}

// command runs a program with cgo off and returns its output in the error
// when it fails.
func command(args ...string) error {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("running %s: %w\n%s", strings.Join(args, " "), err, out)
	}
	return nil
}

// makeLinks makes the folder dir again with a symbolic link to target for
// each name.
func makeLinks(dir, target string, names []string) error {
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("removing %s: %w", dir, err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("making %s: %w", dir, err)
	}
	for _, name := range names {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			return fmt.Errorf("linking %s: %w", name, err)
		}
	}
	return nil
}

// appletNames returns the name of each standalone binary of applets/cmd,
// and [, which are the names of the applets (D54).
func appletNames() ([]string, error) {
	entries, err := os.ReadDir(filepath.Join("applets", "cmd"))
	if err != nil {
		return nil, fmt.Errorf("reading applets/cmd from the root of the repository: %w", err)
	}
	names := []string{"["}
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	return names, nil
}

// buildStandalone puts the standalone binary of each applet, built with
// compiler ("go" or "tinygo"), in the folder dir, through appletgolden
// -build. With reuse, a folder that holds files already is kept.
func buildStandalone(compiler, dir string, reuse bool) error {
	if reuse {
		if entries, err := os.ReadDir(dir); err == nil && len(entries) > 1 {
			return nil
		}
	}
	fmt.Fprintf(os.Stderr, "building the standalone applets with %s\n", compiler)
	err := command("go", "run", "./internal/cmd/appletgolden", "-build", compiler, "-dir", dir, "-jobs", "2")
	if err != nil {
		return fmt.Errorf("building the standalone applets: %w", err)
	}
	return nil
}

// exists reports whether a file is at path.
func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
