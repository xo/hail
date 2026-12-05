// Command wasip2tags rewrites the build lines of hail so that TinyGo builds
// hail for WASI preview 2, the target wasip2 (W31). It is not part of hail.
//
// TinyGo 0.45.0 builds wasip2 as GOOS=linux and GOARCH=arm, with the tag
// wasip2. So a file for unix or linux builds there, and a file for wasip1
// does not. hail reads wasip2 as a WASI system on wasm, as wasip1 is, and
// not as Unix, Linux or ARM.
//
// For each Go file of hail that is not a test, wasip2tags finds whether
// TinyGo builds the file for wasip2, and whether hail wants it there. When
// the two differ, it adds the tag wasip2 to the build line:
//
//	//go:build unix              becomes  //go:build unix && !wasip2
//	//go:build !unix             becomes  //go:build !unix || wasip2
//	//go:build wasip1            becomes  //go:build wasip1 || wasip2
//	//go:build !wasip1 && !js    becomes  //go:build !wasip1 && !js && !wasip2
//
// A file named for linux, such as stat_linux.go, gains the line
// "//go:build !wasip2" when it has no build line. Only the target wasip2
// sets the tag wasip2, so the new line gives every other target the same
// files as before. A line that gives wasip2 the right files does not
// change, so a second run changes nothing. A file named for wasip1 or wasm
// cannot build for wasip2 under any build line, because TinyGo reads the
// name first. wasip2tags names such a file, and a person renames it.
//
// It leaves out the tests, the tools under internal, web and test, which
// are not part of hail. Run it from the root of the repository after a
// change to a build line, or after a merge:
//
//	go run ./internal/cmd/wasip2tags
//
// With --check, it changes nothing, names each file that needs a change,
// and fails when one does. The test of this package runs the check on the
// repository.
package main

import (
	"context"
	"errors"
	"fmt"
	"go/build/constraint"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/xo/ox"
	"github.com/xo/ox/otx"
)

func main() {
	ox.Run(
		ox.Usage("wasip2tags", "rewrites the build lines of hail so that TinyGo builds it for wasip2"),
		ox.Flags().
			Bool("check", "change nothing, and fail when a file needs a change").
			String("dir", "the root of the repository", ox.Default(".")),
		ox.Exec(run),
	)
}

// run fixes the build lines of the files of hail under the root, or checks
// them with --check.
func run(ctx context.Context) error {
	check := otx.Get[bool](ctx, "check")
	changes, err := scan(otx.String(ctx, "dir"))
	for _, c := range changes {
		if check {
			fmt.Printf("%s: needs %s\n", c.path, c.line)
			continue
		}
		if err := os.WriteFile(c.path, c.src, 0o644); err != nil {
			return fmt.Errorf("writing %s: %w", c.path, err)
		}
		fmt.Printf("%s: %s\n", c.path, c.line)
	}
	switch {
	case err != nil:
		return err
	case check && len(changes) != 0:
		return fmt.Errorf("%d files need a new build line for wasip2. Run go run ./internal/cmd/wasip2tags", len(changes))
	}
	return nil
}

// change is a new build line for one file.
type change struct {
	// path is the path of the file.
	path string
	// line is the new build line.
	line string
	// src is the new text of the file.
	src []byte
}

// skipDirs are the folders at the root of the repository that hold no part
// of hail.
var skipDirs = []string{"build", "internal", "test", "web"}

// scan returns the change that each file of hail under root needs. The
// error names each file that only a new name fixes.
func scan(root string) ([]change, error) {
	var changes []change
	var errs []error
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir():
			name := d.Name()
			if path != root && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") ||
				name == "testdata" || name == "node_modules" || name == "vendor" ||
				filepath.Dir(path) == filepath.Clean(root) && slices.Contains(skipDirs, name)) {
				return filepath.SkipDir
			}
			return nil
		case !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go"):
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("reading %s: %w", path, err)
		}
		out, line, err := fix(d.Name(), src)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
		case line != "":
			changes = append(changes, change{path: path, line: line, src: out})
		}
		return nil
	})
	if err != nil {
		errs = append(errs, err)
	}
	return changes, errors.Join(errs...)
}

// targetTags are the tags that TinyGo 0.45.0 sets for -target wasip2, as
// "tinygo info -target wasip2" prints them, with those of GOOS=linux and
// GOARCH=arm. A tag go1.N is set as well. TinyGo 0.44.0 set the same tags
// but tinygo.wasi.
var targetTags = []string{
	"tinygo.wasm", "tinygo.wasi", "wasip2", "tinygo", "purego", "osusergo", "math_big_pure_go",
	"gc.precise", "scheduler.asyncify", "tinygo.unwind.asyncify", "serial.none",
	"tinygo.unicore", "linux", "unix", "arm",
}

// hailTags are the tags as hail reads them for wasip2: those of the target,
// with wasip1 and wasm in place of linux, unix and arm.
var hailTags = append(slices.DeleteFunc(slices.Clone(targetTags), func(tag string) bool {
	return tag == "linux" || tag == "unix" || tag == "arm"
}), "wasip1", "wasm")

// errRename is the error of a file that only a new name lets into wasip2.
var errRename = errors.New("its name keeps it out of wasip2, so give it a name without _wasip1 or _wasm")

// fix returns src with a build line that gives wasip2 the files that hail
// wants there, and the new line. It returns an empty line when src needs
// no change. name is the name of the file.
func fix(name string, src []byte) ([]byte, string, error) {
	lines := strings.SplitAfter(string(src), "\n")
	at := -1
	var x constraint.Expr
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "package ") {
			break
		}
		if constraint.IsPlusBuild(t) {
			return nil, "", errors.New("it has a // +build line, which this tool does not change")
		}
		if constraint.IsGoBuild(t) {
			var err error
			if x, err = constraint.Parse(t); err != nil {
				return nil, "", fmt.Errorf("parsing the build line: %w", err)
			}
			at = i
			break
		}
	}
	builds := nameMatches(name, "linux", "arm") && (x == nil || eval(x, targetTags))
	wants := nameMatches(name, "wasip1", "wasm") && (x == nil || eval(x, hailTags))
	switch {
	case builds == wants:
		return src, "", nil
	case !nameMatches(name, "linux", "arm"):
		return nil, "", errRename
	}
	// The name lets the file in, so the build line decides. The line is
	// true for wasip2 exactly when hail wants the file there, and is the
	// line of before for every other target.
	wasip2 := &constraint.TagExpr{Tag: "wasip2"}
	var y constraint.Expr
	switch {
	case x == nil:
		y = &constraint.NotExpr{X: wasip2}
	case wants:
		y = &constraint.OrExpr{X: x, Y: wasip2}
	default:
		y = &constraint.AndExpr{X: x, Y: &constraint.NotExpr{X: wasip2}}
	}
	line := "//go:build " + y.String()
	if at >= 0 {
		lines[at] = line + "\n"
	} else {
		lines = append([]string{line + "\n", "\n"}, lines...)
	}
	return []byte(strings.Join(lines, "")), line, nil
}

// eval reports whether the build line x holds when the tags are set. A tag
// go1.N is always set.
func eval(x constraint.Expr, tags []string) bool {
	return x.Eval(func(tag string) bool {
		return slices.Contains(tags, tag) || strings.HasPrefix(tag, "go1.")
	})
}

// knownOS and knownArch are the values of GOOS and GOARCH that Go reads in
// the name of a file, from go/build.
var (
	knownOS = []string{
		"aix", "android", "darwin", "dragonfly", "freebsd", "hurd", "illumos",
		"ios", "js", "linux", "nacl", "netbsd", "openbsd", "plan9", "solaris",
		"wasip1", "windows", "zos",
	}
	knownArch = []string{
		"386", "amd64", "amd64p32", "arm", "armbe", "arm64", "arm64be", "loong64",
		"mips", "mipsle", "mips64", "mips64le", "mips64p32", "mips64p32le", "ppc",
		"ppc64", "ppc64le", "riscv", "riscv64", "s390", "s390x", "sparc",
		"sparc64", "wasm",
	}
)

// nameMatches reports whether a file of this name builds for the system
// goos on the architecture goarch, as go/build reads a name such as
// x_linux.go, x_arm.go or x_linux_arm_test.go.
func nameMatches(name, goos, goarch string) bool {
	name, _, _ = strings.Cut(name, ".")
	i := strings.Index(name, "_")
	if i < 0 {
		return true
	}
	l := strings.Split(name[i:], "_")
	if n := len(l); n > 0 && l[n-1] == "test" {
		l = l[:n-1]
	}
	n := len(l)
	switch {
	case n >= 2 && slices.Contains(knownOS, l[n-2]) && slices.Contains(knownArch, l[n-1]):
		return l[n-2] == goos && l[n-1] == goarch
	case n >= 1 && slices.Contains(knownOS, l[n-1]):
		return l[n-1] == goos
	case n >= 1 && slices.Contains(knownArch, l[n-1]):
		return l[n-1] == goarch
	}
	return true
}
