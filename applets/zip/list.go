package zip

import (
	"archive/zip"
	"fmt"
	"strconv"
)

// plural returns "1 file" or the count n with "files".
func plural(n int) string {
	if n == 1 {
		return "1 file"
	}
	return strconv.Itoa(n) + " files"
}

// list writes the members sel for -l.
func (u *unzipper) list(sel []int) {
	fmt.Fprint(u.out, "  Length      Date    Time    Name\n---------  ---------- -----   ----\n")
	var total uint64
	for _, i := range sel {
		f := u.files[i]
		t := modTime(&f.FileHeader, u.loc)
		fmt.Fprintf(u.out, "%9d  %s   %s\n", f.UncompressedSize64, t.Format("2006-01-02 15:04"), caret(f.Name))
		total += f.UncompressedSize64
	}
	fmt.Fprintf(u.out, "---------                     -------\n%9d                     %s\n", total, plural(len(sel)))
}

// methodName returns the name of the method of f for -v, such as
// "Defl:N".
func methodName(f *zip.File) string {
	switch f.Method {
	case zip.Store:
		return "Stored"
	case zip.Deflate:
		return "Defl:" + string("NXFS"[f.Flags>>1&3])
	case 9:
		return "Def64"
	case 12:
		return "BZip2"
	case 14:
		return "LZMA"
	}
	return "Unk:" + fmt.Sprintf("%03d", f.Method)
}

// ratio returns the percentage that compression saved, in a field of 3
// characters, with its sign.
func ratio(n, m uint64) string {
	return fmt.Sprintf("%3d%%", percent(permille(n, m)))
}

// listVerbose writes the members sel for -v.
func (u *unzipper) listVerbose(sel []int) {
	fmt.Fprint(u.out, " Length   Method    Size  Cmpr    Date    Time   CRC-32   Name\n--------  ------  ------- ---- ---------- ----- --------  ----\n")
	var total, csize uint64
	for _, i := range sel {
		f := u.files[i]
		t := modTime(&f.FileHeader, u.loc)
		fmt.Fprintf(u.out, "%8d  %-6s  %7d %s %s %08x  %s\n", f.UncompressedSize64, methodName(f), f.CompressedSize64,
			ratio(f.UncompressedSize64, f.CompressedSize64), t.Format("2006-01-02 15:04"), f.CRC32, caret(f.Name))
		total += f.UncompressedSize64
		csize += f.CompressedSize64
	}
	fmt.Fprintf(u.out, "--------          -------  ---                            -------\n%8d         %8d %s                            %s\n",
		total, csize, ratio(total, csize), plural(len(sel)))
}
