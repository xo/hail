// Command appletgen writes the files of the applets that the manifest
// applets/manifest.yaml implies (D50, D54):
//
//   - applet/known.go, the table of every name that the project knows, with
//     the reference of each, for the version and for the fast path of D48.
//   - applets/all/<name>.go, one file for each applet that has a package,
//     which adds the applet to the registry behind its build tags.
//   - applets/all/<name>_js.go, one file for each name that the browser
//     build lists and cannot run, which adds a command that fails (W139).
//   - applets/all/<name>_tinygo.go, the same for each name that a build by
//     TinyGo lists and does not hold outside a browser (D78, D80). The file
//     holds for wasip1 too, for a name that no build for WASI holds (D89).
//   - cmd/<name>/main.go, the standalone binary of each applet that has a
//     package under applets/ or guests/ (D95).
//
// A row of the manifest has a package when the applet is written. Run it
// from the root of the repository after a change to the manifest:
//
//	go run ./internal/cmd/appletgen
//
// The test of this package fails when a file on the disk differs from what
// appletgen writes. appletgen is not part of hail (rule 13 of AGENTS.md).
package main

import (
	"bytes"
	"cmp"
	"fmt"
	"go/format"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/goccy/go-yaml"
)

func main() {
	if err := run("."); err != nil {
		fmt.Fprintf(os.Stderr, "appletgen: %v\n", err)
		os.Exit(1)
	}
}

// run writes the files under the root of the repository root, and removes
// the generated files that the manifest no longer implies.
func run(root string) error {
	files, err := generate(root)
	if err != nil {
		return err
	}
	stale, err := staleFiles(root, files)
	if err != nil {
		return err
	}
	for _, name := range stale {
		if err := os.Remove(filepath.Join(root, name)); err != nil {
			return err
		}
		// a folder of cmd that is empty now goes too
		_ = os.Remove(filepath.Dir(filepath.Join(root, name)))
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, files[name]) {
			continue
		}
		if err := os.WriteFile(p, files[name], 0o644); err != nil {
			return err
		}
	}
	return nil
}

// manifest is the part of applets/manifest.yaml that appletgen reads.
type manifest struct {
	References map[string]reference `yaml:"references"`
	Applets    []row                `yaml:"applets"`
}

// reference is a program that an applet follows (D51).
type reference struct {
	Program string `yaml:"program"`
	Release string `yaml:"release"`
	// Commit pins a commit after the release, for a reference that the
	// maintainer follows past its last release, such as file (D51).
	Commit string `yaml:"commit"`
}

// row is one name of the manifest.
type row struct {
	Name      string `yaml:"name"`
	Tier      string `yaml:"tier"`
	Reference string `yaml:"reference"`
	// Package is the folder under applets/ that holds the applet, when it
	// is written. A family, such as sum for md5sum and sha1sum, shares one.
	Package string `yaml:"package"`
	// Ident is the name of the variable of the applet in Go, when it is not
	// the one that Ident makes from the name of the applet, such as SSH for ssh.
	Ident string `yaml:"ident"`
	// Job is "always" or "stdin" for an applet that an interactive shell
	// runs as a job of its own (W83).
	Job string `yaml:"job"`
	// Spec names the document that specifies an applet with no reference
	// program, such as nano (D58).
	Spec string `yaml:"spec"`
	// Browser is false for a command that the browser build cannot run,
	// such as ps (W139).
	Browser *bool `yaml:"browser"`
	// TinyGo is false for an applet that a build by TinyGo does not hold
	// outside a browser, such as curl, which needs TLS (D78, D80).
	TinyGo *bool `yaml:"tinygo"`
	// Wasip1 is false for an applet that no build for WASI holds, such as
	// dig, whose module does not build there (D89).
	Wasip1 *bool `yaml:"wasip1"`
	// Windows is true for a command that a build has by default only on
	// Windows, such as cygpath. Its own tag adds it on every system.
	Windows bool `yaml:"windows"`
	// Guest is true for a program that runs only as a copy of hail (D52),
	// such as perl, or as a standalone binary (D95). Its package is under
	// guests/, and it builds with Go only.
	Guest bool `yaml:"guest"`
	// Process is true for an applet that the shell runs only as a copy of
	// hail, such as git, whose library starts goroutines that no recover
	// covers (D124). A guest always runs so.
	Process bool `yaml:"process"`
	// Bits64 is true for a command that no target of 32 bits builds, such
	// as perl (D65).
	Bits64 bool `yaml:"bits64"`
}

// dir returns the folder that holds the package of the row r.
func (r row) dir() string {
	if r.Guest {
		return "guests"
	}
	return "applets"
}

// ident returns the name of the variable of the row r in Go.
func (r row) ident() string {
	return cmp.Or(r.Ident, Ident(r.Name))
}

// browserLacks reports whether the browser build lists the name of the row
// r and does not run it (W139).
func (r row) browserLacks() bool {
	return r.Browser != nil && !*r.Browser
}

// tinygoLacks reports whether a build by TinyGo lists the name of the row r
// and does not run it outside a browser (D78, D80). A guest builds with Go only (D52).
func (r row) tinygoLacks() bool {
	return r.Guest || r.TinyGo != nil && !*r.TinyGo
}

// wasip1Lacks reports whether a build for WASI lists the name of the row r
// and does not run it (D89).
func (r row) wasip1Lacks() bool {
	return r.Wasip1 != nil && !*r.Wasip1
}

// shells are the names that start a shell, which are never applets (D48).
var shells = []string{"bash", "hail", "rbash", "sh"}

// known reports whether the row r names an applet that the project knows:
// a name of a tier that can be an applet.
func (r row) known() bool {
	switch r.Tier {
	case "Builtin", "1", "2", "3", "Wrapper":
		return !slices.Contains(shells, r.Name)
	}
	return false
}

// readManifest reads applets/manifest.yaml under root.
func readManifest(root string) (*manifest, error) {
	buf, err := os.ReadFile(filepath.Join(root, "applets", "manifest.yaml"))
	if err != nil {
		return nil, err
	}
	var m manifest
	if err := yaml.Unmarshal(buf, &m); err != nil {
		return nil, fmt.Errorf("reading the manifest: %w", err)
	}
	return &m, nil
}

// generate returns every file that the manifest under root implies, by its
// path from root.
func generate(root string) (map[string][]byte, error) {
	m, err := readManifest(root)
	if err != nil {
		return nil, err
	}
	files := make(map[string][]byte)
	known, err := knownFile(m)
	if err != nil {
		return nil, err
	}
	files[filepath.Join("applet", "known.go")] = known
	for _, r := range m.Applets {
		if r.browserLacks() {
			if !validDir(r.Name) {
				return nil, fmt.Errorf("%s cannot be the name of a file", r.Name)
			}
			stub, err := gofmt(lackFile(r))
			if err != nil {
				return nil, err
			}
			files[filepath.Join("applets", "all", r.Name+"_js.go")] = stub
		}
		if r.tinygoLacks() {
			if !validDir(r.Name) {
				return nil, fmt.Errorf("%s cannot be the name of a file", r.Name)
			}
			stub, err := gofmt(tinygoLackFile(r))
			if err != nil {
				return nil, err
			}
			files[filepath.Join("applets", "all", r.Name+"_tinygo.go")] = stub
		}
		if r.Package == "" {
			continue
		}
		if !r.known() {
			return nil, fmt.Errorf("%s has a package and its tier %s is not an applet", r.Name, r.Tier)
		}
		if !validDir(r.Name) {
			// [ cannot be a folder of a Go import path. The binary test
			// answers as [ under that name (D54). A build of hail still
			// registers [, under the tag of its package, so that a link
			// named [ runs it (D48).
			o, ok := oddNames[r.Name]
			if !ok {
				return nil, fmt.Errorf("%s cannot be a folder, and has no entry in oddNames", r.Name)
			}
			all, err := gofmt(allFileAs(r, Tag(r.Package), o.ident))
			if err != nil {
				return nil, err
			}
			files[filepath.Join("applets", "all", o.file+".go")] = all
			continue
		}
		all, err := gofmt(allFile(r))
		if err != nil {
			return nil, err
		}
		files[filepath.Join("applets", "all", r.Name+".go")] = all
		cmd, err := gofmt(cmdFile(r))
		if err != nil {
			return nil, err
		}
		files[filepath.Join("cmd", r.Name, "main.go")] = cmd
	}
	return files, nil
}

// header starts every file that appletgen writes.
const header = "// Code generated by internal/cmd/appletgen from applets/manifest.yaml. DO NOT EDIT.\n\n"

// knownFile returns applet/known.go.
func knownFile(m *manifest) ([]byte, error) {
	var b strings.Builder
	b.WriteString(header)
	b.WriteString("package applet\n\n")
	b.WriteString("// known holds every name that the project knows as an applet, with its\n")
	b.WriteString("// reference (D48, D53). A build holds the names of the applets that it\n")
	b.WriteString("// lacks too, so that a link of such a name fails, and does not start a\n")
	b.WriteString("// shell. hail, sh, bash and rbash are never in it.\n")
	b.WriteString("var known = map[string]Info{\n")
	for _, r := range m.Applets {
		if !r.known() {
			continue
		}
		ref := m.References[r.Reference]
		fmt.Fprintf(&b, "\t%q: {Program: %q, Release: %q, ", r.Name, ref.Program, ref.Release)
		if ref.Commit != "" {
			fmt.Fprintf(&b, "Commit: %q, ", ref.Commit)
		}
		fmt.Fprintf(&b, "Line: %q", versionLine(r, ref))
		switch r.Job {
		case "always":
			b.WriteString(", Job: JobAlways")
		case "stdin":
			b.WriteString(", Job: JobStdin")
		}
		if r.Guest || r.Process {
			b.WriteString(", Process: true")
		}
		b.WriteString("},\n")
	}
	b.WriteString("}\n")
	return gofmt(b.String())
}

// versionLine returns the first line of the version of the reference ref
// of the row r, as the reference prints it, or the name of the applet in
// hail for a row with a specification and no reference. It returns "" for
// a reference whose line appletgen does not know yet.
func versionLine(r row, ref reference) string {
	switch {
	case r.Spec != "":
		// an applet with no reference names itself as a program of hail,
		// as in "hail nano" (D58)
		return "hail " + r.Name
	case r.Reference == "binutils":
		// binutils names the program and the package in its own way
		return fmt.Sprintf("GNU %s (GNU Binutils) %s", r.Name, ref.Release)
	case r.Reference == "patch":
		// GNU patch names itself only once
		return fmt.Sprintf("%s %s", ref.Program, ref.Release)
	case r.Reference == "bc":
		// GNU bc names itself without GNU
		return fmt.Sprintf("bc %s", ref.Release)
	case r.Reference == "gawk":
		// the applet awk runs GoAWK, which lacks most extensions of GNU
		// awk. A script that finds "GNU Awk" in the version uses them, so
		// the applet does not print that line (W137).
		return ""
	case r.Reference == "time":
		// GNU time names itself with a capital T
		return fmt.Sprintf("time (GNU Time) %s", ref.Release)
	case r.Reference == "wget":
		// GNU Wget names itself and the system that it was built on
		return fmt.Sprintf("GNU Wget %s built on linux-gnu.", ref.Release)
	case r.Reference == "whois":
		// the client of the whois package does not name itself
		return fmt.Sprintf("Version %s.", ref.Release)
	case r.Reference == "nmap":
		// the license of Nmap gives no right to its name, so the applet
		// names itself as a program of hail (D93)
		return "nmap of hail"
	case r.Reference == "openbsd-netcat":
		// netcat of Debian has no --version, and -h prints this line
		// first. Arch Linux writes the patch level with "_", and Debian
		// with "-".
		return fmt.Sprintf("OpenBSD netcat (Debian patchlevel %s)", strings.ReplaceAll(ref.Release, "_", "-"))
	case r.Reference == "gzip":
		// gzip names itself without GNU. gunzip, zegrep and zfgrep are
		// scripts that run gzip and zgrep. The reference of gzcat is gzip
		// -cd under the name gzcat.
		switch r.Name {
		case "gzip", "gzcat":
			return fmt.Sprintf("%s %s", r.Name, ref.Release)
		case "zegrep", "zfgrep":
			return fmt.Sprintf("zgrep (gzip) %s", ref.Release)
		}
		return fmt.Sprintf("%s (gzip) %s", r.Name, ref.Release)
	case r.Reference == "iputils":
		// ping6 is a link to ping, and names itself ping too
		return fmt.Sprintf("ping from iputils %s", ref.Release)
	case r.Reference == "mtr":
		return fmt.Sprintf("mtr %s", ref.Release)
	case r.Reference == "openssh":
		// the programs of OpenSSH have no --version, and ssh -V prints
		// this name and the release of OpenSSL
		return fmt.Sprintf("OpenSSH_%s", ref.Release)
	case strings.HasPrefix(ref.Program, "GNU "):
		return fmt.Sprintf("%s (%s) %s", r.Name, ref.Program, ref.Release)
	case r.Reference == "file":
		return fmt.Sprintf("file-%s", ref.Release)
	case r.Reference == "xz" && r.Package == "zwrap":
		// the scripts print their own names
		return fmt.Sprintf("%s (%s) %s", r.Name, ref.Program, ref.Release)
	case r.Reference == "bzip2" && r.Package == "zwrap":
		// the scripts of bzip2 print no version
		return fmt.Sprintf("%s (bzip2) %s", r.Name, ref.Release)
	case r.Reference == "xz":
		// every name of xz prints the name xz
		return fmt.Sprintf("xz (%s) %s", ref.Program, ref.Release)
	case r.Reference == "util-linux" || r.Reference == "procps-ng":
		return fmt.Sprintf("%s from %s %s", r.Name, ref.Program, ref.Release)
	case r.Reference == "run-parts":
		return fmt.Sprintf("Debian run-parts program, version %s", ref.Release)
	case r.Reference == "psmisc":
		return fmt.Sprintf("%s (PSmisc) %s", r.Name, ref.Release)
	case r.Reference == "kmod":
		return fmt.Sprintf("kmod version %s", ref.Release)
	case r.Reference == "iproute2":
		// every name of the family of ip prints the name ip, and ip adds
		// the release of libbpf of the host, which the manifest does not
		// pin.
		return fmt.Sprintf("ip utility, iproute2-%s", ref.Release)
	case r.Reference == "dos2unix":
		// dos2unix adds the date of its release, which the manifest does
		// not pin.
		return fmt.Sprintf("%s %s", r.Name, ref.Release)
	case r.Reference == "tree":
		// tree adds its years and its authors, which the manifest does
		// not pin.
		return fmt.Sprintf("tree v%s", ref.Release)
	case r.Reference == "less":
		// less adds the library of its regular expressions, which the
		// manifest does not pin.
		return fmt.Sprintf("less %s", ref.Release)
	case r.Name == "zipinfo":
		// zipinfo has a release of its own inside UnZip.
		return "ZipInfo 3.00"
	case r.Name == "funzip", r.Name == "zipgrep":
		// funzip takes any flag as a password, and zipgrep any flag as
		// one of egrep. They print no version.
		return fmt.Sprintf("%s (UnZip) %s0", r.Name, ref.Release)
	case r.Reference == "unzip":
		// UnZip writes its release with two digits after the point, and
		// then its date and its maintainer, which the manifest does not
		// pin.
		return fmt.Sprintf("UnZip %s0", ref.Release)
	case r.Reference == "7zip":
		// 7-Zip has no --version. Its first line adds the copyright and
		// the date.
		return fmt.Sprintf("7-Zip (z) %s (x64)", ref.Release)
	case r.Reference == "rar":
		// RAR has no --version. The first line of its help adds the
		// copyright and the date.
		return fmt.Sprintf("%s %s", strings.ToUpper(r.Name), ref.Release)
	case r.Reference == "zip":
		// Zip prints its copyright first, then this line and its date.
		return fmt.Sprintf("This is Zip %s", ref.Release)
	case r.Reference == "jq":
		// jq joins its name and its release with a dash
		return fmt.Sprintf("jq-%s", ref.Release)
	case r.Reference == "icdiff":
		// optparse of Python prints the version that icdiff gives it
		return fmt.Sprintf("icdiff version %s", ref.Release)
	case r.Reference == "ncurses":
		// ncurses adds the date of its patch, which the manifest does
		// not pin.
		return fmt.Sprintf("ncurses %s", ref.Release)
	case r.Reference == "lz4":
		// every name of lz4 prints the name lz4
		return fmt.Sprintf("*** lz4 v%s 64-bit multithread, by Yann Collet ***", ref.Release)
	case r.Reference == "digest-sha":
		// shasum prints its release alone
		return ref.Release
	case r.Name == "zstdcat":
		// zstdcat is quiet, and zstd --quiet --version prints the release alone
		return ref.Release
	case r.Reference == "zstd":
		// the names zstd and unzstd print the name Zstandard
		return fmt.Sprintf("*** Zstandard CLI (64-bit) v%s, by Yann Collet ***", ref.Release)
	case r.Reference == "curl":
		// curl adds the system, its libraries and their releases, which
		// the manifest does not pin.
		return fmt.Sprintf("curl %s", ref.Release)
	case r.Name == "dig":
		return fmt.Sprintf("DiG %s", ref.Release)
	case r.Reference == "bind" || r.Reference == "ldns":
		// nslookup -version and drill -v name the program and the release.
		// drill adds the release of its library.
		return fmt.Sprintf("%s %s", r.Name, ref.Release)
	case r.Reference == "brotli" || r.Reference == "lzip":
		// each names itself and its release alone
		return fmt.Sprintf("%s %s", ref.Program, ref.Release)
	case r.Reference == "lzop":
		// every name of lzop prints the name lzop, and then the release of
		// LZO and the copyright
		return fmt.Sprintf("lzop %s", ref.Release)
	case r.Reference == "ncompress":
		// every name of ncompress prints this line for -V
		return fmt.Sprintf("Compress version: (N)compress %s", ref.Release)
	}
	return ""
}

// oddNames gives the file of applets/all and the variable of each applet
// name that cannot be a folder of a Go import path.
var oddNames = map[string]struct{ file, ident string }{
	"[": {file: "bracket", ident: "Bracket"},
}

// allFile returns applets/all/<name>.go for the row r.
func allFile(r row) string {
	return allFileAs(r, Tag(r.Name), r.ident())
}

// allFileAs returns the file of applets/all that adds the variable ident
// of the package of the row r, behind the tag tag.
func allFileAs(r row, tag, ident string) string {
	return header + fmt.Sprintf(`//go:build %s

package all

import "github.com/xo/hail/%s/%s"

func init() {
	add(%s.%s)
}
`, constraint(r, tag), r.dir(), r.Package, r.Package, ident)
}

// bits64 is the end of the build line of a command that no target of 32 bits
// builds.
const bits64 = " && !386 && !arm && !mips && !mipsle"

// constraint returns the build line of the row r, behind the tag tag. A
// build holds every applet by default (D76). The tag no_applets leaves
// them all out, the tag of an applet puts it back, and no_ before its tag
// leaves it out. The browser build leaves out an applet that it cannot run
// (W139), and only a build for Windows has an applet for Windows by
// default. A guest needs a process of its own and the packages of Go that
// TinyGo lacks (D52, D65). A build by TinyGo leaves out an applet that needs
// TLS (D78), but not in a browser, which speaks TLS itself (D80). A build
// for WASI leaves out an applet whose module does not build there (D89).
func constraint(r row, tag string) string {
	byDefault := "!no_applets"
	if r.Windows {
		byDefault = "!no_applets && windows"
	}
	line := fmt.Sprintf("(%s || %s) && !no_%s", byDefault, tag, tag)
	switch {
	case r.Guest:
		line += " && !tinygo && !js && !wasip1"
	case r.browserLacks():
		line += " && !js"
	}
	switch {
	case !r.tinygoLacks() || r.Guest:
	case r.browserLacks():
		line += " && !tinygo"
	default:
		line += " && (!tinygo || js)"
	}
	if r.wasip1Lacks() {
		line += " && !wasip1"
	}
	if r.Bits64 {
		line += bits64
	}
	return line
}

// lackFile returns applets/all/<name>_js.go for the row r, whose name the
// browser build lists and does not run (W139). The name of the file limits
// it to js. The tag of the name keeps it in the builds that ask for the
// applet, as the file of the applet does in the other builds.
func lackFile(r row) string {
	tag := Tag(r.Name)
	return header + fmt.Sprintf(`//go:build (!no_applets || %s) && !no_%s

package all

func init() {
	addLacking(%q)
}
`, tag, tag, r.Name)
}

// tinygoLackFile returns applets/all/<name>_tinygo.go for the row r, whose
// name a build by TinyGo lists and does not run (D78). The browser build has
// the applet (D80), or the file of lackFile for a name that it lacks.
func tinygoLackFile(r row) string {
	tag := Tag(r.Name)
	build := "tinygo"
	if r.wasip1Lacks() {
		build = "(tinygo || wasip1)"
	}
	line := fmt.Sprintf(build+" && (!no_applets || %s) && !no_%s && !js", tag, tag)
	return header + fmt.Sprintf(`//go:build %s

package all

func init() {
	addLacking(%q)
}
`, line, r.Name)
}

// cmdFile returns cmd/<name>/main.go for the row r. TinyGo finds no
// file to build for an applet that needs TLS (D78), and no compiler finds one
// for a system that lacks the applet (D65, D89).
func cmdFile(r row) string {
	build := ""
	switch {
	case r.wasip1Lacks(), r.Guest:
		build = "//go:build !tinygo && !js && !wasip1"
	case r.tinygoLacks():
		build = "//go:build !tinygo"
	}
	if r.Bits64 {
		build += bits64
	}
	if build != "" {
		build += "\n\n"
	}
	return header + build + fmt.Sprintf(`// Command %s is the applet %s of hail as a binary of its own (D95).
package main

import (
	"github.com/xo/hail/applet"
	"github.com/xo/hail/%s/%s"
)

func main() {
	applet.Main(%s.%s)
}
`, r.Name, r.Name, r.dir(), r.Package, r.Package, r.ident())
}

// Tag returns the build tag of the applet name, such as applet_cp or
// applet_run_parts (D50).
func Tag(name string) string {
	return "applet_" + strings.Map(func(c rune) rune {
		if c == '-' || c == '.' {
			return '_'
		}
		return c
	}, name)
}

// Ident returns the name of the variable of the applet name in its
// package: the name with its first letter and each letter after "-" or "."
// in upper case, such as Cat, Md5sum and RunParts.
func Ident(name string) string {
	if name == "7z" {
		// A name of Go cannot start with a digit.
		return "SevenZip"
	}
	var b strings.Builder
	up := true
	for _, c := range name {
		if c == '-' || c == '.' {
			up = true
			continue
		}
		if up {
			c = unicode.ToUpper(c)
			up = false
		}
		b.WriteRune(c)
	}
	return b.String()
}

// validDir reports whether name can be a folder of a Go import path.
func validDir(name string) bool {
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.' || c == '_') {
			return false
		}
	}
	return name != ""
}

// gofmt formats the Go source src.
func gofmt(src string) ([]byte, error) {
	buf, err := format.Source([]byte(src))
	if err != nil {
		return nil, fmt.Errorf("formatting %q: %w", src, err)
	}
	return buf, nil
}

// staleFiles returns the generated files under applets/all and cmd
// that files does not hold.
func staleFiles(root string, files map[string][]byte) ([]string, error) {
	var stale []string
	for _, dir := range []string{filepath.Join("applets", "all"), "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d os.DirEntry, err error) error {
			if os.IsNotExist(err) {
				return filepath.SkipDir
			}
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			if _, ok := files[rel]; ok {
				return nil
			}
			buf, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if bytes.HasPrefix(buf, []byte(header)) {
				stale = append(stale, rel)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return stale, nil
}
