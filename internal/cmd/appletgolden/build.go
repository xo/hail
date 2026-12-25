package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// buildPrograms puts a program for each applet of names, or for every
// folder of applets/cmd when names is empty, into the folder dir. kind
// says which:
//
//   - go: the standalone binary of applets/cmd/NAME, built with Go.
//   - tinygo: the same binary built with TinyGo, -stack-size=8MB and the
//     tag noasm (W121), at most two builds at once (rule 15).
//   - hail: hail built with Go, as dir/hail, and a link
//     to it for each name.
//   - hail-tinygo: hail built with TinyGo and -tags noasm, and a
//     link to it for each name.
//   - links: a link for each name to dir/hail, which is there already,
//     such as a build of CI. A caller whose hail is a build by TinyGo
//     passes the names that it holds (D78).
//
// The folder also gets [, a link to test or to hail.
func buildPrograms(kind, dir string, names []string, jobs int) error {
	if dir == "" {
		return errors.New("-build needs -dir")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if len(names) == 0 {
		if names, err = cmdNames(strings.Contains(kind, "tinygo")); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	switch kind {
	case "go":
		pkgs := make([]string, len(names))
		for i, name := range names {
			pkgs[i] = "./applets/cmd/" + name
		}
		if err := goTool("go", append([]string{"build", "-o", dir + "/"}, pkgs...)...); err != nil {
			return err
		}
		return link(dir, "test", "[")
	case "tinygo":
		if err := tinygoBuilds(dir, names, min(max(jobs, 1), 2)); err != nil {
			return err
		}
		return link(dir, "test", "[")
	case "hail", "hail-tinygo", "links":
		out := filepath.Join(dir, "hail")
		var err error
		switch kind {
		case "hail":
			err = goTool("go", "build", "-o", out, ".")
		case "hail-tinygo":
			err = goTool("tinygo", "build", "-tags", "noasm", "-stack-size=8MB", "-o", out, ".")
		default:
			_, err = os.Stat(out)
		}
		if err != nil {
			return err
		}
		for _, name := range append(names, "[") {
			if err := link(dir, "hail", name); err != nil {
				return err
			}
		}
		return nil
	}
	return fmt.Errorf("-build %q: want go, tinygo, hail, hail-tinygo or links", kind)
}

// cmdNames returns the names of the folders of applets/cmd, which are the
// names of the standalone binaries (D54). With tinygo set, it leaves out
// those that TinyGo does not build (D78).
func cmdNames(tinygo bool) ([]string, error) {
	args := []string{"list", "-f", "{{.ImportPath}}"}
	if tinygo {
		args = append(args, "-tags", "tinygo,noasm")
	}
	out, err := exec.Command("go", append(args, "./applets/cmd/...")...).Output()
	if err != nil {
		return nil, fmt.Errorf("run appletgolden from the root of the repository: %w", err)
	}
	var names []string
	for p := range strings.FieldsSeq(string(out)) {
		names = append(names, path.Base(p))
	}
	slices.Sort(names)
	return names, nil
}

// tinygoBuilds builds the standalone binary of each name with TinyGo, jobs
// at a time. It builds every name, and returns the errors of those that
// failed.
func tinygoBuilds(dir string, names []string, jobs int) error {
	var (
		mu   sync.Mutex
		errs []error
		wg   sync.WaitGroup
	)
	ch := make(chan string)
	for range jobs {
		wg.Go(func() {
			for name := range ch {
				out := filepath.Join(dir, name)
				err := goTool("tinygo", "build", "-tags", "noasm", "-stack-size=8MB", "-o", out, "./applets/cmd/"+name)
				fmt.Fprintf(os.Stderr, "built %s with TinyGo\n", name)
				if err != nil {
					mu.Lock()
					errs = append(errs, fmt.Errorf("%s: %w", name, err))
					mu.Unlock()
				}
			}
		})
	}
	for _, name := range names {
		ch <- name
	}
	close(ch)
	wg.Wait()
	return errors.Join(errs...)
}

// goTool runs the tool name, go or tinygo, with the arguments args and
// cgo off (rule 2), and returns its output in the error when it fails.
func goTool(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, out)
	}
	return nil
}

// link makes dir/name a symbolic link to target, in place of any file of
// that name. It does nothing when dir has no target.
func link(dir, target, name string) error {
	if _, err := os.Stat(filepath.Join(dir, target)); err != nil {
		return nil
	}
	p := filepath.Join(dir, name)
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Symlink(target, p)
}
