package lscpu

import (
	"strconv"
	"strings"
)

// infoKeys gives the field of a type for a key of /proc/cpuinfo in lower
// case. The keys are those of the architectures x86, ARM, RISC-V, LoongArch,
// POWER and s390.
var infoKeys = map[string]func(*cpuType) *string{
	"vendor_id":        func(t *cpuType) *string { return &t.vendor },
	"vendor":           func(t *cpuType) *string { return &t.vendor },
	"cpu implementer":  func(t *cpuType) *string { return &t.vendor },
	"mvendorid":        func(t *cpuType) *string { return &t.vendor },
	"cpu family":       func(t *cpuType) *string { return &t.family },
	"marchid":          func(t *cpuType) *string { return &t.family },
	"model":            func(t *cpuType) *string { return &t.model },
	"cpu revision":     func(t *cpuType) *string { return &t.model },
	"revision":         func(t *cpuType) *string { return &t.model },
	"mimpid":           func(t *cpuType) *string { return &t.model },
	"model name":       func(t *cpuType) *string { return &t.modelName },
	"cpu":              func(t *cpuType) *string { return &t.modelName },
	"cpu model":        func(t *cpuType) *string { return &t.modelName },
	"uarch":            func(t *cpuType) *string { return &t.modelName },
	"cpu part":         func(t *cpuType) *string { return &t.part },
	"stepping":         func(t *cpuType) *string { return &t.stepping },
	"cpu variant":      func(t *cpuType) *string { return &t.stepping },
	"microcode":        func(t *cpuType) *string { return &t.microcode },
	"bogomips":         func(t *cpuType) *string { return &t.bogomips },
	"bogomips per cpu": func(t *cpuType) *string { return &t.bogomips },
	"flags":            func(t *cpuType) *string { return &t.flags },
	"features":         func(t *cpuType) *string { return &t.flags },
	"address sizes":    func(t *cpuType) *string { return &t.addrSizes },
	"isa":              func(t *cpuType) *string { return &t.isa },
	"cpu mhz dynamic":  func(t *cpuType) *string { return &t.dynamicMHz },
	"cpu mhz static":   func(t *cpuType) *string { return &t.staticMHz },
}

// infoBlock is what /proc/cpuinfo says about one processor.
type infoBlock struct {
	id  int
	typ cpuType
	mhz string
}

// readInfo reads text, the file /proc/cpuinfo. arm asks for the names of the
// numbers of ARM.
func (m *machine) readInfo(text string, arm bool) {
	// The lines before the first processor are those of the system.
	common := &infoBlock{id: unknown}
	var blocks []*infoBlock
	cur := common
	for line := range strings.Lines(text) {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name := strings.TrimSpace(key)
		key, value = strings.ToLower(name), strings.TrimSpace(value)
		switch key {
		case "processor", "cpu number":
			// "Processor" of old kernels for ARM is the name of the model.
			n, err := strconv.Atoi(value)
			if err != nil {
				continue
			}
			cur = &infoBlock{id: n}
			blocks = append(blocks, cur)
			continue
		case "cpu mhz":
			cur.mhz = value
			continue
		}
		if f := infoKeys[key]; f != nil && value != "" {
			if p := f(&cur.typ); *p == "" {
				*p = value
			}
		}
	}
	byID := make(map[int]*cpu, len(m.cpus))
	for _, c := range m.cpus {
		byID[c.id] = c
	}
	for _, b := range blocks {
		c := byID[b.id]
		if c == nil {
			continue
		}
		b.typ.inherit(&common.typ)
		if b.typ.vendor == "" && b.typ.modelName == "" && b.typ.model == "" && b.typ.part == "" && b.typ.flags == "" && b.typ.isa == "" {
			continue
		}
		c.infoMHz = float32(number(b.mhz))
		c.bogomips = b.typ.bogomips
		c.typ = m.typeOf(&b.typ)
	}
	m.sortTypes()
	if len(m.types) > 0 {
		t := m.types[0]
		m.addrSizes = t.addrSizes
		if hasWord(t.flags, "lm") || hasWord(t.flags, "zarch") || strings.Contains(t.isa, "loongarch64") {
			m.modes = "32-bit, 64-bit"
		}
		for _, c := range m.cpus {
			// A processor that does not run is not in the file. It counts
			// as one of the first type.
			if c.typ == nil {
				c.typ = m.types[0]
			}
			c.typ.cpus = append(c.typ.cpus, c)
		}
	}
	for _, t := range m.types {
		if arm && t.part != "" {
			t.nameARM()
		}
		if m.virtFeature == "" {
			switch {
			case hasWord(t.flags, "svm"):
				m.virtFeature = "AMD-V"
			case hasWord(t.flags, "vmx"):
				m.virtFeature = "VT-x"
			}
		}
	}
}

// inherit fills the empty fields of t with those of o.
func (t *cpuType) inherit(o *cpuType) {
	for _, f := range infoKeys {
		if p := f(t); *p == "" {
			*p = *f(o)
		}
	}
}

// hasWord reports whether the list s, split by blanks, holds word.
func hasWord(s, word string) bool {
	return strings.Contains(" "+s+" ", " "+word+" ")
}

// number returns the number at the start of s, or 0, as atof of C reads it.
func number(s string) float64 {
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.') {
		i++
	}
	n, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		return 0
	}
	return n
}
