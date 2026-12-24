package sevenzip

import (
	"cmp"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applets/sevenzip/internal/sz"
)

// The defaults and the limits of the encoder.
const (
	defaultLevel = 5
	maxLevel     = 9
	// maxDict is the largest dictionary that hail makes to pack. LZMA
	// needs five times its size.
	maxDict = 64 << 20
	// maxThreads is the most blocks that hail packs at once.
	maxThreads = 16
	// usualThreads bounds the threads without -mmt, for the memory.
	usualThreads = 4
	// The bounds of a solid block, without -ms.
	minSolid = 16 << 20
	maxSolid = 4 << 30
)

// codecs returns the methods of .7z that hail has.
func codecs() []uint64 {
	return []uint64{
		sz.MethodCopy, sz.MethodLZMA2, sz.MethodLZMA, sz.MethodDeflate, sz.MethodBZip2, sz.MethodDelta, sz.MethodBCJ7z,
		sz.MethodBCJ2, sz.MethodARM7z, sz.MethodARMT7z, sz.MethodARM64, sz.MethodPPC7z, sz.MethodIA647z, sz.MethodSPARC7z,
		sz.MethodSwap2, sz.MethodSwap4, sz.MethodAES,
	}
}

// canEncode reports whether hail packs with the method id.
func canEncode(id uint64) bool {
	return id == sz.MethodAES || sz.CanEncode(id)
}

// settings holds how a new archive is packed, from -m.
type settings struct {
	level   int
	methods []sz.Method
	// filter is the filter of -mf. autoFilter chooses it by the data.
	filter     *sz.Method
	autoFilter bool
	// solidFiles and solidBytes bound a solid block, and solidExt puts
	// each extension in its own.
	solidFiles int
	solidBytes uint64
	solidExt   bool

	// hasEncrypt is true when -mhe gives encryptHeader.
	encryptHeader, hasEncrypt bool
	plainHeader               bool
	noMTime, ctime, atime     bool
	noAttr                    bool
	byType                    bool
	threads                   int
}

// methodError is an error in the name or in the settings of a method, which
// 7-Zip finds later than other errors in -m.
type methodError struct {
	err error
}

func (m *methodError) Error() string { return m.err.Error() }

func (m *methodError) Unwrap() error { return m.err }

// parseBool reads a value that is on or off.
func parseBool(v string) (bool, error) {
	switch strings.ToLower(v) {
	case "", "on", "+", "1":
		return true, nil
	case "off", "-", "0":
		return false, nil
	}
	return false, errInvalid
}

// parseSize reads a size with a unit b, k, m, g or t. A number without a
// unit is a power of two when power is true.
func parseSize(v string, power bool) (uint64, error) {
	v = strings.ToLower(v)
	i := 0
	for i < len(v) && v[i] >= '0' && v[i] <= '9' {
		i++
	}
	n, err := strconv.ParseUint(v[:i], 10, 64)
	if err != nil {
		return 0, errInvalid
	}
	shift := 0
	switch v[i:] {
	case "":
		if power {
			if n > 40 {
				return 0, errInvalid
			}
			return 1 << n, nil
		}
	case "b":
	case "k":
		shift = 10
	case "m":
		shift = 20
	case "g":
		shift = 30
	case "t":
		shift = 40
	default:
		return 0, errInvalid
	}
	if n > 1<<62>>shift {
		return 0, errInvalid
	}
	return n << shift, nil
}

// parseInt reads a number of at most limit.
func parseInt(v string, limit int) (int, error) {
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || n > limit {
		return 0, errInvalid
	}
	return n, nil
}

// levelDict returns the size of the dictionary of the level level.
func levelDict(level int) int {
	switch {
	case level <= 4:
		return 1 << (2*level + 16)
	case level <= 6:
		return 1 << (level + 20)
	}
	return maxDict
}

// methodID returns the method of .7z of the name name.
func methodID(name string) (uint64, bool) {
	for _, id := range append(codecs(), sz.MethodPPMd, sz.MethodDefl64, sz.MethodRISCV) {
		if strings.EqualFold(name, methodName(id)) && id != sz.MethodAES {
			return id, true
		}
	}
	return 0, false
}

// parseMethod reads the text of a method, such as LZMA:d=64k:lc=0.
func parseMethod(text string, base sz.Method) (sz.Method, error) {
	parts := strings.Split(text, ":")
	id, ok := methodID(parts[0])
	if !ok {
		return base, errInvalid
	}
	m := base
	m.ID = id
	if !sz.CanEncode(id) {
		return m, errNotImpl
	}
	m.Delta = 1
	for i, p := range parts[1:] {
		prop := parseProperty(p)
		if id == sz.MethodDelta && i == 0 && prop.name == "" {
			n, err := parseInt(prop.value, 256)
			if err != nil || n == 0 {
				return m, errInvalid
			}
			m.Delta = n
			continue
		}
		if prop.name == "" || prop.name[0] >= '0' && prop.name[0] <= '9' {
			// A number alone is the dictionary, as in LZMA:24 and
			// LZMA:64k.
			prop = property{"d", p}
		} else if prop.value == "" {
			// d64k has a unit after its number.
			if k := strings.IndexFunc(p, func(r rune) bool { return r >= '0' && r <= '9' }); k > 0 {
				prop = property{strings.ToLower(p[:k]), p[k:]}
			}
		}
		if err := setMethod(&m, prop); err != nil {
			return m, err
		}
	}
	return m, nil
}

// setMethod sets one value of a method.
func setMethod(m *sz.Method, p property) error {
	switch p.name {
	case "d":
		n, err := parseSize(p.value, true)
		if err != nil {
			return err
		}
		m.Dict = int(min(n, maxDict))
	case "lc", "lp", "pb":
		n, err := parseInt(p.value, 8)
		if err != nil || p.name != "lc" && n > 4 {
			return errInvalid
		}
		switch p.name {
		case "lc":
			m.LC = n
		case "lp":
			m.LP = n
		default:
			m.PB = n
		}
	case "x", "a", "fb", "mc", "mt":
		// These change how the encoder of 7-Zip searches, and not the
		// format.
		if p.name == "mt" {
			return nil
		}
		if _, err := parseInt(p.value, 1<<30); err != nil {
			return err
		}
	case "mf", "eos":
	default:
		return errInvalid
	}
	return nil
}

// newSettings reads the values of -m for an archive of the type typ.
func (z *sevenZip) newSettings(props []property, typ string) (*settings, error) {
	s := &settings{level: defaultLevel, autoFilter: true, solidFiles: -1, threads: 1}
	if z.inv.Host.System != nil {
		if usable, _, err := z.inv.Host.System.NumCPU(); err == nil {
			s.threads = min(max(usable, 1), usualThreads)
		}
	}
	numbered := map[int]string{}
	base := sz.Method{LC: 3, PB: 2}
	var common []property
	solid := ""
	for _, p := range props {
		var err error
		switch {
		case p.name == "x":
			s.level = maxLevel
			if p.value != "" {
				s.level, err = parseInt(p.value, 1<<30)
				s.level = min(s.level, maxLevel)
			}
		case p.name == "mt":
			err = s.setThreads(p.value)
		case p.name == "tm" && typ != "xz" && typ != "gzip":
			s.noMTime, err = parseBool(p.value)
			s.noMTime = !s.noMTime
		case p.name == "memuse":
		case typ == "zip" && p.name == "m":
			// The method of a zip.
			switch strings.ToLower(p.value) {
			case "copy":
				s.level = 0
			case "deflate":
			case "deflate64", "bzip2", "lzma", "ppmd":
				err = errNotImpl
			default:
				err = errInvalid
			}
		case typ == "zip" && p.name == "em":
			// The name of the encryption.
			switch strings.ToLower(p.value) {
			case "zipcrypto":
			case "aes", "aes128", "aes192", "aes256":
				err = errNotImpl
			default:
				err = errInvalid
			}
		case typ != "7z" && slices.Contains([]string{"fb", "pass", "tp", "tc", "ta", "cu", "cl", "cp"}, p.name):
		case typ == "xz" && (p.name == "d" || p.name == "s"):
		case typ != "7z":
			err = errInvalid
		case p.name == "" || p.name[0] >= '0' && p.name[0] <= '9':
			n, perr := parseInt(p.name, 63)
			if perr != nil || p.value == "" {
				return nil, errInvalid
			}
			numbered[n] = p.value
		case p.name == "f":
			err = s.setFilter(p.value, base)
		case p.name == "s":
			solid = strings.ToLower(p.value)
			if solid == "" {
				solid = "on"
			}
		case p.name == "hc":
			s.plainHeader, err = parseBool(p.value)
			s.plainHeader = !s.plainHeader
		case p.name == "he":
			s.hasEncrypt = true
			s.encryptHeader, err = parseBool(p.value)
		case p.name == "m":
			err = &methodError{errInvalid}
		case p.name == "tc":
			s.ctime, err = parseBool(p.value)
		case p.name == "ta":
			s.atime, err = parseBool(p.value)
		case p.name == "tr":
			s.noAttr, err = parseBool(p.value)
			s.noAttr = !s.noAttr
		case p.name == "qs":
			s.byType, err = parseBool(p.value)
		case p.name == "yx":
			if p.value != "" {
				var n int
				n, err = parseInt(p.value, 1<<30)
				s.autoFilter = s.autoFilter && n >= defaultLevel
			}
		case slices.Contains([]string{"hcf", "mtf", "tp", "yv", "yfa", "yfd"}, p.name):
		case slices.Contains([]string{"d", "lc", "lp", "pb", "fb", "mc", "mf", "a", "eos"}, p.name):
			common = append(common, p)
		default:
			err = errInvalid
		}
		if err != nil {
			return nil, err
		}
	}
	base.Dict = levelDict(max(s.level, 1))
	base.Level = max(s.level, 1)
	base.Threads = s.threads
	for _, p := range common {
		if err := setMethod(&base, p); err != nil {
			return nil, err
		}
	}
	order := make([]int, 0, len(numbered))
	for n := range numbered {
		order = append(order, n)
	}
	slices.Sort(order)
	for _, n := range order {
		m, err := parseMethod(numbered[n], base)
		if err != nil {
			return nil, &methodError{err}
		}
		s.methods = append(s.methods, m)
	}
	switch {
	case len(s.methods) > 0:
	case s.level == 0:
		s.methods = []sz.Method{{ID: sz.MethodCopy}}
	default:
		base.ID = sz.MethodLZMA2
		s.methods = []sz.Method{base}
	}
	for _, m := range s.methods {
		if m.ID == sz.MethodLZMA2 && m.LC+m.LP > 4 {
			return nil, errInvalid
		}
	}
	return s, s.setSolid(solid)
}

// setThreads reads the value of -mmt.
func (s *settings) setThreads(v string) error {
	if n, err := parseInt(v, 1<<20); err == nil {
		s.threads = min(max(n, 1), maxThreads)
		return nil
	}
	on, err := parseBool(v)
	if !on {
		s.threads = 1
	}
	return err
}

// setFilter reads the value of -mf.
func (s *settings) setFilter(v string, base sz.Method) error {
	s.filter = nil
	if on, err := parseBool(v); err == nil {
		s.autoFilter = on
		return nil
	}
	m, err := parseMethod(v, base)
	if err != nil {
		return &methodError{err}
	}
	if !isFilter(m.ID) {
		return &methodError{errInvalid}
	}
	s.filter, s.autoFilter = &m, false
	return nil
}

// isFilter reports whether the method id is a filter.
func isFilter(id uint64) bool {
	switch id {
	case sz.MethodCopy, sz.MethodLZMA, sz.MethodLZMA2, sz.MethodDeflate:
		return false
	}
	return true
}

// setSolid reads the value of -ms: on, off, e, a number of files with f,
// and a size.
func (s *settings) setSolid(v string) error {
	s.solidFiles = 1 << 30
	dict := 1 << 20
	for _, m := range s.methods {
		dict = max(dict, m.Dict)
	}
	s.solidBytes = min(max(uint64(dict)<<7, minSolid), maxSolid)
	if s.methods[0].ID == sz.MethodCopy && len(s.methods) == 1 {
		s.solidFiles = 1
	}
	switch v {
	case "", "on", "+":
		return nil
	case "off", "-":
		s.solidFiles = 1
		return nil
	}
	for v != "" {
		if v[0] == 'e' {
			s.solidExt, v = true, v[1:]
			continue
		}
		i := strings.IndexFunc(v, func(r rune) bool { return r < '0' || r > '9' })
		if i <= 0 {
			return errInvalid
		}
		if v[i] == 'f' {
			n, err := parseInt(v[:i], 1<<30)
			if err != nil {
				return err
			}
			s.solidFiles, v = max(n, 1), v[i+1:]
			continue
		}
		n, err := parseSize(v[:i+1], false)
		if err != nil {
			return err
		}
		s.solidBytes, v = n, v[i+1:]
	}
	return nil
}

// chain returns the methods of a new folder with size bytes of data and the
// filter filter, or 0. known is false when the size is not known.
func (s *settings) chain(filter uint64, size uint64, known bool) []sz.Method {
	var out []sz.Method
	first := s.methods[0].ID
	if !isFilter(first) && !(len(s.methods) == 1 && first == sz.MethodCopy) {
		switch {
		case s.filter != nil:
			out = append(out, *s.filter)
		case filter != 0:
			out = append(out, sz.Method{ID: filter})
		}
	}
	out = append(out, s.methods...)
	for i := range out {
		if known && out[i].Dict > 0 {
			out[i].Dict = sz.RoundDict(size, out[i].Dict)
		}
	}
	return out
}

// filterFor returns the filter for a program whose first bytes are head,
// or 0.
func filterFor(head []byte) uint64 {
	if len(head) < 20 {
		return 0
	}
	machine := 0
	switch {
	case string(head[:4]) == "\x7fELF" && head[5] == 1:
		machine = int(head[18]) | int(head[19])<<8
	case string(head[:4]) == "\x7fELF":
		machine = int(head[19]) | int(head[18])<<8
	case string(head[:4]) == "\xcf\xfa\xed\xfe":
		return map[byte]uint64{7: sz.MethodBCJ7z, 12: sz.MethodARM64}[head[4]]
	case string(head[:2]) == "MZ" && len(head) >= 0x40:
		at := int(head[0x3c]) | int(head[0x3d])<<8
		if at+6 > len(head) || string(head[at:at+4]) != "PE\x00\x00" {
			return 0
		}
		switch int(head[at+4]) | int(head[at+5])<<8 {
		case 0x14c, 0x8664:
			return sz.MethodBCJ7z
		case 0xaa64:
			return sz.MethodARM64
		case 0x1c0, 0x1c2, 0x1c4:
			return sz.MethodARMT7z
		case 0x200:
			return sz.MethodIA647z
		}
		return 0
	}
	switch machine {
	case 3, 6, 62:
		return sz.MethodBCJ7z
	case 183:
		return sz.MethodARM64
	case 40:
		return sz.MethodARM7z
	case 20, 21:
		return sz.MethodPPC7z
	case 2, 18, 43:
		return sz.MethodSPARC7z
	case 50:
		return sz.MethodIA647z
	}
	return 0
}

// comparePaths compares two names part by part, so that a folder comes
// right before the files in it.
func comparePaths(a, b string) int {
	for a != "" && b != "" {
		x, restA, _ := strings.Cut(a, "/")
		y, restB, _ := strings.Cut(b, "/")
		if c := strings.Compare(x, y); c != 0 {
			return c
		}
		a, b = restA, restB
	}
	return cmp.Compare(len(a), len(b))
}

// unixMode returns the mode of the file fi as Unix stores it, with its
// type.
func unixMode(fi fs.FileInfo) uint32 {
	m := fi.Mode()
	mode := uint32(m.Perm())
	if m&fs.ModeSetuid != 0 {
		mode |= 0o4000
	}
	if m&fs.ModeSetgid != 0 {
		mode |= 0o2000
	}
	if m&fs.ModeSticky != 0 {
		mode |= 0o1000
	}
	switch {
	case m.IsDir():
		return mode | 0o040000
	case m&fs.ModeSymlink != 0:
		return mode | 0o120000
	}
	return mode | 0o100000
}
