package superblock

import (
	"bytes"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/applets/internal/superblock/samples"
)

// open returns the image with the name.
func open(t testing.TB, name string) *samples.Image {
	t.Helper()
	img, err := samples.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// text returns the tags as lines.
func text(tags []Tag) string {
	var b strings.Builder
	for _, t := range tags {
		b.WriteString(t.Name + "=" + t.Value + "\n")
	}
	return b.String()
}

// probeText returns the tags of the image as lines, or none.
func probeText(img *samples.Image) string {
	res, err := Probe(img, img.Size, Options{})
	if err != nil {
		return ""
	}
	return text(res.Tags())
}

// recorded returns what blkid of util-linux wrote for each sample. The test
// TestReference writes the file.
func recorded(t *testing.T) map[string]string {
	t.Helper()
	b, err := os.ReadFile("testdata/blkid.txt")
	if err != nil {
		t.Fatal(err)
	}
	m := make(map[string]string)
	for part := range strings.SplitSeq(string(b), "== ") {
		if name, tags, ok := strings.Cut(part, "\n"); ok {
			m[name] = tags
		}
	}
	return m
}

func TestSamples(t *testing.T) {
	want := recorded(t)
	for _, name := range samples.Names() {
		w, ok := want[name]
		if !ok {
			t.Errorf("%s: no recorded answer", name)
		}
		if got := probeText(open(t, name)); got != w {
			t.Errorf("%s:\ngot\n%swant\n%s", name, got, w)
		}
	}
}

func TestProbeEmpty(t *testing.T) {
	for _, n := range []int{0, 1, 100, 511, 512, 5000, 1 << 20} {
		b := make([]byte, n)
		for _, size := range []int64{int64(n), 0} {
			if _, err := Probe(bytes.NewReader(b), size, Options{}); !errors.Is(err, ErrNone) {
				t.Errorf("%d zeros with the size %d: error %v", n, size, err)
			}
		}
	}
}

// overlay returns the image a with the pages of the start of b that a does not
// use.
func overlay(t *testing.T, a string, parts ...struct {
	name string
	at   int64
	n    int
}) *samples.Image {
	t.Helper()
	img := open(t, a)
	for _, p := range parts {
		b := make([]byte, p.n)
		if _, err := open(t, p.name).ReadAt(b, p.at); err != nil {
			t.Fatal(err)
		}
		if _, err := img.WriteAt(b, p.at); err != nil {
			t.Fatal(err)
		}
	}
	return img
}

type part = struct {
	name string
	at   int64
	n    int
}

func TestAmbiguous(t *testing.T) {
	img := overlay(t, "ext4", part{"xfs", 0, 512})
	_, err := Probe(img, img.Size, Options{})
	e, ok := errors.AsType[*AmbiguousError](err)
	if !ok {
		t.Fatalf("error %v", err)
	}
	if got, want := err.Error(), "more than one content: xfs, ext4"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if len(e.Contents) != 2 || e.Contents[0].Get("LABEL") != "my_xfs" {
		t.Errorf("contents %v", e.Contents)
	}
	res, err := Probe(img, img.Size, Options{Skip: func(fstype, _ string) bool { return fstype == "xfs" }})
	if err != nil || res.Content.Type != "ext4" {
		t.Errorf("without xfs: %v, error %v", res, err)
	}
}

// TestVolumeFirst checks that a member of a RAID hides the file system in it.
func TestVolumeFirst(t *testing.T) {
	for _, tt := range []struct {
		name string
		part part
		want string
	}{
		{"ext4", part{"luks1", 0, 592}, "crypto_LUKS"},
		{"ext4", part{"lvm2", 512, 512}, "LVM2_member"},
		{"xfs", part{"md1.2", 4096, 512}, "linux_raid_member"},
	} {
		img := overlay(t, tt.name, tt.part)
		res, err := Probe(img, img.Size, Options{})
		if err != nil || res.Content == nil || res.Content.Type != tt.want {
			t.Errorf("%s in %s: %v, error %v", tt.name, tt.want, res, err)
		}
	}
}

// TestNewTable checks a disk that was in LVM and has a table of partitions
// now.
func TestNewTable(t *testing.T) {
	img := overlay(t, "lvm2", part{"dos", 440, 72})
	res, err := Probe(img, img.Size, Options{})
	if err != nil || res.Content != nil || res.Table == nil || res.Table.Type != "dos" {
		t.Errorf("got %v, error %v", res, err)
	}
}

func TestOffset(t *testing.T) {
	img := open(t, "dosfs")
	const mib = 1 << 20
	for _, tt := range []struct {
		o    Options
		want string
	}{
		{Options{}, ""},
		{Options{Offset: mib}, "my_ext2"},
		{Options{Offset: mib, Size: mib}, "my_ext2"},
		{Options{Offset: mib, Size: 1024}, "none"},
		{Options{Offset: 9 * mib}, "none"},
	} {
		res, err := Probe(img, img.Size, tt.o)
		got := "none"
		if err == nil {
			got = Get(res.Tags(), "LABEL")
		}
		if got != tt.want {
			t.Errorf("%+v: got %q, want %q (error %v)", tt.o, got, tt.want, err)
		}
	}
	if _, err := Probe(img, img.Size, Options{Offset: -1}); err == nil || errors.Is(err, ErrNone) {
		t.Errorf("negative offset: error %v", err)
	}
}

func TestTable(t *testing.T) {
	const id = "12345678-9abc-def0-1234-56789abcdef0"
	for _, tt := range []struct {
		name   string
		sector int
		want   []Partition
	}{
		{"dos", 0, []Partition{
			{Number: 1, Start: 2048, Size: 2048, Type: "0x83", UUID: "1234abcd-01", Flags: 0x80},
			{Number: 2, Start: 4096, Size: 8192, Type: "0x5", UUID: "1234abcd-02"},
			{Number: 5, Start: 5120, Size: 1024, Type: "0x82", UUID: "1234abcd-05"},
			{Number: 6, Start: 7168, Size: 1024, Type: "0x7", UUID: "1234abcd-06"},
		}},
		{"gpt", 0, []Partition{
			{Number: 1, Start: 2048, Size: 2048, Type: "0fc63daf-8483-4772-8e79-3d69d8477de4", UUID: id, Name: "first part"},
			{Number: 2, Start: 4096, Size: 2048, Type: "c12a7328-f81f-11d2-ba4b-00a0c93ec93b", Name: "Größe", Flags: 4},
		}},
		{"gpt4k", 0, nil},
		{"gpt4k", 4096, []Partition{{Number: 1, Start: 2048, Size: 2048, Type: "0fc63daf-8483-4772-8e79-3d69d8477de4"}}},
	} {
		img := open(t, tt.name)
		table, err := ReadTable(img, img.Size, Options{SectorSize: tt.sector})
		if err != nil {
			t.Errorf("%s: %v", tt.name, err)
			continue
		}
		got := slices.Clone(table.Partitions)
		for i := range got {
			if i < len(tt.want) && tt.want[i].UUID == "" && len(got[i].UUID) == 36 {
				// sfdisk made it at random.
				got[i].UUID = ""
			}
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s with sectors of %d:\ngot  %+v\nwant %+v", tt.name, tt.sector, got, tt.want)
		}
	}
}

// TestChainEnds checks a chain of logical partitions that leads to itself.
func TestChainEnds(t *testing.T) {
	img := open(t, "dos")
	link := make([]byte, 16)
	link[4] = 5
	link[12] = 1
	if _, err := img.WriteAt(link, 4096*512+bootEntries+16); err != nil {
		t.Fatal(err)
	}
	table, err := ReadTable(img, img.Size, Options{})
	if err != nil || len(table.Partitions) != 3 {
		t.Errorf("got %v, error %v", table, err)
	}
}

// counter counts the bytes that a probe reads.
type counter struct {
	io.ReaderAt
	n int
}

func (c *counter) ReadAt(b []byte, off int64) (int, error) {
	c.n += len(b)
	return c.ReaderAt.ReadAt(b, off)
}

// TestLimit checks that a content cannot make a probe read without end.
func TestLimit(t *testing.T) {
	// Each byte looks like a jump, a size or the number of a sector.
	for _, fill := range []byte{0x01, 0x55, 0xee, 0xff} {
		c := &counter{ReaderAt: filled(fill)}
		_, _ = Probe(c, 1<<50, Options{})
		if c.n > maxPages*pageSize {
			t.Errorf("%#x: read %d bytes", fill, c.n)
		}
	}
}

type filled byte

func (f filled) ReadAt(b []byte, _ int64) (int, error) {
	for i := range b {
		b[i] = byte(f)
	}
	return len(b), nil
}

type broken struct{ error }

func (b broken) ReadAt([]byte, int64) (int, error) { return 0, b.error }

func TestReadError(t *testing.T) {
	want := errors.New("bad disk")
	if _, err := Probe(broken{want}, 1<<20, Options{}); !errors.Is(err, want) {
		t.Errorf("Probe: error %v", err)
	}
	if _, err := ReadTable(broken{want}, 1<<20, Options{}); !errors.Is(err, want) {
		t.Errorf("ReadTable: error %v", err)
	}
}

// TestAligned checks that a probe reads whole pages, which a disk of Windows
// and of the BSD systems needs.
func TestAligned(t *testing.T) {
	img := open(t, "dosfs")
	_, err := Probe(aligned{t, img}, img.Size, Options{Offset: 1<<20 - 512})
	if !errors.Is(err, ErrNone) {
		t.Errorf("error %v", err)
	}
}

type aligned struct {
	t *testing.T
	r io.ReaderAt
}

func (a aligned) ReadAt(b []byte, off int64) (int, error) {
	if off%pageSize != 0 || len(b)%pageSize != 0 {
		a.t.Errorf("read of %d bytes at %d", len(b), off)
	}
	return a.r.ReadAt(b, off)
}

// FuzzProbe changes the samples. It looks for a panic and for a probe that
// reads too much.
func FuzzProbe(f *testing.F) {
	names := samples.Names()
	for i := range names {
		f.Add(uint8(i), uint32(1024), []byte{0xff, 0xff}, uint16(0))
		f.Add(uint8(i), uint32(0x2c), []byte{1, 2, 3, 4}, uint16(4096))
	}
	cache := make(map[string]*samples.Image)
	f.Fuzz(func(t *testing.T, n uint8, at uint32, patch []byte, sector uint16) {
		name := names[int(n)%len(names)]
		if cache[name] == nil {
			cache[name] = open(t, name)
		}
		img := cache[name].Clone()
		if len(img.Pages) > 0 && len(patch) <= 512 {
			// The change goes into one of the pages with data.
			list := make([]int64, 0, len(img.Pages))
			for p := range img.Pages {
				list = append(list, p)
			}
			slices.Sort(list)
			off := list[int(at>>12)%len(list)]*4096 + int64(at&4095)
			_, _ = img.WriteAt(patch, off)
		}
		for _, size := range []int64{img.Size, 0, img.Size / 2} {
			c := &counter{ReaderAt: img}
			o := Options{SectorSize: int(sector)}
			if res, err := Probe(c, size, o); err == nil {
				res.Tags()
			}
			_, _ = ReadTable(c, size, o)
			if c.n > 2*maxPages*pageSize {
				t.Errorf("read %d bytes", c.n)
			}
		}
	})
}

// FuzzRaw probes bytes that are not of a sample.
func FuzzRaw(f *testing.F) {
	f.Add([]byte("LABELONE"), uint16(512))
	f.Fuzz(func(t *testing.T, b []byte, at uint16) {
		img := &samples.Image{Size: 1 << 20, Pages: make(map[int64][]byte)}
		_, _ = img.WriteAt(b[:min(len(b), 1<<16)], int64(at))
		_, _ = Probe(img, img.Size, Options{})
	})
}
