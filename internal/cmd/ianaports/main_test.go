package main

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const head = `<registry xmlns="http://www.iana.org/assignments" id="service-names-port-numbers"><updated>2026-01-02</updated>`

func TestConvert(t *testing.T) {
	text, updated, err := convert(strings.NewReader(head + `
<record><name>ssh</name><protocol>tcp</protocol><number>22</number></record>
<record><protocol>tcp</protocol><number>4</number><description>Unassigned</description></record>
<record><name>x11</name><protocol>tcp</protocol><number>6000-6002</number></record>
<record><name>only-a-name</name><protocol>tcp</protocol></record>
</registry>`))
	if want := "ssh\t22/tcp\nx11\t6000/tcp\nx11\t6001/tcp\nx11\t6002/tcp\n"; err != nil || string(text) != want || updated != "2026-01-02" {
		t.Errorf("got %q of %s, %v", text, updated, err)
	}
	for name, s := range map[string]string{
		"another registry": `<registry id="protocols"><updated>2026-01-02</updated></registry>`,
		"no date":          `<registry id="service-names-port-numbers"></registry>`,
		"a space":          head + `<record><name>a b</name><protocol>tcp</protocol><number>1</number></record></registry>`,
		"a large range":    head + `<record><name>a</name><protocol>tcp</protocol><number>1-65535</number></record></registry>`,
		"a range down":     head + `<record><name>a</name><protocol>tcp</protocol><number>9-3</number></record></registry>`,
		"no port":          head + `<record><name>a</name><protocol>tcp</protocol><number>99999</number></record></registry>`,
	} {
		if _, _, err := convert(strings.NewReader(s)); err == nil {
			t.Errorf("%s gives no error", name)
		}
	}
}

// folder is the folder of the committed files.
const folder = "../../../applets/internal/services/iana"

// TestSame checks that the committed files hold what the command writes, on a
// host that has the registry of the same date. It compares the text and not
// the compressed bytes, which can change with the release of Go.
func TestSame(t *testing.T) {
	const source = "/usr/share/iana-etc/port-numbers.iana"
	f, err := os.Open(source)
	if err != nil {
		t.Skip("this host has no copy of the registry")
	}
	want, updated, err := convert(f)
	_ = f.Close()
	if err != nil {
		t.Fatal(err)
	}
	date, err := os.ReadFile(filepath.Join(folder, "updated.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(date, dateFile(updated)) {
		t.Skipf("the registry of this host is of %s, and that of hail is another one", updated)
	}
	dir := t.TempDir()
	if err := run(source, dir); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{dir, folder} {
		if got := unpack(t, filepath.Join(d, "ports.gz")); !bytes.Equal(got, want) {
			t.Errorf("ports.gz of %s is not what the command writes", d)
		}
	}
}

// unpack returns the text of the file name, which gzip compressed.
func unpack(t *testing.T, name string) []byte {
	t.Helper()
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
