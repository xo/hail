package rsync

import (
	"context"
	"encoding/binary"
	"fmt"
	"hash"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xo/hail/applet"
)

// The versions of the protocol. Version 33 of rsync 3.5 adds what hail does
// not use.
const (
	protocolVersion = 32
	protocolLeast   = 27
)

// The versions from which the protocol has more than the one before.
const (
	// versionFlags has flags of two bytes before an entry, and the numbers of a
	// device apart.
	versionFlags = 28
	// versionItems tells the other side what changes in each file, sorts the
	// files of a directory before its directories, and has a third turn.
	versionItems = 29
)

// What a side can do, which the server tells the client in bits.
const (
	canSteps         = 1 << 0
	canLinkTimes     = 1 << 1
	canLinkCharset   = 1 << 2
	canSafeList      = 1 << 3
	keepXattrRequest = 1 << 4
	canSeedFirst     = 1 << 5
	canPartialPlace  = 1 << 6
	canVarintFlags   = 1 << 7
	canID0Names      = 1 << 8
)

// clientLetters holds the letters that tell a server the same, in the
// argument of -e.
var clientLetters = []struct {
	c   byte
	bit int
}{
	{'i', canSteps}, {'L', canLinkTimes}, {'f', canSafeList}, {'x', keepXattrRequest}, {'C', canSeedFirst},
	{'I', canPartialPlace}, {'v', canVarintFlags}, {'u', canID0Names},
}

// The errors of the walk, in bits.
const (
	ioGeneral  = 1
	ioVanished = 2
	ioDelLimit = 4
)

// session is one side of a transfer.
type session struct {
	ctx  context.Context
	inv  *applet.Invocation
	o    *options
	conn *conn
	rep  *reporter
	// server is true for the side that the other one started, sender for
	// the side that reads the files, and local when both are in this
	// process.
	server, sender, local bool
	// root is true when the process can change owners.
	root bool
	gids map[int32]bool

	version int
	// announced is the version that the other side gave.
	announced int
	can       int
	// steps is true when each directory gets a list of its own.
	steps                bool
	seed                 int32
	transferSum, fileSum *sumAlgo
	// seedData is true when the seed comes before the data of a file.
	seedData bool
	zip      string

	users, groups *idMap
	extras        extras
	rules         *filters
	lists         *lists
	codec         *listCodec
	stats         stats
	prog          *progress
	daemon        *daemonInfo

	// status is the exit status of errors that did not end the run.
	status  atomic.Int32
	ioError atomic.Int32
	// remoteStatus is the status that the other side sent.
	remoteStatus atomic.Int32
	// totalSize is the size of the files of the lists, for the progress.
	listBytes atomic.Int64
	// checking is the place in the lists of the last file whose data came
	// or went, counted from 1.
	checking atomic.Int32

	// success takes the index of each file that the receiver has.
	success func(ndx int32)

	// args holds the paths of the command line, and names gives those of
	// --files-from.
	args  []string
	names func(each func(name string))
	walk  *walker
	recv  *receiver
	buf   []byte
	// close closes the connection, so that every goroutine ends.
	close func()
	// known is true when the greeting of a daemon gave the version already.
	known bool
	// ready is true when messages can go out, and ended holds the error of
	// a goroutine that is not one of the protocol.
	ready atomic.Bool
	ended atomic.Pointer[error]
	// told is true when the other side got the error that ends the run, and
	// then ends on its own.
	told bool

	noteMu sync.Mutex
	notes  map[string]bool
}

// has reports whether both sides can do what the bit says.
func (s *session) has(bit int) bool { return s.can&bit != 0 }

// show returns name for a terminal.
func (s *session) show(name string) string { return printable(name, s.rep.utf, s.o.raw8) }

// role names the side in messages.
func (s *session) role() string {
	if s.sender {
		return "sender"
	}
	return "Receiver"
}

// info gives a message to the user.
func (s *session) info(format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	switch {
	case s.o.quiet:
	case s.server:
		s.conn.post(msgInfo, []byte(text+"\n"))
		s.poke()
		s.rep.logged(text)
	default:
		s.rep.line(text)
	}
}

// warn prints a message that is no error for the status.
func (s *session) warn(format string, args ...any) { s.rep.warning(fmt.Sprintf(format, args...)) }

// poke makes the generator send the messages that wait.
func (s *session) poke() {
	if s.lists == nil {
		return
	}
	s.lists.mu.Lock()
	s.lists.wake = true
	s.lists.cond.Broadcast()
	s.lists.mu.Unlock()
}

// setStatus notes the status code of an error that does not end the run.
func (s *session) setStatus(code int) {
	for {
		old := s.status.Load()
		if old == exitPartial || int(old) == code || old != 0 && code == exitVanished || !s.status.CompareAndSwap(old, int32(code)) {
			if old == exitPartial || int(old) == code || old != 0 && code == exitVanished {
				return
			}
			continue
		}
		return
	}
}

// addIOError notes an error of the walk.
func (s *session) addIOError(bit int32) { s.ioError.Or(bit) }

// fileError prints an error about a file, and notes the status.
func (s *session) fileError(code int, err error, format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	if err != nil {
		text += ": " + reason(err)
	}
	text = "rsync: [" + strings.ToLower(s.role()) + "] " + text
	if code == exitVanished {
		s.rep.warning(text)
	} else {
		s.rep.problem(text)
	}
	s.setStatus(code)
}

// letters returns what a client can do, for the argument of -e.
func letters(o *options, steps bool) string {
	b := []byte{'.'}
	for _, l := range clientLetters {
		if l.bit != canSteps || steps {
			b = append(b, l.c)
		}
	}
	return string(b)
}

// allowsSteps reports whether this side can take the tree in steps. A side
// that receives needs the whole list for some options.
func (o *options) allowsSteps(sender bool) bool {
	if o.recursive == 0 || o.incremental == 0 {
		return false
	}
	return sender || o.delWhen != deleteBefore && o.delWhen != deleteAfter && !o.delay && !o.prune
}

// checksumList and zipList return the names that this side offers.
func (s *session) checksumList() []string {
	return s.envList("RSYNC_CHECKSUM_LIST", func(name string) (string, bool) {
		a := findSum(name)
		if a == nil || a.name == "none" && !s.server {
			return "", false
		}
		return a.name, true
	}, func() []string {
		var out []string
		for _, a := range sumAlgos {
			if a.listed {
				out = append(out, a.name)
			}
		}
		return out
	})
}

func (s *session) zipList() []string {
	return s.envList("RSYNC_COMPRESS_LIST", func(name string) (string, bool) {
		switch name = strings.ToLower(name); name {
		case "zstd", "lz4", "zlibx", "zlib":
			return name, true
		}
		return "", false
	}, func() []string { return []string{"zstd", "lz4", "zlibx", "zlib"} })
}

// envList reads a list of names from the variable env. A "&" divides the one
// for a client from the one for a server.
func (s *session) envList(env string, known func(string) (string, bool), all func() []string) []string {
	text := s.inv.Env.Get(env)
	if client, server, two := strings.Cut(text, "&"); two {
		text = pick(s.server, server, client)
	}
	words := strings.Fields(text)
	if len(words) == 0 {
		return all()
	}
	var out []string
	for _, w := range words {
		if name, ok := known(w); ok {
			out = append(out, name)
		}
	}
	return out
}

// handshake agrees on the version and on the rest. exchange is false when
// the two sides know the version already, as after the greeting of a daemon.
func (s *session) handshake(exchange bool) {
	c := s.conn
	if exchange {
		c.writeInt(int32(s.o.protocol))
		c.flush()
		v := c.readInt()
		if v < 20 || v > 100 {
			s.warn("protocol version mismatch -- is your shell clean?")
			s.warn("(see the rsync manpage for an explanation)")
			failf(exitProtocol, "protocol incompatibility")
		}
		s.version, s.announced = min(int(v), s.o.protocol), int(v)
	}
	if s.version < protocolLeast {
		failf(exitProtocol, "the other side speaks protocol version %d, and hail speaks %d to %d", s.version, protocolLeast, protocolVersion)
	}
	if c.old = s.version < 30; c.old {
		s.oldRules()
	} else if s.server {
		s.can = 0
		for _, l := range clientLetters {
			if strings.IndexByte(s.o.client, l.c) >= 0 {
				s.can |= l.bit
			}
		}
		if !s.o.allowsSteps(s.sender) {
			s.can &^= canSteps
		}
		if runtime.GOOS == "windows" {
			s.can &^= canLinkTimes
		}
		if s.can > 0xff || s.can&canVarintFlags != 0 {
			c.writeVarint(int32(s.can))
		} else {
			c.writeByte(byte(s.can))
		}
	} else {
		s.can = int(c.readVarint())
		if s.has(canSteps) && !s.o.allowsSteps(s.sender) {
			failf(exitUsage, "Incompatible options specified for inc-recursive %s.", pick(s.sender, "receiver", "sender"))
		}
	}
	s.steps = s.has(canSteps)
	s.agree()
	if s.server {
		if s.seed = s.o.seed; !s.o.seedSet {
			s.seed = int32(s.inv.Now().Unix()) ^ int32(s.inv.PID())<<6
		}
		c.writeInt(s.seed)
	} else {
		c.flush()
		s.seed = c.readInt()
	}
	// Before version 30, only the server sends in frames, and a client that
	// tells which source files can go.
	client := !c.old || s.o.removeSource && s.sender == s.server
	if client || s.server {
		c.startMuxOut()
	}
	if client || !s.server {
		c.startMuxIn()
	}
	c.silent = !client && !s.server
	s.lists = newLists(s.steps)
	s.ready.Store(true)
	s.codec = newListCodec(s)
}

// oldRules sets up the session for a version before 30. That version has no
// negotiation, no lists in steps, no access control lists and no extended
// attributes.
func (s *session) oldRules() {
	s.can = 0
	if s.o.delAny {
		s.o.delWhen = deleteBefore
	}
	if s.o.appendMode == 1 {
		// Such a version always has the old data in the checksum.
		s.o.appendMode = 2
	}
	for _, x := range []struct {
		on   bool
		name string
	}{{s.o.acls, "--acls"}, {s.o.xattrs, "--xattrs"}} {
		if x.on {
			failf(exitProtocol, "%s requires protocol 30 or higher (negotiated %d).", x.name, s.version)
		}
	}
	if s.version < versionItems {
		s.oldestRules()
	}
}

// oldestRules sets up the session for a version before 29. The sender does not
// learn there which file the blocks of a transfer are from, and the receiver
// does not learn which directories the sender left out.
func (s *session) oldestRules() {
	s.conn.oldest, s.conn.most = true, maxOldMessage
	o := s.o
	kind := map[int]string{destCompare: "--compare-dest", destCopy: "--copy-dest", destLink: "--link-dest"}[o.destKind]
	for _, x := range []struct {
		on    bool
		name  string
		least int
	}{
		{len(o.dest) > 1, "Using more than one " + kind + " option", versionItems},
		{len(o.dest) > 0 && o.inplace, kind + " with --inplace", versionItems},
		{o.prune, "--prune-empty-dirs", versionItems},
		{o.atimes && s.version < versionFlags, "--atimes", versionFlags},
	} {
		if x.on {
			failf(exitProtocol, "%s requires protocol %d or higher (negotiated %d).", x.name, x.least, s.version)
		}
	}
	if !s.server && o.compress && s.announced == protocolLeast {
		// openrsync takes -z, prints a warning, and then sends and reads data
		// without compression.
		failf(exitUnsupported, "the other side speaks protocol version %d at most, and hail does not compress for such a side. Leave out -z.", s.announced)
	}
}

// turns returns the number of turns after the one of the last list.
func (s *session) turns() int {
	if s.version < versionItems {
		return 1
	}
	return 2
}

// agree chooses the checksums and the compression.
func (s *session) agree() {
	c, o := s.conn, s.o
	names := o.sumChoice == "" || o.sumChoice == "auto"
	s.seedData = c.old && names
	zips := o.compress && o.zipChoice == ""
	var sums, methods []string
	if s.has(canVarintFlags) {
		if names {
			sums = s.checksumList()
			c.writeVstring(strings.Join(sums, " "))
		}
		if zips {
			methods = s.zipList()
			c.writeVstring(strings.Join(methods, " "))
		}
		c.flush()
	}
	first := func(what string, own []string) string {
		theirs := strings.Fields(c.readVstring(1024))
		for _, name := range own {
			for _, t := range theirs {
				if t == name {
					return name
				}
			}
		}
		failf(exitUnsupported, "Failed to negotiate a %s choice.", what)
		return ""
	}
	usual := pick(c.old, "md4", "md5")
	transfer, file := usual, usual
	switch {
	case !names:
		transfer, file = o.sumNames()
		if transfer == "auto" {
			transfer = usual
		}
		if file == "auto" {
			file = usual
		}
	case s.has(canVarintFlags):
		transfer = first("checksum", sums)
		file = transfer
	}
	s.transferSum, s.fileSum = findSum(transfer), findSum(file)
	switch {
	case !o.compress:
	case !zips:
		s.zip = o.zipChoice
	case s.has(canVarintFlags):
		s.zip = first("compress", methods)
	default:
		s.zip = "zlib"
	}
}

// messages takes the messages of the other side.
func (s *session) messages(tag int, p []byte) {
	text := func() string {
		// The names in a message come from the other side. No control
		// character of them reaches the terminal.
		return strings.TrimSuffix(string(p), "\n")
	}
	lines := func(put func(string)) {
		for line := range strings.SplitSeq(text(), "\n") {
			put(safeMessage(line, s.rep.utf))
		}
	}
	number := func() int32 {
		if len(p) != 4 {
			failf(exitStream, "a message of the kind %d has %d bytes", tag, len(p))
		}
		return int32(uint32(p[0]) | uint32(p[1])<<8 | uint32(p[2])<<16 | uint32(p[3])<<24)
	}
	switch tag {
	case msgInfo, msgClient:
		if !s.server && !s.o.quiet {
			lines(s.rep.line)
		} else if s.server {
			s.conn.post(tag, p)
		}
	case msgLog:
		if !s.server {
			lines(s.rep.logged)
		}
	case msgErrorXfer, msgError, msgErrorSock, msgErrorUTF8, msgWarning:
		if tag != msgWarning {
			s.setStatus(exitPartial)
		}
		lines(s.rep.problem)
	case msgIOError:
		s.addIOError(number())
	case msgIOTimeout:
		// The timeout of a daemon. A shorter one of this side stays.
		n := time.Duration(number()) * time.Second
		if n > 0 && (s.o.timeout == 0 || s.o.timeout > n) {
			s.o.timeout = n
		}
	case msgNoop:
	case msgErrorExit:
		code := 0
		if len(p) == 4 {
			code = int(number())
		}
		if s.version >= 31 && len(p) == 0 {
			break
		}
		fail(&exitError{code: code, text: "the other side ended", told: true, silent: code != 0})
	case msgSuccess:
		if s.success != nil {
			s.success(number())
		}
	case msgDeleted:
		// A directory ends with a zero byte.
		name := string(p)
		if n, ok := strings.CutSuffix(name, "\x00"); ok {
			name = n + "/"
		}
		if !s.server {
			s.deleted(name)
		}
	case msgNoSend:
		if !s.sender {
			s.gone(number())
		}
	case msgRedo, msgStats:
	default:
		failf(exitStream, "unexpected tag %d", tag)
	}
}

// safeMessage returns a line of the other side without control characters.
func safeMessage(line string, utf bool) string {
	var b strings.Builder
	for part := range strings.SplitSeq(line, "\t") {
		if b.Len() > 0 {
			b.WriteByte('\t')
		}
		b.WriteString(printable(part, utf, false))
	}
	return b.String()
}

// listSize returns the size of the files in the lists so far.
func (s *session) listSize() int64 { return s.listBytes.Load() }

// checked returns the end of a line of progress.
func (s *session) checked() string {
	l := s.lists
	l.mu.Lock()
	defer l.mu.Unlock()
	left := l.total - int(s.checking.Load())
	return fmt.Sprintf("(xfr#%d, %s-chk=%d/%d)", s.stats.transferred, pick(l.eof || !s.steps, "to", "ir"), max(left, 0), l.total)
}

// keepsTime reports whether the file e gets the time of the sender.
func (s *session) keepsTime(e *entry) bool {
	switch {
	case !s.o.times:
		return false
	case e.isDir():
		return !s.o.omitDirTimes
	case e.isLink():
		return !s.o.omitLinks && runtime.GOOS != "windows"
	}
	return true
}

// countAll adds the files of the list f to the numbers of the run.
func (s *session) countAll(f *flist) {
	for _, e := range f.files {
		if e.dup {
			continue
		}
		s.stats.files.add(e)
		if e.isFile() || e.isLink() {
			s.stats.totalSize += e.size
		}
		if e.isFile() {
			s.listBytes.Add(e.size)
		}
	}
}

// once reports whether key is new. A message that repeats prints once.
func (s *session) once(key string) bool {
	s.noteMu.Lock()
	defer s.noteMu.Unlock()
	if s.notes[key] || len(s.notes) > 1000 {
		return false
	}
	if s.notes == nil {
		s.notes = map[string]bool{}
	}
	s.notes[key] = true
	return true
}

// hangUp closes the connection after an error.
func (s *session) hangUp() {
	if s.close != nil {
		s.close()
	}
}

// lingerTime is how long the last messages of the other side can take after it
// closed the connection.
const lingerTime = 5 * time.Second

// stopWait is the time that a program of the connection has to end.
const stopWait = 2 * time.Second

// linger hangs up after a while, so that the messages that explain why the
// other side ended can still come. The caller calls stop after them.
func (s *session) linger() (stop func()) {
	ctx, cancel := context.WithCancel(s.ctx)
	task := applet.Go(func() {
		if s.inv.Sleep(ctx, lingerTime) == nil {
			s.hangUp()
		}
	})
	return func() {
		cancel()
		_ = task.Wait()
	}
}

// blockSum returns the function that hashes a block.
func (s *session) blockSum() func(dst, p []byte) []byte {
	return s.transferSum.blockSum(s.seed, s.has(canSeedFirst))
}

// newSum returns the hash of the data of a file. Before version 30, the seed
// comes first.
func (s *session) newSum() hash.Hash {
	h := s.transferSum.make()
	if s.seedData {
		_, _ = h.Write(binary.LittleEndian.AppendUint32(nil, uint32(s.seed)))
	}
	return h
}
