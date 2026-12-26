package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// finder looks for the Go file of a part among the files of its C file.
type finder struct {
	files map[string][]string
	names map[string]map[string]bool // the functions of each Go file, in lower case
	words map[string]map[string]bool // the C names in the comments of each Go file
}

var cName = regexp.MustCompile(`\b[a-z][a-z0-9]*(?:_[a-z0-9]+)+\b`)

func newFinder(root string, files map[string][]string) (*finder, error) {
	f := &finder{files: make(map[string][]string), names: make(map[string]map[string]bool), words: make(map[string]map[string]bool)}
	for c, list := range files {
		for _, name := range list {
			if !strings.HasSuffix(name, "/") {
				f.files[c] = append(f.files[c], name)
				continue
			}
			found, err := filepath.Glob(filepath.Join(root, name, "*.go"))
			if err != nil {
				return nil, fmt.Errorf("reading %s: %w", name, err)
			}
			for _, g := range found {
				if !strings.HasSuffix(g, "_test.go") {
					f.files[c] = append(f.files[c], name+filepath.Base(g))
				}
			}
		}
		for _, name := range f.files[c] {
			if err := f.read(root, name); err != nil {
				return nil, err
			}
		}
	}
	return f, nil
}

func (f *finder) read(root, name string) error {
	if name == "-" || f.names[name] != nil {
		return nil
	}
	src, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		return fmt.Errorf("reading a file of the port: %w", err)
	}
	file, err := parser.ParseFile(gotoken.NewFileSet(), name, src, parser.ParseComments)
	if err != nil {
		return fmt.Errorf("reading a file of the port: %w", err)
	}
	f.names[name], f.words[name] = make(map[string]bool), make(map[string]bool)
	for _, d := range file.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok {
			f.names[name][strings.ToLower(fn.Name.Name)] = true
		}
	}
	for _, g := range file.Comments {
		for _, w := range cName.FindAllString(g.Text(), -1) {
			f.words[name][w] = true
		}
	}
	return nil
}

// port returns the one file that has a C function, or nothing when that is not
// clear. A comment that names the C function decides, and then a Go function
// whose name is the end of the C name.
func (f *finder) port(p part) string {
	c, ok := strings.CutSuffix(p.name, "()")
	list := f.files[p.path]
	if !ok || len(list) < 2 {
		return ""
	}
	if g := only(list, func(g string) bool { return f.words[g][c] }); g != "" {
		return g
	}
	words := strings.Split(c, "_")
	for i := range words {
		end := strings.Join(words[i:], "")
		// The end of a name with one word, such as free, says too little.
		if i > 0 && len(words)-i < 2 {
			break
		}
		if g := only(list, func(g string) bool { return f.names[g][end] }); g != "" {
			return g
		}
	}
	return ""
}

// only returns the one file for which ok is true.
func only(list []string, ok func(string) bool) string {
	i := slices.IndexFunc(list, ok)
	if i < 0 || slices.ContainsFunc(list[i+1:], ok) {
		return ""
	}
	return list[i]
}
