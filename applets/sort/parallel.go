package sort

import (
	"encoding/binary"
	"slices"
	"sync"
)

// maxWorkers is the most goroutines that sort uses by default, as GNU sort
// runs at most 8 sorts at once unless --parallel asks for more.
const maxWorkers = 8

// minChunk is the fewest lines that one goroutine sorts. A batch with
// fewer lines than two chunks sorts on one goroutine.
const minChunk = 4096

// workers returns the number of goroutines that sort uses: the value of
// --parallel, or the processors that the process can use, at most
// maxWorkers. Neither is more than the processors that the process can
// use. TinyGo runs goroutines on threads on Linux, and on one thread on
// WebAssembly, where the host gives one processor.
func (o *options) workers(cpus int) int {
	cpus = max(cpus, 1)
	if o.parallel > 0 {
		return min(o.parallel, cpus)
	}
	return min(cpus, maxWorkers)
}

// psort sorts s with cmp on up to workers goroutines. Each goroutine sorts
// a part of s, and then pairs of parts merge, in parallel, until one part
// is left. stable keeps the order of the elements that cmp finds equal,
// as the merge takes the first part on a tie. The merge needs a second
// slice as long as s.
func psort[E any](s []E, cmp func(a, b E) int, stable bool, workers int) {
	workers = min(workers, len(s)/minChunk)
	if workers < 2 {
		sortPart(s, cmp, stable)
		return
	}
	bounds := make([]int, workers+1)
	for i := range bounds {
		bounds[i] = len(s) * i / workers
	}
	inParallel(workers, func(i int) {
		sortPart(s[bounds[i]:bounds[i+1]], cmp, stable)
	})
	src, dst := s, make([]E, len(s))
	for len(bounds) > 2 {
		pairs := (len(bounds) - 1) / 2
		b := bounds
		inParallel(len(bounds)/2, func(i int) {
			lo := b[2*i]
			if i == pairs {
				// The last part has no partner.
				copy(dst[lo:b[2*i+1]], src[lo:b[2*i+1]])
				return
			}
			merge(dst[lo:b[2*i+2]], src[lo:b[2*i+1]], src[b[2*i+1]:b[2*i+2]], cmp)
		})
		next := make([]int, 0, pairs+2)
		for i := 0; i < len(bounds); i += 2 {
			next = append(next, bounds[i])
		}
		if next[len(next)-1] != len(s) {
			next = append(next, len(s))
		}
		bounds = next
		src, dst = dst, src
	}
	if &src[0] != &s[0] {
		copy(s, src)
	}
}

// sortPart sorts s with cmp on the current goroutine.
func sortPart[E any](s []E, cmp func(a, b E) int, stable bool) {
	if stable {
		slices.SortStableFunc(s, cmp)
	} else {
		slices.SortFunc(s, cmp)
	}
}

// merge merges the sorted slices a and b into dst, which is as long as
// both. On a tie the element of a comes first.
func merge[E any](dst, a, b []E, cmp func(x, y E) int) {
	i, j, k := 0, 0, 0
	for i < len(a) && j < len(b) {
		if cmp(b[j], a[i]) < 0 {
			dst[k] = b[j]
			j++
		} else {
			dst[k] = a[i]
			i++
		}
		k++
	}
	k += copy(dst[k:], a[i:])
	copy(dst[k:], b[j:])
}

// inParallel calls f with each number from 0 to n-1, each on a goroutine
// of its own, and waits for every call. A panic in a call is raised again
// on the goroutine of inParallel, after the wait.
func inParallel(n int, f func(i int)) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	var failure any
	wg.Add(n)
	for i := range n {
		go func() {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					mu.Lock()
					if failure == nil {
						failure = r
					}
					mu.Unlock()
				}
			}()
			f(i)
		}()
	}
	wg.Wait()
	if failure != nil {
		panic(failure)
	}
}

// prefix returns the first 16 bytes of s as two numbers, in the order of
// the bytes, with zeros after the end of s. Two keys whose prefixes
// differ compare as their prefixes do.
func prefix(s []byte) (uint64, uint64) {
	var buf [16]byte
	copy(buf[:], s)
	return binary.BigEndian.Uint64(buf[:8]), binary.BigEndian.Uint64(buf[8:])
}

// upperPrefix returns the prefix of s with its letters in upper case, as
// the key of -f compares them.
func upperPrefix(s []byte) (uint64, uint64) {
	var buf [16]byte
	for i := 0; i < len(buf) && i < len(s); i++ {
		buf[i] = upper(s[i])
	}
	return binary.BigEndian.Uint64(buf[:8]), binary.BigEndian.Uint64(buf[8:])
}

// numericPrefix returns two numbers in the order of the numbers of -n at
// the start of s. Two numbers whose prefixes differ compare as their
// prefixes do. The first holds the sign and the count of the digits
// before the point, and the second the first 19 digits.
func numericPrefix(s []byte) (uint64, uint64) {
	n := parseNumber(s)
	if len(n.whole) == 0 && len(n.frac) == 0 {
		return 1 << 63, 0
	}
	var digits uint64
	count := 0
	for _, part := range [][]byte{n.whole, n.frac} {
		for _, c := range part {
			if count == 19 {
				break
			}
			digits = digits*10 + uint64(c-'0')
			count++
		}
	}
	for ; count < 19; count++ {
		digits *= 10
	}
	order := uint64(len(n.whole)) + 1
	if n.neg {
		// A larger number of digits is a smaller number.
		return 1<<63 - order, ^digits
	}
	return 1<<63 + order, digits
}

// humanPrefix returns the prefix of the number of -h at the start of s,
// after blanks: the power of its suffix, and then its prefix of -n.
func humanPrefix(s []byte) (uint64, uint64) {
	s = skipBlanks(s)
	p1, p2 := numericPrefix(s)
	// The power is from -10 to 10, and the count of the digits of p1 is
	// far below 1<<55, so both fit in p1 in their order.
	return uint64(unitOrder(s)+16)<<56 + (p1 - 1<<63 + 1<<55), p2
}
