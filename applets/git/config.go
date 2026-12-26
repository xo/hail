//go:build !tinygo && !js && !wasip1

package git

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"runtime"
	"strconv"
	"strings"

	"github.com/go-git/gcfg/v2"
	"github.com/xo/ox"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// maxConfig is the most bytes of a file of the configuration.
const maxConfig = 8 << 20

// setting is one line of the configuration.
type setting struct {
	section, sub, key, value string
	// blank is true for a key with no value, which means true.
	blank bool
}

// name returns the name of the setting, as config --list prints it.
func (s *setting) name() string {
	n := strings.ToLower(s.section) + "."
	if s.sub != "" {
		n += s.sub + "."
	}
	return n + strings.ToLower(s.key)
}

// fold returns the name of a setting with the parts that have no case in
// lower case: the section and the key, but not the subsection.
func fold(name string) (string, error) {
	i, j := strings.IndexByte(name, '.'), strings.LastIndexByte(name, '.')
	if i <= 0 || j == len(name)-1 {
		return "", errorf("key does not contain a section: %s", name)
	}
	return strings.ToLower(name[:i]) + name[i:j] + strings.ToLower(name[j:]), nil
}

// parseParam reads the argument of -c.
func parseParam(arg string) (setting, error) {
	name, value, ok := strings.Cut(arg, "=")
	return newSetting(name, value, !ok)
}

func newSetting(name, value string, blank bool) (setting, error) {
	n, err := fold(name)
	if err != nil {
		return setting{}, err
	}
	i, j := strings.IndexByte(n, '.'), strings.LastIndexByte(n, '.')
	s := setting{section: n[:i], key: n[j+1:], value: value, blank: blank}
	if i < j {
		s.sub = n[i+1 : j]
	}
	return s, nil
}

// readSettings returns the settings of the file p. A file that does not
// exist has none.
func (g *git) readSettings(p string) ([]setting, error) {
	f, err := g.inv.Open(p)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
		return nil, nil
	}
	if err != nil {
		return nil, fatalf("cannot read '%s': %s", p, applet.ErrorText(err))
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxConfig+1))
	switch {
	case err != nil:
		return nil, fatalf("cannot read '%s': %s", p, applet.ErrorText(err))
	case len(b) > maxConfig:
		return nil, fatalf("the file '%s' is too large", p)
	}
	var list []setting
	err = gcfg.ReadWithCallback(bytes.NewReader(b), func(section, sub, key, value string, blank bool) error {
		if key != "" {
			list = append(list, setting{section, sub, key, value, blank})
		}
		return nil
	})
	if err != nil {
		return nil, fatalf("bad config file '%s': %s", p, err)
	}
	return list, nil
}

// loadSettings reads the configuration of the system and of the user, and
// then adds the settings of the environment and of -c. The files are the
// ones that Git reads. An include in them is not followed.
func (g *git) loadSettings() error {
	env := g.inv.Env
	var files []string
	if off, _ := parseBool(env.Get("GIT_CONFIG_NOSYSTEM")); !off {
		files = g.systemFiles()
	}
	files = append(files, g.userFiles()...)
	var err error
	if g.settings, err = g.readAll(files); err != nil {
		return err
	}
	if v := env.Get("GIT_CONFIG_COUNT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 10000 {
			return fatalf("bad number in GIT_CONFIG_COUNT: %s", v)
		}
		for i := range n {
			key, ok := env.Lookup("GIT_CONFIG_KEY_" + strconv.Itoa(i))
			value, ok2 := env.Lookup("GIT_CONFIG_VALUE_" + strconv.Itoa(i))
			if !ok || !ok2 {
				return fatalf("GIT_CONFIG_KEY_%d or GIT_CONFIG_VALUE_%d is not set", i, i)
			}
			s, err := newSetting(key, value, false)
			if err != nil {
				return err
			}
			g.settings = append(g.settings, s)
		}
	}
	return nil
}

// readAll returns the settings of the files, in their order.
func (g *git) readAll(files []string) ([]setting, error) {
	var all []setting
	for _, p := range files {
		if p == "" {
			continue
		}
		list, err := g.readSettings(p)
		if err != nil {
			return nil, err
		}
		all = append(all, list...)
	}
	return all, nil
}

// systemFiles returns the files of the configuration of the system.
func (g *git) systemFiles() []string {
	if p, ok := g.inv.Env.Lookup("GIT_CONFIG_SYSTEM"); ok {
		return []string{p}
	}
	return []string{g.gitForWindows(), "/etc/gitconfig"}
}

// gitForWindows returns the file of the system of Git for Windows, or "". Its
// installer writes core.autocrlf there, so without the file each text of a
// clone of Git for Windows looks changed. The folder comes from PATH: Git
// for Windows is where a folder on PATH, such as cmd or mingw64/bin, has
// cmd/git.exe beside it or above it.
func (g *git) gitForWindows() string {
	if runtime.GOOS != "windows" {
		return ""
	}
	for dir := range strings.SplitSeq(vfs.HostMSYS().ShellList(g.inv.Env.Get("PATH")), ":") {
		if !vfs.IsAbs(dir) {
			continue
		}
		for range 2 {
			dir = path.Dir(dir)
			if g.exists(dir+"/cmd/git.exe") && g.exists(dir+"/etc/gitconfig") {
				return dir + "/etc/gitconfig"
			}
		}
	}
	return ""
}

// autoCRLF returns the setting core.autocrlf that holds for r in the form
// that go-git knows, or "".
func (g *git) autoCRLF(r *repo) string {
	v, ok := g.lookup(r, "core.autocrlf")
	if !ok || strings.EqualFold(v, "input") {
		return strings.ToLower(v)
	}
	b, err := parseBool(v)
	if err != nil {
		return ""
	}
	return strconv.FormatBool(b)
}

// userFiles returns the files of the configuration of the user.
func (g *git) userFiles() []string {
	env := g.inv.Env
	if p, ok := env.Lookup("GIT_CONFIG_GLOBAL"); ok {
		return []string{p}
	}
	var files []string
	home := env.Get("HOME")
	if x := env.Get("XDG_CONFIG_HOME"); x != "" {
		files = append(files, x+"/git/config")
	} else if home != "" {
		files = append(files, home+"/.config/git/config")
	}
	if home != "" {
		files = append(files, home+"/.gitconfig")
	}
	return files
}

// all returns every setting that holds for the repository r, which can be
// nil. A later one wins.
func (g *git) all(r *repo) []setting {
	list := append([]setting(nil), g.settings...)
	if r != nil {
		// the settings of the environment and of -c come after the ones of
		// the repository, and the order only matters for one key
		n := len(g.settings) - g.envCount()
		list = append(append(append([]setting(nil), g.settings[:n]...), r.settings...), g.settings[n:]...)
	}
	return append(list, g.params...)
}

// envCount returns the number of settings that GIT_CONFIG_COUNT gave.
func (g *git) envCount() int {
	n, _ := strconv.Atoi(g.inv.Env.Get("GIT_CONFIG_COUNT"))
	return min(max(n, 0), len(g.settings))
}

// lookup returns the last value of the setting name.
func (g *git) lookup(r *repo, name string) (value string, ok bool) {
	for _, s := range g.all(r) {
		if s.name() == name {
			value, ok = s.value, true
			if s.blank {
				value = "true"
			}
		}
	}
	return value, ok
}

// isTrue reports whether the setting name is true, or def when it is not
// there or has no sense.
func (g *git) isTrue(r *repo, name string, def bool) bool {
	v, ok := g.lookup(r, name)
	if !ok {
		return def
	}
	b, err := parseBool(v)
	if err != nil {
		return def
	}
	return b
}

// parseBool reads a value of the type bool as Git does.
func parseBool(v string) (bool, error) {
	switch strings.ToLower(v) {
	case "true", "yes", "on":
		return true, nil
	case "false", "no", "off", "":
		return false, nil
	}
	n, err := strconv.Atoi(v)
	return n != 0, err
}

// config is the command config. It only reads.
func (g *git) config(args []string) error {
	var get, getAll, list, local, global, system, asBool, asInt, nul, names, origin bool
	var typ, def string
	var hasDef bool
	ops, after, _, err := g.options("config", "print the configuration", "[NAME]", args, ox.Flags().
		Bool("get", "print the last value of NAME", ox.Bind(&get)).
		Bool("get-all", "print every value of NAME", ox.Bind(&getAll)).
		Bool("list", "print every setting", ox.Bind(&list), ox.Short("l")).
		Bool("local", "read only the file of the repository", ox.Bind(&local)).
		Bool("global", "read only the files of the user", ox.Bind(&global)).
		Bool("system", "read only the file of the system", ox.Bind(&system)).
		Bool("bool", "print true or false", ox.Bind(&asBool)).
		Bool("int", "print a number", ox.Bind(&asInt)).
		String("type", "print the value as TYPE: bool, int or path", ox.Spec("TYPE"), ox.Bind(&typ)).
		String("default", "print VALUE when NAME is not set", ox.Spec("VALUE"), ox.BindSet(&def, &hasDef)).
		Bool("null", "end each value with a NUL", ox.Bind(&nul), ox.Short("z")).
		Bool("name-only", "with --list, print only the names", ox.Bind(&names)).
		Bool("show-origin", "not supported", ox.Bind(&origin)))
	if err != nil {
		return err
	}
	ops = append(ops, after...)
	if !get && !getAll && !list && len(ops) > 0 {
		// the form of newer releases of Git, as in "config get NAME"
		switch {
		case ops[0] == "get":
			ops, get = ops[1:], true
		case ops[0] == "list":
			ops, list = ops[1:], true
		case len(ops) == 1 && strings.Contains(ops[0], "."):
			get = true
		}
	}
	switch {
	case origin:
		return usagef("git config of hail has no --show-origin")
	case list && len(ops) == 0:
	case (get || getAll) && len(ops) == 1:
	case get || getAll || list:
		return usagef("wrong number of arguments")
	default:
		return errorf("git config of hail only reads. Write the setting into the file with an editor, or give it with 'git -c NAME=VALUE'")
	}
	switch {
	case typ == "" && asBool:
		typ = "bool"
	case typ == "" && asInt:
		typ = "int"
	}
	r, err := g.open()
	if err != nil {
		if local || !errors.Is(err, errNoRepo) {
			return err
		}
		r = nil
	}
	var from []setting
	switch {
	case local:
		from = r.settings
	case global:
		if from, err = g.readAll(g.userFiles()); err != nil {
			return err
		}
	case system:
		if from, err = g.readAll(g.systemFiles()); err != nil {
			return err
		}
	default:
		from = g.all(r)
	}
	end := "\n"
	if nul {
		end = "\x00"
	}
	if list {
		for _, s := range from {
			switch {
			case names || s.blank:
				fmt.Fprintf(g.out, "%s%s", s.name(), end)
			case nul:
				fmt.Fprintf(g.out, "%s\n%s%s", s.name(), redact(s.value), end)
			default:
				fmt.Fprintf(g.out, "%s=%s%s", s.name(), redact(s.value), end)
			}
		}
		return nil
	}
	name, err := fold(ops[0])
	if err != nil {
		return err
	}
	var values []setting
	for _, s := range from {
		if s.name() == name {
			values = append(values, s)
		}
	}
	if len(values) == 0 {
		if !hasDef {
			return &stop{status: 1}
		}
		values = []setting{{value: def}}
	}
	if !getAll {
		values = values[len(values)-1:]
	}
	for _, s := range values {
		v, err := g.typed(name, s, typ)
		if err != nil {
			return err
		}
		fmt.Fprintf(g.out, "%s%s", v, end)
	}
	return nil
}

// typed returns the value of the setting s in the form of the type typ.
func (g *git) typed(name string, s setting, typ string) (string, error) {
	switch typ {
	case "":
		return s.value, nil
	case "bool":
		if s.blank {
			return "true", nil
		}
		b, err := parseBool(s.value)
		if err != nil {
			return "", fatalf("bad boolean config value '%s' for '%s'", s.value, name)
		}
		return strconv.FormatBool(b), nil
	case "int":
		v, mul := strings.ToLower(s.value), int64(1)
		for i, unit := range []string{"k", "m", "g"} {
			if n, ok := strings.CutSuffix(v, unit); ok {
				v, mul = n, int64(1)<<(10*(i+1))
				break
			}
		}
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n > (1<<62)/mul || n < -(1<<62)/mul {
			return "", fatalf("bad numeric config value '%s' for '%s'", s.value, name)
		}
		return strconv.FormatInt(n*mul, 10), nil
	case "path":
		if rest, ok := strings.CutPrefix(s.value, "~/"); ok {
			return g.inv.Env.Get("HOME") + "/" + rest, nil
		}
		return s.value, nil
	}
	return "", usagef("unrecognized --type argument, %s", typ)
}
