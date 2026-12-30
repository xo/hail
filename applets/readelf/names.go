package readelf

import (
	"fmt"
	"strings"

	"github.com/xo/hail/applets/internal/objfile"
)

// osSystems holds the systems of the byte EI_OSABI.
var osSystems = map[byte]string{
	0: "UNIX - System V", 1: "UNIX - HP-UX", 2: "UNIX - NetBSD", 3: "UNIX - GNU",
	6: "UNIX - Solaris", 7: "UNIX - AIX", 8: "UNIX - IRIX", 9: "UNIX - FreeBSD",
	10: "UNIX - TRU64", 11: "Novell - Modesto", 12: "UNIX - OpenBSD",
	13: "VMS - OpenVMS", 14: "HP - Non-Stop Kernel", 15: "AROS", 16: "FenixOS",
	17: "Nuxi CloudABI", 18: "Stratus Technologies OpenVOS",
}

// The systems that change the meaning of a value.
const (
	osGNU     = 3
	osFreeBSD = 9
)

// osName returns the name of the system os for the processor machine.
func osName(os byte, machine uint16) string {
	if s, ok := osSystems[os]; ok {
		return s
	}
	if os == 97 && machine == objfile.MachineARM {
		return "ARM"
	}
	return fmt.Sprintf("<unknown: %x>", os)
}

// machines holds the names of the processors.
var machines = map[uint16]string{
	0: "None", 2: "Sparc", 3: "Intel 80386", 4: "MC68000", 5: "MC88000",
	6: "Intel MCU", 7: "Intel 80860", 8: "MIPS R3000", 9: "IBM System/370",
	10: "MIPS R4000 big-endian", 15: "HPPA", 18: "Sparc v8+", 19: "Intel 80960",
	20: "PowerPC", 21: "PowerPC64", 22: "IBM S/390", 40: "ARM",
	41: "Digital Alpha (old)", 42: "Renesas / SuperH SH", 43: "Sparc v9",
	50: "Intel IA-64", 62: "Advanced Micro Devices X86-64",
	83: "Atmel AVR 8-bit microcontroller", 92: "OpenRISC 1000",
	94: "Tensilica Xtensa Processor", 106: "Analog Devices Blackfin",
	164: "QUALCOMM DSP6 Processor", 183: "AArch64", 189: "Xilinx MicroBlaze",
	190: "NVIDIA CUDA architecture", 224: "AMD GPU", 243: "RISC-V",
	247: "Linux BPF", 252: "C-SKY", 258: "LoongArch", 0x9026: "Alpha",
}

// machineName returns the name of the processor m.
func machineName(m uint16) string {
	if s, ok := machines[m]; ok {
		return s
	}
	return fmt.Sprintf("<unknown>: 0x%x", m)
}

// sectionTypes holds the types of sections without their start SHT_.
var sectionTypes = map[uint32]string{
	0: "NULL", 1: "PROGBITS", 2: "SYMTAB", 3: "STRTAB", 4: "RELA", 5: "HASH",
	6: "DYNAMIC", 7: "NOTE", 8: "NOBITS", 9: "REL", 10: "SHLIB", 11: "DYNSYM",
	14: "INIT_ARRAY", 15: "FINI_ARRAY", 16: "PREINIT_ARRAY", 17: "GROUP",
	18: "SYMTAB SECTION INDICES", 19: "RELR",
	0x6fff4c03: "LLVM_ADDRSIG",
	0x6ffffff4: "GNU_SFRAME", 0x6ffffff5: "GNU_ATTRIBUTES", 0x6ffffff6: "GNU_HASH",
	0x6ffffff7: "GNU_LIBLIST", 0x6ffffff8: "CHECKSUM", 0x6ffffffa: "SUNW_MOVE",
	0x6ffffffb: "SUNW_COMDAT", 0x6ffffffc: "SUNW_SYMINFO", 0x6ffffffd: "VERDEF",
	0x6ffffffe: "VERNEED", 0x6fffffff: "VERSYM",
}

// Types of sections that belong to one processor.
var (
	sectionTypesMIPS = map[uint32]string{
		0x70000000: "MIPS_LIBLIST", 0x70000001: "MIPS_MSYM", 0x70000002: "MIPS_CONFLICT",
		0x70000003: "MIPS_GPTAB", 0x70000004: "MIPS_UCODE", 0x70000005: "MIPS_DEBUG",
		0x70000006: "MIPS_REGINFO", 0x7000000b: "MIPS_IFACE", 0x7000000c: "MIPS_CONTENT",
		0x7000000d: "MIPS_OPTIONS", 0x7000001e: "MIPS_DWARF", 0x70000020: "MIPS_SYMBOL_LIB",
		0x70000021: "MIPS_EVENTS", 0x7000002a: "MIPS_ABIFLAGS", 0x7000002b: "MIPS_XHASH",
	}
	sectionTypesARM = map[uint32]string{
		0x70000001: "ARM_EXIDX", 0x70000002: "ARM_PREEMPTMAP", 0x70000003: "ARM_ATTRIBUTES",
		0x70000004: "ARM_DEBUGOVERLAY", 0x70000005: "ARM_OVERLAYSECTION",
	}
	sectionTypesAArch64 = map[uint32]string{
		0x70000003: "AARCH64_ATTRIBUTES", 0x70000004: "AARCH64_AUTH_RELR",
		0x70000007: "AARCH64_MEMTAG_GLOBALS_STATIC", 0x70000008: "AARCH64_MEMTAG_GLOBALS_DYNAMIC",
	}
)

// sectionType returns the name of the type t.
func sectionType(t uint32, machine uint16) string {
	name := ""
	switch machine {
	case objfile.MachineMIPS:
		name = sectionTypesMIPS[t]
	case objfile.MachineARM:
		name = sectionTypesARM[t]
	case objfile.MachineAArch64:
		name = sectionTypesAArch64[t]
	case objfile.MachineX8664:
		if t == 0x70000001 {
			name = "X86_64_UNWIND"
		}
	case objfile.MachineRISCV:
		if t == 0x70000003 {
			name = "RISCV_ATTRIBUTES"
		}
	}
	if name == "" {
		name = sectionTypes[t]
	}
	switch {
	case name != "":
		return name
	case t >= 0x80000000:
		return fmt.Sprintf("LOUSER+%s", hexOrZero(t-0x80000000))
	case t >= 0x70000000:
		return fmt.Sprintf("LOPROC+%s", hexOrZero(t-0x70000000))
	case t >= 0x60000000:
		return fmt.Sprintf("LOOS+%s", hexOrZero(t-0x60000000))
	}
	return fmt.Sprintf("%08x: <unknown>", t)
}

// hexOrZero returns n as %#x of C writes it.
func hexOrZero(n uint32) string {
	if n == 0 {
		return "0"
	}
	return fmt.Sprintf("0x%x", n)
}

// flagLetters holds the letters of the flags of a section.
var flagLetters = map[uint64]byte{
	0x1: 'W', 0x2: 'A', 0x4: 'X', 0x10: 'M', 0x20: 'S', 0x40: 'I', 0x80: 'L',
	0x100: 'O', 0x200: 'G', 0x400: 'T', 0x800: 'C', 0x80000000: 'E',
}

// flagWords holds the names of the flags of a section.
var flagWords = []struct {
	bit  uint64
	name string
}{
	{0x1, "WRITE"}, {0x2, "ALLOC"}, {0x4, "EXEC"}, {0x10, "MERGE"}, {0x20, "STRINGS"},
	{0x40, "INFO LINK"}, {0x80, "LINK ORDER"}, {0x100, "OS NONCONF"}, {0x200, "GROUP"},
	{0x400, "TLS"}, {0x800, "COMPRESSED"},
}

// The flags of a section that only GNU and FreeBSD give a meaning.
const (
	flagRetain  = 0x200000
	flagMbind   = 0x1000000
	flagsOS     = 0x0ff00000
	flagsProc   = 0xf0000000
	flagExclude = 0x80000000
	flagLarge   = 0x10000000
	flagPure    = 0x20000000
)

// sectionFlags returns the letters of the flags fl.
func sectionFlags(fl uint64, machine uint16, os byte) string {
	var b strings.Builder
	osSeen, procSeen := false, false
	for bit := uint64(1); bit != 0; bit <<= 1 {
		if fl&bit == 0 {
			continue
		}
		c, ok := flagLetters[bit]
		switch {
		case ok:
		case bit == flagLarge && machine == objfile.MachineX8664:
			c = 'l'
		case bit == flagLarge && machine == objfile.MachinePPC:
			c = 'v'
		case bit == flagPure && machine == objfile.MachineARM:
			c = 'y'
		case bit == flagRetain && (os == osGNU || os == osFreeBSD):
			c = 'R'
		case bit == flagMbind && flagsOS&fl == bit:
			c = 'D'
		case bit&flagsOS != 0:
			if osSeen {
				continue
			}
			c, osSeen = 'o', true
		case bit&flagsProc != 0:
			if procSeen {
				continue
			}
			c, procSeen = 'p', true
		default:
			c = 'x'
		}
		b.WriteByte(c)
	}
	return b.String()
}

// segmentTypes holds the types of segments without their start PT_.
var segmentTypes = map[uint32]string{
	0: "NULL", 1: "LOAD", 2: "DYNAMIC", 3: "INTERP", 4: "NOTE", 5: "SHLIB",
	6: "PHDR", 7: "TLS",
	0x6474e550: "GNU_EH_FRAME", 0x6474e551: "GNU_STACK", 0x6474e552: "GNU_RELRO",
	0x6474e553: "GNU_PROPERTY", 0x6474e554: "GNU_SFRAME",
	0x65a3dbe5: "OPENBSD_MUTABLE", 0x65a3dbe6: "OPENBSD_RANDOMIZE",
	0x65a3dbe7: "OPENBSD_WXNEEDED", 0x65a3dbe8: "OPENBSD_NOBTCFI",
	0x65a41be6: "OPENBSD_BOOTDATA",
}

// segmentType returns the name of the type t of a segment.
func segmentType(t uint32, machine uint16) string {
	name := segmentTypes[t]
	switch {
	case name != "":
		return name
	case machine == objfile.MachineMIPS && t-0x70000000 < 4:
		return [...]string{"REGINFO", "RTPROC", "OPTIONS", "ABIFLAGS"}[t-0x70000000]
	case machine == objfile.MachineARM && t == 0x70000000:
		return "ARM_ARCHEXT"
	case machine == objfile.MachineARM && t == segmentExidx:
		return "ARM_EXIDX"
	case machine == objfile.MachineAArch64 && t == 0x70000000:
		return "AARCH64_ARCHEXT"
	case machine == objfile.MachineAArch64 && t == 0x70000002:
		return "AARCH64_MEMTAG_MTE"
	case machine == objfile.MachineRISCV && t == 0x70000003:
		return "RISCV_ATTRIBUTES"
	case machine == objfile.MachineS390 && t == 0x70000000:
		return "S390_PGSTE"
	case t >= 0x70000000 && t <= 0x7fffffff:
		return "LOPROC+" + hexOrZero(t-0x70000000)
	case t >= 0x60000000 && t < 0x70000000:
		return "LOOS+" + hexOrZero(t-0x60000000)
	}
	return fmt.Sprintf("<unknown>: %x", t)
}

// segmentExidx is the segment of the tables to unwind the stack on ARM.
const segmentExidx = 0x70000001

// The tags of a dynamic section that the program reads.
const (
	tagNull       = 0
	tagNeeded     = 1
	tagPltRelSz   = 2
	tagPltGot     = 3
	tagHash       = 4
	tagStrTab     = 5
	tagSymTab     = 6
	tagRela       = 7
	tagRelaSz     = 8
	tagStrSz      = 10
	tagSoname     = 14
	tagRpath      = 15
	tagRel        = 17
	tagRelSz      = 18
	tagPltRel     = 20
	tagJmpRel     = 23
	tagBindNow    = 24
	tagRunpath    = 29
	tagFlags      = 30
	tagRelrSz     = 35
	tagRelr       = 36
	tagGNUHash    = 0x6ffffef5
	tagRelaCount  = 0x6ffffff9
	tagRelCount   = 0x6ffffffa
	tagFlags1     = 0x6ffffffb
	tagVerDef     = 0x6ffffffc
	tagVerDefNum  = 0x6ffffffd
	tagVerNeedNum = 0x6fffffff
	tagGNUFlags1  = 0x6ffffdf4
	tagPrelinked  = 0x6ffffdf5
	tagConfig     = 0x6ffffefa
	tagDepAudit   = 0x6ffffefb
	tagAudit      = 0x6ffffefc
	tagAuxiliary  = 0x7ffffffd
	tagFilter     = 0x7fffffff

	tagMIPSTime     = 0x70000002
	tagMIPSIVersion = 0x70000004
	tagMIPSFlags    = 0x70000005
	tagMIPSLocalGot = 0x7000000a
	tagMIPSSymCount = 0x70000011
	tagMIPSGotSym   = 0x70000013
)

// dynamicTags holds the names of the tags without their start DT_.
var dynamicTags = map[uint64]string{
	0: "NULL", 1: "NEEDED", 2: "PLTRELSZ", 3: "PLTGOT", 4: "HASH", 5: "STRTAB",
	6: "SYMTAB", 7: "RELA", 8: "RELASZ", 9: "RELAENT", 10: "STRSZ", 11: "SYMENT",
	12: "INIT", 13: "FINI", 14: "SONAME", 15: "RPATH", 16: "SYMBOLIC", 17: "REL",
	18: "RELSZ", 19: "RELENT", 20: "PLTREL", 21: "DEBUG", 22: "TEXTREL",
	23: "JMPREL", 24: "BIND_NOW", 25: "INIT_ARRAY", 26: "FINI_ARRAY",
	27: "INIT_ARRAYSZ", 28: "FINI_ARRAYSZ", 29: "RUNPATH", 30: "FLAGS",
	32: "PREINIT_ARRAY", 33: "PREINIT_ARRAYSZ", 34: "SYMTAB_SHNDX", 35: "RELRSZ",
	36: "RELR", 37: "RELRENT",
	0x6ffffdf4: "GNU_FLAGS_1", 0x6ffffdf5: "GNU_PRELINKED",
	0x6ffffdf6: "GNU_CONFLICTSZ", 0x6ffffdf7: "GNU_LIBLISTSZ",
	0x6ffffdf8: "CHECKSUM", 0x6ffffdf9: "PLTPADSZ", 0x6ffffdfa: "MOVEENT",
	0x6ffffdfb: "MOVESZ", 0x6ffffdfc: "FEATURE", 0x6ffffdfd: "POSFLAG_1",
	0x6ffffdfe: "SYMINSZ", 0x6ffffdff: "SYMINENT", 0x6ffffe00: "ADDRRNGLO",
	0x6ffffef5: "GNU_HASH", 0x6ffffef6: "TLSDESC_PLT", 0x6ffffef7: "TLSDESC_GOT",
	0x6ffffef8: "GNU_CONFLICT", 0x6ffffef9: "GNU_LIBLIST", 0x6ffffefa: "CONFIG",
	0x6ffffefb: "DEPAUDIT", 0x6ffffefc: "AUDIT", 0x6ffffefd: "PLTPAD",
	0x6ffffefe: "MOVETAB", 0x6ffffeff: "SYMINFO", 0x6ffffff0: "VERSYM",
	0x6ffffff9: "RELACOUNT", 0x6ffffffa: "RELCOUNT", 0x6ffffffb: "FLAGS_1",
	0x6ffffffc: "VERDEF", 0x6ffffffd: "VERDEFNUM", 0x6ffffffe: "VERNEED",
	0x6fffffff: "VERNEEDNUM", 0x7ffffffd: "AUXILIARY", 0x7ffffffe: "USED",
	0x7fffffff: "FILTER",
}

// dynamicTagsMIPS holds the tags of MIPS from 0x70000001, in their order.
var dynamicTagsMIPS = strings.Fields(`RLD_VERSION TIME_STAMP ICHECKSUM IVERSION
	FLAGS BASE_ADDRESS MSYM CONFLICT LIBLIST LOCAL_GOTNO CONFLICTNO - - - -
	LIBLISTNO SYMTABNO UNREFEXTNO GOTSYM HIPAGENO - RLD_MAP DELTA_CLASS
	DELTA_CLASS_NO DELTA_INSTANCE DELTA_INSTANCE_NO DELTA_RELOC DELTA_RELOC_NO
	DELTA_SYM DELTA_SYM_NO - DELTA_CLASSSYM DELTA_CLASSSYM_NO CXX_FLAGS
	PIXIE_INIT SYMBOL_LIB LOCALPAGE_GOTIDX LOCAL_GOTIDX HIDDEN_GOTIDX
	PROTECTED_GOTIDX OPTIONS INTERFACE DYNSTR_ALIGN INTERFACE_SIZE
	RLD_TEXT_RESOLVE_ADDR PERF_SUFFIX COMPACT_SIZE GP_VALUE AUX_DYNAMIC PLTGOT -
	RWPLT RLD_MAP_REL XHASH`)

// dynamicTag returns the name of the tag t.
func dynamicTag(t uint64, machine uint16) string {
	name := dynamicTags[t]
	switch proc := t - 0x70000000; {
	case name != "":
		return name
	case t < 0x70000000 || proc > 0x40:
	case machine == objfile.MachineMIPS:
		if proc > 0 && proc <= uint64(len(dynamicTagsMIPS)) && dynamicTagsMIPS[proc-1] != "-" {
			return "MIPS_" + dynamicTagsMIPS[proc-1]
		}
	case machine == objfile.MachinePPC && proc < 2:
		return [...]string{"PPC_GOT", "PPC_OPT"}[proc]
	case machine == objfile.MachinePPC64 && proc < 4:
		return [...]string{"PPC64_GLINK", "PPC64_OPD", "PPC64_OPDSZ", "PPC64_OPT"}[proc]
	case machine == objfile.MachineRISCV && proc == 1:
		return "RISCV_VARIANT_CC"
	case machine == objfile.MachineX8664:
		switch proc {
		case 0:
			return "DT_X86_64_PLT"
		case 1:
			return "DT_X86_64_PLTSZ"
		case 3:
			return "DT_X86_64_PLTENT"
		}
	case machine == objfile.MachineAArch64:
		switch proc {
		case 1:
			return "AARCH64_BTI_PLT"
		case 3:
			return "AARCH64_PAC_PLT"
		case 5:
			return "AARCH64_VARIANT_PCS"
		case 9:
			return "AARCH64_MEMTAG_MODE"
		case 12:
			return "AARCH64_MEMTAG_STACK"
		}
	}
	switch {
	case t >= 0x6000000d && t <= 0x6ffff000:
		return fmt.Sprintf("Operating System specific: %x", t)
	case t >= 0x70000000 && t <= 0x7fffffff:
		return fmt.Sprintf("Processor Specific: %x", t)
	}
	return fmt.Sprintf("<unknown>: %x", t)
}

// flags1 holds the bits of DT_FLAGS_1, from bit 0.
var flags1 = strings.Fields(`NOW GLOBAL GROUP NODELETE LOADFLTR INITFIRST NOOPEN
	ORIGIN DIRECT TRANS INTERPOSE NODEFLIB NODUMP CONFALT ENDFILTEE DISPRELDNE
	DISPRELPND NODIRECT IGNMULDEF NOKSYMS NOHDR EDITED NORELOC SYMINTPOSE
	GLOBAUDIT SINGLETON STUB PIE`)

// flags0 holds the bits of DT_FLAGS, from bit 0.
var flags0 = strings.Fields(`ORIGIN SYMBOLIC TEXTREL BIND_NOW STATIC_TLS`)

// flagsMIPS holds the bits of DT_MIPS_FLAGS, from bit 0.
var flagsMIPS = strings.Fields(`QUICKSTART NOTPOT NO_LIBRARY_REPLACEMENT NO_MOVE
	SGI_ONLY GUARANTEE_INIT DELTA_C_PLUS_PLUS GUARANTEE_START_INIT PIXIE
	DEFAULT_DELAY_LOAD REQUICKSTART REQUICKSTARTED CORD NO_UNRES_UNDEF
	RLD_ORDER_SAFE`)

// bitNames returns the names of the bits of n, separated by spaces.
func bitNames(n uint64, names []string) string {
	var out []string
	for i, name := range names {
		if n&(1<<i) != 0 {
			out = append(out, name)
			n &^= 1 << i
		}
	}
	if n != 0 {
		out = append(out, fmt.Sprintf("%x", n))
	}
	return strings.Join(out, " ")
}

// symbolTypes and symbolBinds hold the names of the types and of the bindings
// of symbols.
var (
	symbolTypes = [...]string{"NOTYPE", "OBJECT", "FUNC", "SECTION", "FILE", "COMMON", "TLS", "", "RELC", "SRELC"}
	symbolBinds = [...]string{"LOCAL", "GLOBAL", "WEAK"}
	symbolSeen  = [...]string{"DEFAULT", "INTERNAL", "HIDDEN", "PROTECTED"}
)

// symbolType returns the name of the type t.
func symbolType(t byte, machine uint16, os byte) string {
	switch {
	case int(t) < len(symbolTypes) && symbolTypes[t] != "":
		return symbolTypes[t]
	case t == objfile.SymIFunc && (os == osGNU || os == osFreeBSD):
		return "IFUNC"
	case t == 13 && machine == objfile.MachineARM:
		return "THUMB_FUNC"
	case t == 13 && (machine == objfile.MachineSPARCV9 || machine == objfile.MachineSPARC || machine == objfile.MachineSPARC32):
		return "REGISTER"
	}
	return numbered(t)
}

// symbolBind returns the name of the binding b.
func symbolBind(b byte, os byte) string {
	switch {
	case int(b) < len(symbolBinds):
		return symbolBinds[b]
	case b == objfile.BindUnique && os == osGNU:
		return "UNIQUE"
	}
	return numbered(b)
}

// numbered returns the text for the type or the binding n without a name.
func numbered(n byte) string {
	switch {
	case n >= 13:
		return fmt.Sprintf("<processor specific>: %d", n)
	case n >= 10:
		return fmt.Sprintf("<OS specific>: %d", n)
	}
	return fmt.Sprintf("<unknown>: %d", n)
}
