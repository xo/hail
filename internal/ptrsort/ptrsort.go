// Package ptrsort sorts a slice of structs through pointers to its elements.
//
// Go compiles one copy of slices.SortFunc for each type of struct that it
// sorts, and a copy takes from 8 to 25 KB. Every type of pointer shares one
// copy. Use this package for a struct, and use the package slices for a
// string, a number or a pointer.
package ptrsort

import "slices"

// Func sorts s as slices.SortFunc does. It does not keep the order of equal
// elements.
func Func[S ~[]E, E any](s S, compare func(a, b *E) int) {
	if len(s) > 1 {
		p := pointers(s)
		slices.SortFunc(p, compare)
		reorder(s, p)
	}
}

// StableFunc sorts s as slices.SortStableFunc does. It keeps the order of
// equal elements.
func StableFunc[S ~[]E, E any](s S, compare func(a, b *E) int) {
	if len(s) > 1 {
		p := pointers(s)
		slices.SortStableFunc(p, compare)
		reorder(s, p)
	}
}

// pointers returns a pointer to each element of s.
func pointers[S ~[]E, E any](s S) []*E {
	p := make([]*E, len(s))
	for i := range s {
		p[i] = &s[i]
	}
	return p
}

// reorder puts the elements of s in the order of p, which holds one pointer
// to each of them.
func reorder[S ~[]E, E any](s S, p []*E) {
	t := make(S, len(s))
	for i := range p {
		t[i] = *p[i]
	}
	copy(s, t)
}
