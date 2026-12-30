package readelf

import (
	"fmt"
	"strings"

	"github.com/xo/hail/applets/internal/objfile"
)

// noteNames holds the names of the notes that a program or a library has,
// whoever made them.
var noteNames = map[uint32]string{
	1: "NT_VERSION (version)", 2: "NT_ARCH (architecture)", 4: "GO BUILDID",
	0x100: "OPEN", 0x101: "func",
}

// noteNamesGNU holds the names of the notes of GNU.
var noteNamesGNU = map[uint32]string{
	1: "NT_GNU_ABI_TAG (ABI version tag)",
	2: "NT_GNU_HWCAP (DSO-supplied software HWCAP info)",
	3: "NT_GNU_BUILD_ID (unique build ID bitstring)",
	4: "NT_GNU_GOLD_VERSION (gold version)",
	5: "NT_GNU_PROPERTY_TYPE_0",
}

// noteNamesCore holds the names of the notes of a dump of a process.
var noteNamesCore = map[uint32]string{
	0x1: "NT_PRSTATUS (prstatus structure)", 0x2: "NT_FPREGSET (floating point registers)",
	0x3: "NT_PRPSINFO (prpsinfo structure)", 0x4: "NT_TASKSTRUCT (task structure)",
	0x6: "NT_AUXV (auxiliary vector)", 0x7: "NT_THRMISC (thrmisc structure)",
	0xa: "NT_PSTATUS (pstatus structure)", 0xc: "NT_FPREGS (floating point registers)",
	0xd: "NT_PSINFO (psinfo structure)", 0x10: "NT_LWPSTATUS (lwpstatus_t structure)",
	0x11: "NT_LWPSINFO (lwpsinfo_t structure)", 0x12: "NT_WIN32PSTATUS (win32_pstatus structure)",
	0x100: "NT_PPC_VMX (ppc Altivec registers)", 0x102: "NT_PPC_VSX (ppc VSX registers)",
	0x103: "NT_PPC_TAR (ppc TAR register)", 0x104: "NT_PPC_PPR (ppc PPR register)",
	0x105: "NT_PPC_DSCR (ppc DSCR register)", 0x106: "NT_PPC_EBB (ppc EBB registers)",
	0x107:      "NT_PPC_PMU (ppc PMU registers)",
	0x108:      "NT_PPC_TM_CGPR (ppc checkpointed GPR registers)",
	0x109:      "NT_PPC_TM_CFPR (ppc checkpointed floating point registers)",
	0x10a:      "NT_PPC_TM_CVMX (ppc checkpointed Altivec registers)",
	0x10b:      "NT_PPC_TM_CVSX (ppc checkpointed VSX registers)",
	0x10c:      "NT_PPC_TM_SPR (ppc TM special purpose registers)",
	0x10d:      "NT_PPC_TM_CTAR (ppc checkpointed TAR register)",
	0x10e:      "NT_PPC_TM_CPPR (ppc checkpointed PPR register)",
	0x10f:      "NT_PPC_TM_CDSCR (ppc checkpointed DSCR register)",
	0x200:      "NT_386_TLS (x86 TLS information)",
	0x201:      "NT_386_IOPERM (x86 I/O permissions)",
	0x202:      "NT_X86_XSTATE (x86 XSAVE extended state)",
	0x203:      "NT_X86_CET (x86 CET state)",
	0x204:      "NT_X86_SHSTK (x86 SHSTK state)",
	0x205:      "NT_X86_XSAVE_LAYOUT (x86 XSAVE Layout description)",
	0x300:      "NT_S390_HIGH_GPRS (s390 upper register halves)",
	0x301:      "NT_S390_TIMER (s390 timer register)",
	0x302:      "NT_S390_TODCMP (s390 TOD comparator register)",
	0x303:      "NT_S390_TODPREG (s390 TOD programmable register)",
	0x304:      "NT_S390_CTRS (s390 control registers)",
	0x305:      "NT_S390_PREFIX (s390 prefix register)",
	0x306:      "NT_S390_LAST_BREAK (s390 last breaking event address)",
	0x307:      "NT_S390_SYSTEM_CALL (s390 system call restart data)",
	0x308:      "NT_S390_TDB (s390 transaction diagnostic block)",
	0x309:      "NT_S390_VXRS_LOW (s390 vector registers 0-15 upper half)",
	0x30a:      "NT_S390_VXRS_HIGH (s390 vector registers 16-31)",
	0x30b:      "NT_S390_GS_CB (s390 guarded-storage registers)",
	0x30c:      "NT_S390_GS_BC (s390 guarded-storage broadcast control)",
	0x400:      "NT_ARM_VFP (arm VFP registers)",
	0x401:      "NT_ARM_TLS (AArch TLS registers)",
	0x402:      "NT_ARM_HW_BREAK (AArch hardware breakpoint registers)",
	0x403:      "NT_ARM_HW_WATCH (AArch hardware watchpoint registers)",
	0x404:      "NT_ARM_SYSTEM_CALL (AArch system call number)",
	0x405:      "NT_ARM_SVE (AArch SVE registers)",
	0x406:      "NT_ARM_PAC_MASK (AArch pointer authentication code masks)",
	0x407:      "NT_ARM_PACA_KEYS (ARM pointer authentication address keys)",
	0x408:      "NT_ARM_PACG_KEYS (ARM pointer authentication generic keys)",
	0x409:      "NT_ARM_TAGGED_ADDR_CTRL (AArch tagged address control)",
	0x40a:      "NT_ARM_PAC_ENABLED_KEYS (AArch64 pointer authentication enabled keys)",
	0x40b:      "NT_ARM_SSVE (AArch64 streaming SVE registers)",
	0x40c:      "NT_ARM_ZA (AArch64 SME ZA register)",
	0x40d:      "NT_ARM_ZT (AArch64 SME2 ZT registers)",
	0x40e:      "NT_ARM_FPMR (AArch64 Floating Point Mode Register)",
	0x40f:      "NT_ARM_POE (AArch64 Permission Overlay Extension Register)",
	0x600:      "NT_ARC_V2 (ARC HS accumulator/extra registers)",
	0x900:      "NT_RISCV_CSR (RISC-V control and status registers)",
	noteFile:   "NT_FILE (mapped files)",
	0x46e62b7f: "NT_PRXFPREG (user_xfpregs structure)",
	0x53494749: "NT_SIGINFO (siginfo_t data)",
}

// noteNamesFreeBSD holds the notes of a dump of FreeBSD that differ.
var noteNamesFreeBSD = map[uint32]string{
	0x8: "NT_PROCSTAT_PROC (proc data)", 0x9: "NT_PROCSTAT_FILES (files data)",
	0xa: "NT_PROCSTAT_VMMAP (vmmap data)", 0xb: "NT_PROCSTAT_GROUPS (groups data)",
	0xc: "NT_PROCSTAT_UMASK (umask data)", 0xd: "NT_PROCSTAT_RLIMIT (rlimit data)",
	0xe: "NT_PROCSTAT_OSREL (osreldate data)", 0xf: "NT_PROCSTAT_PSSTRINGS (ps_strings data)",
	0x10: "NT_PROCSTAT_AUXV (auxv data)", 0x11: "NT_PTLWPINFO (ptrace_lwpinfo structure)",
	0x200: "NT_X86_SEGBASES (x86 segment base registers)",
}

// noteNamesOpenBSD holds the notes of a dump of OpenBSD that differ.
var noteNamesOpenBSD = map[uint32]string{
	0xa: "OpenBSD procinfo structure", 0xb: "OpenBSD ELF auxiliary vector data",
	0x14: "OpenBSD regular registers", 0x15: "OpenBSD floating point registers",
	0x17: "OpenBSD window cookie",
}

// noteFile is the note with the files that a process had in its memory.
const noteFile = 0x46494c45

// noteName returns the name of the note t of the owner owner.
func (d *dumper) noteName(owner string, t uint32) string {
	name := ""
	core := d.f.Type == objfile.TypeCore
	switch {
	case owner == "GNU":
		name = noteNamesGNU[t]
	case owner == "stapsdt":
		if t == 3 {
			name = "NT_STAPSDT (SystemTap probe descriptors)"
		}
	case owner == "FDO" && t == 0xcafe1a7e:
		name = "FDO_PACKAGING_METADATA"
	case owner == "FDO" && t == 0x407c0c0a:
		name = "FDO_DLOPEN_METADATA"
	case strings.HasPrefix(owner, "NetBSD-CORE"):
		name = noteNameNetBSD(t)
	case core && owner == "FreeBSD":
		if name = noteNamesFreeBSD[t]; name == "" {
			name = noteNamesCore[t]
		}
	case core && strings.HasPrefix(owner, "OpenBSD"):
		if name = noteNamesOpenBSD[t]; name == "" {
			name = noteNamesCore[t]
		}
	case core:
		name = noteNamesCore[t]
	case t == 7 && owner == "FreeBSD":
		name = noteNamesCore[t]
	default:
		name = noteNames[t]
	}
	if name == "" {
		return fmt.Sprintf("Unknown note type: (0x%08x)", t)
	}
	return name
}

// noteNameNetBSD returns the name of the note t in a dump of NetBSD.
func noteNameNetBSD(t uint32) string {
	switch {
	case t == 1:
		return "NetBSD procinfo structure"
	case t == 2:
		return "NetBSD ELF auxiliary vector data"
	case t == 24:
		return "PT_LWPSTATUS (ptrace_lwpstatus structure)"
	case t == 33:
		return "PT_GETREGS (reg structure)"
	case t == 35:
		return "PT_GETFPREGS (fpreg structure)"
	case t >= 32:
		return fmt.Sprintf("PT_FIRSTMACH+%d", t-32)
	}
	return ""
}

// notes writes the notes of the file. The segments of a dump of a process
// have them, and the sections of any other file.
func (d *dumper) notes() {
	found := false
	if d.f.Type != objfile.TypeCore {
		for i := range d.f.Sections {
			if s := &d.f.Sections[i]; s.Type == objfile.SectionNote && s.Len != 0 {
				if d.ctx.Err() != nil {
					return
				}
				d.noteSection(i)
				found = true
			}
		}
	}
	if found {
		return
	}
	for i := range d.f.Segments {
		if d.ctx.Err() != nil {
			return
		}
		p := &d.f.Segments[i]
		if p.Type != objfile.SegmentNote || p.FileLen == 0 {
			continue
		}
		d.printf("\nDisplaying notes found at file offset 0x%08x with length 0x%08x:\n", p.Off, p.FileLen)
		b, err := d.f.Bytes(p.Off, p.FileLen)
		if err != nil {
			d.errorf("the notes at offset 0x%x cannot be read: %s", p.Off, err)
			continue
		}
		d.noteList(b, p.Aligned)
		found = true
	}
	if !found && d.f.Type == objfile.TypeCore {
		d.printf("No notes found file.\n")
	}
}

// noteSection writes the notes in the section i.
func (d *dumper) noteSection(i int) {
	b, err := d.f.Data(i)
	if err != nil {
		d.errorf("the notes in section %d cannot be read: %s", i, err)
		return
	}
	d.printf("\nDisplaying notes found in: %s\n", d.p.Name(d.sectionName(i)))
	d.noteList(b, d.f.Sections[i].Align)
}

// noteList writes the notes in b, whose parts start at multiples of align.
func (d *dumper) noteList(b []byte, align uint64) {
	d.printf("  %-20s %-10s\tDescription\n", "Owner", "Data size")
	switch {
	case align < 4:
		align = 4
	case align != 4 && align != 8:
		d.warnf("Corrupt note: alignment %d, expecting 4 or 8", align)
		return
	}
	round := func(n uint64) uint64 { return (n + align - 1) &^ (align - 1) }
	size := uint64(len(b))
	for at := uint64(0); at < size; {
		if d.ctx.Err() != nil {
			return
		}
		if size-at < 12 {
			d.warnf("Corrupt note: only %d bytes remain, not enough for a full note", size-at)
			return
		}
		names, descs := uint64(d.f.Order.Uint32(b[at:])), uint64(d.f.Order.Uint32(b[at+4:]))
		kind := d.f.Order.Uint32(b[at+8:])
		name := at + 12
		desc := round(name + names)
		next := round(desc + descs)
		if names > size-name || desc > size || descs > size-desc || next > size {
			d.warnf("note with invalid namesz and/or descsz found at offset 0x%x", at)
			d.warnf(" type: 0x%x, namesize: 0x%x, descsize: 0x%x, alignment: %d", kind, names, descs, align)
			return
		}
		owner := "(NONE)"
		if names > 0 {
			owner = string(b[name : name+names])
			if i := strings.IndexByte(owner, 0); i >= 0 {
				owner = owner[:i]
			}
		}
		d.note(owner, kind, b[desc:desc+descs])
		at = next
	}
}

// note writes one note.
func (d *dumper) note(owner string, kind uint32, b []byte) {
	if strings.HasPrefix(owner, "NetBSD") && !strings.HasPrefix(owner, "NetBSD-CORE") {
		d.noteNetBSD(kind, b)
		return
	}
	end := "\n"
	if d.o.wide {
		end = "\t"
	}
	d.printf("  %s 0x%08x\t%s%s", pad(d.p.Name(owner), 20), len(b), d.noteName(owner, kind), end)
	switch {
	case owner == "GNU":
		d.noteGNU(kind, b)
		return
	case owner == "stapsdt":
		d.noteProbe(b)
		return
	case owner == "FDO":
		title := ""
		switch kind {
		case 0xcafe1a7e:
			title = "    Packaging Metadata: "
		case 0x407c0c0a:
			title = "    Dlopen Metadata: "
		default:
			if d.o.wide {
				d.printf("\n")
			}
			return
		}
		d.printf("%s%s\n", title, d.p.Name(text(string(b), 0)))
		return
	case owner == "CORE" && kind == noteFile:
		d.noteFiles(b)
		return
	case owner == "CORE":
		if d.o.wide {
			d.printf("\n")
		}
		return
	}
	if len(b) > 0 {
		d.printf("   description data: ")
		d.hexBytes(b)
	}
	d.printf("\n")
}

// hexBytes writes the bytes b in hexadecimal.
func (d *dumper) hexBytes(b []byte) {
	for _, c := range b {
		d.printf("%02x ", c)
	}
}

// noteNetBSD writes a note that NetBSD puts in its programs.
func (d *dumper) noteNetBSD(kind uint32, b []byte) {
	number := func() uint32 {
		var full [4]byte
		copy(full[:], b)
		return d.f.Order.Uint32(full[:])
	}
	switch kind {
	case 1:
		v := number()
		tail := fmt.Sprintf(".%d", v/100%100)
		if letter := v / 10000 % 100; letter != 0 {
			tail = string(rune('A' + letter%26))
			if letter > 26 {
				tail = "Z" + tail
			}
		}
		d.printf("  NetBSD\t\t0x%08x\tIDENT %d (%d.%d%s)\n", len(b), v, v/100000000, v/1000000%100, tail)
	case 3:
		d.printf("  NetBSD\t\t0x%08x\tPaX <%s>\n", len(b), paxNames(number()))
	case 5:
		d.printf("  NetBSD\t\t0x%08x\tMARCH <%s>\n", len(b), d.p.Name(text(string(b), 0)))
	default:
		d.printf("  NetBSD\t0x%08x\tUnknown note type: (0x%08x)\n", len(b), kind)
	}
}

// paxNames returns the names of the bits of n for the system PaX.
func paxNames(n uint32) string {
	out := ""
	for i, name := range [...]string{"+mprotect", "-mprotect", "+guard", "-guard", "+ASLR", "-ASLR"} {
		if n&(1<<i) != 0 {
			out += name
		}
	}
	return out
}

// noteGNU writes the data of a note of GNU.
func (d *dumper) noteGNU(kind uint32, b []byte) {
	order := d.f.Order
	switch kind {
	case 1:
		if len(b) < 16 {
			d.printf("    <corrupt GNU_ABI_TAG>\n")
			return
		}
		name := "Unknown"
		if n := order.Uint32(b); n < 7 {
			name = [...]string{"Linux", "Hurd", "Solaris", "FreeBSD", "NetBSD", "Syllable", "NaCl"}[n]
		}
		d.printf("    OS: %s, ABI: %d.%d.%d\n", name, order.Uint32(b[4:]), order.Uint32(b[8:]), order.Uint32(b[12:]))
	case 2:
		d.printf("      Hardware Capabilities: ")
		if len(b) < 8 {
			d.printf("\n")
			d.errorf("<corrupt GNU_HWCAP>")
			return
		}
		d.printf("num entries: %d, enabled mask: %x\n", order.Uint32(b), order.Uint32(b[4:]))
	case 3:
		d.printf("    Build ID: %x\n", b)
	case 4:
		d.printf("    Version: %s\n", d.p.Name(text(string(b)+"\x00", 0)))
	case 5:
		d.properties(b)
	default:
		if len(b) > 0 {
			d.printf("    Description data: ")
			d.hexBytes(b)
		}
		d.printf("\n")
	}
}

// noteProbe writes a note of SystemTap.
func (d *dumper) noteProbe(b []byte) {
	unit := int(d.f.Unit())
	var words [3]string
	ok := len(b) >= 3*unit
	if ok {
		rest := string(b[3*unit:])
		for i := range words {
			end := strings.IndexByte(rest, 0)
			if ok = end >= 0; !ok {
				break
			}
			words[i], rest = rest[:end], rest[end+1:]
		}
	}
	if !ok {
		d.printf("  <corrupt - note is too small>\n")
		d.errorf("the data of a note of SystemTap is too small")
		return
	}
	d.printf("    Provider: %s\n    Name: %s\n", d.p.Name(words[0]), d.p.Name(words[1]))
	d.printf("    Location: 0x%s, Base: 0x%s, Semaphore: 0x%s\n", d.address(d.f.Word(b)), d.address(d.f.Word(b[unit:])), d.address(d.f.Word(b[2*unit:])))
	d.printf("    Arguments: %s\n", d.p.Name(words[2]))
}

// noteFiles writes the files that a process had in its memory.
func (d *dumper) noteFiles(b []byte) {
	unit := uint64(d.f.Unit())
	if uint64(len(b)) < 2*unit {
		d.errorf("the note with the files is too short for its header")
		return
	}
	count, page := d.f.Word(b), d.f.Word(b[unit:])
	if b = b[2*unit:]; count > uint64(len(b))/(3*unit) {
		d.errorf("the note with the files is too short for %d files", count)
		return
	}
	width := 2 + 2*int(unit)
	d.printf("    Page size: %d\n", page)
	d.printf("    %*s%*s%*s\n", width, "Start", width+2, "End", width+2-boolInt(!d.f.Wide), "Page Offset")
	names := string(b[count*3*unit:])
	for range count {
		d.printf("    0x%s  0x%s  0x%s\n", d.address(d.f.Word(b)), d.address(d.f.Word(b[unit:])), d.address(d.f.Word(b[2*unit:])))
		b = b[3*unit:]
		end := strings.IndexByte(names, 0)
		if end < 0 {
			d.errorf("the note with the files has too few names")
			return
		}
		d.printf("        %s\n", d.p.Name(names[:end]))
		names = names[end+1:]
	}
}

// boolInt returns 1 for true.
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// The bits of the properties of a program, from bit 0. The names of the parts
// of the processor are those of the supplement for x86-64.
var (
	x86Features = []string{"IBT", "SHSTK", "LAM_U48", "LAM_U57"}
	x86Uses     = strings.Fields("x86 x87 MMX XMM YMM ZMM FXSR XSAVE XSAVEOPT XSAVEC TMM MASK")
	x86Levels   = strings.Fields("x86-64-baseline x86-64-v2 x86-64-v3 x86-64-v4")
	x86Old      = strings.Fields(`i486 586 686 SSE SSE2 SSE3 SSSE3 SSE4_1 SSE4_2 AVX AVX2
		AVX512F AVX512CD AVX512ER AVX512PF AVX512VL AVX512DQ AVX512BW`)
	x86Old2 = strings.Fields(`CMOV SSE SSE2 SSE3 SSSE3 SSE4_1 SSE4_2 AVX AVX2 FMA AVX512F
		AVX512CD AVX512ER AVX512PF AVX512VL AVX512DQ AVX512BW AVX512_4FMAPS AVX512_4VNNIW
		AVX512_BITALG AVX512_IFMA AVX512_VBMI AVX512_VBMI2 AVX512_VNNI AVX512_BF16`)
)

// property describes a property whose value is a set of bits.
type property struct {
	title string
	bits  []string
	// none is the text for no bit.
	none string
}

// propertyOf returns the property kind of the processor machine.
func propertyOf(kind uint32, machine uint16) (property, bool) {
	switch machine {
	case objfile.Machine386, objfile.MachineX8664:
		switch kind {
		case 0xc0000000:
			return property{"x86 ISA used", x86Old, ""}, true
		case 0xc0000001:
			return property{"x86 ISA needed", x86Old, ""}, true
		case 0xc0000002:
			return property{"x86 feature", x86Features, "<None>"}, true
		case 0xc0008000:
			return property{"x86 ISA needed", x86Old2, ""}, true
		case 0xc0008001:
			return property{"x86 feature needed", x86Uses, "<None>"}, true
		case 0xc0008002:
			return property{"x86 ISA needed", x86Levels, ""}, true
		case 0xc0010000:
			return property{"x86 ISA used", x86Old2, ""}, true
		case 0xc0010001:
			return property{"x86 feature used", x86Uses, "<None>"}, true
		case 0xc0010002:
			return property{"x86 ISA used", x86Levels, ""}, true
		}
	case objfile.MachineAArch64:
		if kind == 0xc0000000 {
			return property{"AArch64 feature", []string{"BTI", "PAC", "GCS"}, ""}, true
		}
	case objfile.MachineRISCV:
		if kind == 0xc0000000 {
			return property{"RISC-V AND feature", []string{"CFI_LP_UNLABELED", "CFI_SS"}, ""}, true
		}
	}
	if kind == 0xb0008000 {
		return property{"1_needed", []string{"indirect external access"}, ""}, true
	}
	return property{}, false
}

// set returns the names of the bits of n.
func (p *property) set(n uint32) string {
	if n == 0 {
		return p.none
	}
	var out []string
	for i := range 32 {
		switch {
		case n&(1<<i) == 0:
		case i < len(p.bits):
			out = append(out, p.bits[i])
		default:
			out = append(out, fmt.Sprintf("<unknown: %x>", uint32(1)<<i))
		}
	}
	return strings.Join(out, ", ")
}

// properties writes the properties in b.
func (d *dumper) properties(b []byte) {
	unit := int(d.f.Unit())
	d.printf("      Properties: ")
	if len(b) < 8 || len(b)%unit != 0 {
		d.printf("<corrupt GNU_PROPERTY_TYPE, size = %s>\n", hexOrZero(uint32(len(b))))
		return
	}
	between := "\n\t"
	if d.o.wide {
		between = ", "
	}
	for i := 0; ; i++ {
		if i > 0 {
			d.printf("%s", between)
		}
		if len(b) < 8 {
			d.printf("<corrupt descsz: %s>", hexOrZero(uint32(len(b))))
			break
		}
		kind, size := d.f.Order.Uint32(b), d.f.Order.Uint32(b[4:])
		b = b[8:]
		if uint64(size) > uint64(len(b)) {
			d.printf("<corrupt type (0x%x) datasz: 0x%x>", kind, size)
			break
		}
		d.printf("%s", d.property(kind, b[:size]))
		b = b[min((int(size)+unit-1)/unit*unit, len(b)):]
		if len(b) == 0 {
			break
		}
	}
	d.printf("\n")
}

// property returns the text for the property kind with the data b.
func (d *dumper) property(kind uint32, b []byte) string {
	bad := fmt.Sprintf("<corrupt length: %s> ", hexOrZero(uint32(len(b))))
	order := d.f.Order
	if p, ok := propertyOf(kind, d.f.Machine); ok {
		if len(b) != 4 {
			return p.title + ": " + bad
		}
		return p.title + ": " + p.set(order.Uint32(b))
	}
	switch {
	case kind == 1:
		if uint64(len(b)) != d.f.Unit() {
			return "stack size: " + bad
		}
		return fmt.Sprintf("stack size: 0x%x", d.f.Word(b))
	case kind == 2 || kind == 3:
		name := "no copy on protected "
		if kind == 3 {
			name = "memory seal "
		}
		if len(b) != 0 {
			return name + bad
		}
		return name
	case kind >= 0xb0000000 && kind <= 0xb000ffff:
		name := "UINT32_AND"
		if kind >= 0xb0008000 {
			name = "UINT32_OR"
		}
		name += fmt.Sprintf(" (0x%x): ", kind)
		if len(b) != 4 {
			return name + bad
		}
		return name + hexOrZero(order.Uint32(b))
	}
	name := "unknown"
	switch {
	case kind >= 0xe0000000:
		name = "application-specific"
	case kind >= 0xc0000000:
		name = "processor-specific"
	}
	var out strings.Builder
	fmt.Fprintf(&out, "<%s type 0x%x data: ", name, kind)
	for _, c := range b {
		fmt.Fprintf(&out, "%02x ", c)
	}
	return out.String() + ">"
}
