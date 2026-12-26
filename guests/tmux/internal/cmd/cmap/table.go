package main

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// dir is the folder of the tables.
var dir = filepath.Join("docs", "upstream")

type key struct{ path, name string }

// row is what the table has for a part.
type row struct{ hash, port string }

// table is what the documents say.
type table struct {
	checkout string
	matched  string // the commit that the port matches
	files    map[string][]string
	parts    map[key]row
	order    []key
}

// load reads the tables of the repository in root. The table of the parts can
// be missing.
func load(root string) (*table, error) {
	t := &table{files: make(map[string][]string), parts: make(map[key]row)}
	rows, err := readTSV(filepath.Join(root, dir, "upstreams.tsv"), 8)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r[0] == "tmux" {
			t.checkout, t.matched = filepath.Join(root, r[2]), r[7]
			if t.matched == "" {
				t.matched = r[6]
			}
		}
	}
	if rows, err = readTSV(filepath.Join(root, dir, "files.tsv"), 2); err != nil {
		return nil, err
	}
	for _, r := range rows {
		t.files[r[0]] = strings.Fields(r[1])
	}
	rows, err = readTSV(filepath.Join(root, dir, "parts.tsv"), 4)
	if errors.Is(err, fs.ErrNotExist) {
		return t, nil
	}
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		k := key{r[0], r[1]}
		t.parts[k] = row{hash: r[2], port: r[3]}
		t.order = append(t.order, k)
	}
	return t, nil
}

// readTSV reads the rows after the header of a file of tab-separated values
// with n columns.
func readTSV(name string, n int) ([][]string, error) {
	b, err := os.ReadFile(name)
	if err != nil {
		return nil, fmt.Errorf("reading a table: %w", err)
	}
	var rows [][]string
	for i, line := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")[1:] {
		cols := strings.Split(line, "\t")
		if len(cols) != n {
			return nil, fmt.Errorf("%s:%d: expected %d columns, got: %d", name, i+2, n, len(cols))
		}
		rows = append(rows, cols)
	}
	return rows, nil
}

// partsAt returns the parts of a commit of upstream, in the order of their
// files. It reads the files of files.tsv, and those that are new.
func (t *table) partsAt(commit string) ([]part, error) {
	c := exec.Command("git", "-C", t.checkout, "archive", "--format=tar", commit)
	var errs bytes.Buffer
	c.Stderr = &errs
	b, err := c.Output()
	if err != nil {
		return nil, fmt.Errorf("reading commit %s of upstream: %w: %s", commit, err, strings.TrimSpace(errs.String()))
	}
	rules, err := readTSV(filepath.Join(filepath.Dir(filepath.Dir(t.checkout)), dir, "paths.tsv"), 4)
	if err != nil {
		return nil, err
	}
	var parts []part
	for r := tar.NewReader(bytes.NewReader(b)); ; {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("reading commit %s of upstream: %w", commit, err)
		}
		if h.Typeflag != tar.TypeReg || !isCode(h.Name, rules) {
			continue
		}
		src, err := io.ReadAll(r)
		if err != nil {
			return nil, fmt.Errorf("reading %s of upstream: %w", h.Name, err)
		}
		list, err := split(h.Name, string(src))
		if err != nil {
			return nil, err
		}
		parts = append(parts, list...)
	}
	slices.SortStableFunc(parts, func(a, b part) int { return strings.Compare(a.path, b.path) })
	return parts, nil
}

// isCode reports whether a file is C code that belongs in the port.
func isCode(name string, rules [][]string) bool {
	switch path.Ext(name) {
	case ".c", ".h", ".y":
	default:
		return false
	}
	for _, r := range rules {
		// As in the ledger, a star does not match a slash, and a pattern
		// without a slash is for the root.
		if ok, err := path.Match(r[0], name); err == nil && ok {
			return r[1] == "port"
		}
	}
	return false
}

// difference is a part that the table does not have as it is upstream.
type difference struct {
	kind       string
	path, name string
	port       []string
}

// compare returns what differs between the table and the parts of a commit.
func (t *table) compare(now []part) []difference {
	var list []difference
	seen := make(map[key]bool, len(now))
	for _, p := range now {
		k := key{p.path, p.name}
		seen[k] = true
		switch old, ok := t.parts[k]; {
		case !ok:
			list = append(list, difference{"new", p.path, p.name, t.portOf(k)})
		case old.hash != p.hash:
			list = append(list, difference{"changed", p.path, p.name, t.portOf(k)})
		}
	}
	for _, k := range t.order {
		if !seen[k] {
			list = append(list, difference{"gone", k.path, k.name, t.portOf(k)})
		}
	}
	return list
}

// portOf returns the Go files of a part, or those of its C file.
func (t *table) portOf(k key) []string {
	if p := t.parts[k].port; p != "" {
		return strings.Fields(p)
	}
	return t.files[k.path]
}
