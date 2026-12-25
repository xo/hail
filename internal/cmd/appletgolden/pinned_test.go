package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

func TestIsPinned(t *testing.T) {
	for _, tt := range []struct {
		line, release string
		want          bool
	}{
		{"cat (GNU coreutils) 9.13", "9.13", true},
		{"cat (GNU coreutils) 9.12", "9.13", false},
		{"cat (GNU coreutils) 9.13", "9.1", false},
		{"grep (GNU grep) 3.12-modified", "3.12", false},
		{"GNU Awk 5.4.1, API 4.1, PMA Avon 8-g1", "5.4.1", true},
		{"ip utility, iproute2-7.4.0, libbpf 1.8.0", "7.4.0", true},
		{"tree v2.3.2 (c) 1996 - 2026", "2.3.2", true},
		{"", "1.0", false},
	} {
		if got := isPinned(tt.line, applet.Info{Release: tt.release}); got != tt.want {
			t.Errorf("isPinned(%q, %q) = %t, want %t", tt.line, tt.release, got, tt.want)
		}
	}
}

// TestGoldenReleases checks that each golden file holds the answers of the
// release that the manifest pins.
func TestGoldenReleases(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	paths, err := filepath.Glob(applettest.GoldenPath(root, "*"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("golden files = %v, %v", paths, err)
	}
	for _, p := range paths {
		name := strings.TrimSuffix(filepath.Base(p), ".yaml")
		known := applet.Known(name)
		if known.Release == "" || slices.Contains(noRelease, name) {
			continue
		}
		buf, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		_, line, _ := strings.Cut(string(buf), "\nreference: ")
		line, _, _ = strings.Cut(line, "\n")
		if line = strings.Trim(line, `'"`); !isPinned(line, known) {
			t.Errorf("golden/%s.yaml is of %q, and the manifest pins %s %s", name, line, known.Program, known.Release)
		}
	}
}
