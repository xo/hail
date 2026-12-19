package zip

import (
	"archive/zip"
	"fmt"
	"io/fs"
	"strconv"
	"strings"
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
		fmt.Fprintf(u.out, "%9d  %s   %s\n", f.UncompressedSize64, t.Format("2006-01-02 15:04"), f.Name)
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

// shortMethod returns the name of the method of f for zipinfo, such as
// "defN".
func shortMethod(f *zip.File) string {
	switch f.Method {
	case zip.Store:
		return "stor"
	case zip.Deflate:
		return "def" + string("NXFS"[f.Flags>>1&3])
	case 9:
		return "d64" + string("NXFS"[f.Flags>>1&3])
	case 12:
		return "bzp2"
	case 14:
		return "lzma"
	}
	return fmt.Sprintf("u%03d", f.Method)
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
			ratio(f.UncompressedSize64, f.CompressedSize64), t.Format("2006-01-02 15:04"), f.CRC32, f.Name)
		total += f.UncompressedSize64
		csize += f.CompressedSize64
	}
	fmt.Fprintf(u.out, "--------          -------  ---                            -------\n%8d         %8d %s                            %s\n",
		total, csize, ratio(total, csize), plural(len(sel)))
}

// hostNames holds the names that zipinfo gives the systems that make
// archives, by their number.
var hostNames = []string{
	"fat", "amg", "vms", "unx", "vcm", "atr", "hpf", "mac", "zzz", "cpm",
	"t20", "ntf", "qds", "aos", "vft", "mvs", "be ", "nsk", "ths", "os4",
}

// zipinfo writes the members sel in the short format of zipinfo, or
// only their names for -Z1.
func (u *unzipper) zipinfo(sel []int) {
	if u.o.names {
		for _, i := range sel {
			fmt.Fprintln(u.out, u.files[i].Name)
		}
		return
	}
	whole := len(u.o.include) == 0 && len(u.o.exclude) == 0
	if whole {
		fmt.Fprintf(u.out, "Zip file size: %d bytes, number of entries: %d\n", u.size, len(u.files))
	}
	var total, csize uint64
	for _, i := range sel {
		f := u.files[i]
		host := "???"
		if h := int(f.CreatorVersion >> 8); h < len(hostNames) {
			host = hostNames[h]
		}
		v := f.CreatorVersion & 0xff
		kind := 'b'
		if u.attrs != nil && u.attrs[i]&1 != 0 {
			kind = 't'
		}
		if f.Flags&1 != 0 {
			kind -= 'a' - 'A'
		}
		extra := '-'
		switch {
		case f.Flags&8 != 0 && len(f.Extra) > 0:
			extra = 'X'
		case f.Flags&8 != 0:
			extra = 'l'
		case len(f.Extra) > 0:
			extra = 'x'
		}
		t := modTime(&f.FileHeader, u.loc)
		fmt.Fprintf(u.out, "%-10s  %d.%d %s %8d %c%c %s %s %s\n", attrText(f), v/10, v%10, host, f.UncompressedSize64,
			kind, extra, shortMethod(f), t.Format("06-Jan-02 15:04"), f.Name)
		total += f.UncompressedSize64
		csize += f.CompressedSize64
	}
	if whole {
		p := permille(total, csize)
		sign := ""
		if p < 0 {
			sign, p = "-", -p
		}
		fmt.Fprintf(u.out, "%s, %d bytes uncompressed, %d bytes compressed:  %s%d.%d%%\n", plural(len(sel)), total, csize, sign, p/10, p%10)
	}
}

// attrText returns the mode of f as zipinfo shows it: the mode of Unix as
// ls shows it, or the attributes of MS-DOS.
func attrText(f *zip.File) string {
	if isUnix(&f.FileHeader) {
		return modeText(fs.FileMode(f.ExternalAttrs>>16&0o7777), f.ExternalAttrs>>16&0o170000)
	}
	a := f.ExternalAttrs & 0xff
	b := []byte("-rw-----")
	if a&0x10 != 0 {
		b[0] = 'd'
	}
	if a&1 != 0 {
		b[2] = '-'
	}
	if a&0x20 != 0 {
		b[3] = 'a'
	}
	if a&2 != 0 {
		b[4] = 'h'
	}
	if a&4 != 0 {
		b[5] = 's'
	}
	return strings.TrimRight(string(b), "-")
}

// modeText returns the type typ and the permissions perm of a mode of
// Unix, as ls shows them.
func modeText(perm fs.FileMode, typ uint32) string {
	b := []byte("----------")
	switch typ {
	case 0o040000:
		b[0] = 'd'
	case 0o120000:
		b[0] = 'l'
	case 0o020000:
		b[0] = 'c'
	case 0o060000:
		b[0] = 'b'
	case 0o010000:
		b[0] = 'p'
	case 0o140000:
		b[0] = 's'
	}
	for i, c := range "rwxrwxrwx" {
		if perm&(1<<(8-i)) != 0 {
			b[i+1] = byte(c)
		}
	}
	special := func(bit fs.FileMode, i int, set, unset byte) {
		if perm&bit == 0 {
			return
		}
		if b[i] == 'x' {
			b[i] = set
		} else {
			b[i] = unset
		}
	}
	special(0o4000, 3, 's', 'S')
	special(0o2000, 6, 's', 'S')
	special(0o1000, 9, 't', 'T')
	return string(b)
}
