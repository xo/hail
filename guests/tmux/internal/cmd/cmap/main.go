// Command cmap says where the port has the behavior of each part of the C code
// of tmux (D100). A part is a function, a table, a type or a macro.
//
//	git -C guests/tmux/upstream/tmux fetch
//	go run ./guests/tmux/internal/cmd/cmap
//	go run ./guests/tmux/internal/cmd/cmap -write
//
// Without -write, the program lists the parts that differ between the table
// guests/tmux/docs/upstream/parts.tsv and the commit of -to, with the Go files to look at.
// With -write, it writes the table for the commit that the port matches. It
// keeps the Go files that the table names for a part.
//
// guests/tmux/docs/upstream/files.tsv names the Go files of each C file. A person writes
// it. The table names them for a part only when they are fewer.
//
// A difference shows a change that nobody looked at. No difference does not
// show that the port is right. Run the program in the root of the repository.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	to := flag.String("to", "origin/master", "the upstream `commit` to compare the table with")
	write := flag.Bool("write", false, "write the table for the commit that the port matches")
	flag.Parse()
	// The tables and the checkout are below the folder of the port.
	err := os.Chdir(filepath.Join("guests", "tmux"))
	if err == nil {
		err = run(*to, *write)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "cmap:", err)
		os.Exit(1)
	}
}

func run(to string, write bool) error {
	m, err := load(".")
	if err != nil {
		return err
	}
	if !write {
		now, err := m.partsAt(to)
		if err != nil {
			return err
		}
		list := m.compare(now)
		for _, d := range list {
			fmt.Printf("%-8s %s: %s\n         %s\n", d.kind, d.path, d.name, strings.Join(d.port, " "))
		}
		fmt.Printf("%d parts of %d differ\n", len(list), len(now))
		return nil
	}
	now, err := m.partsAt(m.matched)
	if err != nil {
		return err
	}
	find, err := newFinder(".", m.files)
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("path\tname\thash\tport\n")
	for _, p := range now {
		port := ""
		if old, ok := m.parts[key{p.path, p.name}]; ok {
			port = old.port
		} else {
			port = find.port(p)
		}
		b.WriteString(p.path + "\t" + p.name + "\t" + p.hash + "\t" + port + "\n")
	}
	if err := os.WriteFile(filepath.Join(dir, "parts.tsv"), []byte(b.String()), 0o644); err != nil { //nolint:gosec // a document
		return fmt.Errorf("writing the table: %w", err)
	}
	fmt.Printf("wrote %d parts\n", len(now))
	return nil
}
