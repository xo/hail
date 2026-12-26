package feature

import "testing"

func TestParse(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ list, on, off string }{
		{"256", "256", ""},
		{"rgb:title,sync", "RGB,sync,title", ""},
		{"title,title@", "", "title"},
		{"title@,title", "", "title"},
		{"title,nothing,sync", "title", ""},
		{"title,,sync", "title", ""},
		{"", "", ""},
	} {
		var on, off Set
		if Parse(test.list, ":,", &on, &off); on.String() != test.on || off.String() != test.off {
			t.Errorf("%q: expected %q and %q, got: %q and %q", test.list, test.on, test.off, on, off)
		}
	}
	on := Set(1)
	if Parse("256@,256", ",", &on, nil); on != 1 {
		t.Errorf("expected the feature again, got: %v", on)
	}
}

func TestEachDefaultIsAFeature(t *testing.T) {
	t.Parallel()
	for name, list := range defaults {
		var on Set
		if Parse(list, ",", &on, nil); len(on.String()) != len(list) {
			t.Errorf("%s: expected %q, got: %q", name, list, on)
		}
	}
	if len(table) != 28 {
		t.Errorf("expected 28 features, got: %d", len(table))
	}
}
