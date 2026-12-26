package lscpu

import (
	"math/bits"
	"strconv"
	"strings"
)

// maxCPUs bounds the numbers of the processors. Linux has at most 8192.
const maxCPUs = 1 << 16

// cpuSet is a set of processors, a bit for each.
type cpuSet []uint64

// add adds the processor n to s.
func (s *cpuSet) add(n int) {
	if n < 0 || n >= maxCPUs {
		return
	}
	for len(*s) <= n/64 {
		*s = append(*s, 0)
	}
	(*s)[n/64] |= 1 << (n % 64)
}

// has reports whether s holds the processor n.
func (s cpuSet) has(n int) bool {
	return n >= 0 && n/64 < len(s) && s[n/64]&(1<<(n%64)) != 0
}

// count returns the number of processors in s.
func (s cpuSet) count() int {
	n := 0
	for _, w := range s {
		n += bits.OnesCount64(w)
	}
	return n
}

// members returns the processors of s in increasing order.
func (s cpuSet) members() []int {
	var list []int
	for i, w := range s {
		for ; w != 0; w &= w - 1 {
			list = append(list, 64*i+bits.TrailingZeros64(w))
		}
	}
	return list
}

// parseList reads a list of sysfs, such as 0-3,8.
func parseList(text string) cpuSet {
	var s cpuSet
	for part := range strings.SplitSeq(strings.TrimSpace(text), ",") {
		lo, hi, isRange := strings.Cut(part, "-")
		a, err := strconv.Atoi(lo)
		if err != nil {
			continue
		}
		b := a
		if isRange {
			if b, err = strconv.Atoi(hi); err != nil {
				continue
			}
		}
		for n := max(a, 0); n <= min(b, maxCPUs-1); n++ {
			s.add(n)
		}
	}
	return s
}

// parseMask reads a mask of sysfs, such as 00000003,ffffffff, whose last
// digit holds the processors 0 to 3.
func parseMask(text string) cpuSet {
	digits := strings.ReplaceAll(strings.TrimSpace(text), ",", "")
	var s cpuSet
	for i := 0; i < len(digits) && 4*i < maxCPUs; i++ {
		v, err := strconv.ParseUint(digits[len(digits)-1-i:len(digits)-i], 16, 8)
		if err != nil {
			return nil
		}
		for b := range 4 {
			if v&(1<<b) != 0 {
				s.add(4*i + b)
			}
		}
	}
	return s
}

// list returns s as a list. Three or more processors at an equal distance are
// a range, such as 0-2, and 0-4:2 for the distance 2.
func (s cpuSet) list() string {
	var b strings.Builder
	m := s.members()
	for i := 0; i < len(m); {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Itoa(m[i]))
		j := i + 1
		for j+1 < len(m) && m[j+1]-m[j] == m[i+1]-m[i] {
			j++
		}
		if j < i+2 {
			i++
			continue
		}
		b.WriteString("-" + strconv.Itoa(m[j]))
		if step := m[i+1] - m[i]; step > 1 {
			b.WriteString(":" + strconv.Itoa(step))
		}
		i = j + 1
	}
	return b.String()
}

// mask returns s as a number in hexadecimal.
func (s cpuSet) mask() string {
	var b strings.Builder
	for i := len(s) - 1; i >= 0; i-- {
		switch {
		case b.Len() > 0:
			w := strconv.FormatUint(s[i], 16)
			b.WriteString(strings.Repeat("0", 16-len(w)) + w)
		case s[i] != 0:
			b.WriteString(strconv.FormatUint(s[i], 16))
		}
	}
	if b.Len() == 0 {
		return "0"
	}
	return b.String()
}
