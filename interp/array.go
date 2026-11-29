package interp

// This file follows src/variables.rs of brush-core, for the values of
// arrays. The order of the keys of an associative array follows the hash
// table of bash, so that ${!a[@]} lists the keys in the order that bash
// gives.

import (
	"slices"
	"strconv"
	"strings"
)

// indexedArray is an indexed array. It can be sparse: keys holds the
// indices that are set, sorted, and vals their values.
type indexedArray struct {
	keys []int64
	vals []string
}

// clone returns a copy of the array.
func (a *indexedArray) clone() *indexedArray {
	return &indexedArray{keys: slices.Clone(a.keys), vals: slices.Clone(a.vals)}
}

// find returns the position of the index i in keys, and whether it is set.
func (a *indexedArray) find(i int64) (int, bool) {
	return slices.BinarySearch(a.keys, i)
}

// get returns the element at the index i.
func (a *indexedArray) get(i int64) (string, bool) {
	if n, ok := a.find(i); ok {
		return a.vals[n], true
	}
	return "", false
}

// set sets the element at the index i.
func (a *indexedArray) set(i int64, v string) {
	if n := len(a.keys); n == 0 || a.keys[n-1] < i {
		a.keys = append(a.keys, i)
		a.vals = append(a.vals, v)
		return
	}
	n, ok := a.find(i)
	if ok {
		a.vals[n] = v
		return
	}
	a.keys = slices.Insert(a.keys, n, i)
	a.vals = slices.Insert(a.vals, n, v)
}

// unset removes the element at the index i.
func (a *indexedArray) unset(i int64) {
	if n, ok := a.find(i); ok {
		a.keys = slices.Delete(a.keys, n, n+1)
		a.vals = slices.Delete(a.vals, n, n+1)
	}
}

// next returns the index after the last element, where a += (...) adds.
func (a *indexedArray) next() int64 {
	if len(a.keys) == 0 {
		return 0
	}
	return a.keys[len(a.keys)-1] + 1
}

// resolve turns a negative index into the index that it counts back to
// from the end. It returns false when it counts back past the start.
func (a *indexedArray) resolve(i int64) (int64, bool) {
	if i >= 0 {
		return i, true
	}
	i += a.next()
	return i, i >= 0
}

// keyStrings returns the indices as decimal text.
func (a *indexedArray) keyStrings() []string {
	out := make([]string, len(a.keys))
	for n, k := range a.keys {
		out[n] = strconv.FormatInt(k, 10)
	}
	return out
}

// The sizes of the hash tables of bash: of a new associative array, of a
// variable that becomes one (hash_create of 0), of the aliases and of the
// commands that hash remembers.
const (
	assocBuckets   = 1024
	defaultBuckets = 128
	aliasBuckets   = 64
	hashBuckets    = 256
)

// assocArray is an associative array. It keeps its keys in the buckets of
// a hash table, as bash does: the hash of a key is FNV-1 of 32 bits, a new
// key goes to the head of its bucket, and the table grows four times when
// it holds twice as many keys as buckets. The keys are listed bucket by
// bucket, each bucket from its head.
type assocArray struct {
	buckets [][]string
	vals    map[string]string
	// size is the number of buckets that the table starts with.
	size int
}

// newAssocArray returns an empty associative array, as a new variable of
// declare -A gets.
func newAssocArray() *assocArray {
	return newAssocArraySize(assocBuckets)
}

// newAssocArraySize returns an empty associative array whose table starts
// with size buckets, a power of two.
func newAssocArraySize(size int) *assocArray {
	return &assocArray{vals: make(map[string]string), size: size}
}

// nbuckets returns the number of buckets of the table.
func (a *assocArray) nbuckets() int {
	if a.buckets != nil {
		return len(a.buckets)
	}
	return a.size
}

// clone returns a copy of the array.
func (a *assocArray) clone() *assocArray {
	c := &assocArray{vals: make(map[string]string, len(a.vals)), size: a.size}
	for k, v := range a.vals {
		c.vals[k] = v
	}
	if a.buckets != nil {
		c.buckets = make([][]string, len(a.buckets))
		for i, b := range a.buckets {
			c.buckets[i] = slices.Clone(b)
		}
	}
	return c
}

// hashString is the hash of bash for the keys of a table: FNV-1 of 32
// bits.
func hashString(s string) uint32 {
	h := uint32(2166136261)
	for i := 0; i < len(s); i++ {
		h *= 16777619
		h ^= uint32(s[i])
	}
	return h
}

// get returns the element at the key k.
func (a *assocArray) get(k string) (string, bool) {
	v, ok := a.vals[k]
	return v, ok
}

// set sets the element at the key k. A new key goes to the head of its
// bucket.
func (a *assocArray) set(k, v string) {
	if _, ok := a.vals[k]; ok {
		a.vals[k] = v
		return
	}
	if a.buckets == nil {
		if a.size == 0 {
			a.size = assocBuckets
		}
		a.buckets = make([][]string, a.size)
	}
	if len(a.vals) >= 2*len(a.buckets) {
		a.grow()
	}
	b := hashString(k) & uint32(len(a.buckets)-1)
	a.buckets[b] = slices.Insert(a.buckets[b], 0, k)
	a.vals[k] = v
}

// grow makes the table four times larger, and moves each key to the head
// of its new bucket, in the order of the old buckets, as bash does.
func (a *assocArray) grow() {
	old := a.buckets
	a.buckets = make([][]string, 4*len(old))
	for _, bucket := range old {
		for _, k := range bucket {
			b := hashString(k) & uint32(len(a.buckets)-1)
			a.buckets[b] = slices.Insert(a.buckets[b], 0, k)
		}
	}
}

// unset removes the element at the key k.
func (a *assocArray) unset(k string) {
	if _, ok := a.vals[k]; !ok {
		return
	}
	delete(a.vals, k)
	b := hashString(k) & uint32(len(a.buckets)-1)
	if i := slices.Index(a.buckets[b], k); i >= 0 {
		a.buckets[b] = slices.Delete(a.buckets[b], i, i+1)
	}
}

// keys returns the keys in the order of bash.
func (a *assocArray) keys() []string {
	out := make([]string, 0, len(a.vals))
	for _, b := range a.buckets {
		out = append(out, b...)
	}
	return out
}

// values returns the values in the order of the keys.
func (a *assocArray) values() []string {
	keys := a.keys()
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = a.vals[k]
	}
	return out
}

// tableOrder returns names in the order in which a hash table of bash with
// size buckets lists them: bucket by bucket. hail does not keep the order
// in which the names went into the table, so the names of one bucket are
// sorted.
func tableOrder(names []string, size int) []string {
	out := slices.Clone(names)
	mask := uint32(size - 1)
	slices.SortFunc(out, func(x, y string) int {
		bx, by := hashString(x)&mask, hashString(y)&mask
		if bx != by {
			if bx < by {
				return -1
			}
			return 1
		}
		return strings.Compare(x, y)
	})
	return out
}
