package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// TestTheFilesAreCurrent fails when a file that appletgen writes differs
// from the file on the disk, or when a generated file is stale (W107).
func TestTheFilesAreCurrent(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	files, err := generate(root)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s is not what appletgen writes: run go run ./internal/cmd/appletgen", name)
		}
	}
	stale, err := staleFiles(root, files)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range stale {
		t.Errorf("%s is stale: run go run ./internal/cmd/appletgen", name)
	}
}

// TestIdent checks the names of the variables of applets.
func TestIdent(t *testing.T) {
	for name, want := range map[string]string{
		"cat":       "Cat",
		"md5sum":    "Md5sum",
		"run-parts": "RunParts",
		"mkfs.vfat": "MkfsVfat",
		"7z":        "SevenZip",
	} {
		if got := Ident(name); got != want {
			t.Errorf("Ident(%q) = %q, want %q", name, got, want)
		}
	}
	if got := Tag("run-parts"); got != "applet_run_parts" {
		t.Errorf("Tag(run-parts) = %q", got)
	}
}
