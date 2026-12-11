package app

// This file writes the terminfo entry of the terminal of a host page
// (W135), in the format that tic of ncurses writes and term(5) of ncurses
// describes. The page has no terminfo database, and clear, reset, less,
// more and hail nano read the strings of the terminal from one.

import (
	"encoding/binary"
	"maps"
	"slices"

	"github.com/xo/terminfo"
)

// terminfoEntry is one entry of a terminfo database.
type terminfoEntry struct {
	// name is the name of the terminal, as TERM gives it, and names the
	// names of the entry, separated by "|".
	name  string
	names string
	// bools, nums and strs are the capabilities, by their short names.
	// ext holds the extended string capabilities, such as E3.
	bools []string
	nums  map[string]int
	strs  map[string]string
	ext   map[string]string
}

// terminfoEntries are the entries that a host page gets. The terminal of
// the page is ghostty-web, which follows xterm. The entry holds the
// capabilities of xterm-256color of ncurses 6.6 that the applets read, and
// the ones that a program for a terminal reads most often.
var terminfoEntries = []terminfoEntry{{
	name:  "xterm-256color",
	names: "xterm-256color|xterm with 256 colors",
	bools: []string{"am", "bce", "km", "mc5i", "mir", "msgr", "npc", "xenl"},
	nums: map[string]int{
		"cols": 80, "it": 8, "lines": 24, "colors": 256,
		// pairs is 65536 in ncurses. The format with numbers of 16 bits
		// holds at most 32767, which tic writes in its place.
		"pairs": 32767,
	},
	strs: map[string]string{
		"bel":   "\a",
		"bold":  "\x1b[1m",
		"civis": "\x1b[?25l",
		"clear": "\x1b[H\x1b[2J",
		"cnorm": "\x1b[?12l\x1b[?25h",
		"cr":    "\r",
		"csr":   "\x1b[%i%p1%d;%p2%dr",
		"cub":   "\x1b[%p1%dD",
		"cub1":  "\b",
		"cud":   "\x1b[%p1%dB",
		"cud1":  "\n",
		"cuf":   "\x1b[%p1%dC",
		"cuf1":  "\x1b[C",
		"cup":   "\x1b[%i%p1%d;%p2%dH",
		"cuu":   "\x1b[%p1%dA",
		"cuu1":  "\x1b[A",
		"dch":   "\x1b[%p1%dP",
		"dch1":  "\x1b[P",
		"dim":   "\x1b[2m",
		"dl":    "\x1b[%p1%dM",
		"dl1":   "\x1b[M",
		"ech":   "\x1b[%p1%dX",
		"ed":    "\x1b[J",
		"el":    "\x1b[K",
		"el1":   "\x1b[1K",
		"home":  "\x1b[H",
		"hpa":   "\x1b[%i%p1%dG",
		"ht":    "\t",
		"ich":   "\x1b[%p1%d@",
		"il":    "\x1b[%p1%dL",
		"il1":   "\x1b[L",
		"ind":   "\n",
		"indn":  "\x1b[%p1%dS",
		"is2":   "\x1b[!p\x1b[?3;4l\x1b[4l\x1b>",
		"kbs":   "\x7f",
		"kcub1": "\x1bOD",
		"kcud1": "\x1bOB",
		"kcuf1": "\x1bOC",
		"kcuu1": "\x1bOA",
		"kdch1": "\x1b[3~",
		"kend":  "\x1bOF",
		"khome": "\x1bOH",
		"kich1": "\x1b[2~",
		"knp":   "\x1b[6~",
		"kpp":   "\x1b[5~",
		"mgc":   "\x1b[?69l",
		"op":    "\x1b[39;49m",
		"rev":   "\x1b[7m",
		"ri":    "\x1bM",
		"rin":   "\x1b[%p1%dT",
		"ritm":  "\x1b[23m",
		"rmcup": "\x1b[?1049l\x1b[23;0;0t",
		"rmkx":  "\x1b[?1l\x1b>",
		"rmso":  "\x1b[27m",
		"rmul":  "\x1b[24m",
		"rs1":   "\x1bc\x1b]104\a",
		"rs2":   "\x1b[!p\x1b[?3;4l\x1b[4l\x1b>",
		"setab": "\x1b[%?%p1%{8}%<%t4%p1%d%e%p1%{16}%<%t10%p1%{8}%-%d%e48;5;%p1%d%;m",
		"setaf": "\x1b[%?%p1%{8}%<%t3%p1%d%e%p1%{16}%<%t9%p1%{8}%-%d%e38;5;%p1%d%;m",
		"sgr0":  "\x1b(B\x1b[m",
		"sitm":  "\x1b[3m",
		"smcup": "\x1b[?1049h\x1b[22;0;0t",
		"smkx":  "\x1b[?1h\x1b=",
		"smso":  "\x1b[7m",
		"smul":  "\x1b[4m",
		"vpa":   "\x1b[%i%p1%dd",
	},
	ext: map[string]string{
		"E3": "\x1b[3J",
	},
}}

// terminfoMagic is the magic number of an entry whose numbers take 16
// bits.
const terminfoMagic = 0o432

// capIndex returns the index of the capability whose short name is short,
// among the count capabilities that name names, or -1.
func capIndex(count int, name func(int) string, short string) int {
	for i := range count {
		if name(i) == short {
			return i
		}
	}
	return -1
}

// encode returns the entry in the format of tic. It leaves out a
// capability whose name terminfo does not know.
func (e *terminfoEntry) encode() []byte {
	var bools []byte
	for _, short := range e.bools {
		if i := capIndex(terminfo.CapCountBool, terminfo.BoolCapNameShort, short); i >= 0 {
			for len(bools) <= i {
				bools = append(bools, 0)
			}
			bools[i] = 1
		}
	}
	var nums []int
	for short, v := range e.nums {
		if i := capIndex(terminfo.CapCountNum, terminfo.NumCapNameShort, short); i >= 0 {
			for len(nums) <= i {
				nums = append(nums, -1)
			}
			nums[i] = v
		}
	}
	vals := map[int]string{}
	for short, v := range e.strs {
		if i := capIndex(terminfo.CapCountString, terminfo.StringCapNameShort, short); i >= 0 {
			vals[i] = v
		}
	}
	var offsets []int
	var table []byte
	for _, i := range slices.Sorted(maps.Keys(vals)) {
		for len(offsets) < i {
			offsets = append(offsets, -1)
		}
		offsets = append(offsets, len(table))
		table = append(append(table, vals[i]...), 0)
	}
	var b []byte
	put := func(v ...int) {
		for _, n := range v {
			b = binary.LittleEndian.AppendUint16(b, uint16(int16(n))) //nolint:gosec // -1 marks an absent capability
		}
	}
	align := func() {
		if len(b)%2 == 1 {
			b = append(b, 0)
		}
	}
	put(terminfoMagic, len(e.names)+1, len(bools), len(nums), len(offsets), len(table))
	b = append(append(b, e.names...), 0)
	b = append(b, bools...)
	align()
	put(nums...)
	put(offsets...)
	b = append(b, table...)
	align()
	// The extended part holds only strings: their values, and then their
	// names, each name at an offset from the first name.
	keys := slices.Sorted(maps.Keys(e.ext))
	var extVals, extNames []byte
	var valOffsets, nameOffsets []int
	for _, k := range keys {
		valOffsets = append(valOffsets, len(extVals))
		extVals = append(append(extVals, e.ext[k]...), 0)
		nameOffsets = append(nameOffsets, len(extNames))
		extNames = append(append(extNames, k...), 0)
	}
	put(0, 0, len(keys), 2*len(keys), len(extVals)+len(extNames))
	put(valOffsets...)
	put(nameOffsets...)
	b = append(b, extVals...)
	return append(b, extNames...)
}
