package term

import "testing"

func TestKeyReader(t *testing.T) {
	t.Parallel()
	press := func(units ...uint16) []keyRecord {
		l := make([]keyRecord, 0, 2*len(units))
		for _, u := range units {
			l = append(l, keyRecord{down: true, repeat: 1, unit: u}, keyRecord{unit: u})
		}
		return l
	}
	for _, tt := range []struct {
		name string
		keys []keyRecord
		want string
	}{
		{"letters", press('a', 0xe9, 0x65e5), "aé日"},
		{"an arrow", press(0x1b, '[', 'A'), "\x1b[A"},
		{"a repeat", []keyRecord{{down: true, repeat: 3, unit: 'x'}}, "xxx"},
		{"a pair", press(0xd83d, 0xde00), "😀"},
		{"half a pair", press(0xd83d, 'a'), "\ufffda"},
		{"two first halves", press(0xd83d, 0xd83d, 0xde00), "\ufffd😀"},
		{"a second half", press(0xde00), "\ufffd"},
		{"shift alone", []keyRecord{{down: true, repeat: 1, virtual: 0x10}}, ""},
		{"Ctrl-Space", []keyRecord{{down: true, repeat: 1, virtual: virtualSpace, control: 0x8}}, "\x00"},
		{"Ctrl-Alt-2 of a layout", []keyRecord{{down: true, repeat: 1, virtual: virtualTwo, control: 0x9}}, ""},
		{"Alt with digits", []keyRecord{{down: true, repeat: 1, virtual: virtualMenu}, {virtual: virtualMenu, unit: 0xe9}}, "é"},
	} {
		var r keyReader
		var got []byte
		for _, k := range tt.keys {
			got = r.add(got, k)
		}
		if string(got) != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}
