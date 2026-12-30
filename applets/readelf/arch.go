package readelf

import (
	"encoding/binary"
	"fmt"
	"slices"
	"strings"

	"github.com/xo/hail/applets/internal/objfile"
)

// archSpecific writes what only the processor of the file has.
func (d *dumper) archSpecific() {
	var kind uint32
	switch d.f.Machine {
	case objfile.MachineARM, objfile.MachineRISCV:
		kind = objfile.SectionARMAttrs
	case objfile.MachineMIPS, objfile.MachinePPC, objfile.MachinePPC64, objfile.MachineS390,
		objfile.Machine386, objfile.MachineX8664, objfile.MachineSPARC, objfile.MachineSPARC32, objfile.MachineSPARCV9:
		kind = sectionGNUAttrs
	default:
		return
	}
	for i := range d.f.Sections {
		if s := &d.f.Sections[i]; s.Type == kind && s.Len != 0 {
			b, err := d.f.Data(i)
			if err != nil {
				d.errorf("the attributes in section %d cannot be read: %s", i, err)
				continue
			}
			d.attributes(b)
		}
	}
	if d.f.Machine == objfile.MachineMIPS {
		d.archMIPS()
	}
}

// sectionGNUAttrs is a section with the attributes of GNU.
const sectionGNUAttrs = 0x6ffffff5

// attribute describes one attribute of an object.
type attribute struct {
	name string
	// kind says how to read and write the value: 's' is a string, 'v' a
	// number with the names in values, 'n' a number, 'b' a number of bytes,
	// 'c' a number and a string, 'd' a mark without a use of its number, 'a'
	// one attribute in another, and 'l' an alignment.
	kind   byte
	values []string
}

// yesNo holds the names of the values of an attribute that is allowed or not.
var yesNo = []string{"Not Allowed", "Allowed"}

// attributesARM holds the attributes of the ABI for the processors of Arm.
var attributesARM = map[uint64]attribute{
	4: {"CPU_raw_name", 's', nil},
	5: {"CPU_name", 's', nil},
	6: {"CPU_arch", 'v', []string{
		"Pre-v4", "v4", "v4T", "v5T", "v5TE", "v5TEJ", "v6", "v6KZ", "v6T2", "v6K",
		"v7", "v6-M", "v6S-M", "v7E-M", "v8", "v8-R", "v8-M.baseline", "v8-M.mainline",
		"v8.1-A", "v8.2-A", "v8.3-A", "v8.1-M.mainline", "v9",
	}},
	7:  {"CPU_arch_profile", 'p', nil},
	8:  {"ARM_ISA_use", 'v', []string{"No", "Yes"}},
	9:  {"THUMB_ISA_use", 'v', []string{"No", "Thumb-1", "Thumb-2", "Yes"}},
	10: {"FP_arch", 'v', []string{"No", "VFPv1", "VFPv2", "VFPv3", "VFPv3-D16", "VFPv4", "VFPv4-D16", "FP for ARMv8", "FPv5/FP-D16 for ARMv8"}},
	11: {"WMMX_arch", 'v', []string{"No", "WMMXv1", "WMMXv2"}},
	12: {"Advanced_SIMD_arch", 'v', []string{"No", "NEONv1", "NEONv1 with Fused-MAC", "NEON for ARMv8", "NEON for ARMv8.1"}},
	13: {"PCS_config", 'v', []string{
		"None", "Bare platform", "Linux application", "Linux DSO", "PalmOS 2004",
		"PalmOS (reserved)", "SymbianOS 2004", "SymbianOS (reserved)",
	}},
	14: {"ABI_PCS_R9_use", 'v', []string{"V6", "SB", "TLS", "Unused"}},
	15: {"ABI_PCS_RW_data", 'v', []string{"Absolute", "PC-relative", "SB-relative", "None"}},
	16: {"ABI_PCS_RO_data", 'v', []string{"Absolute", "PC-relative", "None"}},
	17: {"ABI_PCS_GOT_use", 'v', []string{"None", "direct", "GOT-indirect"}},
	18: {"ABI_PCS_wchar_t", 'v', []string{"None", "??? 1", "2", "??? 3", "4"}},
	19: {"ABI_FP_rounding", 'v', []string{"Unused", "Needed"}},
	20: {"ABI_FP_denormal", 'v', []string{"Unused", "Needed", "Sign only"}},
	21: {"ABI_FP_exceptions", 'v', []string{"Unused", "Needed"}},
	22: {"ABI_FP_user_exceptions", 'v', []string{"Unused", "Needed"}},
	23: {"ABI_FP_number_model", 'v', []string{"Unused", "Finite", "RTABI", "IEEE 754"}},
	24: {"ABI_align_needed", 'l', []string{"None", "8-byte", "4-byte", "??? 3"}},
	25: {"ABI_align_preserved", 'l', []string{"None", "8-byte, except leaf SP", "8-byte", "??? 3"}},
	26: {"ABI_enum_size", 'v', []string{"Unused", "small", "int", "forced to int"}},
	27: {"ABI_HardFP_use", 'v', []string{"As Tag_FP_arch", "SP only", "Reserved", "Deprecated"}},
	28: {"ABI_VFP_args", 'v', []string{"AAPCS", "VFP registers", "custom", "compatible"}},
	29: {"ABI_WMMX_args", 'v', []string{"AAPCS", "WMMX registers", "custom"}},
	30: {"ABI_optimization_goals", 'v', []string{
		"None", "Prefer Speed", "Aggressive Speed", "Prefer Size", "Aggressive Size",
		"Prefer Debug", "Aggressive Debug",
	}},
	31: {"ABI_FP_optimization_goals", 'v', []string{
		"None", "Prefer Speed", "Aggressive Speed", "Prefer Size", "Aggressive Size",
		"Prefer Accuracy", "Aggressive Accuracy",
	}},
	32: {"compatibility", 'c', nil},
	34: {"CPU_unaligned_access", 'v', []string{"None", "v6"}},
	36: {"FP_HP_extension", 'v', yesNo},
	38: {"ABI_FP_16bit_format", 'v', []string{"None", "IEEE 754", "Alternative Format"}},
	42: {"MPextension_use", 'v', yesNo},
	44: {"DIV_use", 'v', []string{"Allowed in Thumb-ISA, v7-R or v7-M", "Not allowed", "Allowed in v7-A with integer division extension"}},
	46: {"DSP_extension", 'v', []string{"Follow architecture", "Allowed"}},
	48: {"MVE_arch", 'v', []string{"No MVE", "MVE Integer only", "MVE Integer and FP"}},
	50: {"PAC_extension", 'v', []string{
		"No PAC/AUT instructions", "PAC/AUT instructions permitted in the NOP space",
		"PAC/AUT instructions permitted in the NOP and in the non-NOP space",
	}},
	52: {"BTI_extension", 'v', []string{
		"BTI instructions not permitted", "BTI instructions permitted in the NOP space",
		"BTI instructions permitted in the NOP and in the non-NOP space",
	}},
	64: {"nodefaults", 'd', nil},
	65: {"also_compatible_with", 'a', nil},
	66: {"T2EE_use", 'v', yesNo},
	67: {"conformance", 's', nil},
	68: {"Virtualization_use", 'v', []string{
		"Not Allowed", "TrustZone", "Virtualization Extensions",
		"TrustZone and Virtualization Extensions",
	}},
	70: {"MPextension_use_legacy", 'v', yesNo},
	74: {"BTI_use", 'v', []string{"Compiled without branch target enforcement", "Compiled with branch target enforcement"}},
	76: {"PACRET_use", 'v', []string{"Compiled without return address signing and authentication", "Compiled with return address signing and authentication"}},
}

// attributesRISCV holds the attributes of the ABI for RISC-V.
var attributesRISCV = map[uint64]attribute{
	4:  {"RISCV_stack_align", 'b', nil},
	5:  {"RISCV_arch", 's', nil},
	6:  {"RISCV_unaligned_access", 'v', []string{"No unaligned access", "Unaligned access"}},
	8:  {"RISCV_priv_spec", 'n', nil},
	10: {"RISCV_priv_spec_minor", 'n', nil},
	12: {"RISCV_priv_spec_revision", 'n', nil},
}

// floatsMIPS holds the forms of floating point that a file of MIPS uses.
var floatsMIPS = []string{
	"Hard or soft float", "Hard float (double precision)", "Hard float (single precision)",
	"Soft float", "Hard float (MIPS32r2 64-bit FPU 12 callee-saved)",
	"Hard float (32-bit CPU, Any FPU)", "Hard float (32-bit CPU, 64-bit FPU)",
	"Hard float compat (32-bit CPU, 64-bit FPU)", "NaN 2008 compatibility",
}

// attributesOf returns the attributes that the vendor vendor gives to files
// for the processor machine.
func attributesOf(vendor string, machine uint16) map[uint64]attribute {
	switch {
	case vendor == "aeabi" && machine == objfile.MachineARM:
		return attributesARM
	case vendor == "riscv" && machine == objfile.MachineRISCV:
		return attributesRISCV
	case vendor != "gnu":
		return nil
	case machine == objfile.MachineMIPS:
		return map[uint64]attribute{
			4: {"GNU_MIPS_ABI_FP", 'v', floatsMIPS},
			8: {"GNU_MIPS_ABI_MSA", 'v', []string{"Any MSA or not", "128-bit MSA"}},
		}
	case machine == objfile.MachinePPC || machine == objfile.MachinePPC64:
		return map[uint64]attribute{
			4:  {"GNU_Power_ABI_FP", 'f', nil},
			8:  {"GNU_Power_ABI_Vector", 'm', []string{"unspecified", "generic", "AltiVec", "SPE"}},
			12: {"GNU_Power_ABI_Struct_Return", 'm', []string{"unspecified", "r3/r4", "memory", "???"}},
		}
	case machine == objfile.MachineS390:
		return map[uint64]attribute{8: {"GNU_S390_ABI_Vector", 'v', []string{"any", "software", "hardware"}}}
	}
	return map[uint64]attribute{}
}

// attributes writes the attributes in b.
func (d *dumper) attributes(b []byte) {
	if b[0] != 'A' {
		d.printf("Unknown attributes version '%s'(%d) - expecting 'A'\n", d.p.Name(string(b[:1])), b[0])
		return
	}
	for b = b[1:]; len(b) > 0; {
		if len(b) < 4 {
			d.errorf("the attributes end too early")
			return
		}
		size := uint64(d.f.Order.Uint32(b))
		if size > uint64(len(b)) {
			d.errorf("a part of the attributes has %d bytes, and only %d are there", size, len(b))
			size = uint64(len(b))
		}
		if size < 5 {
			d.errorf("a part of the attributes has only %d bytes", size)
			return
		}
		part := string(b[4:size])
		b = b[size:]
		end := strings.IndexByte(part, 0)
		if end < 0 {
			d.errorf("the name of a vendor of attributes has no end")
			return
		}
		name := part[:end]
		d.printf("Attribute Section: %s\n", d.p.Name(name))
		list := attributesOf(name, d.f.Machine)
		for part = part[end+1:]; len(part) > 0; {
			if d.ctx.Err() != nil {
				return
			}
			if len(part) < 6 {
				d.errorf("a part of the attributes ends too early")
				break
			}
			tag := part[0]
			size := uint64(d.f.Order.Uint32([]byte(part[1:5])))
			if size > uint64(len(part)) {
				d.errorf("a part of the attributes has %d bytes, and only %d are there", size, len(part))
				size = uint64(len(part))
			}
			if size < 6 {
				d.errorf("a part of the attributes has only %d bytes", size)
				break
			}
			body := part[5:size]
			part = part[size:]
			switch tag {
			case 1:
				d.printf("File Attributes\n")
			case 2, 3:
				d.printf("%s Attributes:", [...]string{"Section", "Symbol"}[tag-2])
				for len(body) > 0 {
					n, rest, ok := leb(body)
					body = rest
					if !ok || n == 0 {
						break
					}
					d.printf(" %d", n)
				}
				d.printf("\n")
			default:
				d.printf("Unknown tag: %d\n", tag)
				list = nil
			}
			if list == nil {
				d.printf("  Unknown attribute:\n")
				d.hexLines([]byte(body), 0)
				d.printf("\n")
				continue
			}
			for len(body) > 0 {
				body = d.attribute(body, list)
			}
		}
	}
}

// leb reads a number of the form LEB128 at the start of s.
func leb(s string) (n uint64, rest string, ok bool) {
	for i := 0; i < len(s); i++ {
		if i < 9 {
			n |= uint64(s[i]&0x7f) << (7 * i)
		}
		if s[i]&0x80 == 0 {
			return n, s[i+1:], true
		}
	}
	return n, "", false
}

// attribute writes the attribute at the start of s, and returns the rest.
func (d *dumper) attribute(s string, list map[uint64]attribute) string {
	tag, s, ok := leb(s)
	if !ok {
		d.errorf("the number of an attribute has no end")
		return ""
	}
	a, known := list[tag]
	if !known {
		a = attribute{name: fmt.Sprintf("unknown_%d", tag), kind: 'x'}
		if tag&1 != 0 {
			a.kind = 's'
		}
	}
	d.printf("  Tag_%s: ", a.name)
	str := func() string {
		out := s
		if i := strings.IndexByte(s, 0); i >= 0 {
			out, s = s[:i], s[i+1:]
		} else {
			s = ""
			d.warnf("the text of an attribute has no end")
		}
		return d.p.Name(out)
	}
	if a.kind == 's' {
		d.printf("\"%s\"\n", str())
		return s
	}
	n, rest, ok := leb(s)
	if s = rest; !ok {
		d.printf("\n")
		d.errorf("the value of an attribute has no end")
		return ""
	}
	value := fmt.Sprintf("??? (%d)", n)
	if n < uint64(len(a.values)) {
		value = a.values[n]
	}
	switch a.kind {
	case 'x':
		value = fmt.Sprintf("%d (0x%x)", n, n)
	case 'n':
		value = fmt.Sprintf("%d", n)
	case 'b':
		value = fmt.Sprintf("%d-bytes", n)
	case 'd':
		value = "True"
	case 'c':
		value = fmt.Sprintf("flag = %d, vendor = %s", n, str())
	case 'p':
		switch n {
		case 0:
			value = "None"
		case 'A':
			value = "Application"
		case 'R':
			value = "Realtime"
		case 'M':
			value = "Microcontroller"
		case 'S':
			value = "Application or Realtime"
		}
	case 'l':
		if n >= 4 && n <= 12 {
			value = fmt.Sprintf("8-byte and up to %d-byte extended", 1<<n)
		}
	case 'a':
		value = "???"
		if n == 6 {
			var arch uint64
			if arch, s, ok = leb(s); ok && arch < uint64(len(attributesARM[6].values)) {
				value = attributesARM[6].values[arch]
			}
		}
		_ = str()
	case 'm':
		value = a.values[n&3]
		if n > 3 {
			value = fmt.Sprintf("(0x%x), %s", n, value)
		}
	case 'f':
		value = [...]string{"unspecified hard/soft float", "hard float", "soft float", "single-precision hard float"}[n&3] +
			[...]string{", unspecified long double", ", 128-bit IBM long double", ", 64-bit long double", ", 128-bit IEEE long double"}[n>>2&3]
		if n > 15 {
			value = fmt.Sprintf("(0x%x), %s", n, value)
		}
	}
	d.printf("%s\n", value)
	return s
}

// extensionsMIPS holds the extensions of the processors of MIPS.
var extensionsMIPS = []string{
	"None", "RMI XLR", "Cavium Networks Octeon2", "Cavium Networks OcteonP", "",
	"Cavium Networks Octeon", "Toshiba R5900", "MIPS R4650", "LSI R4010", "NEC VR4100",
	"Toshiba R3900", "MIPS R10000", "Broadcom SB-1", "NEC VR4111/VR4181", "NEC VR4120",
	"NEC VR5400", "NEC VR5500", "ST Microelectronics Loongson 2E",
	"ST Microelectronics Loongson 2F", "Cavium Networks Octeon3", "Imagination interAptiv MR2",
}

// asesMIPS holds the sets of instructions that a file of MIPS uses, from
// bit 0.
var asesMIPS = []string{
	"DSP ASE", "DSP R2 ASE", "Enhanced VA Scheme", "MCU (MicroController) ASE", "MDMX ASE",
	"MIPS-3D ASE", "MT ASE", "SmartMIPS ASE", "VZ ASE", "MSA ASE", "MIPS16 ASE",
	"MICROMIPS ASE", "XPA ASE", "DSP R3 ASE", "MIPS16e2 ASE", "CRC ASE", "", "GINV ASE",
	"Loongson MMI ASE", "Loongson CAM ASE", "Loongson EXT ASE", "Loongson EXT2 ASE",
}

// archMIPS writes the flags of the ABI and the global offset table of MIPS.
func (d *dumper) archMIPS() {
	i := d.f.Find(objfile.SectionMIPSFlags)
	if i >= 0 && d.f.Sections[i].Len != 0 {
		b, err := d.f.Data(i)
		if err != nil || len(b) != 24 {
			d.errorf("the section with the flags of the ABI of MIPS is not valid")
		} else {
			d.flagsMIPS(b)
		}
	}
	d.gotMIPS()
}

// flagsMIPS writes the flags of the ABI in b.
func (d *dumper) flagsMIPS(b []byte) {
	order := d.f.Order
	d.printf("\nMIPS ABI Flags Version: %d\n\nISA: MIPS%d", order.Uint16(b), b[2])
	if b[3] > 1 {
		d.printf("r%d", b[3])
	}
	d.printf("\n")
	for k, name := range [...]string{"GPR", "CPR1", "CPR2"} {
		size := -1
		if n := b[4+k]; n < 4 {
			size = [...]int{0, 32, 64, 128}[n]
		}
		d.printf("%s size: %d\n", name, size)
	}
	value := func(list []string, n uint32, unknown string) string {
		if n < uint32(len(list)) && list[n] != "" {
			return list[n]
		}
		return fmt.Sprintf(unknown, n)
	}
	d.printf("FP ABI: %s\n", value(floatsMIPS, uint32(b[7]), "??? (%d)"))
	d.printf("ISA Extension: %s\nASEs:", value(extensionsMIPS, order.Uint32(b[8:]), "Unknown (%d)"))
	ases := order.Uint32(b[12:])
	if ases == 0 {
		d.printf("\n\tNone")
	}
	for k := range 32 {
		switch {
		case ases&(1<<k) == 0:
		case k < len(asesMIPS) && asesMIPS[k] != "":
			d.printf("\n\t%s", asesMIPS[k])
		default:
			d.printf("\n\tUnknown (%x)", uint32(1)<<k)
		}
	}
	d.printf("\nFLAGS 1: %08x\nFLAGS 2: %08x\n", order.Uint32(b[16:]), order.Uint32(b[20:]))
}

// gotMIPS writes the global offset table of MIPS, whose parts the dynamic
// section gives.
func (d *dumper) gotMIPS() {
	unit := d.f.Unit()
	width := int(2 * unit)
	addr, dynamic := d.tag(tagPltGot)
	var local, first, all uint64
	var b []byte
	if dynamic {
		var ok1, ok2, ok3 bool
		local, ok1 = d.tag(tagMIPSLocalGot)
		first, ok2 = d.tag(tagMIPSGotSym)
		all, ok3 = d.tag(tagMIPSSymCount)
		if !ok1 || !ok2 || !ok3 {
			return
		}
		if first > all || all-first > maxHash || local > maxHash {
			d.errorf("the numbers of the global offset table in the dynamic section are not valid")
			return
		}
		var err error
		if b, err = d.memory(addr, (local+all-first)*unit); err != nil {
			d.errorf("the global offset table at address 0x%x cannot be read: %s", addr, err)
			return
		}
	} else {
		i := d.find(".got")
		if len(d.dyn) > 0 || i < 0 || d.f.Sections[i].Type == objfile.SectionNobits || d.f.Type == objfile.TypeRel {
			return
		}
		data, err := d.f.Data(i)
		if err != nil || len(data) == 0 {
			return
		}
		addr, b = d.f.Sections[i].Addr, data
		local = uint64(len(b)) / unit
	}
	value := func(i uint64) uint64 { return d.f.Word(b[i*unit:]) }
	entry := func(i uint64) {
		at := addr + i*unit
		d.printf("  %s %6d(gp) %s", d.address(at), int64(i*unit)-0x7ff0, d.address(value(i)))
	}
	title, initial := "Primary", "Initial"
	if !dynamic {
		title, initial = "Static", "Value"
	}
	d.printf("\n%s GOT:\n Canonical gp value: %s\n", title, d.address(addr+0x7ff0))
	head := func(name, more string) {
		d.printf("\n %s entries:\n  %*s %10s %*s%s\n", name, width, "Address", "Access", width, initial, more)
	}
	next := uint64(0)
	if local > 0 {
		purpose := func(s string) {
			if dynamic {
				d.printf(" %s", s)
			}
			d.printf("\n")
		}
		if dynamic {
			head("Reserved", " Purpose")
		} else {
			head("Reserved", "")
		}
		entry(0)
		purpose("Lazy resolver")
		next = 1
		if local > 1 && value(1)>>(8*unit-1) != 0 {
			entry(1)
			purpose("Module pointer (GNU extension)")
			next = 2
		}
	}
	if next < local {
		head("Local", "")
		for ; next < local; next++ {
			entry(next)
			d.printf("\n")
		}
	}
	if first < all {
		head("Global", fmt.Sprintf(" %*s %-7s %3s %s", width, "Sym.Val.", "Type", "Ndx", "Name"))
		t := d.dynTable()
		for n := first; n < all; n++ {
			entry(local + n - first)
			if n >= uint64(len(t.syms)) {
				d.printf(" <symbol index %d exceeds number of dynamic symbols>\n", n)
				continue
			}
			y := &t.syms[n]
			d.printf(" %s %-7s %3s %s\n", d.address(y.Value), symbolType(y.Kind(), d.f.Machine, d.f.Ident[7]),
				strings.TrimSpace(d.symbolSection16(y)), d.p.Name(text(t.strs, uint64(y.NameOff))))
		}
	}
	d.printf("\n")
}

// unwind writes the tables to unwind the stack of ARM.
func (d *dumper) unwind() {
	switch d.f.Machine {
	case objfile.MachineARM:
	case objfile.Machine386, objfile.MachineX8664:
		d.printf("No processor specific unwind information to decode\n")
		return
	default:
		d.printf("\nThe decoding of unwind sections for machine type %s is not currently supported.\n", machineName(d.f.Machine))
		return
	}
	found := false
	for i := range d.f.Sections {
		s := &d.f.Sections[i]
		if s.Type != sectionExidx {
			continue
		}
		found = true
		b, err := d.f.Data(i)
		if err != nil {
			d.errorf("section %d cannot be read: %s", i, err)
			continue
		}
		d.printf("\nUnwind section '%s' at offset 0x%x contains %d %s:\n\n", d.p.Name(d.sectionName(i)), s.Off, len(b)/8, entries(len(b)/8))
		d.unwindEntries(i, b)
	}
	if !found {
		d.printf("\nThere are no unwind sections in this file.\n")
	}
}

// sectionExidx is a section with an index of the tables for the stack.
const sectionExidx = 0x70000001

// unwindTarget is the place that a word of the tables names.
type unwindTarget struct {
	section int
	addr    uint32
}

// unwindEntries writes the entries of the index b in the section section.
func (d *dumper) unwindEntries(section int, b []byte) {
	order := d.f.Order
	// links holds what the relocations of an object say about a word.
	links := map[int]map[uint32]uint32{}
	loadLinks := func(section int) map[uint32]uint32 {
		if m, ok := links[section]; ok {
			return m
		}
		m := map[uint32]uint32{}
		links[section] = m
		if d.f.Type != objfile.TypeRel {
			return m
		}
		for k := range d.f.Sections {
			r := &d.f.Sections[k]
			if r.Type != objfile.SectionRel && r.Type != objfile.SectionRela || int(r.Info) != section {
				continue
			}
			data, err := d.f.Data(k)
			if err != nil {
				continue
			}
			for _, e := range d.parseRelocs(data, r.Type == objfile.SectionRela) {
				if e.kind != 0 {
					m[uint32(e.off)] = e.sym
				}
			}
		}
		return m
	}
	t := d.table(d.f.Find(objfile.SectionSymtab))
	addr := func(section int, off, word uint32) unwindTarget {
		rel := uint32(int32(word<<1) >> 1)
		if sym, ok := loadLinks(section)[off]; ok && uint64(sym) < uint64(len(t.syms)) {
			y := &t.syms[sym]
			return unwindTarget{int(y.Section), uint32(y.Value) + rel}
		}
		if d.f.Type == objfile.TypeRel {
			return unwindTarget{-1, rel}
		}
		return unwindTarget{-1, uint32(d.f.Sections[section].Addr) + off + rel}
	}
	names := d.functions(t)
	for off := uint32(0); len(b) >= 8; off, b = off+8, b[8:] {
		if d.ctx.Err() != nil {
			return
		}
		fn, word := addr(section, off, order.Uint32(b)), order.Uint32(b[4:])
		_, linked := loadLinks(section)[off+4]
		d.printf("0x%x%s: ", fn.addr, names(fn))
		switch {
		case word == 1 && !linked:
			d.printf("0x1 [cantunwind]\n")
		case word&0x80000000 != 0:
			d.printf("0x%x\n", word)
			d.unwindInline(word, nil)
		default:
			table := addr(section, off+4, word)
			d.printf("@0x%x\n", table.addr)
			d.unwindTable(table, addr, names)
		}
		d.printf("\n")
	}
}

// functions returns a function that names a place by the symbol before it.
func (d *dumper) functions(t *table) func(unwindTarget) string {
	type fn struct {
		at   uint32
		name string
	}
	bySection := map[int][]fn{}
	for i := range t.syms {
		y := &t.syms[i]
		k := y.Kind()
		if k != objfile.SymFunc && k != objfile.SymNone && k != objfile.SymObject || y.Raw == objfile.IndexUndef || y.Reserved() {
			continue
		}
		if name := text(t.strs, uint64(y.NameOff)); name != "" && !strings.HasPrefix(name, "$") {
			f := fn{uint32(y.Value) &^ uint32(boolInt(k == objfile.SymFunc)), name}
			bySection[int(y.Section)] = append(bySection[int(y.Section)], f)
			if d.f.Type != objfile.TypeRel {
				bySection[-1] = append(bySection[-1], f)
			}
		}
	}
	for _, list := range bySection {
		slices.SortStableFunc(list, func(a, b fn) int { return int(int64(a.at) - int64(b.at)) })
	}
	return func(p unwindTarget) string {
		if p.addr == 0 {
			return ""
		}
		best := -1
		list := bySection[p.section]
		for i, f := range list {
			if f.at > p.addr {
				break
			}
			if best < 0 || list[best].at != f.at {
				best = i
			}
		}
		switch {
		case best < 0:
			return ""
		case list[best].at == p.addr:
			return " <" + d.p.Name(list[best].name) + ">"
		}
		return fmt.Sprintf(" <%s+0x%x>", d.p.Name(list[best].name), p.addr-list[best].at)
	}
}

// unwindTable writes the entry of a table at the place p.
func (d *dumper) unwindTable(p unwindTarget, addr func(int, uint32, uint32) unwindTarget, names func(unwindTarget) string) {
	i := p.section
	if i < 0 {
		i = slices.IndexFunc(d.f.Sections, func(s objfile.ELFSection) bool {
			return s.Type == objfile.SectionProgbits && uint64(p.addr) >= s.Addr && uint64(p.addr)-s.Addr < s.Len
		})
	}
	if i < 0 || i >= len(d.f.Sections) {
		d.warnf("no section holds the table at 0x%x", p.addr)
		return
	}
	b, err := d.f.Data(i)
	off := p.addr - uint32(d.f.Sections[i].Addr)
	if err != nil || uint64(off)+4 > uint64(len(b)) {
		d.warnf("the table at 0x%x cannot be read", p.addr)
		return
	}
	word := d.f.Order.Uint32(b[off:])
	rest := b[off+4:]
	if word&0x80000000 == 0 {
		fn := addr(i, off, word)
		d.printf("  Personality routine: 0x%x%s\n", fn.addr, names(fn))
		if len(rest) < 4 {
			return
		}
		word, rest = d.f.Order.Uint32(rest), rest[4:]
		d.unwindCode(word, 24, int(word>>24), rest)
		return
	}
	d.unwindInline(word, rest)
}

// unwindInline writes the codes in the word word, and in the words after it.
func (d *dumper) unwindInline(word uint32, rest []byte) {
	n := word >> 24 & 0x7f
	d.printf("  Compact model index: %d\n", n)
	if n == 0 {
		d.unwindCode(word, 24, 0, rest)
		return
	}
	d.unwindCode(word, 16, int(word>>16&0xff), rest)
}

// unwindCode writes the codes to unwind the stack. The low bits bits of word
// hold the first ones, and the next more words in rest the others.
func (d *dumper) unwindCode(word uint32, bits, more int, rest []byte) {
	code := binary.BigEndian.AppendUint32(nil, word)[4-bits/8:]
	for range more {
		if len(rest) < 4 {
			d.errorf("the codes to unwind the stack pass the end of the table")
			break
		}
		code = binary.BigEndian.AppendUint32(code, d.f.Order.Uint32(rest))
		rest = rest[4:]
	}
	for len(code) > 0 {
		n, s := unwindOp(code)
		line := "  "
		for _, c := range code[:min(n, len(code))] {
			line += fmt.Sprintf("0x%02x ", c)
		}
		if n > len(code) {
			d.printf("%s[Truncated opcode]\n", line)
			return
		}
		d.printf("%s%s%s\n", line, strings.Repeat(" ", max(5*(2-n), 0)), s)
		code = code[n:]
	}
}

// registers returns the names of the registers of the bits of n, with the
// number of the first.
func registers(prefix string, n uint32, first int) string {
	var out []string
	for i := range 32 {
		if n&(1<<i) != 0 {
			out = append(out, fmt.Sprintf("%s%d", prefix, first+i))
		}
	}
	return "pop {" + strings.Join(out, ", ") + "}"
}

// span returns the names of count+1 registers from the register first.
func span(prefix string, first, count byte) string {
	if count == 0 {
		return fmt.Sprintf("pop {%s%d}", prefix, first)
	}
	return fmt.Sprintf("pop {%s%d-%s%d}", prefix, first, prefix, first+count)
}

// unwindOp returns the size and the meaning of the first code in b. The codes
// are in the ABI for the exceptions of the processors of Arm. The size is
// more than the size of b for a code that is cut.
func unwindOp(b []byte) (int, string) {
	c := b[0]
	switch {
	case c>>6 == 0:
		return 1, fmt.Sprintf("vsp = vsp + %d", int(c&0x3f)<<2+4)
	case c>>6 == 1:
		return 1, fmt.Sprintf("vsp = vsp - %d", int(c&0x3f)<<2+4)
	case c == 0x9d || c == 0x9f:
		return 1, "[Reserved]"
	case c>>4 == 9:
		return 1, fmt.Sprintf("vsp = r%d", c&15)
	case c>>4 == 10:
		n := uint32(1)<<(c&7+1) - 1
		if c&8 != 0 {
			n |= 1 << 10
		}
		return 1, registers("r", n, 4)
	case c == 0xb0:
		return 1, "finish"
	case c == 0xb4:
		return 1, "pop {ra_auth_code}"
	case c == 0xb5:
		return 1, "vsp as modifier for PAC validation"
	case c >= 0xb8 && c <= 0xbf, c >= 0xd0 && c <= 0xd7:
		return 1, span("D", 8, c&7)
	case c >= 0xc0 && c <= 0xc5:
		return 1, span("wR", 10, c&7)
	case c>>4 != 8 && c != 0xb1 && c != 0xb2 && c != 0xb3 && (c < 0xc6 || c > 0xc9):
		return 1, "[unsupported opcode]"
	case len(b) < 2:
		return 2, ""
	}
	x := b[1]
	switch c {
	case 0xb1, 0xc7:
		if x == 0 || x > 15 {
			return 2, "[Spare]"
		}
		if c == 0xc7 {
			return 2, registers("wCGR", uint32(x), 0)
		}
		return 2, registers("r", uint32(x), 0)
	case 0xb2:
		n, rest, ok := leb(string(b[1:]))
		if !ok {
			return len(b) + 1, ""
		}
		return len(b) - len(rest), fmt.Sprintf("vsp = vsp + %d", 0x204+n<<2)
	case 0xb3, 0xc9:
		return 2, span("D", x>>4, x&15)
	case 0xc6:
		return 2, span("wR", x>>4, x&15)
	case 0xc8:
		return 2, span("D", 16+x>>4, x&15)
	}
	n := uint32(c&15)<<8 | uint32(x)
	if n == 0 {
		return 2, "Refuse to unwind"
	}
	return 2, registers("r", n, 4)
}
