package slabs

import (
	"slices"
	"strings"
	"syscall"
	"testing"
)

func TestParse(t *testing.T) {
	const (
		head = "slabinfo - version: 2.1\n# name            <active_objs> <num_objs>\n"
		tail = " : tunables    0    0    0 : slabdata     3     4      0\n"
	)
	want := Cache{Name: "x", Active: 1, Objects: 5, Size: 100, PerSlab: 6, Pages: 2, ActiveSlabs: 3, Slabs: 4}
	for _, test := range []struct {
		text string
		want []Cache
		err  error
	}{
		{head + "x 1 5 100 6 2" + tail, []Cache{want}, nil},
		{head + "x 1 5 100 6 2" + tail + "# more\nx 1 5 100 6 2" + tail, []Cache{want, want}, nil},
		{strings.Replace(head, "2.1", "2.0 (statistics)", 1) + "x 1 5 100 6 2" + strings.TrimSuffix(tail, "\n") + " : globalstat 1", []Cache{want}, nil},
		{head, nil, nil},
		{"", nil, syscall.EINVAL},
		{"x 1 5 100 6 2" + tail, nil, syscall.ERANGE},
		{strings.Replace(head, "2.1", "1.1", 1), nil, syscall.ERANGE},
		{head + "x 1 5 100 6 2\n", nil, syscall.ERANGE},
		{head + "\n", nil, syscall.ERANGE},
		{head + "x 1 5 z 6 2" + tail, nil, syscall.ERANGE},
		{head + strings.Repeat("x", 128) + " 1 5 100 6 2" + tail, nil, syscall.ERANGE},
	} {
		if got, err := Parse(test.text); err != test.err || !slices.Equal(got, test.want) {
			t.Errorf("Parse(%q) = %+v, %v, want %+v, %v", test.text, got, err, test.want, test.err)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add("slabinfo - version: 2.1\n#\nx 1 5 100 6 2 : tunables 0 0 0 : slabdata 3 4 0\n\n")
	f.Fuzz(func(t *testing.T, s string) { _, _ = Parse(s) })
}
