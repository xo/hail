package readelf

import (
	"context"
	"debug/elf"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/objfile"
	"github.com/xo/hail/vfs"
)

// TestRelocNames compares the names of the relocations with the constants of
// Go, for each number that Go knows.
func TestRelocNames(t *testing.T) {
	for _, tt := range []struct {
		machine uint16
		name    func(int) string
	}{
		{objfile.MachineX8664, func(n int) string { return elf.R_X86_64(n).String() }},
		{objfile.Machine386, func(n int) string { return elf.R_386(n).String() }},
		{objfile.MachineARM, func(n int) string { return elf.R_ARM(n).String() }},
		{objfile.MachineAArch64, func(n int) string { return elf.R_AARCH64(n).String() }},
		{objfile.MachineRISCV, func(n int) string { return elf.R_RISCV(n).String() }},
		{objfile.MachinePPC64, func(n int) string { return elf.R_PPC64(n).String() }},
		{objfile.MachineS390, func(n int) string { return elf.R_390(n).String() }},
		{objfile.MachineMIPS, func(n int) string { return elf.R_MIPS(n).String() }},
		{objfile.MachineLoongArch, func(n int) string { return elf.R_LARCH(n).String() }},
	} {
		names := relocNames(tt.machine)
		found := 0
		for n := range 2048 {
			want := tt.name(n)
			// The String of Go gives a number, or a name with an offset, for
			// a number that it does not know.
			if !strings.HasPrefix(want, "R_") || strings.Contains(want, "+") {
				continue
			}
			found++
			if got := names[uint32(n)]; plain(got) != plain(want) && newNames[want] != got {
				t.Errorf("machine %d: relocation %d is %q, want %q", tt.machine, n, got, want)
			}
		}
		if found < 20 {
			t.Errorf("machine %d: Go knows only %d relocations", tt.machine, found)
		}
	}
}

// newNames holds the names that the ABI gives now to relocations for which Go
// has an old name.
var newNames = map[string]string{
	"R_ARM_PC13": "R_ARM_LDR_PC_G0", "R_ARM_THM_PC22": "R_ARM_THM_CALL",
	"R_ARM_AMP_VCALL9": "R_ARM_BREL_ADJ", "R_ARM_SWI24": "R_ARM_TLS_DESC",
	"R_ARM_GOTOFF": "R_ARM_GOTOFF32", "R_ARM_GOTPC": "R_ARM_BASE_PREL", "R_ARM_GOT32": "R_ARM_GOT_BREL",
	"R_ARM_LDR_SBREL_11_10_NC": "R_ARM_LDR_SBREL_11_0", "R_ARM_ALU_SBREL_19_12_NC": "R_ARM_ALU_SBREL_19_12",
	"R_ARM_ALU_SBREL_27_20_CK": "R_ARM_ALU_SBREL_27_20", "R_ARM_THM_TLS_DESCSEQ16": "R_ARM_THM_TLS_DESCSEQ",
	"R_ARM_THM_ALU_ABS_G3":           "R_ARM_THM_ALU_ABS_G3_NC",
	"R_AARCH64_TLSDESC_LD64_LO12_NC": "R_AARCH64_TLSDESC_LD64_LO12",
	"R_AARCH64_TLSDESC_ADD_LO12_NC":  "R_AARCH64_TLSDESC_ADD_LO12",
	"R_PPC64_PLTGOT_LO_DS":           "R_PPC64_PLTGOT16_LO_DS",
	"R_390_GOTOFF":                   "R_390_GOTOFF32", "R_390_GOTPLTOFF16": "R_390_PLTOFF16",
	"R_390_GOTPLTOFF32": "R_390_PLTOFF32", "R_390_GOTPLTOFF64": "R_390_PLTOFF64",
}

// plain returns the name s without the parts that Go and the ABI spell in two
// ways.
func plain(s string) string {
	return strings.NewReplacer("_", "", "JMPSLOT", "JUMPSLOT", "JMP_SLOT", "JUMPSLOT").Replace(strings.ToUpper(s))
}

// runOn runs readelf on the bytes data, with a UTF-8 locale and the output on a
// terminal when terminal is true.
func runOn(t testing.TB, data []byte, terminal bool, args ...string) (string, applet.Result) {
	t.Helper()
	mem := vfs.NewMem()
	if err := applettest.MakeTree(mem, ".", []applettest.File{{Path: "f", Data: string(data)}}, 0o022); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	inv := &applet.Invocation{
		Args: append(append([]string{"readelf"}, args...), "/f"), Stdin: strings.NewReader(""),
		Stdout: &out, Stderr: io.Discard, FS: mem, Dir: "/",
	}
	if terminal {
		inv.Env = applet.Environ{"LC_ALL=C.UTF-8"}
		inv.Host.Terms = applettest.NewTerms(applet.WinSize{Cols: 80, Rows: 24}, &out)
	}
	res := Readelf.Run(context.Background(), inv)
	return out.String(), res
}

// FuzzReadelf shows all parts of broken files. The applet must end without a
// panic, and must write no control character. A pipe can get those from 0x80
// to 0x9f, as from the reference, and a terminal gets none (D82).
func FuzzReadelf(f *testing.F) {
	c, err := applettest.ReadCases(filepath.Join("..", ".."), "readelf")
	if err != nil {
		f.Fatal(err)
	}
	for _, k := range c.Cases {
		for _, file := range k.Files {
			if k.Args[1] == "-a" || k.Args[1] == "-aW" || k.Args[1] == "-c" {
				f.Add([]byte(file.Data))
			}
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, args := range [][]string{{"-a"}, {"-aW", "-D"}, {"-t", "-X", "-s", "-c", "-x", "1", "-j", "2", "-p", "3"}} {
			for _, terminal := range []bool{false, true} {
				out, res := runOn(t, data, terminal, args...)
				if res.Status > 1 {
					t.Fatalf("status %d", res.Status)
				}
				if i := strings.IndexFunc(out, func(r rune) bool {
					return r < ' ' && r != '\n' && r != '\t' || r == 0x7f || terminal && r > 0x7f && r < 0xa0
				}); i >= 0 {
					t.Fatalf("the output has a control character, terminal %t: %q", terminal, out[max(i-40, 0):i+1])
				}
			}
		}
	})
}

// TestRelocPrefix checks the names of MIPS16 and microMIPS, which start with
// other words than those of MIPS, and which Go does not know.
func TestRelocPrefix(t *testing.T) {
	names := relocNames(objfile.MachineMIPS)
	for n, want := range map[uint32]string{
		4: "R_MIPS_26", 100: "R_MIPS16_26", 113: "R_MIPS16_PC16_S1", 127: "R_MIPS_JUMP_SLOT",
		133: "R_MICROMIPS_26_S1", 173: "R_MICROMIPS_PC23_S2", 248: "R_MIPS_PC32",
	} {
		if got := names[n]; got != want {
			t.Errorf("relocation %d is %q, want %q", n, got, want)
		}
	}
}
