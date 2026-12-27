//go:build !tinygo && !js && !wasip1

package git

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/xo/ox"
)

// forEachModule is submodule foreach. It runs the command of the command
// line in each submodule, and never one that a file of the repository holds.
func (g *git) forEachModule(args []string, quiet bool) error {
	recursive := false
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "--recursive":
			recursive = true
		case "-q", "--quiet":
			quiet = true
		default:
			return usagef("submodule foreach has no option '%s'", args[0])
		}
		args = args[1:]
	}
	if len(args) == 0 {
		return usagef("submodule foreach needs a command")
	}
	r, err := g.openTree()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	return g.runInModules(r, args, "", recursive, quiet, 0)
}

// runInModules runs argv in each submodule of r. before is the path of r
// from the first repository.
func (g *git) runInModules(r *repo, argv []string, before string, recursive, quiet bool, depth int) error {
	list, err := g.modules(r, nil)
	if err != nil {
		return err
	}
	if len(list) > 0 && depth >= maxNesting {
		return fatalf("submodules are nested more than %d deep", maxNesting)
	}
	if len(list) > 0 && g.inv.Runner == nil {
		return fatalf("this build of hail starts no program")
	}
	if len(argv) == 1 {
		// path is a variable of the shell only, as in Git. In the environment,
		// Windows would take it for PATH.
		argv = []string{"sh", "-c", "path=$sm_path; " + argv[0]}
	}
	for _, m := range list {
		if err := g.ctx.Err(); err != nil {
			return err
		}
		sub, err := g.openModule(r, m)
		if err != nil {
			return err
		}
		if sub == nil {
			continue
		}
		shown := r.relative(before + m.path)
		if !quiet {
			fmt.Fprintf(g.out, "Entering '%s'\n", shown)
		}
		if err := g.out.Flush(); err != nil {
			return err
		}
		child := *g.inv
		child.Dir = sub.top
		child.Env = slices.DeleteFunc(slices.Clone(g.inv.Env), func(v string) bool {
			name, _, _ := strings.Cut(v, "=")
			return name == "GIT_DIR" || name == "GIT_WORK_TREE" || name == "PWD"
		})
		child.Env = append(child.Env, "PWD="+sub.top, "name="+m.Config().Name, "sm_path="+m.path, "displaypath="+shown, "sha1="+m.want.String(), "toplevel="+hostTop(r.top))
		res, err := g.inv.Runner.Run(g.ctx, &child, argv)
		if err != nil {
			return fatalf("cannot run '%s': %s", argv[0], errText(err))
		}
		if res.Status != 0 {
			return fatalf("run_command returned non-zero status for %s\n.", shown)
		}
		if recursive {
			if err := g.runInModules(sub, argv, before+m.path+"/", true, quiet, depth+1); err != nil {
				return err
			}
		}
		_ = sub.Close()
	}
	return nil
}

// syncModules is submodule sync. It writes the URLs of .gitmodules into the
// settings.
func (g *git) syncModules(r *repo, args []string, before string, recursive, quiet bool, depth int) error {
	list, err := g.modules(r, args)
	if err != nil {
		return err
	}
	if len(list) > 0 && depth >= maxNesting {
		return fatalf("submodules are nested more than %d deep", maxNesting)
	}
	cfg, err := r.Config()
	if err != nil {
		return err
	}
	for _, m := range list {
		name := m.Config().Name
		if cfg.Submodules[name] == nil {
			continue
		}
		if !quiet {
			fmt.Fprintf(g.out, "Synchronizing submodule url for '%s'\n", r.relative(before+m.path))
		}
		file, err := r.moduleFile()
		if err != nil {
			return err
		}
		// go-git gives the URL of the settings, which is the old one
		for _, s := range file {
			if s.name() == inSection("submodule", name, "url").full {
				m.Config().URL = s.value
			}
		}
		url, err := g.moduleURL(r, m)
		if err != nil {
			return err
		}
		if err := g.changeConfig(r, setTo(inSection("submodule", name, "url"), url)); err != nil {
			return err
		}
		sub, err := g.openModule(r, m)
		if err != nil {
			return err
		}
		if sub == nil {
			continue
		}
		if err := g.changeConfig(sub, setTo(inSection("remote", "origin", "url"), url)); err != nil {
			return err
		}
		if recursive {
			if err := g.syncModules(sub, nil, before+m.path+"/", true, quiet, depth+1); err != nil {
				return err
			}
		}
		_ = sub.Close()
	}
	return nil
}

// sparseCheckout is the command sparse-checkout. The action checkout of
// GitHub always turns it off, which is what the applet has.
func (g *git) sparseCheckout(args []string) error {
	ops, after, _, err := g.options("sparse-checkout", "say that every file is checked out", "disable|list", args, ox.Flags())
	if err != nil {
		return err
	}
	ops = append(ops, after...)
	if len(ops) == 0 {
		return usagef("sparse-checkout needs a command")
	}
	r, err := g.openTree()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	sparse := g.isTrue(r, "core.sparsecheckout", false)
	switch {
	case ops[0] == "disable" && !sparse:
		return nil
	case ops[0] == "list" && !sparse:
		return fatalf("this worktree is not sparse")
	}
	return fatalf("git of hail always checks out every file, and has no 'git sparse-checkout %s' here", ops[0])
}

// moduleFile returns the settings of .gitmodules.
func (r *repo) moduleFile() ([]setting, error) {
	f, err := r.work.Open(".gitmodules")
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(f, maxConfig))
	if err := errors.Join(err, f.Close()); err != nil {
		return nil, err
	}
	return parseSettings(".gitmodules", b)
}

// moduleURL returns the URL of the submodule m of r. One that starts with ./
// or ../ goes from the URL of the remote of r.
func (g *git) moduleURL(r *repo, m module) (string, error) {
	url := m.Config().URL
	if !strings.HasPrefix(url, "./") && !strings.HasPrefix(url, "../") {
		return url, nil
	}
	cfg, err := r.Config()
	if err != nil {
		return "", err
	}
	name, _ := r.follows(cfg)
	if names := sortedKeys(cfg.Remotes); name == "" && len(names) == 1 {
		name = names[0]
	}
	if name == "" {
		name = "origin"
	}
	base := hostTop(r.top)
	if rc := cfg.Remotes[name]; rc != nil && len(rc.URLs) > 0 {
		base = rc.URLs[0]
	}
	base = strings.TrimSuffix(base, "/")
	sep := "/"
	for {
		if rest, ok := strings.CutPrefix(url, "./"); ok {
			url = rest
			continue
		}
		rest, ok := strings.CutPrefix(url, "../")
		if !ok {
			break
		}
		url = rest
		i := strings.LastIndexByte(base, '/')
		if i < 0 {
			if i, sep = strings.LastIndexByte(base, ':'), ":"; i < 0 {
				return "", fatalf("cannot strip one component off url '%s'", base)
			}
		}
		base = base[:i]
	}
	return strings.TrimSuffix(base+sep+url, "/"), nil
}
