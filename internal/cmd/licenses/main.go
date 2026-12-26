// Command licenses writes the file LICENSE of a release. It holds the license
// of hail, and then the licenses and notices of the code that the binary links.
// It is not part of hail.
//
// Run it from the root of the repository. It writes to the standard output:
//
//	go run ./internal/cmd/licenses > LICENSE.release
//
// licenses asks Go for the packages of hail on each system of a release. It
// takes the files with a name such as LICENSE, COPYING, NOTICE or PATENTS from
// the folder of each package and from the folders above it, up to the root of
// the module. So it also finds the notice of code that hail or a module copied.
// A text that several packages share comes once.
//
// The licenses of Go and TinyGo are in no module. --extra adds such a file
// under a name:
//
//	go run ./internal/cmd/licenses --extra "go=$(go env GOROOT)/LICENSE"
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/xo/ox"
	"github.com/xo/ox/otx"
)

func main() {
	ox.Run(
		ox.Usage("licenses", "writes the license of hail and the licenses of the code that it links"),
		ox.Flags().
			Slice("extra", "one more license, as NAME=FILE"),
		ox.Exec(run),
	)
}

// targets are the systems of a release. A package for one system of BSD, or
// for one architecture, brings no module of its own.
var targets = []string{
	"linux/amd64", "linux/arm64", "darwin/arm64", "windows/amd64", "freebsd/amd64", "netbsd/amd64", "openbsd/amd64",
	"js/wasm", "wasip1/wasm",
}

// run writes the licenses to the standard output.
func run(ctx context.Context) error {
	folders, err := listFolders(ctx, targets)
	if err != nil {
		return err
	}
	files, err := collect(folders)
	if err != nil {
		return err
	}
	for _, extra := range otx.Slice[string](ctx, "extra") {
		name, path, ok := strings.Cut(extra, "=")
		if !ok {
			return fmt.Errorf("--extra %s: %w", extra, errExtra)
		}
		files = append(files, file{name: name, path: path})
	}
	var buf bytes.Buffer
	if err := write(&buf, "LICENSE", files); err != nil {
		return err
	}
	if _, err := os.Stdout.Write(buf.Bytes()); err != nil {
		return fmt.Errorf("writing the licenses: %w", err)
	}
	return nil
}

// folder is the folder of a package that hail links.
type folder struct {
	// module is the path of the module, and root is its folder.
	module, root string
	// dir is the folder of the package.
	dir string
}

// listFolders returns the folders of the packages that hail links on the
// systems, without those of the standard library.
func listFolders(ctx context.Context, systems []string) ([]folder, error) {
	var folders []folder
	for _, system := range systems {
		goos, goarch, _ := strings.Cut(system, "/")
		cmd := exec.CommandContext(ctx, "go", "list", "-deps", "-f",
			"{{with .Module}}{{.Path}}\t{{.Dir}}\t{{$.Dir}}{{end}}", ".")
		cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0")
		cmd.Stderr = os.Stderr
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("listing the packages for %s: %w", system, err)
		}
		for line := range strings.Lines(string(out)) {
			fields := strings.Split(strings.TrimSpace(line), "\t")
			if len(fields) == 3 {
				folders = append(folders, folder{module: fields[0], root: fields[1], dir: fields[2]})
			}
		}
	}
	slices.SortFunc(folders, func(a, b folder) int {
		return strings.Compare(a.module+"\t"+a.dir, b.module+"\t"+b.dir)
	})
	return slices.Compact(folders), nil
}

// file is a file with a license.
type file struct {
	// name is the path that the reader sees.
	name string
	// path is where the file is.
	path string
}

var (
	// errNoLicense is the error for a module or a file that holds no license.
	errNoLicense = errors.New("no license")
	// errExtra is the error for a value of --extra without a name.
	errExtra = errors.New("want NAME=FILE")
)

// collect returns the files with a license of the folders. Each module must
// have one, because hail cannot hold code without a license.
func collect(folders []folder) ([]file, error) {
	var files []file
	count := make(map[string]int)
	for _, f := range folders {
		found, err := f.files()
		if err != nil {
			return nil, err
		}
		files = append(files, found...)
		count[f.module] += len(found)
	}
	for _, f := range folders {
		if count[f.module] == 0 {
			return nil, fmt.Errorf("%s: %w", f.module, errNoLicense)
		}
	}
	return files, nil
}

// notice matches the name of a file with a license or a notice.
var notice = regexp.MustCompile(`(?i)^(un)?(licen[cs]es?|copying|copyright|notice|patents)([.-].*)?$`)

// files returns the files with a license in the folder of the package and in
// the folders above it, up to the root of the module.
func (f folder) files() ([]file, error) {
	var files []file
	for dir := f.dir; ; dir = filepath.Dir(dir) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, fmt.Errorf("reading the folder of a package: %w", err)
		}
		for _, e := range entries {
			if !notice.MatchString(e.Name()) || strings.HasSuffix(e.Name(), ".go") {
				continue
			}
			// A folder such as licenses holds the files.
			err := filepath.WalkDir(filepath.Join(dir, e.Name()), func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				rel, err := filepath.Rel(f.root, path)
				if err != nil {
					return fmt.Errorf("naming %s: %w", path, err)
				}
				files = append(files, file{name: f.module + "/" + filepath.ToSlash(rel), path: path})
				return nil
			})
			if err != nil {
				return nil, fmt.Errorf("finding the licenses of %s: %w", f.module, err)
			}
		}
		if dir == f.root || dir == filepath.Dir(dir) {
			return files, nil
		}
	}
}

// write writes the file own, which is the license of hail, and then the text of
// each other file. A text that several files share comes once, after their
// names.
func write(w io.Writer, own string, files []file) error {
	first, err := os.ReadFile(own)
	if err != nil {
		return fmt.Errorf("reading the license of hail: %w", err)
	}
	names := make(map[string][]string)
	var texts []string
	for _, f := range files {
		b, err := os.ReadFile(f.path)
		if err != nil {
			return fmt.Errorf("reading a license: %w", err)
		}
		text := string(bytes.TrimSpace(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))))
		if text == string(bytes.TrimSpace(first)) {
			continue
		}
		if text == "" {
			return fmt.Errorf("%s: %w", f.name, errNoLicense)
		}
		if _, ok := names[text]; !ok {
			texts = append(texts, text)
		}
		if !slices.Contains(names[text], f.name) {
			names[text] = append(names[text], f.name)
		}
	}
	line := strings.Repeat("=", 78)
	fmt.Fprintf(w, "%s\n\n%s\n\nhail holds code of other projects. Their licenses and notices follow.\n",
		bytes.TrimSpace(first), line)
	for _, text := range texts {
		fmt.Fprintf(w, "\n%s\n\n%s\n\n%s\n", line, strings.Join(names[text], "\n"), text)
	}
	return nil
}
