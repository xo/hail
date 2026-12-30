package applet

import (
	"encoding/binary"
	"reflect"
	"slices"
	"testing"
	"unicode/utf16"
)

// inotifyRecord returns a record of inotify with the name padded to n bytes.
func inotifyRecord(id int32, mask WatchMask, cookie uint32, name string, n int) []byte {
	b := binary.NativeEndian.AppendUint32(nil, uint32(id))
	b = binary.NativeEndian.AppendUint32(b, uint32(mask))
	b = binary.NativeEndian.AppendUint32(b, cookie)
	b = binary.NativeEndian.AppendUint32(b, uint32(n))
	return append(b, append([]byte(name), make([]byte, n-len(name))...)...)
}

// change returns a record of FILE_NOTIFY_INFORMATION. last is true for the
// last one.
func change(action uint32, name string, last bool) []byte {
	u := utf16.Encode([]rune(name))
	size := (12 + 2*len(u) + 3) &^ 3
	next := uint32(size)
	if last {
		next = 0
	}
	b := binary.LittleEndian.AppendUint32(nil, next)
	b = binary.LittleEndian.AppendUint32(b, action)
	b = binary.LittleEndian.AppendUint32(b, uint32(2*len(u)))
	for _, c := range u {
		b = binary.LittleEndian.AppendUint16(b, c)
	}
	return append(b, make([]byte, size-len(b))...)
}

func TestDecodeInotify(t *testing.T) {
	b := slices.Concat(
		inotifyRecord(1, WatchCreate|WatchIsDir, 0, "sub", 16),
		inotifyRecord(1, WatchMovedFrom, 7, "a", 16),
		inotifyRecord(-1, WatchOverflow, 0, "", 0),
	)
	want := []WatchEvent{
		{ID: 1, Mask: WatchCreate | WatchIsDir, Name: "sub"},
		{ID: 1, Mask: WatchMovedFrom, Cookie: 7, Name: "a"},
		{ID: -1, Mask: WatchOverflow},
	}
	got, err := decodeInotify(b)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("decodeInotify = %+v, %v, want %+v", got, err, want)
	}
	for _, n := range []int{1, 15, 20, len(b) - 1} {
		if got, err := decodeInotify(b[:n]); err == nil {
			t.Errorf("%d bytes give %+v and no error", n, got)
		}
	}
}

func TestDecodeDirChanges(t *testing.T) {
	b := slices.Concat(change(fileActionAdded, "a", false), change(fileActionRenamedOld, "naïve 😀", false), change(fileActionModified, "b.txt", true))
	want := []dirChange{{fileActionAdded, "a"}, {fileActionRenamedOld, "naïve 😀"}, {fileActionModified, "b.txt"}}
	got, err := decodeDirChanges(b)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("decodeDirChanges = %+v, %v, want %+v", got, err, want)
	}
	for _, n := range []int{0, 11, 13, 20} {
		if got, err := decodeDirChanges(b[:n]); err == nil {
			t.Errorf("%d bytes give %+v and no error", n, got)
		}
	}
}

// FuzzWatchRecords decodes broken records. The decoders must end without a
// panic, and must give no more events than the bytes can hold.
func FuzzWatchRecords(f *testing.F) {
	f.Add(slices.Concat(inotifyRecord(1, WatchCreate, 0, "sub", 16), inotifyRecord(-1, WatchOverflow, 0, "", 0)))
	f.Add(slices.Concat(change(fileActionAdded, "a", false), change(fileActionModified, "b.txt", true)))
	f.Fuzz(func(t *testing.T, b []byte) {
		if got, _ := decodeInotify(b); len(got) > len(b)/inotifyHeader {
			t.Errorf("%d events of inotify from %d bytes", len(got), len(b))
		}
		if got, _ := decodeDirChanges(b); len(got) > len(b)/12+1 {
			t.Errorf("%d changes from %d bytes", len(got), len(b))
		}
	})
}

func TestDiffDirs(t *testing.T) {
	file := func(ino uint64) dirEntry { return dirEntry{key: fileKey{1, ino}} }
	dir := func(ino uint64) dirEntry { return dirEntry{key: fileKey{1, ino}, dir: true} }
	gone := func(ino uint64) dirEntry { return dirEntry{key: fileKey{1, ino}, renamed: true} }
	type list = map[string]dirEntry
	for _, tt := range []struct {
		name  string
		lists []dirLists
		want  []WatchEvent
	}{
		{"no change", []dirLists{{1, list{"a": file(1)}, list{"a": file(1)}}}, nil},
		{
			"a new file and a new directory",
			[]dirLists{{1, list{"a": file(1)}, list{"a": file(1), "c": dir(3), "b": file(2)}}},
			[]WatchEvent{{ID: 1, Mask: WatchCreate, Name: "b"}, {ID: 1, Mask: WatchCreate | WatchIsDir, Name: "c"}},
		},
		{
			"a deleted file",
			[]dirLists{{1, list{"a": file(1), "b": file(2)}, list{"b": file(2)}}},
			[]WatchEvent{{ID: 1, Mask: WatchDelete, Name: "a"}},
		},
		{
			"a rename",
			[]dirLists{{1, list{"a": gone(1)}, list{"b": file(1)}}},
			[]WatchEvent{{ID: 1, Mask: WatchMovedFrom, Name: "a", Cookie: 1}, {ID: 1, Mask: WatchMovedTo, Name: "b", Cookie: 1}},
		},
		{
			"a rename over a file",
			[]dirLists{{1, list{"a": gone(1), "b": file(2)}, list{"b": file(1)}}},
			[]WatchEvent{{ID: 1, Mask: WatchMovedFrom, Name: "a", Cookie: 1}, {ID: 1, Mask: WatchMovedTo, Name: "b", Cookie: 1}},
		},
		{
			"a move between two directories",
			[]dirLists{{1, list{"a": gone(1)}, list{}}, {2, list{}, list{"b": file(1)}}},
			[]WatchEvent{{ID: 1, Mask: WatchMovedFrom, Name: "a", Cookie: 1}, {ID: 2, Mask: WatchMovedTo, Name: "b", Cookie: 1}},
		},
		{
			"a move out of the directory",
			[]dirLists{{1, list{"a": gone(1)}, list{}}},
			[]WatchEvent{{ID: 1, Mask: WatchMovedFrom, Name: "a", Cookie: 1}},
		},
		{
			"two names that change places",
			[]dirLists{{1, list{"a": gone(1), "b": gone(2)}, list{"a": file(2), "b": file(1)}}},
			[]WatchEvent{
				{ID: 1, Mask: WatchMovedFrom, Name: "b", Cookie: 1}, {ID: 1, Mask: WatchMovedTo, Name: "a", Cookie: 1},
				{ID: 1, Mask: WatchMovedFrom, Name: "a", Cookie: 2}, {ID: 1, Mask: WatchMovedTo, Name: "b", Cookie: 2},
			},
		},
		{
			"another file with the name",
			[]dirLists{{1, list{"a": file(1)}, list{"a": file(2)}}},
			[]WatchEvent{{ID: 1, Mask: WatchDelete, Name: "a"}, {ID: 1, Mask: WatchCreate, Name: "a"}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var cookie uint32
			moves := 0
			got := diffDirs(tt.lists, &cookie, func(from, to dirPlace) { moves++ })
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("events = %+v\nwant     %+v", got, tt.want)
			}
			if n := slices.IndexFunc(got, func(e WatchEvent) bool { return e.Mask&WatchMovedTo != 0 }); (n >= 0) != (moves > 0) {
				t.Errorf("%d moves", moves)
			}
		})
	}
}
