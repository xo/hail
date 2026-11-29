package compat

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The folders of the cases that bash answers, and of their golden files.
var (
	compatCasesDir  = filepath.Join(casesDir, "compat")
	compatGoldenDir = filepath.Join(goldenDir, "compat")
)

// TestGoldenFilesNameThePinnedBash fails when a golden file was written by
// another release of bash than the pin (D25), or when a YAML file of cases
// and its golden file disagree on the cases, as they do after a copy of new
// cases that nobody recorded. Record the files again with internal/cmd/golden.
func TestGoldenFilesNameThePinnedBash(t *testing.T) {
	t.Parallel()
	var files []string
	err := filepath.WalkDir(compatCasesDir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && filepath.Ext(path) == ".yaml" {
			files = append(files, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	// A test that reads nothing passes, so guard the count.
	if len(files) < 100 {
		t.Fatalf("found %d YAML files in %s, want more than 100", len(files), compatCasesDir)
	}
	for _, path := range files {
		rel, err := filepath.Rel(compatCasesDir, path)
		if err != nil {
			t.Fatal(err)
		}
		set, err := ReadCaseSet(path)
		if err != nil {
			t.Error(err)
			continue
		}
		golden, err := ReadGoldenSet(filepath.Join(compatGoldenDir, rel))
		if err != nil {
			t.Errorf("%s has no golden file: %v. Record it with internal/cmd/golden", rel, err)
			continue
		}
		if golden.Bash != PinnedBash {
			t.Errorf("%s was recorded by bash %s, and the pin is %s. Record it again", rel, golden.Bash, PinnedBash)
		}
		var want, got []string
		for _, c := range set.Cases {
			want = append(want, c.Name)
		}
		for _, c := range golden.Cases {
			got = append(got, c.Name)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: the golden file holds other cases than the YAML file. Record it again", rel)
		}
	}
	// A golden file with no YAML file is left over from cases that went away.
	err = filepath.WalkDir(compatGoldenDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(compatGoldenDir, path)
		if err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(compatCasesDir, rel)); err != nil {
			t.Errorf("golden file %s has no YAML file of cases. Remove it", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
