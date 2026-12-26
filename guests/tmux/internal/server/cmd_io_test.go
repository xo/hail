package server

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseDelay(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		text string
		want time.Duration
		ok   bool
	}{
		{"0", 0, true},
		{"1.5", 1500 * time.Millisecond, true},
		{" \t+2", 2 * time.Second, true},
		{".25", 250 * time.Millisecond, true},
		{"0x10", 16 * time.Second, true},
		{"0x1p1", 2 * time.Second, true},
		{"1e2", 100 * time.Second, true},
		{"2147483647", 2147483647 * time.Second, true},
		{"2147483648", 0, false},
		{"", 0, false},
		{"-1", 0, false},
		{"1 ", 0, false},
		{"1_0", 0, false},
		{"nan", 0, false},
		{"inf", 0, false},
		{"1x", 0, false},
	} {
		if got, ok := parseDelay(tt.text); got != tt.want || ok != tt.ok {
			t.Errorf("parseDelay(%q) = %v, %v, want %v, %v", tt.text, got, ok, tt.want, tt.ok)
		}
	}
}

func FuzzParseDelay(f *testing.F) {
	for _, s := range []string{"1", "0x1p-3", "nan", " +1e9", "1_0", "-0"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		if d, ok := parseDelay(text); d < 0 || !ok && d != 0 {
			t.Errorf("parseDelay(%q) = %v, %v", text, d, ok)
		}
	})
}

func TestGlob(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, name := range []string{"b.conf", "a.conf", ".h.conf", "x[1].conf", "d/a.conf", "e/a.conf"} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	root := filepath.ToSlash(dir)
	for _, tt := range []struct {
		pattern string
		want    []string
	}{
		{"*.conf", []string{"a.conf", "b.conf", "x[1].conf"}},
		{".*.conf", []string{".h.conf"}},
		{"[ab].conf", []string{"a.conf", "b.conf"}},
		{"*/a.conf", []string{"d/a.conf", "e/a.conf"}},
		{"d//a.conf", []string{"d//a.conf"}},
		{"d/", []string{"d/"}},
		{"none", nil},
		{"none/*", nil},
		{"a.conf/x", nil},
		{quoteGlob("x[1].conf"), []string{"x[1].conf"}},
		{"x[1].conf", nil},
	} {
		got := glob(quoteGlob(root) + "/" + tt.pattern)
		for i := range got {
			got[i] = strings.TrimPrefix(got[i], root+"/")
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("glob(%q) = %q, want %q", tt.pattern, got, tt.want)
		}
	}
}

// FuzzUnquoteGlob checks that a quoted path is a pattern for only itself.
func FuzzUnquoteGlob(f *testing.F) {
	for _, s := range []string{"a", "[x]", `a\`, "*?", "\xff", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, path string) {
		unquoteGlob(path)
		if got, ok := unquoteGlob(quoteGlob(path)); !ok || got != path {
			t.Errorf("unquoteGlob(quoteGlob(%q)) = %q, %v", path, got, ok)
		}
	})
}

func TestAccessList(t *testing.T) {
	t.Parallel()
	var l accessList
	for _, id := range []accessID{{id: 5}, {group: true, id: 1}, {id: 0}, {id: 7}, {id: 5}} {
		l.allow(id, "")
	}
	want := []accessID{{id: 0}, {id: 5}, {id: 7}, {group: true, id: 1}}
	got := make([]accessID, len(l))
	for i, a := range l {
		got[i] = a.accessID
	}
	if !slices.Equal(got, want) {
		t.Errorf("the list is %v, want %v", got, want)
	}
	l.deny(accessID{id: 5})
	l.deny(accessID{id: 9})
	if len(l) != 3 || l.find(accessID{id: 5}) != nil || l.find(accessID{group: true, id: 1}) == nil {
		t.Errorf("the list after two calls of deny has %d entries", len(l))
	}
}

func TestClientAccess(t *testing.T) {
	t.Parallel()
	s := &server{uid: 1000}
	s.access.allow(accessID{id: 1000}, "owner")
	s.access.allow(accessID{group: true, id: 50}, "team").readOnly = true
	s.access.allow(accessID{id: 1001}, "writer")
	for _, tt := range []struct {
		name     string
		uid, gid int
		ok       bool
		readOnly bool
	}{
		{"the owner", 1000, 1000, true, false},
		{"one of the group", 1002, 50, true, true},
		{"a user before the group", 1001, 50, true, false},
		{"a stranger", 1002, 51, false, false},
		{"no group", 1002, -1, false, false},
		{"nobody knows", -1, 50, false, false},
	} {
		c := &client{srv: s, uid: tt.uid, gid: tt.gid}
		c.checkAccess()
		if ok := c.flags&clientExit == 0; ok != tt.ok {
			t.Errorf("%s: access is %v, want %v", tt.name, ok, tt.ok)
		}
		if readOnly := c.flags&clientReadOnly != 0; readOnly != tt.readOnly {
			t.Errorf("%s: read only is %v, want %v", tt.name, readOnly, tt.readOnly)
		}
	}
}
