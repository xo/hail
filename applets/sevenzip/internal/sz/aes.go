package sz

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"io"
	"unicode/utf16"
)

const (
	// aesPower is the power of two of the rounds of the hash that makes a
	// key, as 7-Zip writes it.
	aesPower = 19
	// maxPower is the highest power that the reader takes, as 7-Zip has it.
	maxPower = 24
	// rawPower is the power that says that the password is the key.
	rawPower = 0x3f
)

// keyCache holds the last key, because each folder of an archive usually
// has the same salt.
type keyCache struct {
	power    int
	salt     string
	password string
	key      []byte
}

// get returns the key of the password. Its making costs time by design.
func (k *keyCache) get(power int, salt, password string) []byte {
	if k.key != nil && k.power == power && k.salt == salt && k.password == password {
		return k.key
	}
	*k = keyCache{power: power, salt: salt, password: password, key: deriveKey(power, salt, password)}
	return k.key
}

// deriveKey returns the key of AES-256 for the password: the SHA-256 of the
// salt, the password in UTF-16 and a counter, for each value of the counter.
func deriveKey(power int, salt, password string) []byte {
	units := utf16.Encode([]rune(password))
	msg := make([]byte, 0, len(salt)+2*len(units)+8)
	msg = append(msg, salt...)
	for _, u := range units {
		msg = binary.LittleEndian.AppendUint16(msg, u)
	}
	if power == rawPower {
		key := make([]byte, 32)
		copy(key, msg)
		return key
	}
	n := len(msg)
	msg = append(msg, make([]byte, 8)...)
	// Many rounds in one write save the cost of the calls.
	h := sha256.New()
	batch := make([]byte, 0, 64*len(msg))
	for i := uint64(0); i < 1<<power; i++ {
		binary.LittleEndian.PutUint64(msg[n:], i)
		if batch = append(batch, msg...); len(batch) == cap(batch) {
			h.Write(batch)
			batch = batch[:0]
		}
	}
	h.Write(batch)
	return h.Sum(nil)
}

// aesProps reads the properties of the coder of AES.
func aesProps(p []byte) (power int, salt string, iv [aes.BlockSize]byte, err error) {
	if len(p) == 0 {
		return 0, "", iv, ErrMethod
	}
	power = int(p[0] & 0x3f)
	if power > maxPower && power != rawPower {
		return 0, "", iv, ErrMethod
	}
	if p[0]&0xc0 == 0 {
		if len(p) != 1 {
			return 0, "", iv, ErrMethod
		}
		return power, "", iv, nil
	}
	if len(p) < 2 {
		return 0, "", iv, ErrMethod
	}
	numSalt := int(p[0]>>7&1) + int(p[1]>>4)
	numIV := int(p[0]>>6&1) + int(p[1]&0x0f)
	if len(p) != 2+numSalt+numIV {
		return 0, "", iv, ErrMethod
	}
	copy(iv[:], p[2+numSalt:])
	return power, string(p[2 : 2+numSalt]), iv, nil
}

// aesReader decodes the blocks of AES-CBC of r.
type aesReader struct {
	r          io.Reader
	mode       cipher.BlockMode
	buf        []byte
	start, end int
	err        error
}

func newAESReader(r io.Reader, key []byte, iv [aes.BlockSize]byte) (io.Reader, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return &aesReader{r: r, mode: cipher.NewCBCDecrypter(block, iv[:]), buf: make([]byte, 32<<10)}, nil
}

func (a *aesReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if a.start == a.end {
		if a.err != nil {
			return 0, a.err
		}
		n, err := io.ReadFull(a.r, a.buf)
		if err == io.ErrUnexpectedEOF {
			err = io.EOF
			if n%aes.BlockSize != 0 {
				err = ErrDataEnd
			}
		}
		a.err = err
		n -= n % aes.BlockSize
		if n == 0 {
			return 0, a.err
		}
		a.mode.CryptBlocks(a.buf[:n], a.buf[:n])
		a.start, a.end = 0, n
	}
	n := copy(p, a.buf[a.start:a.end])
	a.start += n
	return n, nil
}

// aesWriter encodes what it gets in blocks of AES-CBC. Zeros fill the last
// block.
type aesWriter struct {
	w    io.WriteCloser
	mode cipher.BlockMode
	buf  []byte
	end  int
}

// newAESWriter returns a writer with the key and a new random start vector,
// and the properties of its coder.
func newAESWriter(w io.WriteCloser, key []byte) (io.WriteCloser, []byte, error) {
	props := make([]byte, 2+aes.BlockSize)
	props[0], props[1] = aesPower|0x40, aes.BlockSize-1
	iv := props[2:]
	if _, err := rand.Read(iv); err != nil {
		return nil, nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}
	return &aesWriter{w: w, mode: cipher.NewCBCEncrypter(block, iv), buf: make([]byte, 32<<10)}, props, nil
}

func (a *aesWriter) Write(p []byte) (int, error) {
	total := 0
	for len(p) > 0 {
		n := copy(a.buf[a.end:], p)
		a.end += n
		p = p[n:]
		total += n
		if a.end == len(a.buf) {
			if err := a.flush(); err != nil {
				return total, err
			}
		}
	}
	return total, nil
}

// flush encodes and writes the whole blocks of the buffer.
func (a *aesWriter) flush() error {
	a.mode.CryptBlocks(a.buf[:a.end], a.buf[:a.end])
	_, err := a.w.Write(a.buf[:a.end])
	a.end = 0
	return err
}

func (a *aesWriter) Close() error {
	for a.end%aes.BlockSize != 0 {
		a.buf[a.end] = 0
		a.end++
	}
	if err := a.flush(); err != nil {
		return err
	}
	return a.w.Close()
}
