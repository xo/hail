package applets

// These tests keep manifest.yaml complete and consistent (W80). The test of
// the rows runs everywhere. The tests that compare the rows with the pinned
// releases run when contrib/fetch-applet-sources.sh fetched them, and the
// variables HAIL_COREUTILS_SRC, HAIL_BUSYBOX_SRC and HAIL_TOYBOX_SRC name
// their folders.

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

// manifest is the content of manifest.yaml.
type manifest struct {
	// Releases names the pinned release of each list of names.
	Releases map[string]string `yaml:"releases"`
	// References holds the programs that applets follow, by key.
	References map[string]reference `yaml:"references"`
	// Suites holds the test suites that are fetched for applets, by key.
	Suites map[string]string `yaml:"suites"`
	// Applets holds one row for each name, in the order of the names.
	Applets []row `yaml:"applets"`
}

// reference is a program that an applet follows (D51).
type reference struct {
	Program string `yaml:"program"`
	Release string `yaml:"release"`
	// Commit pins a commit after the release, as for file (D51).
	Commit  string `yaml:"commit"`
	License string `yaml:"license"`
	Arch    string `yaml:"arch"`
}

// row is one candidate name.
type row struct {
	Name      string   `yaml:"name"`
	Lists     []string `yaml:"lists"`
	Tier      string   `yaml:"tier"`
	Reference string   `yaml:"reference"`
	Suites    []string `yaml:"suites"`
	Reason    string   `yaml:"reason"`
	// Package is the folder under applets/ that holds the applet, when it
	// is written (D50).
	Package string `yaml:"package"`
	// Ident is the name of the variable of the applet in Go, when it does not
	// follow from the name, such as SSH for ssh.
	Ident string `yaml:"ident"`
	// Job is "always" or "stdin" for an applet that an interactive shell
	// runs as a job of its own (W83).
	Job string `yaml:"job"`
	// Spec is the path from the root of the repository of the document
	// that specifies an applet with no reference program, such as
	// docs/EDITOR.md for nano (D58).
	Spec string `yaml:"spec"`
	// Browser is false for a command that the browser build lists and
	// cannot run, such as ps (W139).
	Browser *bool `yaml:"browser"`
	// TinyGo is false for an applet that a build by TinyGo lists and does
	// not hold outside a browser, such as curl (D78, D80).
	TinyGo *bool `yaml:"tinygo"`
	// Wasip1 is false for an applet that a build for WASI lists and does not
	// hold, such as dig (D89).
	Wasip1 *bool `yaml:"wasip1"`
	// Windows is true for a command that a build has by default only on
	// Windows, such as cygpath.
	Windows bool `yaml:"windows"`
	// Guest is true for a program that runs only as a copy of hail, such as
	// perl (D52). Its package is under guests/.
	Guest bool `yaml:"guest"`
	// Process is true for an applet that always runs as a copy of hail.
	Process bool `yaml:"process"`
	// Bits64 is true for a command that no target of 32 bits builds.
	Bits64 bool `yaml:"bits64"`
}

// tiers are the tiers of D47.
var tiers = []string{"Builtin", "1", "2", "3", "Wrapper", "Later", "Out"}

// reserved are the folders under applets/ that are not applets (D50,
// D54). No applet takes one of their names.
var reserved = []string{"all", "cmd", "internal"}

// lists are the releases whose names the manifest covers.
var lists = []string{"coreutils", "busybox"}

// other is the list of a name that neither release has, which the
// maintainer chose as an applet, such as file.
const other = "other"

// readManifest reads manifest.yaml.
func readManifest(t *testing.T) *manifest {
	t.Helper()
	buf, err := os.ReadFile("manifest.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var m manifest
	if err := yaml.UnmarshalWithOptions(buf, &m, yaml.Strict()); err != nil {
		t.Fatalf("reading manifest.yaml: %v", err)
	}
	return &m
}

// TestTheManifestIsConsistent checks every row of manifest.yaml against the
// rules of W80 and D47.
func TestTheManifestIsConsistent(t *testing.T) {
	m := readManifest(t)
	for _, l := range lists {
		if m.Releases[l] == "" {
			t.Errorf("releases names no release of %s", l)
		}
	}
	for key, ref := range m.References {
		if ref.Program == "" || ref.Release == "" || ref.License == "" {
			t.Errorf("reference %s needs a program, a release and a license", key)
		}
	}
	for key, desc := range m.Suites {
		if desc == "" {
			t.Errorf("suite %s needs a description", key)
		}
	}
	var prev string
	for i, r := range m.Applets {
		if r.Name == "" {
			t.Errorf("row %d has no name", i)
			continue
		}
		if r.Name <= prev {
			t.Errorf("%s comes after %s: keep the names sorted and unique", r.Name, prev)
		}
		prev = r.Name
		if slices.Contains(reserved, r.Name) {
			t.Errorf("%s is the name of a folder under applets/ that is not an applet", r.Name)
		}
		if !slices.Contains(tiers, r.Tier) {
			t.Errorf("%s: tier %q is not one of %v", r.Name, r.Tier, tiers)
		}
		if r.Reason == "" {
			t.Errorf("%s: no reason", r.Name)
		}
		if len(r.Lists) == 0 {
			t.Errorf("%s: no list", r.Name)
		}
		if r.Job != "" && (r.Job != "always" && r.Job != "stdin" || r.Package == "") {
			t.Errorf("%s: job %q needs the value always or stdin, on a row with a package", r.Name, r.Job)
		}
		if r.Browser != nil && (*r.Browser || r.Tier == "Builtin") {
			t.Errorf("%s: browser can only be false, on a row that is not a builtin", r.Name)
		}
		if r.TinyGo != nil && (*r.TinyGo || r.Package == "" || r.Guest) {
			t.Errorf("%s: tinygo can only be false, on a row with a package that is not a guest", r.Name)
		}
		if r.Wasip1 != nil && (*r.Wasip1 || r.TinyGo == nil || r.Browser == nil) {
			t.Errorf("%s: wasip1 can only be false, on a row whose fields tinygo and browser are false", r.Name)
		}
		for _, l := range r.Lists {
			if !slices.Contains(lists, l) && l != other {
				t.Errorf("%s: list %q is not one of %v or %s", r.Name, l, lists, other)
			}
		}
		switch {
		case r.Tier == "Out":
			if r.Reference != "" || len(r.Suites) != 0 || r.Spec != "" {
				t.Errorf("%s: a row of tier Out has no reference, no suite and no specification", r.Name)
			}
		case r.Spec != "":
			// An applet with a specification has no reference (D58).
			if r.Reference != "" || r.Package == "" {
				t.Errorf("%s: a row with a specification has a package and no reference", r.Name)
			}
			if _, err := os.Stat(filepath.Join("..", filepath.FromSlash(r.Spec))); err != nil {
				t.Errorf("%s: no specification %s", r.Name, r.Spec)
			}
		case r.Reference == "":
			t.Errorf("%s: a row of tier %s needs a reference", r.Name, r.Tier)
		default:
			if _, ok := m.References[r.Reference]; !ok {
				t.Errorf("%s: no reference %q", r.Name, r.Reference)
			}
		}
		for _, s := range r.Suites {
			if _, ok := m.Suites[s]; !ok {
				t.Errorf("%s: no suite %q", r.Name, s)
			}
		}
		if r.Package != "" {
			if slices.Contains(reserved, r.Package) {
				t.Errorf("%s: the package %s is a reserved folder", r.Name, r.Package)
			}
			dir := r.Package
			if r.Guest {
				dir = filepath.Join("..", "guests", r.Package)
			}
			if _, err := os.Stat(dir); err != nil {
				t.Errorf("%s: no package %s", r.Name, dir)
			}
		}
	}
}

// TestTheManifestCoversCoreutils fails on a program of the pinned release
// of GNU coreutils that has no row, and on a row that names coreutils and is
// not a program of it.
func TestTheManifestCoversCoreutils(t *testing.T) {
	dir := sourceDir(t, "HAIL_COREUTILS_SRC")
	m := readManifest(t)
	checkRelease(t, filepath.Join(dir, ".tarball-version"), m.Releases["coreutils"])
	names, err := coreutilsNames(filepath.Join(dir, "build-aux", "gen-lists-of-programs.sh"))
	if err != nil {
		t.Fatal(err)
	}
	checkList(t, m, "coreutils", names)
}

// TestTheManifestCoversBusyBox fails on an applet of the pinned release of
// BusyBox that has no row, and on a row that names busybox and is not an
// applet of it.
func TestTheManifestCoversBusyBox(t *testing.T) {
	dir := sourceDir(t, "HAIL_BUSYBOX_SRC")
	m := readManifest(t)
	version, err := busyboxVersion(filepath.Join(dir, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	if version != m.Releases["busybox"] {
		t.Fatalf("%s holds BusyBox %s, and the manifest pins %s", dir, version, m.Releases["busybox"])
	}
	names, err := busyboxNames(dir)
	if err != nil {
		t.Fatal(err)
	}
	checkList(t, m, "busybox", names)
}

// TestTheSuitesOfToyboxExist fails when a row names the suite of toybox and
// toybox has no test for it, and when toybox has a test for a name whose row
// does not name that suite.
func TestTheSuitesOfToyboxExist(t *testing.T) {
	dir := sourceDir(t, "HAIL_TOYBOX_SRC")
	m := readManifest(t)
	for _, r := range m.Applets {
		_, err := os.Stat(filepath.Join(dir, "tests", r.Name+".test"))
		has := err == nil
		named := slices.Contains(r.Suites, "toybox")
		switch {
		case named && !has:
			t.Errorf("%s names the suite of toybox, which has no test of it", r.Name)
		case has && !named && r.Tier != "Out":
			t.Errorf("toybox has a test of %s, and its row does not name the suite", r.Name)
		}
	}
}

// sourceDir returns the folder that the variable env names, and skips the
// test when it names none.
func sourceDir(t *testing.T, env string) string {
	t.Helper()
	dir := os.Getenv(env)
	if dir == "" {
		t.Skipf("%s is not set: run contrib/fetch-applet-sources.sh", env)
	}
	return dir
}

// checkRelease fails when the first line of the file at path is not want.
func checkRelease(t *testing.T, path, want string) {
	t.Helper()
	buf, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(buf)); got != want {
		t.Fatalf("%s gives the release %s, and the manifest pins %s", path, got, want)
	}
}

// checkList compares the names of the list l with the rows that name it.
func checkList(t *testing.T, m *manifest, l string, names []string) {
	t.Helper()
	if len(names) == 0 {
		t.Fatalf("found no name of %s", l)
	}
	rows := make(map[string]row, len(m.Applets))
	for _, r := range m.Applets {
		rows[r.Name] = r
	}
	for _, n := range names {
		r, ok := rows[n]
		switch {
		case !ok:
			t.Errorf("%s of %s has no row", n, l)
		case !slices.Contains(r.Lists, l):
			t.Errorf("the row of %s does not name %s", n, l)
		}
	}
	for _, r := range m.Applets {
		if slices.Contains(r.Lists, l) && !slices.Contains(names, r.Name) {
			t.Errorf("the row of %s names %s, which has no such name", r.Name, l)
		}
	}
}

// coreutilsLists are the variables of gen-lists-of-programs.sh that list
// programs.
var coreutilsLists = []string{
	"disabled_by_default_progs",
	"build_if_possible_progs",
	"build_if_appropriate_progs",
	"normal_progs",
}

// coreutilsNames reads the names of the programs of coreutils from the
// lists in the script at path, as text. The script builds install as
// ginstall, and lists libstdbuf.so, which is a library.
func coreutilsNames(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var names []string
	in := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case !in:
			name, value, ok := strings.Cut(line, "=")
			in = ok && slices.Contains(coreutilsLists, name) && value == "'"
		case line == "'":
			in = false
		case line == "" || line == "libstdbuf.so":
		case line == "ginstall":
			names = append(names, "install")
		default:
			names = append(names, line)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

// busyboxVersion reads the release from the Makefile of BusyBox at path.
func busyboxVersion(path string) (string, error) {
	buf, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	vars := make(map[string]string)
	for line := range strings.Lines(string(buf)) {
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		vars[strings.TrimSpace(name)] = strings.TrimSpace(value)
		if len(vars) > 8 {
			break
		}
	}
	return vars["VERSION"] + "." + vars["PATCHLEVEL"] + "." + vars["SUBLEVEL"] + vars["EXTRAVERSION"], nil
}

// appletLine matches the first argument of each macro of a line
// //applet: of BusyBox, such as APPLET(cat, ...) or APPLET_ODDNAME([[, ...).
var appletLine = regexp.MustCompile(`APPLET(?:_ODDNAME|_NOEXEC|_NOFORK|_SCRIPTED)?\(\s*([^,)\s]+)`)

// busyboxNames reads the names of the applets of BusyBox from the lines
// //applet: in its sources under dir, as text.
func busyboxNames(dir string) ([]string, error) {
	var names []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || (filepath.Ext(path) != ".c" && filepath.Ext(path) != ".h") {
			return nil
		}
		buf, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for line := range bytes.Lines(buf) {
			if !bytes.HasPrefix(line, []byte("//applet:")) {
				continue
			}
			for _, m := range appletLine.FindAllSubmatch(line, -1) {
				names = append(names, string(m[1]))
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

// TestTheReferencesToBuild checks that contrib/build-references.sh builds the
// releases that the manifest pins.
func TestTheReferencesToBuild(t *testing.T) {
	m := readManifest(t)
	buf, err := os.ReadFile(filepath.Join("..", "contrib", "build-references.sh"))
	if err != nil {
		t.Fatal(err)
	}
	_, list, _ := strings.Cut(string(buf), "\nlist=\"\n")
	list, _, ok := strings.Cut(list, "\n\"\n")
	if !ok {
		t.Fatal("build-references.sh has no list")
	}
	for line := range strings.Lines(list) {
		f := strings.Fields(line)
		if len(f) != 4 {
			t.Errorf("the line %q does not hold a name, a release, a sum and a URL", line)
			continue
		}
		if ref, ok := m.References[f[0]]; !ok || ref.Release != f[1] {
			t.Errorf("build-references.sh builds %s %s, and the manifest pins %q", f[0], f[1], ref.Release)
		}
	}
}
