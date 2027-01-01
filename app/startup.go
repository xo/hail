package app

// This file reads the startup files of hail, by the name that it runs under
// and by its mode (D19). It follows the startup of bash in shell.c, which
// brush follows in src/entry.rs, and reads config.yaml in place of a bashrc
// under any name but bash and sh.

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/xo/hail/env"
	"github.com/xo/hail/interp"
	"github.com/xo/hail/repl"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox/otx"
	"github.com/xo/transit/styles"
)

// systemProfile is the startup file of a login shell for every user, which
// bash reads first. The tests give another, so that they never read the
// file of the host.
var systemProfile = "/etc/profile"

// shellName returns the name that decides the startup files of hail: "bash"
// or "sh" when argv0 names one of them, with any directory, a "-" before it
// for a login shell, or ".exe" after it, and "" for any other name. The
// name rbash gives "bash", because bash under that name is bash with its
// restrictions (D39).
func shellName(argv0 string) string {
	switch base := baseName(argv0); base {
	case "bash", "sh":
		return base
	case "rbash":
		return "bash"
	}
	return ""
}

// restrictedName reports whether argv0 names rbash, which starts a
// restricted shell, as RESTRICTED_SHELL_NAME of bash does (D39).
func restrictedName(argv0 string) bool {
	return baseName(argv0) == "rbash"
}

// baseName returns the base of argv0, without a "-" before it for a login
// shell or ".exe" after it.
func baseName(argv0 string) string {
	base := path.Base(filepath.ToSlash(strings.TrimPrefix(argv0, "-")))
	return strings.TrimSuffix(base, ".exe")
}

// startup holds what decides the startup files of a shell.
type startup struct {
	// h is the host of hail.
	h   *host
	ctx context.Context
	sh  *interp.Shell
	// name is $0, for the messages. shell is the result of shellName.
	name, shell        string
	login, interactive bool
	// skip is true when the shell reads no startup file, because its real
	// and effective IDs differed when it started (D56). bash reads none then,
	// even with -p.
	skip bool
	// conf is config.yaml, once it is read.
	conf *env.Config
	// style is the style that editor.style names, or nil for the default.
	style *styles.Style
}

// run reads the startup files, as D19 says. It reports whether the shell
// must end, because a startup file ran exit.
func (st *startup) run() bool {
	if st.skip {
		return false
	}
	noprofile := otx.Bool(st.ctx, "noprofile")
	norc := otx.Bool(st.ctx, "norc")
	switch st.shell {
	case "bash":
		if st.login && !noprofile {
			if st.source(systemProfile) {
				return true
			}
			for _, name := range []string{"~/.bash_profile", "~/.bash_login", "~/.profile"} {
				if st.exists(name) {
					if st.source(name) {
						return true
					}
					break
				}
			}
		}
		if st.interactive && !st.login && !norc {
			rc := "~/.bashrc"
			if v := otx.String(st.ctx, "rcfile"); v != "" {
				rc = v
			}
			if v := otx.String(st.ctx, "init-file"); v != "" {
				rc = v
			}
			return st.source(rc)
		}
		if !st.interactive {
			return st.sourceEnv("BASH_ENV")
		}
	case "sh":
		if st.login && !noprofile {
			if st.source(systemProfile) || st.source("~/.profile") {
				return true
			}
		}
		if st.interactive {
			return st.sourceEnv("ENV")
		}
	default:
		if st.interactive && !norc {
			return st.config()
		}
		if !st.interactive {
			return st.sourceEnv("BASH_ENV")
		}
	}
	return false
}

// home returns the path with a "~/" at its start turned into $HOME.
func (st *startup) home(name string) string {
	rest, ok := strings.CutPrefix(name, "~/")
	if !ok {
		return name
	}
	home, err := st.sh.Var("HOME")
	if err != nil || home == "" {
		return name
	}
	return strings.TrimSuffix(home, "/") + "/" + rest
}

// exists reports whether the file name exists.
func (st *startup) exists(name string) bool {
	_, err := statPath(st.h.ns, vfs.Abs(st.cwd(), st.home(name)))
	return err == nil
}

// cwd returns the working directory of the shell.
func (st *startup) cwd() string {
	dir, _ := st.sh.Var("PWD")
	return dir
}

// source runs the file name in the shell, if it exists, and reports whether
// the shell must end.
func (st *startup) source(name string) bool {
	return st.sh.SourceFile(st.home(name))
}

// sourceEnv runs the file that the variable name names, after its
// expansion, as bash runs $BASH_ENV and $ENV. In POSIX mode a shell that is
// not interactive reads no BASH_ENV, and a shell with the option privileged on
// reads neither, as in bash.
func (st *startup) sourceEnv(name string) bool {
	if st.option("privileged") {
		return false
	}
	v, err := st.sh.Var(name)
	if err != nil || v == "" {
		return false
	}
	if name == "BASH_ENV" && st.option("posix") {
		return false
	}
	file, err := st.sh.ExpandString(v)
	if err != nil || file == "" {
		return false
	}
	return st.sh.SourceFile(file)
}

// config reads config.yaml and applies it to the shell: the variables, the
// options, the aliases, the history and the key bindings, and then the
// scripts that it names.
// An error in the file is reported, and the shell starts without it.
func (st *startup) config() bool {
	if st.h.configDir == nil {
		return false
	}
	dir, err := st.h.configDir()
	if err != nil {
		st.warn("%v", err)
		return false
	}
	// At the first start, hail makes the directory, with a config.yaml
	// to fill in (W143). A directory that exists stays as it is.
	if err := createConfigDir(st.h.ns, dir); err != nil {
		st.warn("making the configuration directory %s: %s", dir, interp.ErrorText(err))
	}
	file := filepath.Join(dir, env.FileName)
	var fsys fs.FS
	if st.h.configInNS {
		fsys = nsFS{st.h.ns}
	}
	conf, err := env.LoadFS(fsys, file)
	if err != nil {
		st.warn("%v", err)
		return false
	}
	st.conf = conf
	for _, k := range sortedKeys(conf.Env) {
		if err := st.sh.Export(k, conf.Env[k]); err != nil {
			st.warn("%s: env: %s: %v", file, k, err)
		}
	}
	vars := []struct{ name, value string }{
		{"PS1", conf.Prompt}, {"PS2", conf.Prompt2},
		{"HISTFILE", st.home(conf.HistoryFile)}, {"HISTSIZE", conf.HistorySize},
		{"HISTFILESIZE", conf.HistoryFileSize},
		{"HISTCONTROL", strings.Join(conf.HistoryControl, ":")},
		{"HISTIGNORE", strings.Join(conf.HistoryIgnore, ":")},
	}
	for _, v := range vars {
		if v.value == "" {
			continue
		}
		if err := st.sh.Assign(v.name, v.value); err != nil {
			st.warn("%s: %s: %v", file, v.name, err)
		}
	}
	for _, o := range conf.Set {
		if err := st.sh.SetOption(o, true); err != nil {
			st.warn("%s: set: %v", file, err)
		}
	}
	for _, o := range conf.Shopt {
		if err := st.sh.Shopt(o, true); err != nil {
			st.warn("%s: shopt: %v", file, err)
		}
	}
	for _, k := range sortedKeys(conf.Aliases) {
		st.sh.SetAlias(k, conf.Aliases[k])
	}
	if conf.Vi {
		_ = st.sh.SetOption("vi", true)
	}
	if conf.Style != "" {
		// A style that cannot be read leaves the default, after a warning.
		// A relative path is relative to the directory of the file.
		style, err := repl.LoadStyle(conf.Style, func(path string) ([]byte, error) {
			return readScript(st.h.ns, dir, st.home(path))
		})
		if err != nil {
			st.warn("%s: editor.style: %v. hail uses %s", file, err, repl.DefaultStyle)
		}
		st.style = style
	}
	if len(conf.Bindings) > 0 {
		// The key bindings go over those of the inputrc file of the user
		// (D14), in the keymap of the editing mode that the lines above
		// chose.
		st.sh.ReadBindings(file+": editor.bindings", strings.Join(conf.Bindings, "\n")+"\n")
	}
	if conf.Z {
		st.sh.EnableZ()
	}
	for _, s := range conf.Source {
		s = st.home(s)
		if !vfs.IsAbs(s) {
			s = filepath.Join(dir, s)
		}
		if st.sh.SourceFile(s) {
			return true
		}
	}
	return false
}

// replConfig returns how the interactive shell reads its commands, from the
// command line, config.yaml and the shell.
func (st *startup) replConfig() repl.Config {
	cfg := repl.Config{
		Terminal: st.h.term,
		Color:    st.h.getenv("NO_COLOR") == "",
	}
	cfg.Stdin, _ = st.h.stdin.(*os.File)
	cfg.Stderr, _ = st.h.stderr.(*os.File)
	if st.conf != nil {
		cfg.Color = cfg.Color && st.conf.Color
		cfg.Style = st.style
		cfg.Styles = st.conf.Styles
	}
	// config.yaml, the command line and the startup files set the mode
	// through set -o vi.
	cfg.Vi = st.option("vi")
	if v, err := st.sh.Var("INPUTRC"); err == nil && v != "" {
		cfg.InputrcFile = v
	}
	return cfg
}

// option reports whether the option of set -o name is on.
func (st *startup) option(name string) bool {
	opts, _ := st.sh.Param("SHELLOPTS")
	return slices.Contains(strings.Split(opts, ":"), name)
}

// warn prints a message about the startup on standard error.
func (st *startup) warn(format string, args ...any) {
	fmt.Fprintf(st.h.stderr, "%s: %s\n", st.name, fmt.Sprintf(format, args...))
}

// sortedKeys returns the keys of m in order, so that the shell applies
// them in the same order each time.
func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
