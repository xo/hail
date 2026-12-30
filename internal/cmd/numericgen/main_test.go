package main

import (
	"bytes"
	"os"
	"testing"
)

// TestTable checks that the table is the one of the version of
// golang.org/x/text in go.mod.
func TestTable(t *testing.T) {
	want, err := source()
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("../../numeric/table.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Error("internal/numeric/table.go is old: run go run ./internal/cmd/numericgen")
	}
}
