//go:build unix

package compat

import (
	"os"
	"strings"
	"sync"
	"testing"
)

// TestHarnessAgainstBash runs every case that has a golden answer under the
// bash that HAIL_COMPAT_BASH names, and fails on any difference. That bash is
// the one that wrote the golden files, so a difference is a fault of the
// harness, or a golden file that is out of date. CONTRIBUTING.md says how to
// build the bash. Without the variable, the test skips.
func TestHarnessAgainstBash(t *testing.T) {
	bash := os.Getenv("HAIL_COMPAT_BASH")
	if bash == "" {
		t.Skip("set HAIL_COMPAT_BASH to the pinned bash to check the harness")
	}
	entries, err := LoadSuite(casesDir, goldenDir)
	if err != nil {
		t.Fatal(err)
	}
	sh := Shell{Path: bash}
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ran := 0
	for i := range entries {
		e := &entries[i]
		if e.Skipped != "" || !strings.HasPrefix(e.File, "compat/") {
			continue
		}
		ran++
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			got, err := sh.Run(e.Set, e.Case, e.Dir)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				t.Errorf("%s: %s: %v", e.File, e.Case.Name, err)
				return
			}
			for _, d := range Compare(e.Case, e.Want, got) {
				t.Errorf("%s: %s: %s", e.File, e.Case.Name, d)
			}
		}()
	}
	wg.Wait()
	t.Logf("ran %d cases under %s", ran, bash)
}
