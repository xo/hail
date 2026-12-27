//go:build !tinygo && !js && !wasip1

package git

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

// zipList returns the names, the modes, the times and the data of a zip
// file, and its comment. The bytes of two writers of deflate are not the
// same.
func zipList(t *testing.T, data string) string {
	t.Helper()
	z, err := zip.NewReader(strings.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("%v in %d bytes", err, len(data))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "comment %s\n", z.Comment)
	for _, f := range z.File {
		rd, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(io.LimitReader(rd, 1<<20))
		if err != nil {
			t.Fatal(err)
		}
		text := string(body)
		if len(text) > 200 {
			text = fmt.Sprintf("%x", sha256.Sum256(body))
		}
		fmt.Fprintf(&b, "%s %v %d %q\n", f.Name, f.Mode(), f.Modified.Unix(), text)
	}
	return b.String()
}

// archiveRepo makes a repository with files of each kind.
func (e *env) archiveRepo() {
	e.t.Helper()
	s := e.newStore("src.git")
	blob := func(text string) string { return s.object("blob", text) }
	long := strings.Repeat("long-name-", 13)
	deep := s.tree(entry{"100644", long, blob("long\n")})
	for range 5 {
		deep = s.tree(entry{"40000", strings.Repeat("d", 40), deep})
	}
	docs := s.tree(entry{"100644", ".gitattributes", blob("draft.txt -export-ignore\nnotes export-ignore\n")}, entry{"100644", "draft.txt", blob("draft\n")}, entry{"100644", "guide.txt", blob("guide\n")}, entry{"100644", "notes", blob("notes\n")})
	tree := s.tree(
		entry{"100644", ".gitattributes", blob("*.sub export-subst\ntests/ export-ignore\nhidden export-ignore\n/docs/draft.txt export-ignore\n*.bat eol=crlf\n*.id ident\nonly export-ignore\n")},
		entry{"100755", "build.sh", blob("#!/bin/sh\n")},
		entry{"40000", "deep", deep},
		entry{"40000", "docs", docs},
		entry{"100644", "empty", blob("")},
		entry{"100644", "hidden", blob("hidden\n")},
		entry{"120000", "link", blob("docs/guide.txt")},
		entry{"120000", "longlink", blob(strings.Repeat("x/", 80))},
		entry{"160000", "module", strings.Repeat("12", 20)},
		entry{"40000", "only", s.files(map[string]string{"a": "a"})},
		entry{"100644", "run.bat", blob("one\ntwo\r\nthree")},
		entry{"40000", "tests", s.files(map[string]string{"a": "a", "sub/b": "b"})},
		entry{"100644", "text.txt", blob(strings.Repeat("text\n", 5000))},
		entry{"100644", "v.id", blob("$Id$ $Id: old $ $Id\n$\n")},
		entry{"100644", "v.sub", blob("$Format:%H|%h|%an|%ct|%D|%s|%%$ and $Format:%ad$ $Format:open\n")},
	)
	c := s.commit(tree, "The files")
	s.tag("v1.0", c, "One")
	s.ref("refs/heads/main", c)
}

// TestArchive compares archive with Git. The bytes of a tar file are the
// same, and a zip file has the same entries.
func TestArchive(t *testing.T) {
	t.Parallel()
	realGit(t)
	e := newEnv(t)
	e.archiveRepo()
	forms := [][]string{
		{"HEAD"}, {"main"}, {"v1.0"}, {"HEAD^{tree}", "docs"}, {"HEAD:docs"}, {"--prefix=p-1.0/", "HEAD"}, {"--prefix=a/b/c", "HEAD"}, {"--prefix", "x/y/", "HEAD", "docs"},
		{"HEAD", "docs/guide.txt"}, {"HEAD", "docs", "build.sh"}, {"HEAD", "--", "deep"}, {"HEAD", "*.txt"}, {"HEAD", "d*/g*"}, {"HEAD", "docs/"}, {"HEAD", "module"},
		{"HEAD", "tests"}, {"HEAD", "nothing"}, {"HEAD", "docs", "nothing"}, {"nope"}, {"HEAD:build.sh"}, {"--format=nope", "HEAD"}, {},
	}
	compare := func(dir string, args ...string) {
		t.Helper()
		zipped := append([]string{"archive", "--format=zip"}, args...)
		got, want := e.git(dir, zipped...), e.real(dir, zipped...)
		if got.status != want.status {
			t.Errorf("git %q: status %d %q, want %d %q", zipped, got.status, got.stderr, want.status, want.stderr)
		} else if want.status == 0 {
			if a, b := zipList(t, got.stdout), zipList(t, want.stdout); a != b {
				t.Errorf("git %q:\n got %s\nwant %s", zipped, a, b)
			}
		}
		tarred := append([]string{"archive"}, args...)
		got, want = e.git(dir, tarred...), e.real(dir, tarred...)
		if got.status != want.status || want.status != 0 && got.stdout != want.stdout {
			t.Errorf("git %q: status %d %q, want %d %q", tarred, got.status, got.stderr, want.status, want.stderr)
		} else if a, b := []byte(got.stdout), []byte(want.stdout); !bytes.Equal(a, b) {
			at := 0
			for at < min(len(a), len(b)) && a[at] == b[at] {
				at++
			}
			t.Errorf("git %q: %d and %d bytes, not the same at %d:\n got %q\nwant %q", tarred, len(a), len(b), at, part(a, at), part(b, at))
		}
	}
	for _, form := range some(forms, 5) {
		if len(form) > 0 && strings.HasSuffix(form[0], "}") || len(form) > 0 && strings.HasPrefix(form[0], "HEAD:") {
			// the time of an archive of a tree is the one of the clock
			got, want := e.git("src.git", append([]string{"archive"}, form...)...), e.real("src.git", append([]string{"archive"}, form...)...)
			if got.status != want.status || tarNames(t, got.stdout) != tarNames(t, want.stdout) {
				t.Errorf("git archive %q: %d %s, want %d %s", form, got.status, tarNames(t, got.stdout), want.status, tarNames(t, want.stdout))
			}
			continue
		}
		compare("src.git", form...)
	}
	for _, conf := range [][]string{{"core.autocrlf", "true"}, {"core.autocrlf", "input"}, {"core.eol", "crlf"}} {
		e.real("src.git", "config", conf[0], conf[1]).ok()
		compare("src.git", "HEAD")
		e.real("src.git", "config", "--unset", conf[0]).ok()
	}
	// go turns the attributes off
	e.write("src.git/info/attributes", "* -export-subst -export-ignore\n")
	compare("src.git", "HEAD")
	compare("src.git", "--prefix=prefix/", "HEAD", "tests")
	e.write("src.git/info/attributes", "[attr]drop export-ignore\n*.txt drop\n")
	compare("src.git", "HEAD")

	e.git("src.git", "archive", "--list").ok()
	for name, start := range map[string]string{"x.zip": "PK", "x.tar.gz": "\x1f\x8b", "x.tgz": "\x1f\x8b", "x.tar": "pax_global_header", "x": "pax_global_header"} {
		if r := e.git("src.git", "archive", "-o", "../"+name, "HEAD"); r.ok() != "" || !strings.HasPrefix(e.read(name), start) {
			t.Errorf("%s starts with %q", name, part([]byte(e.read(name)), 0))
		}
	}
	e.git("src.git", "archive", "-9", "--format=tar.gz", "HEAD").ok()
}

// part returns some bytes of b around the place at.
func part(b []byte, at int) []byte { return b[min(len(b), max(0, at-40)):min(len(b), at+80)] }

// tarNames returns the names of a tar file.
func tarNames(t *testing.T, data string) string {
	t.Helper()
	var b strings.Builder
	for r := tar.NewReader(strings.NewReader(data)); ; {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			return b.String()
		}
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "%s %o %d %s\n", h.Name, h.Mode, h.Size, h.Linkname)
	}
}

// TestArchiveFolder makes an archive in a folder of the work tree, which is
// then the top of the archive.
func TestArchiveFolder(t *testing.T) {
	t.Parallel()
	realGit(t)
	e := newEnv(t)
	e.newProject("src.git")
	e.real("", "clone", "-q", "--ref-format=files", "src.git", "c").ok()
	e.write("c/sub/deep/f", "f")
	e.write("c/sub/g", "g")
	e.real("c", "add", "sub").ok()
	e.real("c", "commit", "-qm", "Sub").ok()
	for _, args := range [][]string{{"HEAD"}, {"HEAD", "g"}, {"HEAD", "deep"}, {"HEAD", "."}, {"--prefix=p/", "HEAD", "deep"}, {"HEAD", "../README"}, {"v1.0"}} {
		e.alike("c/sub", append([]string{"archive"}, args...)...)
	}
}
