package iconv

// Text converts the text p of the character set from to UTF-8, or to ASCII
// when isUTF8 is false. A character that ASCII does not have becomes the text
// of //TRANSLIT. Text returns false when hail does not have the set, or when p
// is not a text of it.
func Text(p []byte, from string, isUTF8 bool) ([]byte, bool) {
	in, ok := find(from)
	if !ok {
		return nil, false
	}
	c := &converter{in: in.newInput(), out: asciiSet{}, translit: true}
	if isUTF8 {
		c.out = utf8Set{}
	}
	dst := make([]byte, 0, len(p))
	for len(p) > 0 {
		r, n, f := c.in.decode(p)
		if f != faultNone {
			return nil, false
		}
		if r >= 0 {
			if dst, ok = c.encode(dst, r); !ok {
				return nil, false
			}
		}
		p = p[n:]
	}
	return dst, true
}
