package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xo/hail/internal/idlist"
)

const head = "#\n# Version: 2026.01.02\n# Date:    2026-01-02 03:15:02\n#\n\n"

// small is a source whose list can be short.
var small = source{name: "x.ids", dir: "xids", cards: true, unused: []string{"HUT"}, vendors: 2, devices: 1, classes: 1}

const body = "0001  First\n# a comment\n\t0002  A dev\u200cice\n\t\t0003 0004  A card\n0005  Second\r\n" +
	"C 02  Network\n\t00  Ethernet\n\t\t01  Form\nHUT 07  Keyboard\n\t034  \xb4 in another set of characters\nVT 0201  Camera\n"

func TestConvert(t *testing.T) {
	const parts = "C 02  Network\n\t00  Ethernet\n\t\t01  Form\nVT 0201  Camera\n"
	for cards, want := range map[bool]string{
		true:  "0001  First\n\t0002  A device\n\t\t0003 0004  A card\n0005  Second\n" + parts,
		false: "0001  First\n\t0002  A device\n0005  Second\n" + parts,
	} {
		src := small
		src.cards = cards
		data := head + body
		if !cards {
			// The third level of usb.ids has one number.
			data = strings.Replace(data, "0003 0004", "0003", 1)
		}
		l, err := src.convert([]byte(data))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := idlist.Unpack(string(l.packed)); err != nil || got != want {
			t.Errorf("got %q and %v, want %q", got, err, want)
		}
		if l.version != "2026.01.02" || l.updated != "2026-01-02" || l.count != [3]int{2, 1, 1} {
			t.Errorf("got the version %s of %s, and %v lines", l.version, l.updated, l.count)
		}
		if v := string(src.versionFile(l)); !strings.Contains(v, "package xids\n") || !strings.Contains(v, `Updated = "2026-01-02"`) {
			t.Errorf("got the file\n%s", v)
		}
	}
	for name, data := range map[string]string{
		"no version":              strings.Replace(head, "Version", "V", 1) + body,
		"no date":                 strings.Replace(head, "Date", "D", 1) + body,
		"a month 13":              strings.Replace(head, "2026-01-02 ", "2026-13-02 ", 1) + body,
		"a page of HTML":          head + "<html>\n",
		"a list that ends early":  head + "0001  First\n",
		"no classes":              head + "0001  First\n\t0002  A device\n0005  Second\n",
		"a control character":     head + body + "C 03  A\x1b[31m\n",
		"a control character, C1": head + body + "C 03  A\u009b31m\n",
		"other characters":        head + body + "C 03  \xb4\n",
		"no name":                 head + body + "C 03\n",
		"an unknown key":          head + body + "c 03  A\n",
		"a card with one number":  head + strings.Replace(body, "0003 0004", "0003", 1),
		"a level too deep":        head + "0001  First\n\t\t0003 0004  A card\n" + body,
		"a device first":          head + "\t0002  A device\n" + body,
		"a vendor after a class":  head + body + "0006  Third\n\t0007 0008  A\n",
	} {
		if _, err := small.convert([]byte(data)); err == nil {
			t.Errorf("%s gives no error", name)
		}
	}
}

// TestRead refuses a file whose size no list has.
func TestRead(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pci.ids"), []byte(head+body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(context.Background(), dir, dir); err == nil {
		t.Error("a short file gives no error")
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 1 {
		t.Errorf("the broken list left %v", files)
	}
}

// TestSame compares the committed lists with those of the host, when the host has
// lists of the same version. It compares the text, because the packed bytes can
// change with the release of Go.
func TestSame(t *testing.T) {
	for _, src := range sources {
		t.Run(src.name, func(t *testing.T) {
			data, err := src.read(context.Background(), "/usr/share/hwdata")
			if err != nil {
				t.Skip("this host has no list")
			}
			l, err := src.convert(data)
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join("../../../applets/internal/sysdev", src.dir)
			if v, err := os.ReadFile(filepath.Join(dir, "updated.go")); err != nil || string(v) != string(src.versionFile(l)) {
				t.Skipf("the list of this host is of %s, and that of hail is another one: %v", l.updated, err)
			}
			b, err := os.ReadFile(filepath.Join(dir, "list.gz"))
			if err != nil {
				t.Fatal(err)
			}
			if got, err := idlist.Unpack(string(b)); err != nil || got != l.text {
				t.Errorf("the committed list is not what the command writes: %v", err)
			}
		})
	}
}
