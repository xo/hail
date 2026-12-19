package jq

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"

	"github.com/itchyny/gojq"
	"github.com/xo/hail/applet"
)

// defaultLibPaths is the list of the folders of modules without -L.
var defaultLibPaths = []string{"~/.jq", "$ORIGIN/../lib/jq", "$ORIGIN/../lib"}

// modules loads the modules of import and include, and the modules of the
// start, through the file system of the invocation. It implements the
// interface of gojq for a loader of modules.
type modules struct {
	inv *applet.Invocation
	// paths holds the folders to search, as the command line gives them.
	paths []string
	// origin is the folder of the program, against which a relative
	// folder of paths is read.
	origin string
	// clock is the module that hides the functions of the clock of gojq.
	clock *gojq.Query
}

// errModule is the error of a module that is not found.
type errModule struct {
	name string
}

func (e *errModule) Error() string {
	// jq ends the message with a newline, so that an empty line follows
	// it.
	return "module not found: " + e.name + "\n"
}

// LoadInitModules returns the modules of the start: the module of the
// clock, and ~/.jq when it is a file, as jq loads it.
func (m *modules) LoadInitModules() ([]*gojq.Query, error) {
	qs := []*gojq.Query{m.clock}
	home, ok := m.inv.Env.Lookup("HOME")
	if !ok || home == "" {
		return qs, nil
	}
	p := path.Join(home, ".jq")
	if fi, err := m.inv.Stat(p); err != nil || !fi.Mode().IsRegular() {
		return qs, nil
	}
	q, err := m.parse(p)
	if err != nil {
		return nil, err
	}
	return append(qs, q), nil
}

// LoadModuleWithMeta loads the module name, from the folders of the search
// key of meta, or of the command line.
func (m *modules) LoadModuleWithMeta(name string, meta map[string]any) (*gojq.Query, error) {
	p, err := m.find(name, ".jq", meta)
	if err != nil {
		return nil, err
	}
	return m.parse(p)
}

// LoadJSONWithMeta loads the JSON texts of the file of data name, as an
// array.
func (m *modules) LoadJSONWithMeta(name string, meta map[string]any) (any, error) {
	p, err := m.find(name, ".json", meta)
	if err != nil {
		return nil, err
	}
	data, err := m.read(p)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(strings.NewReader(data))
	dec.UseNumber()
	vals := []any{}
	for {
		var v any
		if err := dec.Decode(&v); err != nil {
			if err == io.EOF {
				return vals, nil
			}
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		vals = append(vals, v)
	}
}

// find returns the path of the file of the module name with the extension
// ext. It looks for NAME.ext, and then for NAME/BASE.ext, in each folder.
func (m *modules) find(name, ext string, meta map[string]any) (string, error) {
	dirs := m.paths
	if search, ok := meta["search"]; ok {
		list, ok := search.([]any)
		if !ok {
			list = []any{search}
		}
		dirs = nil
		for _, s := range list {
			if s, ok := s.(string); ok {
				dirs = append(dirs, s)
			}
		}
	}
	for _, dir := range dirs {
		dir, ok := m.resolve(dir, m.origin)
		if !ok {
			continue
		}
		for _, p := range []string{path.Join(dir, name+ext), path.Join(dir, name, path.Base(name)+ext)} {
			if fi, err := m.inv.Stat(p); err == nil && !fi.IsDir() {
				return p, nil
			}
		}
	}
	return "", &errModule{name}
}

// resolve returns the folder dir of a search path, with ~ and $ORIGIN
// expanded, and a relative folder read against base.
func (m *modules) resolve(dir, base string) (string, bool) {
	switch {
	case strings.HasPrefix(dir, "~/") || dir == "~":
		home := m.inv.Env.Get("HOME")
		if home == "" {
			return "", false
		}
		return path.Join(home, strings.TrimPrefix(dir, "~")), true
	case strings.HasPrefix(dir, "$ORIGIN/"):
		// jq takes $ORIGIN from the folder of its name as it was run.
		origin := path.Dir(m.inv.Args[0])
		return m.inv.Abs(path.Join(origin, dir[len("$ORIGIN/"):])), true
	case path.IsAbs(dir):
		return dir, true
	}
	return m.inv.Abs(path.Join(base, dir)), true
}

// read returns the text of the file p.
func (m *modules) read(p string) (string, error) {
	f, err := m.inv.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// parse reads and parses the module in the file p. A relative folder of
// the search key of an import in it is read against the folder of p.
func (m *modules) parse(p string) (*gojq.Query, error) {
	text, err := m.read(p)
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			return nil, fmt.Errorf("%s: %s", p, applet.ErrorText(err))
		}
		return nil, err
	}
	q, err := gojq.Parse(text)
	if err != nil {
		return nil, &moduleError{path: p, text: text, err: err}
	}
	dir := path.Dir(p)
	for _, i := range q.Imports {
		if i.Meta == nil {
			continue
		}
		for _, kv := range i.Meta.KeyVals {
			if kv.Key != "search" && kv.KeyString != "search" || kv.Val == nil {
				continue
			}
			terms := []*gojq.ConstTerm{kv.Val}
			if kv.Val.Array != nil {
				terms = kv.Val.Array.Elems
			}
			for _, t := range terms {
				if t.Str != "" {
					t.Str, _ = m.resolve(t.Str, dir)
				}
			}
		}
	}
	return q, nil
}

// moduleError is a syntax error in the module in the file path.
type moduleError struct {
	path string
	text string
	err  error
}

func (e *moduleError) Error() string {
	return fmt.Sprintf("%s in %s", e.err, e.path)
}

func (e *moduleError) Unwrap() error {
	return e.err
}
