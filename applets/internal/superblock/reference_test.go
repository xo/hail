//go:build linux

package superblock

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applets/internal/superblock/samples"
)

var record = flag.Bool("record", false, "write testdata/blkid.txt from blkid of util-linux 2.42.4")

// reference skips the test when the program on PATH is not the reference.
func reference(t *testing.T) {
	t.Helper()
	out, err := exec.Command("blkid", "-V").CombinedOutput()
	if err != nil || !strings.HasPrefix(string(out), "blkid from util-linux 2.42.4 ") {
		t.Skip("blkid of util-linux 2.42.4 is not on PATH")
	}
}

// blkid returns the tags that the reference finds in the file p, as lines.
func blkid(t *testing.T, p string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "blkid", "-p", "-d", "-o", "json", p).Output()
	if err != nil && ctx.Err() != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for line := range strings.SplitSeq(string(out), "\n") {
		name, value, ok := strings.Cut(strings.TrimSuffix(strings.TrimSpace(line), ","), ": ")
		if !ok || !strings.HasSuffix(value, `"`) || name == `"device"` {
			continue
		}
		s, err := strconv.Unquote(value)
		if err != nil {
			s = value
		}
		b.WriteString(strings.ToUpper(strings.Trim(name, `"`)) + "=" + s + "\n")
	}
	return b.String()
}

// file writes the image into a file, which has holes in place of the zeros.
func file(t *testing.T, p string, img *samples.Image) {
	t.Helper()
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(img.Size); err != nil {
		t.Fatal(err)
	}
	for n, b := range img.Pages {
		if _, err := f.WriteAt(b[:min(int64(len(b)), img.Size-n*pageSize)], n*pageSize); err != nil {
			t.Fatal(err)
		}
	}
}

// TestReference compares the samples with the reference, and records its
// answers with -record.
func TestReference(t *testing.T) {
	reference(t)
	var out bytes.Buffer
	for _, name := range samples.Names() {
		p := filepath.Join(t.TempDir(), name)
		img := open(t, name)
		file(t, p, img)
		want := blkid(t, p)
		fmt.Fprintf(&out, "== %s\n%s", name, want)
		if got := probeText(img); got != want {
			t.Errorf("%s:\ngot\n%swant\n%s", name, got, want)
		}
	}
	if *record {
		if err := os.WriteFile("testdata/blkid.txt", out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestReferenceDamage changes some bytes of the samples, and compares the
// type that the package and the reference find. The package makes fewer
// checks on some formats and more on others, so a few answers differ. The
// environment variable HAIL_TEST_DAMAGE is the number of changes of each
// sample.
func TestReferenceDamage(t *testing.T) {
	count, _ := strconv.Atoi(os.Getenv("HAIL_TEST_DAMAGE"))
	if count == 0 {
		t.Skip("HAIL_TEST_DAMAGE is not set")
	}
	reference(t)
	seed := uint64(time.Now().UnixNano())
	rnd := rand.New(rand.NewPCG(seed, 0))
	runs, types, tags := 0, 0, 0
	for _, name := range samples.Names() {
		img := open(t, name)
		pages := make([]int64, 0, len(img.Pages))
		for n := range img.Pages {
			pages = append(pages, n)
		}
		slices.Sort(pages)
		if len(pages) == 0 {
			continue
		}
		p := filepath.Join(t.TempDir(), name)
		for range count {
			bad := img.Clone()
			at := pages[rnd.IntN(len(pages))]*pageSize + int64(rnd.IntN(pageSize-4))
			if rnd.IntN(2) == 0 {
				// Most bytes are zero and change nothing, so half of the
				// changes start at a byte that is not.
				page := img.Pages[at/pageSize]
				for range 4 * pageSize {
					if page[at%pageSize] != 0 {
						break
					}
					at = at/pageSize*pageSize + int64(rnd.IntN(pageSize-4))
				}
			}
			patch := make([]byte, 1+rnd.IntN(4))
			for i := range patch {
				patch[i] = byte(rnd.Uint32() >> rnd.IntN(9))
			}
			if _, err := bad.WriteAt(patch, at); err != nil {
				continue
			}
			file(t, p, bad)
			want, got := blkid(t, p), probeText(bad)
			runs++
			if want == got {
				continue
			}
			tags++
			if kind(want) != kind(got) {
				types++
				t.Logf("%s with %x at %#x: got %q, want %q", name, patch, at, kind(got), kind(want))
			}
		}
	}
	t.Logf("seed %d: %d changes, %d with other tags, %d of them with another type", seed, runs, tags, types)
	if types*10 > runs {
		t.Errorf("the type differs in %d of %d changes", types, runs)
	}
}

// kind returns the types in the lines of tags.
func kind(tags string) string {
	var list []string
	for line := range strings.SplitSeq(tags, "\n") {
		if name, value, _ := strings.Cut(line, "="); name == "TYPE" || name == "PTTYPE" {
			list = append(list, value)
		}
	}
	return strings.Join(list, " ")
}
