package main

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestFix(t *testing.T) {
	tests := []struct {
		name, src, want string
		err             error
	}{
		{"x.go", "//go:build unix\n\npackage x\n", "//go:build unix && !wasip2\n\npackage x\n", nil},
		{"x.go", "//go:build !unix\n\npackage x\n", "//go:build !unix || wasip2\n\npackage x\n", nil},
		{"x.go", "//go:build linux\n\npackage x\n", "//go:build linux && !wasip2\n\npackage x\n", nil},
		{"x.go", "//go:build wasip1\n\npackage x\n", "//go:build wasip1 || wasip2\n\npackage x\n", nil},
		{"x.go", "//go:build !wasip1 && !js\n\npackage x\n", "//go:build !wasip1 && !js && !wasip2\n\npackage x\n", nil},
		{"x.go", "//go:build unix || windows\n\npackage x\n", "//go:build (unix || windows) && !wasip2\n\npackage x\n", nil},
		{"x.go", "//go:build !unix && (!windows || tinygo)\n\npackage x\n", "//go:build (!unix && (!windows || tinygo)) || wasip2\n\npackage x\n", nil},
		// A line that gives wasip2 the right files does not change.
		{"x.go", "//go:build unix && !tinygo\n\npackage x\n", "", nil},
		{"x.go", "//go:build windows\n\npackage x\n", "", nil},
		{"x.go", "//go:build wasip1 || js || wasip2\n\npackage x\n", "", nil},
		{"x.go", "package x\n", "", nil},
		{"x_test.go", "//go:build !tinygo\n\npackage x\n", "", nil},
		// A file named for linux gains a line, or a term in its line.
		{"x_linux.go", "// Package x.\npackage x\n", "//go:build !wasip2\n\n// Package x.\npackage x\n", nil},
		{"x_linux.go", "//go:build tinygo\n\npackage x\n", "//go:build tinygo && !wasip2\n\npackage x\n", nil},
		{"x_linux.go", "//go:build !tinygo\n\npackage x\n", "", nil},
		{"x_arm.go", "package x\n", "//go:build !wasip2\n\npackage x\n", nil},
		// A file named for another system stays out of wasip2.
		{"x_darwin.go", "package x\n", "", nil},
		{"x_js.go", "package x\n", "", nil},
		// Only a new name lets a file for wasip1 or wasm into wasip2.
		{"x_wasip1.go", "package x\n", "", errRename},
		{"x_wasm.go", "//go:build wasip1 || js\n\npackage x\n", "", errRename},
		{"x_wasm.go", "//go:build js\n\npackage x\n", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name+" "+tt.src, func(t *testing.T) {
			out, line, err := fix(tt.name, []byte(tt.src))
			switch {
			case !errors.Is(err, tt.err):
				t.Fatalf("fix = %v, want %v", err, tt.err)
			case err != nil:
				return
			case tt.want == "" && line != "":
				t.Fatalf("fix changed the file to %q", out)
			case tt.want != "" && string(out) != tt.want:
				t.Fatalf("fix = %q, want %q", out, tt.want)
			}
			// A second run changes nothing.
			if again, line, err := fix(tt.name, out); err != nil || line != "" {
				t.Errorf("a second fix = %q, %v, want no change", again, err)
			}
		})
	}
}

// TestRepository fails when a file of hail needs a new build line for
// wasip2. Run go run ./internal/cmd/wasip2tags to fix it.
func TestRepository(t *testing.T) {
	changes, err := scan(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Error(err)
	}
	for _, c := range changes {
		t.Errorf("%s needs %s. Run go run ./internal/cmd/wasip2tags", c.path, c.line)
	}
}
