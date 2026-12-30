package readelf

import (
	"fmt"

	"github.com/xo/hail/applets/internal/objfile"
)

// field writes one line of the header.
func (d *dumper) field(name, format string, args ...any) {
	d.printf("  %-34s %s\n", name, fmt.Sprintf(format, args...))
}

// fileType returns the name of the type of the file.
func (d *dumper) fileType() string {
	t := d.f.Type
	switch {
	case t == objfile.TypeRel:
		return "REL (Relocatable file)"
	case t == objfile.TypeExec:
		return "EXEC (Executable file)"
	case t == objfile.TypeDyn && d.flags1()&flagPIE != 0:
		return "DYN (Position-Independent Executable file)"
	case t == objfile.TypeDyn:
		return "DYN (Shared object file)"
	case t == objfile.TypeCore:
		return "CORE (Core file)"
	case t == 0:
		return "NONE (None)"
	case t >= 0xff00:
		return fmt.Sprintf("Processor Specific: (%x)", t)
	case t >= 0xfe00:
		return fmt.Sprintf("OS Specific: (%x)", t)
	}
	return fmt.Sprintf("<unknown>: %x", t)
}

// flagPIE is the bit of DT_FLAGS_1 of a program that can run at any address.
const flagPIE = 0x08000000

// flags1 returns the value of DT_FLAGS_1.
func (d *dumper) flags1() uint64 {
	v, _ := d.tag(tagFlags1)
	return v
}

// header writes the header of the file.
func (d *dumper) header() {
	f := d.f
	d.printf("ELF Header:\n  Magic:   ")
	for _, c := range f.Ident {
		d.printf("%02x ", c)
	}
	d.printf("\n")
	switch f.Ident[4] {
	case 0:
		d.field("Class:", "none")
	case 1:
		d.field("Class:", "ELF32")
	case 2:
		d.field("Class:", "ELF64")
	default:
		d.field("Class:", "<unknown: %x>", f.Ident[4])
	}
	switch f.Ident[5] {
	case 0:
		d.field("Data:", "none")
	case 1:
		d.field("Data:", "2's complement, little endian")
	case 2:
		d.field("Data:", "2's complement, big endian")
	default:
		d.field("Data:", "<unknown: %x>", f.Ident[5])
	}
	switch f.Ident[6] {
	case 0:
		d.field("Version:", "0")
	case 1:
		d.field("Version:", "1 (current)")
	default:
		d.field("Version:", "%d <unknown>", f.Ident[6])
	}
	d.field("OS/ABI:", "%s", osName(f.Ident[7], f.Machine))
	d.field("ABI Version:", "%d", f.Ident[8])
	d.field("Type:", "%s", d.fileType())
	d.field("Machine:", "%s", machineName(f.Machine))
	d.field("Version:", "0x%x", f.Version)
	d.field("Entry point address:", "0x%x", f.Entry)
	d.field("Start of program headers:", "%d (bytes into file)", int64(f.ProgOff))
	d.field("Start of section headers:", "%d (bytes into file)", int64(f.SectOff))
	d.field("Flags:", "0x%x%s", f.Flags, headerFlags(f.Flags, f.Machine))
	d.field("Size of this header:", "%d (bytes)", f.HeaderSize)
	d.field("Size of program headers:", "%d (bytes)", f.ProgSize)
	if f.Segs != uint64(f.ProgNum) {
		d.field("Number of program headers:", "%d (%d)", f.ProgNum, f.Segs)
	} else {
		d.field("Number of program headers:", "%d", f.ProgNum)
	}
	d.field("Size of section headers:", "%d (bytes)", f.SectSize)
	if f.SectNum == 0 && f.SectOff != 0 {
		d.field("Number of section headers:", "%d (%d)", f.SectNum, f.Count)
	} else {
		d.field("Number of section headers:", "%d", f.SectNum)
	}
	switch {
	case f.StrSect == objfile.IndexExtension:
		d.field("Section header string table index:", "%d (%d)", f.StrSect, f.StrIndex)
	case f.StrIndex != 0 && f.StrIndex >= f.Count:
		d.field("Section header string table index:", "%d <corrupt: out of range>", f.StrSect)
	default:
		d.field("Section header string table index:", "%d", f.StrSect)
	}
}

// flagBit names a bit of the flags of the header.
type flagBit struct {
	bit  uint32
	name string
}

// headerFlags returns the meaning of the flags fl of the header for the
// processor machine, with a comma before each word.
func headerFlags(fl uint32, machine uint16) string {
	if fl == 0 {
		return ""
	}
	out := ""
	add := func(s string) { out += ", " + s }
	bits := func(list []flagBit) {
		for _, b := range list {
			if fl&b.bit != 0 {
				add(b.name)
			}
		}
	}
	switch machine {
	case objfile.MachineARM:
		armFlags(fl, add)
	case objfile.MachineMIPS:
		bits([]flagBit{
			{0x1, "noreorder"}, {0x2, "pic"}, {0x4, "cpic"}, {0x10, "ugen_reserved"},
			{0x20, "abi2"}, {0x80, "odk first"}, {0x100, "32bitmode"}, {0x200, "fp64"},
			{0x400, "nan2008"},
		})
		if fl&0xff0000 != 0 {
			add(mipsCPU(fl >> 16 & 0xff))
		}
		switch abi := fl >> 12 & 15; abi {
		case 0:
		case 1, 2, 3, 4:
			add([...]string{"o32", "o64", "eabi32", "eabi64"}[abi-1])
		default:
			add("unknown ABI")
		}
		bits([]flagBit{{0x8000000, "mdmx"}, {0x4000000, "mips16"}, {0x2000000, "micromips"}})
		if arch := fl >> 28; arch < 11 {
			add([...]string{"mips1", "mips2", "mips3", "mips4", "mips5", "mips32", "mips64", "mips32r2", "mips64r2", "mips32r6", "mips64r6"}[arch])
		} else {
			add("unknown ISA")
		}
	case objfile.MachineRISCV:
		bits([]flagBit{{0x1, "RVC"}, {0x8, "RVE"}, {0x10, "TSO"}})
		add([...]string{"soft-float ABI", "single-float ABI", "double-float ABI", "quad-float ABI"}[fl>>1&3])
	case objfile.MachineLoongArch:
		if n := fl & 7; n >= 1 && n <= 3 {
			add([...]string{"SOFT-FLOAT", "SINGLE-FLOAT", "DOUBLE-FLOAT"}[n-1])
		}
		if n := fl >> 6 & 3; n < 2 {
			add(fmt.Sprintf("OBJ-v%d", n))
		}
	case objfile.MachinePPC64:
		if n := fl & 3; n != 0 {
			add(fmt.Sprintf("abiv%d", n))
		}
	case objfile.MachinePPC:
		bits([]flagBit{{0x80000000, "emb"}, {0x10000, "relocatable"}, {0x8000, "relocatable-lib"}})
	case objfile.MachineS390:
		bits([]flagBit{{0x1, "highgprs"}})
	case objfile.MachineSPARCV9, objfile.MachineSPARC32:
		if machine == objfile.MachineSPARC32 && fl&0xffff00 == 0 {
			break
		}
		bits([]flagBit{{0x100, "v8+"}, {0x200, "ultrasparcI"}, {0x800, "ultrasparcIII"}, {0x400, "halr1"}, {0x800000, "ledata"}})
		if n := fl & 3; n < 3 && machine == objfile.MachineSPARCV9 {
			add([...]string{"tso", "pso", "rmo"}[n])
		}
	}
	return out
}

// mipsCPU returns the name of the processor n of the flags of MIPS.
func mipsCPU(n uint32) string {
	switch n {
	case 0x81:
		return "3900"
	case 0x82:
		return "4010"
	case 0x83:
		return "4100"
	case 0x85:
		return "4650"
	case 0x8b:
		return "octeon"
	case 0x8c:
		return "octeon"
	case 0x8d:
		return "octeon2"
	case 0x8e:
		return "octeon3"
	case 0x91:
		return "5400"
	case 0x98:
		return "5500"
	case 0xa0:
		return "loongson-2e"
	case 0xa1:
		return "loongson-2f"
	case 0xa2:
		return "gs464"
	}
	return "unknown CPU"
}

// armFlags adds the words for the flags fl of ARM.
func armFlags(fl uint32, add func(string)) {
	if fl&0x1 != 0 {
		add("relocatable executable")
	}
	if fl&0x20 != 0 {
		add("position independent")
	}
	version, rest := fl>>24, fl&0xffffff&^0x21
	var words []flagBit
	switch version {
	case 0:
		add("GNU EABI")
		words = []flagBit{
			{0x4, "interworking enabled"}, {0x8, "uses APCS/26"}, {0x10, "uses APCS/float"},
			{0x40, "8 bit structure alignment"}, {0x80, "uses new ABI"}, {0x100, "uses old ABI"},
			{0x200, "software FP"}, {0x400, "VFP"},
		}
	case 1:
		add("Version1 EABI")
		words = []flagBit{{0x4, "sorted symbol tables"}}
	case 2:
		add("Version2 EABI")
		words = []flagBit{{0x4, "sorted symbol tables"}, {0x8, "dynamic symbols use segment index"}, {0x10, "mapping symbols precede others"}}
	case 3:
		add("Version3 EABI")
		return
	case 4:
		add("Version4 EABI")
		words = []flagBit{{0x400000, "LE8"}, {0x800000, "BE8"}}
	case 5:
		add("Version5 EABI")
		words = []flagBit{{0x200, "soft-float ABI"}, {0x400, "hard-float ABI"}, {0x400000, "LE8"}, {0x800000, "BE8"}}
	default:
		add("<unrecognized EABI>")
	}
	for _, w := range words {
		if rest&w.bit != 0 {
			add(w.name)
			rest &^= w.bit
		}
	}
	if rest != 0 {
		add("<unknown>")
	}
}
