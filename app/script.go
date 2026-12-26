package app

// This file follows open_shell_script of shell.c of bash 5.3: how bash
// finds and checks the script that its command line names.

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/xo/hail/interp"
	"github.com/xo/hail/vfs"
)

// openScript reads the script that the command line names, as bash opens
// it. A name with no slash that names no file is looked up in path, which
// is $PATH. It prints the error of bash on h.stderr and returns its exit
// status when the script cannot run: 127 when it does not exist, and 126
// when it is a directory, a binary file or cannot be read. Only a binary
// file comes back with its data then. name is the name of the
// shell, which errors before the script opens begin with. The errors after
// it opens begin with the name of the script.
func openScript(h *host, name, dir, path, script string) ([]byte, int) {
	file := script
	data, err := readScript(h.ns, dir, file)
	if errors.Is(err, fs.ErrNotExist) && !strings.ContainsRune(filepath.ToSlash(script), '/') {
		if p, ok := findPathFile(h.ns, dir, path, script); ok {
			file = p
			data, err = readScript(h.ns, dir, file)
		}
	}
	switch {
	case isDir(h.ns, vfs.Abs(dir, file)):
		// NetBSD reads a directory as a file, and Linux fails with EISDIR.
		fmt.Fprintf(h.stderr, "%s: %s: Is a directory\n", script, file)
		return nil, 126
	case err == nil:
	default:
		fmt.Fprintf(h.stderr, "%s: %s: %s\n", name, file, interp.ErrorText(err))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, 127
		}
		return nil, 126
	}
	if checkBinaryFile(data[:min(len(data), 80)]) {
		// The data of the file comes back with the status, so that the
		// caller can tell a binary file from a file that cannot open.
		fmt.Fprintf(h.stderr, "%s: %s: cannot execute binary file\n", script, file)
		return data, 126
	}
	return data, 0
}

// isDir reports whether p is a directory.
func isDir(ns vfs.Namespace, p string) bool {
	info, err := statPath(ns, p)
	return err == nil && info.IsDir()
}

// findPathFile returns the first regular file named name in the
// directories of path, as find_path_file of bash does.
func findPathFile(ns vfs.Namespace, dir, path, name string) (string, bool) {
	for _, d := range filepath.SplitList(path) {
		if d == "" {
			d = "."
		}
		p := filepath.Join(d, name)
		if info, err := statPath(ns, vfs.Abs(dir, p)); err == nil && info.Mode().IsRegular() {
			return p, true
		}
	}
	return "", false
}

// checkBinaryFile reports whether sample, the start of a file, is the start
// of a binary file, as check_binary_file of bash decides: an ELF header,
// or a NUL byte in the first line, or in the first two lines after "#!".
func checkBinaryFile(sample []byte) bool {
	if len(sample) >= 4 && string(sample[:4]) == "\x7fELF" {
		return true
	}
	lines := 1
	if len(sample) >= 2 && sample[0] == '#' && sample[1] == '!' {
		lines = 2
	}
	for _, c := range sample {
		if c == '\n' {
			lines--
			if lines == 0 {
				return false
			}
		}
		if c == 0 {
			return true
		}
	}
	return false
}
