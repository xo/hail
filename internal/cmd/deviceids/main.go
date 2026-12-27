// Command deviceids writes the lists of the names of devices that hail carries
// for lspci and lsusb (D125, W301). It is not part of hail.
//
// Run it from the root of the repository. It fetches pci.ids of the PCI ID
// Project and usb.ids of the USB ID Repository:
//
//	go run ./internal/cmd/deviceids
//
// With --from, it reads the two files from a folder and fetches nothing:
//
//	go run ./internal/cmd/deviceids --from /usr/share/hwdata
//
// It makes sure that each list is whole and has the form of a list. Then it
// writes list.gz and updated.go into applets/internal/sysdev/pciids and
// applets/internal/sysdev/usbids. The same list gives the same files with the
// same release of Go. The comments of a list, and the parts that no applet
// reads, do not go into list.gz.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/xo/ox"
	"github.com/xo/ox/otx"

	"github.com/xo/hail/internal/idlist"
)

func main() {
	ox.Run(
		ox.Usage("deviceids", "writes the lists of the names of devices that hail carries"),
		ox.Flags().
			String("from", "a folder with pci.ids and usb.ids, to fetch nothing").
			String("out", "the folder of the packages", ox.Default("applets/internal/sysdev")),
		ox.Exec(func(ctx context.Context) error {
			return run(ctx, otx.String(ctx, "from"), otx.String(ctx, "out"))
		}),
	)
}

// source is a list that hail carries.
type source struct {
	// name is the name of the file, and dir the folder of its package.
	name, dir string
	// url is where the project publishes the list.
	url string
	// cards tells that the applet reads the lines of the third level below a
	// vendor. lsusb does not read them.
	cards bool
	// unused holds the parts that the applet does not read, by the first word
	// of their lines.
	unused []string
	// vendors, devices and classes are the least of each that a whole list has.
	vendors, devices, classes int
}

var sources = []source{
	{
		name: "pci.ids", dir: "pciids", url: "https://pci-ids.ucw.cz/v2.2/pci.ids", cards: true,
		vendors: 2000, devices: 15000, classes: 15,
	},
	{
		// http://www.linux-usb.org has the same file. Its certificate had
		// expired on 2026-12-27.
		name: "usb.ids", dir: "usbids", url: "https://usb-ids.gowdy.us/usb.ids",
		unused:  []string{"BIAS", "HUT", "L", "PHY", "R"},
		vendors: 3000, devices: 18000, classes: 20,
	},
}

// The bounds of the size of a list.
const (
	minSize = 500 << 10
	maxSize = 16 << 20
)

// run writes each list. It writes nothing when one of them is broken.
func run(ctx context.Context, from, out string) error {
	made := make([]list, len(sources))
	for i, src := range sources {
		data, err := src.read(ctx, from)
		if err != nil {
			return fmt.Errorf("reading %s: %w", src.name, err)
		}
		if made[i], err = src.convert(data); err != nil {
			return fmt.Errorf("converting %s: %w", src.name, err)
		}
	}
	for i, src := range sources {
		dir := filepath.Join(out, src.dir)
		if err := os.WriteFile(filepath.Join(dir, "list.gz"), made[i].packed, 0o644); err != nil {
			return fmt.Errorf("writing the list: %w", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "updated.go"), src.versionFile(made[i]), 0o644); err != nil {
			return fmt.Errorf("writing the version: %w", err)
		}
		fmt.Printf("%s %s: %d vendors, %d devices, %d cards, %d bytes\n",
			src.name, made[i].version, made[i].count[0], made[i].count[1], made[i].count[2], len(made[i].packed))
	}
	return nil
}

var (
	errStatus = errors.New("unexpected status")
	errSize   = errors.New("unexpected size")
	errForm   = errors.New("not the form of a list")
	errShort  = errors.New("the list is not whole")
)

// read returns the list, from the folder from or from the project.
func (src source) read(ctx context.Context, from string) ([]byte, error) {
	if from != "" {
		f, err := os.Open(filepath.Join(from, src.name))
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return readAll(f)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.url, nil)
	if err != nil {
		return nil, err
	}
	// A redirect must not leave https.
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) > 5 {
			return fmt.Errorf("going to %s: %w", req.URL, errStatus)
		}
		return nil
	}}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetching %s: %w %s", src.url, errStatus, res.Status)
	}
	return readAll(res.Body)
}

// readAll reads a file of a size that a list can have.
func readAll(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxSize+1))
	if err != nil {
		return nil, err
	}
	if len(b) < minSize || len(b) > maxSize {
		return nil, fmt.Errorf("%w of %d bytes or more", errSize, len(b))
	}
	return b, nil
}

// list is a list in the form that hail carries.
type list struct {
	// version and updated come from the head of the list.
	version, updated string
	// text is the part of the list that hail carries, and packed is the file
	// list.gz.
	text   string
	packed []byte
	// count holds the number of the vendors, the devices and the cards.
	count [3]int
}

var (
	versionLine = regexp.MustCompile(`(?m)^#\s*Version:\s*(\d{4}\.\d\d\.\d\d)\s*$`)
	dateLine    = regexp.MustCompile(`(?m)^#\s*Date:\s*(\d{4}-\d\d-\d\d) `)
	vendorKey   = regexp.MustCompile(`^[0-9a-f]{4}$`)
	cardKey     = regexp.MustCompile(`^[0-9a-f]{4} [0-9a-f]{4}$`)
	// partKey matches a line of another part, such as "C 02" or "HID 21".
	partKey = regexp.MustCompile(`^[A-Z]+ [0-9a-f]{1,4}$`)
	// belowKey matches a line below it.
	belowKey = regexp.MustCompile(`^[0-9a-f]{1,4}$`)
)

// convert checks the list data and packs it.
func (src source) convert(data []byte) (list, error) {
	var l list
	head := data[:min(len(data), 4096)]
	version, date := versionLine.FindSubmatch(head), dateLine.FindSubmatch(head)
	if version == nil || date == nil {
		return l, fmt.Errorf("%w: it has no version or no date", errForm)
	}
	l.version, l.updated = string(version[1]), string(date[1])
	if _, err := time.Parse(time.DateOnly, l.updated); err != nil {
		return l, fmt.Errorf("reading the date: %w", err)
	}
	var c checker
	n := 0
	for line := range strings.Lines(string(data)) {
		n++
		line = strings.TrimRight(line, "\r\n")
		rest := strings.TrimLeft(line, "\t")
		if strings.TrimSpace(rest) == "" || rest[0] == '#' {
			continue
		}
		if err := c.line(src, len(line)-len(rest), rest); err != nil {
			return l, fmt.Errorf("reading line %d, %q: %w", n, line, err)
		}
	}
	l.count = c.count
	if c.count[0] < src.vendors || c.count[1] < src.devices || c.classes < src.classes {
		return l, fmt.Errorf("%w: %d vendors, %d devices and %d classes", errShort, c.count[0], c.count[1], c.classes)
	}
	l.text = c.vendors.String() + c.parts.String()
	var err error
	if l.packed, err = idlist.Pack(l.text); err != nil {
		return l, err
	}
	// The reader of hail must give back what went in.
	text, err := idlist.Unpack(string(l.packed))
	if err != nil {
		return l, err
	}
	if text != l.text {
		return l, fmt.Errorf("%w: the packed list has another text", errForm)
	}
	return l, nil
}

// checker checks the lines of a list and collects those that hail carries.
type checker struct {
	// vendors holds the lines of the vendors and below, and parts the others.
	vendors, parts strings.Builder
	// depth is the level of the last line, or 0 before the first one.
	depth int
	// started tells that a line of the first level came. inPart tells that the
	// last one was no vendor, and skip that no applet reads its part.
	started, inPart, skip bool
	// count holds the number of the vendors, the devices and the cards.
	count   [3]int
	classes int
}

// line takes the line text of the level depth, without its tabs.
func (c *checker) line(src source, depth int, text string) error {
	key, name, ok := strings.Cut(text, "  ")
	if !ok || name == "" {
		return fmt.Errorf("%w: no name", errForm)
	}
	if depth > 2 || depth > c.depth+1 || depth > 0 && !c.started {
		return fmt.Errorf("%w: no line above it", errForm)
	}
	c.depth, c.started = depth, true
	if depth == 0 {
		c.inPart = !vendorKey.MatchString(key)
		kind, _, _ := strings.Cut(key, " ")
		c.skip = slices.Contains(src.unused, kind)
	}
	if c.skip {
		return nil
	}
	want, out := vendorKey, &c.vendors
	switch {
	case c.inPart && depth == 0:
		want, out = partKey, &c.parts
	case c.inPart:
		want, out = belowKey, &c.parts
	case depth == 2 && src.cards:
		want = cardKey
	}
	if !want.MatchString(key) {
		return fmt.Errorf("%w: an unknown key", errForm)
	}
	switch {
	case !c.inPart:
		c.count[depth]++
	case depth == 0 && strings.HasPrefix(key, "C "):
		c.classes++
	}
	if !c.inPart && depth == 2 && !src.cards {
		return nil
	}
	if !utf8.ValidString(text) {
		return fmt.Errorf("%w: not UTF-8", errForm)
	}
	if strings.ContainsFunc(text, unicode.IsControl) {
		return fmt.Errorf("%w: a control character", errForm)
	}
	// A character that only tells how to draw others, such as a joiner of no
	// width, adds nothing to a name.
	text = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, text)
	out.WriteString(strings.Repeat("\t", depth) + text + "\n")
	return nil
}

// versionFile returns the file updated.go for the list l.
func (src source) versionFile(l list) []byte {
	return fmt.Appendf(nil, `// Code generated by internal/cmd/deviceids. DO NOT EDIT.

package %s

// Version is the version of %[2]s that list.gz holds, and Updated is its date.
const (
	Version = %[3]q
	Updated = %[4]q
)
`, src.dir, src.name, l.version, l.updated)
}
