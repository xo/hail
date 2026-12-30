package zstd

import (
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"math/bits"

	"github.com/klauspost/compress/zstd"
	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/lz4"
	"github.com/xo/hail/applets/xz"
	"github.com/xo/hail/vfs"
)

// This file loads the dictionary, and compresses.

// dictionary is the file of -D or --patch-from.
type dictionary struct {
	data []byte
	// id is the ID, or 0 for data without the header of a dictionary.
	id uint32
}

// minDict is the size of the shortest dictionary that counts.
const minDict = 8

// dictMagic starts a dictionary that zstd --train made.
const dictMagic = "\x37\xa4\x30\xec"

// loadDict reads the dictionary. src is the size of the largest input, or -1
// when it is not known. The size of the file has a bound before the memory
// is taken.
func (p *prog) loadDict(src int64) error {
	const maxDict = 32 << 20
	o := &p.o
	if !o.hasDict {
		return nil
	}
	info, err := p.inv.Stat(o.dict)
	switch {
	case err != nil:
		return p.fail(31, "Stat failed on dictionary file %s: %s", o.dict, applet.ErrorText(err))
	case !info.Mode().IsRegular():
		return p.fail(32, "Dictionary %s must be a regular file.", o.dict)
	}
	limit := uint64(maxDict)
	if o.patch {
		if src < 0 {
			return p.fail(42, "Using --patch-from with stdin requires --stream-size")
		}
		o.memory = max(o.memory, uint64(info.Size()), uint64(src))
		if o.memory > 1<<maxWindowLog {
			return p.fail(42, "Can't handle files larger than %d GB\n", 1<<(maxWindowLog-30))
		}
		limit = o.memory
	}
	f, err := p.inv.Open(o.dict)
	if err != nil {
		return p.fail(33, "Couldn't open dictionary %s: %s", o.dict, applet.ErrorText(err))
	}
	defer f.Close()
	if uint64(info.Size()) > limit {
		return p.fail(34, "Dictionary file %s is too large (> %d bytes)", o.dict, limit)
	}
	p.dictInfo = info
	data := make([]byte, info.Size())
	if _, err := io.ReadFull(&input{ctx: p.ctx, r: f}, data); err != nil {
		if cerr := p.ctx.Err(); cerr != nil {
			return cerr
		}
		return p.fail(35, "Error reading dictionary file %s : %s", o.dict, applet.ErrorText(err))
	}
	if len(data) < minDict {
		return nil
	}
	p.dict.data = data
	if !o.patch && string(data[:4]) == dictMagic {
		d, err := zstd.InspectDictionary(data)
		if err != nil {
			return p.fail(11, "Dictionary is corrupted")
		}
		p.dict.id = d.ID()
	}
	return nil
}

// compress compresses all the inputs.
func (p *prog) compress() error {
	o := &p.o
	if o.threads == threadsUnset {
		o.threads = p.threadsEnv(1)
	}
	if o.threads == 0 && !o.single {
		// It asks for one thread for each processor.
		o.threads = 1
	}
	if o.jobSize > 0 && o.threads == 0 {
		p.log(showNormal, "Setting block size is useless in single-thread mode \n")
	}
	if o.adapt && o.threads == 0 {
		return p.fail(1, "Adaptive mode is not compatible with single thread mode \n")
	}
	if o.rsyncable && o.threads == 0 {
		return p.fail(1, "Rsyncable mode is not compatible with single thread mode \n")
	}
	o.level = min(max(o.level, o.adaptMin), o.adaptMax)
	if err := p.loadDict(p.largest()); err != nil {
		return err
	}
	bounded := append(o.bounded, bound{uint64(o.window), 10, maxWindowLog}, bound{uint64(o.strategy), 1, 9})
	for _, b := range bounded {
		if b.value != 0 && (b.value < b.low || b.value > b.high) {
			return p.fail(11, "Parameter is out of bound")
		}
	}
	var failed bool
	var err error
	switch {
	case p.single():
		failed, err = p.into(p.compressFile)
	case o.hasOut:
		if !p.concat() {
			return &stop{1}
		}
		out, ok := p.openOutput(o.out, nil)
		if !ok {
			return &stop{1}
		}
		p.shared = out
		failed, err = p.into(p.compressFile)
		if cerr := out.close(); cerr != nil && err == nil {
			if err = p.broken(cerr); err == nil {
				err = p.fail(29, "Write error (%s) : cannot properly close %s", applet.ErrorText(cerr), o.out)
			}
		}
	default:
		failed, err = p.each(p.compressFile, p.packedName, "compress", " \n")
	}
	if err != nil {
		return err
	}
	if p.processed > 0 && len(p.files) > 1 {
		p.blank()
		in, out := p.human(uint64(p.read), 6, 4), p.human(uint64(p.written), 6, 4)
		if p.read == 0 {
			p.summary("%3d files compressed : (%s => %s)\n", p.processed, in, out)
		} else {
			p.summary("%3d files compressed : %.2f%% (%s => %s)\n", p.processed, percent(p.written, p.read), in, out)
		}
	}
	if failed {
		return &stop{1}
	}
	return nil
}

// percent returns out as a percentage of in.
func percent(out, in int64) float64 {
	return float64(out) / float64(in) * 100
}

// largest returns the size of the largest input, or -1 when the size of one
// is not known. It is for --patch-from.
func (p *prog) largest() int64 {
	size := int64(0)
	for _, name := range p.files {
		info, err := p.inv.Stat(name)
		switch {
		case err == nil && info.Mode().IsRegular():
			size = max(size, info.Size())
		case p.o.streamSize == 0:
			return -1
		}
	}
	if n := p.o.streamSize; n > 0 {
		return int64(min(n, 1<<62))
	}
	return size
}

// compressFile compresses the file in into the file out. ok is false after a
// message about one of the files.
func (p *prog) compressFile(in, out string) (ok bool, err error) {
	if in != stdinName {
		if info, err := p.inv.Stat(in); err == nil {
			if info.IsDir() {
				p.log(showErrors, "zstd: %s is a directory -- ignored \n", in)
				return false, nil
			}
			if p.dictInfo != nil && vfs.SameFile(info, p.dictInfo) {
				p.log(showErrors, "zstd: cannot use %s as an input file and dictionary \n", in)
				return false, nil
			}
		}
	}
	if p.o.exclude && compressed(in) {
		p.log(showMore, "File is already compressed : %s \n", in)
		return true, nil
	}
	f, info, ok := p.openInput(in)
	if !ok {
		return false, nil
	}
	start := p.inv.Now()
	dst := p.shared
	if dst == nil {
		if dst, ok = p.openOutput(out, info); !ok {
			_ = f.Close()
			return false, nil
		}
	}
	src := &input{ctx: p.ctx, r: f}
	before := dst.n
	err = p.encode(src, dst, info)
	if err == nil {
		written := dst.n - before
		p.read += src.n
		p.written += written
		p.blank()
		if p.showFile() {
			from, to := p.human(uint64(src.n), 6, 0), p.human(uint64(written), 6, 0)
			if src.n == 0 {
				p.summary("%s :  (%s => %s, %s) \n", pad(in), from, to, out)
			} else {
				p.summary("%s :%6.2f%%   (%s => %s, %s) \n", pad(in), percent(written, src.n), from, to, out)
			}
		}
		p.log(showMore, "%s : Completed in %.2f sec \n", pad(in), p.inv.Now().Sub(start).Seconds())
	}
	// Windows removes no file that is open.
	_ = f.Close()
	if p.shared == nil {
		ok, err = p.finish(dst, info, err == nil, err)
	}
	if err != nil || !ok {
		return false, err
	}
	if p.o.remove && in != stdinName {
		dst.done()
		if err := p.removeInput(in); err != nil {
			return false, p.fail(1, "zstd: %s: %s", in, applet.ErrorText(err))
		}
	}
	return true, nil
}

// encode compresses src into dst in the format that the flags ask for. info
// is the information of the input, or nil.
func (p *prog) encode(src *input, dst *output, info fs.FileInfo) error {
	size := int64(-1)
	if info != nil && info.Mode().IsRegular() {
		size = info.Size()
	}
	level := p.o.level
	var err error
	switch p.o.format {
	case formatZstd:
		return p.encodeZstd(src, dst, size)
	case formatXZ, formatLZMA:
		err = xz.Encode(p.ctx, dst, src, p.o.format == formatLZMA, min(max(level, 0), 9))
	case formatGzip:
		if level > gzip.BestCompression {
			level = gzip.BestCompression
		}
		// zlib takes any level below 0 as its default.
		if level < 0 {
			level = gzip.DefaultCompression
		}
		var z *gzip.Writer
		if z, err = gzip.NewWriterLevel(dst, level); err == nil {
			// The byte of the system says Unix, as zlib writes it.
			z.OS = 3
			err = copyAll(z, src)
		}
	case formatLZ4:
		h := lz4.Header{Linked: true, BlockID: 4, ContentChecksum: !p.o.noSum}
		if size > 0 {
			h.HasSize, h.Size = true, uint64(size)
		}
		err = copyAll(lz4.NewWriter(dst, lz4.Options{Header: h, Level: level}), src)
	}
	return p.encodeError(src, dst, err)
}

// encodeError reports the error err of an encoder.
func (p *prog) encodeError(src *input, dst *output, err error) error {
	switch {
	case dst.err != nil:
		return p.writeError(dst.err)
	case src.err != nil:
		return p.readError()
	case err != nil:
		return p.fail(26, "Compression error : %s", err)
	}
	return nil
}

// copyAll copies r to w, and closes w.
func copyAll(w io.WriteCloser, r io.Reader) error {
	buf := make([]byte, maxBlock)
	for {
		n, err := r.Read(buf)
		if _, werr := w.Write(buf[:n]); werr != nil {
			return werr
		}
		if errors.Is(err, io.EOF) {
			return w.Close()
		}
		if err != nil {
			return err
		}
	}
}

// windowLogs holds the logarithm of the window of each level, from 0 to 22,
// for data of any size. Level 0 stands for the levels below 1.
var windowLogs = [levelUltra + 1]int{
	19, 19, 20, 21, 21, 21, 21, 21, 21, 22, 22, 22, 22, 22, 22, 22, 22, 23, 23, 23, 25, 26, 27,
}

// strategies holds the level of zstd that stands for each strategy.
var strategies = [...]int{0, 1, 3, 6, 6, 6, 10, 10, 19, 19}

// encodeZstd compresses src into one frame. size is the size of a file, or
// -1.
func (p *prog) encodeZstd(src *input, dst *output, size int64) error {
	o := &p.o
	want, start := size, src.n
	if size < 0 && o.streamSize > 0 {
		want = int64(min(o.streamSize, 1<<62))
	}
	buf := make([]byte, maxBlock)
	n, err := src.Read(buf)
	if want < 0 && n == 0 && errors.Is(err, io.EOF) {
		// zstd knows the size of an empty input.
		want = 0
	}
	level := o.level
	if level == 0 {
		level = levelDefault
	}
	log := windowLogs[max(level, 0)]
	if o.window != 0 {
		log = int(o.window)
	}
	if o.strategy != 0 {
		level = strategies[o.strategy]
	}
	if o.patch {
		// The encoder has no search for matches at a long distance, as zstd
		// has. This level has the largest tables that take a moderate time,
		// so it finds the most of the old file.
		level = levelPatch
	}
	if want >= 0 {
		// A match reaches the start of the data, and the dictionary before
		// it.
		need := bits.Len64(uint64(want) + uint64(len(p.dict.data)))
		if o.patch {
			log = need
		}
		log = min(log, need)
	}
	log = min(max(log, bits.Len(zstd.MinWindowSize)-1), bits.Len(zstd.MaxWindowSize)-1)
	opts := []zstd.EOption{
		zstd.WithEncoderLevel(zstd.EncoderLevelFromZstd(level)),
		zstd.WithEncoderConcurrency(1),
		zstd.WithEncoderCRC(!o.noSum),
		zstd.WithZeroFrames(true),
		zstd.WithWindowSize(1 << log),
		// It moves the whole window for each block, which costs too much
		// time for a large window.
		zstd.WithLowerEncoderMem(log <= 22),
	}
	switch {
	case p.dict.id != 0:
		opts = append(opts, zstd.WithEncoderDict(p.dict.data))
	case p.dict.data != nil:
		opts = append(opts, zstd.WithEncoderDictRaw(0, p.dict.data))
	}
	hasSize := want >= 0 && !o.noSize
	w := &headerWriter{w: dst, change: func(h *header) {
		// The encoder can name a smaller window for data that it knows.
		h.window = 1 << log
		h.hasSize, h.size = hasSize, uint64(max(want, 0))
		h.single = hasSize && h.window >= h.size
		if h.single {
			h.window = h.size
		}
		if o.noDictID {
			h.dictID = 0
		}
		p.log(showMore, "Decompression will require %s of memory\n", p.human(max(h.window, 1), 0, 0))
	}}
	z, zerr := zstd.NewWriter(w, opts...)
	if zerr != nil {
		return p.encodeError(src, dst, zerr)
	}
	for ; ; n, err = src.Read(buf) {
		if _, werr := z.Write(buf[:n]); werr != nil {
			return p.encodeError(src, dst, werr)
		}
		if want >= 0 && src.n-start > want {
			return p.fail(11, "Src size is incorrect")
		}
		if err != nil {
			break
		}
	}
	if !errors.Is(err, io.EOF) {
		return p.readError()
	}
	switch got := src.n - start; {
	case size >= 0 && got != size:
		return p.fail(27, "Read error : Incomplete read : %d / %d B", got, size)
	case want >= 0 && got != want:
		return p.fail(11, "Src size is incorrect")
	}
	err = z.Close()
	return p.encodeError(src, dst, err)
}
