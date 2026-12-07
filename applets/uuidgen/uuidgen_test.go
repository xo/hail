package uuidgen

import (
	"bytes"
	"context"
	"crypto/rand"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of uuidgen and compares the answers with
// uuidgen of util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Uuidgen)
}

// TestForms checks the version and the variant of the UUIDs that differ
// on each run.
func TestForms(t *testing.T) {
	tests := []struct {
		args    []string
		version string
		count   int
	}{
		{nil, "4", 1},
		{[]string{"-r"}, "4", 1},
		{[]string{"-t"}, "1", 1},
		{[]string{"-6"}, "6", 1},
		{[]string{"-7"}, "7", 1},
		{[]string{"-C", "3", "-t"}, "1", 3},
		{[]string{"-C", " +2"}, "4", 2},
		{[]string{"extra"}, "4", 1},
	}
	for _, test := range tests {
		var out, errOut bytes.Buffer
		inv := &applet.Invocation{
			Args:   append([]string{"uuidgen"}, test.args...),
			Stdin:  strings.NewReader(""),
			Stdout: &out,
			Stderr: &errOut,
			Host:   applet.SystemHost(),
		}
		res := Uuidgen.Run(context.Background(), inv)
		if res.Status != 0 || errOut.Len() != 0 {
			t.Fatalf("%v: status %d, stderr %q", test.args, res.Status, errOut.String())
		}
		re := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-` + test.version + `[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
		lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
		if len(lines) != test.count {
			t.Fatalf("%v: got %d lines, want %d", test.args, len(lines), test.count)
		}
		seen := map[string]bool{}
		for _, line := range lines {
			if !re.MatchString(line) {
				t.Errorf("%v: %q is not of version %s", test.args, line, test.version)
			}
			if seen[line] {
				t.Errorf("%v: %q twice", test.args, line)
			}
			seen[line] = true
		}
	}
}

// TestTime checks that the UUIDs of versions 1, 6 and 7 hold the time,
// and that two in the same tick of the clock still differ and keep their
// order.
func TestTime(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	g := &Generator{Rand: rand.Reader}
	a, _ := g.New('6', now)
	b, _ := g.New('6', now)
	if a.String() >= b.String() {
		t.Errorf("version 6 out of order: %s, %s", a, b)
	}
	v1, _ := g.New('t', now)
	ts := int64(v1[6]&0x0f)<<56 | int64(v1[7])<<48 | int64(v1[4])<<40 | int64(v1[5])<<32 |
		int64(v1[0])<<24 | int64(v1[1])<<16 | int64(v1[2])<<8 | int64(v1[3])
	if got := time.Unix(0, (ts-gregorian)*100).UTC(); got.Sub(now) > time.Microsecond {
		t.Errorf("version 1 holds %v, want %v", got, now)
	}
	if v1[10]&1 == 0 {
		t.Errorf("node %x lacks the bit of multicast", v1[10:])
	}
	v7, _ := g.New('7', now)
	ms := int64(v7[0])<<40 | int64(v7[1])<<32 | int64(v7[2])<<24 | int64(v7[3])<<16 | int64(v7[4])<<8 | int64(v7[5])
	if ms != now.UnixMilli() {
		t.Errorf("version 7 holds %d, want %d", ms, now.UnixMilli())
	}
}
