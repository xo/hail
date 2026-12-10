package nano

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"runtime"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/env"
)

// section is the name of the section of hail nano in config.yaml.
const section = "nano"

// maxConfig is the most bytes of config.yaml that the editor reads.
const maxConfig = 1 << 20

// configKeys holds the keys of the section nano, and whether each takes
// true or false. Each key gives the flag of the same name.
var configKeys = []struct {
	key  string
	bool bool
}{
	{"tabsize", false},
	{"tabstospaces", true},
	{"finalnewline", true},
	{"nohelp", true},
	{"constantshow", true},
}

// The messages about config.yaml never quote its values. The editor can
// run with more rights than the user who chose the file, under sudo -E.

// configArgs reads the section nano of config.yaml, and returns its keys as
// flags, to come before the command line (D58). A key that is true gives
// its flag, and a key that is false gives none. It finds config.yaml as
// the shell finds it, from the environment of inv, and reads it through
// inv.FS. A file that does not exist, or that has no section nano, gives
// no flag. It reports a file that it cannot read or decode, and a key with
// a value that is not valid, and goes on without them, as the shell does.
// It ignores a key that it does not know, as the shell does.
func configArgs(inv *applet.Invocation) []string {
	name, err := env.PathFrom(getenv(inv))
	if err != nil {
		return nil
	}
	data, err := readConfig(inv, name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		inv.Error(err)
		return nil
	}
	keys, err := env.Section(data, section)
	if err != nil {
		inv.Errorf("reading %s: %s", name, err)
		return nil
	}
	var args []string
	for _, k := range configKeys {
		v, ok := keys[k.key]
		if !ok || v == nil {
			continue
		}
		if k.bool {
			b, ok := v.(bool)
			if !ok {
				inv.Errorf("%s: %s.%s: the value is not true or false", name, section, k.key)
				continue
			}
			// false is the default of each flag.
			if b {
				args = append(args, "--"+k.key)
			}
			continue
		}
		s := fmt.Sprint(v)
		if n, err := strconv.Atoi(s); err != nil || n < 1 || n > 256 {
			inv.Errorf("%s: %s.%s: the tab size is not a number from 1 to 256", name, section, k.key)
			continue
		}
		args = append(args, "--"+k.key+"="+s)
	}
	return args
}

// readConfig reads the file name, up to maxConfig bytes.
func readConfig(inv *applet.Invocation, name string) ([]byte, error) {
	f, err := inv.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxConfig+1))
	switch {
	case err != nil:
		return nil, &fs.PathError{Op: "read", Path: name, Err: err}
	case len(data) > maxConfig:
		return nil, &fs.PathError{Op: "read", Path: name, Err: errors.New("the file is larger than 1 MB")}
	}
	return data, nil
}

// getenv returns a function that reads a variable of the environment of
// inv. On Windows the case of a name does not matter, as on the system.
func getenv(inv *applet.Invocation) func(string) string {
	return func(name string) string {
		if v, ok := inv.Env.Lookup(name); ok {
			return v
		}
		if runtime.GOOS != "windows" {
			return ""
		}
		for i := len(inv.Env) - 1; i >= 0; i-- {
			if k, v, ok := strings.Cut(inv.Env[i], "="); ok && strings.EqualFold(k, name) {
				return v
			}
		}
		return ""
	}
}
