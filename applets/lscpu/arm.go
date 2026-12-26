package lscpu

import (
	"strconv"
	"strings"
)

// The register MIDR_EL1 of a processor of ARM holds the number of the company
// that made it, the number of the part, a variant and a revision. The tables
// below are not those of util-linux, which are longer. The companies are in
// the description of MIDR_EL1 in the Arm Architecture Reference Manual, and
// HiSilicon and Apple are in llvm/lib/TargetParser/Host.cpp of LLVM. The part
// numbers of Arm are in the manual of each core and in the same file of LLVM.
// A part that is not here has no name.

// armName is a name of a number in MIDR_EL1.
type armName struct {
	id   uint64
	name string
}

// armLtd is the number of Arm Limited.
const armLtd = 0x41

// armCompanies holds the companies.
var armCompanies = []armName{
	{armLtd, "ARM"},
	{0x42, "Broadcom"},
	{0x43, "Cavium"},
	{0x44, "DEC"},
	{0x46, "Fujitsu"},
	{0x48, "HiSilicon"},
	{0x49, "Infineon"},
	{0x4d, "Motorola"},
	{0x4e, "NVIDIA"},
	{0x50, "Applied Micro"},
	{0x51, "Qualcomm"},
	{0x56, "Marvell"},
	{0x61, "Apple"},
	{0x69, "Intel"},
	{0xc0, "Ampere"},
}

// armParts holds the cores of Arm Limited that run Linux.
var armParts = []armName{
	{0xb76, "ARM1176"},
	{0xc05, "Cortex-A5"},
	{0xc07, "Cortex-A7"},
	{0xc08, "Cortex-A8"},
	{0xc09, "Cortex-A9"},
	{0xc0e, "Cortex-A17"},
	{0xc0f, "Cortex-A15"},
	{0xd03, "Cortex-A53"},
	{0xd04, "Cortex-A35"},
	{0xd05, "Cortex-A55"},
	{0xd07, "Cortex-A57"},
	{0xd08, "Cortex-A72"},
	{0xd09, "Cortex-A73"},
	{0xd0a, "Cortex-A75"},
	{0xd0b, "Cortex-A76"},
	{0xd0c, "Neoverse-N1"},
	{0xd0d, "Cortex-A77"},
	{0xd40, "Neoverse-V1"},
	{0xd41, "Cortex-A78"},
	{0xd44, "Cortex-X1"},
	{0xd46, "Cortex-A510"},
	{0xd47, "Cortex-A710"},
	{0xd48, "Cortex-X2"},
	{0xd49, "Neoverse-N2"},
	{0xd4a, "Neoverse-E1"},
	{0xd4d, "Cortex-A715"},
	{0xd4e, "Cortex-X3"},
	{0xd4f, "Neoverse-V2"},
	{0xd80, "Cortex-A520"},
	{0xd81, "Cortex-A720"},
	{0xd82, "Cortex-X4"},
	{0xd84, "Neoverse-V3"},
	{0xd85, "Cortex-X925"},
	{0xd87, "Cortex-A725"},
	{0xd8e, "Neoverse-N3"},
}

// armLookup returns the name of the number id in list, or "".
func armLookup(list []armName, id uint64) string {
	for _, n := range list {
		if n.id == id {
			return n.name
		}
	}
	return ""
}

// armPartsOf returns the known parts of the company id.
func armPartsOf(id uint64) []armName {
	if id == armLtd {
		return armParts
	}
	return nil
}

// isARM reports whether the machine machine of uname(2) is one of ARM.
func isARM(machine string) bool {
	return strings.HasPrefix(machine, "aarch64") || strings.HasPrefix(machine, "arm")
}

// parseID reads the number s, in decimal or after 0x in hexadecimal.
func parseID(s string) (uint64, bool) {
	n, err := strconv.ParseUint(s, 0, 32)
	return n, err == nil
}

// nameARM gives the type t of a processor of ARM the names of its company and
// of its part, and its stepping the form rNpN.
func (t *cpuType) nameARM() {
	company, ok := parseID(t.vendor)
	if !ok || armLookup(armCompanies, company) == "" {
		return
	}
	t.vendor = armLookup(armCompanies, company)
	if part, ok := parseID(t.part); ok {
		if name := armLookup(armPartsOf(company), part); name != "" {
			t.modelName = name
		}
	}
	variant, ok1 := parseID(t.stepping)
	revision, ok2 := parseID(t.model)
	if company == armLtd && ok1 && ok2 {
		t.stepping = "r" + strconv.FormatUint(variant, 10) + "p" + strconv.FormatUint(revision, 10)
	}
}
