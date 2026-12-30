package main

// ruleInfo describes a rule: the decision or the rule of AGENTS.md that it
// comes from, and what it asks of an applet.
type ruleInfo struct {
	source string
	text   string
}

// rules holds every rule of the analyzer, by the name that an exception
// gives.
var rules = map[string]ruleInfo{
	"exit": {
		"D49",
		"an applet never ends the process. It returns a Result from Run",
	},
	"stdio": {
		"D49",
		"an applet never uses the descriptors of the process. It uses inv.Stdin, inv.Stdout, inv.Stderr and inv.Descriptors",
	},
	"env": {
		"D49",
		"an applet never reads or changes the environment of the process. It reads inv.Env",
	},
	"dir": {
		"D49, D7",
		"an applet never reads or changes the directory of the process. It reads inv.Dir",
	},
	"process": {
		"D49",
		"an applet never reads the arguments or the IDs of the process. It reads inv.Args, inv.PID and inv.Host",
	},
	"files": {
		"D23, AGENTS.md rule 12",
		"an applet reaches files only through vfs, such as inv.Open, inv.OpenFile, inv.Stat and inv.Resolve",
	},
	"flag": {
		"D49",
		"an applet never parses with the package flag. It parses with inv.Parse",
	},
	"signal": {
		"D49",
		"an applet never changes the signals of the process",
	},
	"umask": {
		"D49, D7",
		"an applet never changes the umask of the process. It reads inv.Umask",
	},
	"privilege": {
		"D49",
		"an applet never changes the identity, the root, the limits or the priority of the process",
	},
	"exec": {
		"D57, AGENTS.md rule 14",
		"an applet never starts or replaces a process. A wrapper runs its program through inv.Runner",
	},
	"system": {
		"D49",
		"an applet reaches the system only through inv.Host",
	},
	"clock": {
		"D49",
		"an applet reads the clock and the zone only through inv.Now, inv.Sleep and inv.Zone",
	},
	"network": {
		"D49",
		"an applet reaches the network only through inv.Host",
	},
	"unsafe": {
		"D56",
		"an applet never uses unsafe",
	},
	"linkname": {
		"D56",
		"an applet never uses go:linkname",
	},
	"state": {
		"D56",
		"an applet never writes a variable of a package after init",
	},
	"init": {
		"D56",
		"an init function of an applet only sets the variables of its own package",
	},
	"go": {
		"D49",
		"an applet starts a goroutine only through applet.Go, which recovers a panic and waits",
	},
	"import": {
		"D56",
		"an applet imports only the packages of the allowed list",
	},
}

// memberPolicy holds the functions and the variables of one package that
// an applet must not use. Constants and types are always allowed.
type memberPolicy struct {
	// deny maps a name to the rule that its use breaks.
	deny map[string]string
	// allow holds the functions that other does not cover.
	allow map[string]bool
	// other is the rule of every other function. If it is empty, every
	// other function is allowed. A variable is denied only by name.
	other string
}

// members holds the policy of each package that an applet may import but
// not use in full.
var members = map[string]memberPolicy{
	"os": {
		deny: map[string]string{
			"Exit":         "exit",
			"Stdin":        "stdio",
			"Stdout":       "stdio",
			"Stderr":       "stdio",
			"Getenv":       "env",
			"LookupEnv":    "env",
			"Environ":      "env",
			"Setenv":       "env",
			"Unsetenv":     "env",
			"Clearenv":     "env",
			"ExpandEnv":    "env",
			"Getwd":        "dir",
			"Chdir":        "dir",
			"Args":         "process",
			"Getpid":       "process",
			"Getppid":      "process",
			"Getuid":       "process",
			"Geteuid":      "process",
			"Getgid":       "process",
			"Getegid":      "process",
			"Getgroups":    "process",
			"Executable":   "process",
			"Hostname":     "system",
			"StartProcess": "exec",
			"FindProcess":  "exec",
		},
		allow: set("SameFile", "Getpagesize", "IsExist", "IsNotExist",
			"IsPermission", "IsTimeout", "IsPathSeparator", "NewSyscallError"),
		other: "files",
	},
	"syscall":               sysPolicy,
	"golang.org/x/sys/unix": sysPolicy,
	"golang.org/x/sys/windows": {
		deny:  sysPolicy.deny,
		other: "system",
	},
	"runtime": {
		deny: map[string]string{
			"Goexit": "exit",
		},
		allow: set("KeepAlive", "Gosched", "Caller", "Callers",
			"CallersFrames", "FuncForPC", "Version", "NumCPU",
			"NumGoroutine"),
		other: "system",
	},
	"time": {
		deny: map[string]string{
			"Now":          "clock",
			"Since":        "clock",
			"Until":        "clock",
			"Sleep":        "clock",
			"After":        "clock",
			"AfterFunc":    "clock",
			"Tick":         "clock",
			"NewTimer":     "clock",
			"NewTicker":    "clock",
			"LoadLocation": "clock",
			"Local":        "clock",
		},
	},
	"fmt": {
		deny: map[string]string{
			"Print":   "stdio",
			"Printf":  "stdio",
			"Println": "stdio",
			"Scan":    "stdio",
			"Scanf":   "stdio",
			"Scanln":  "stdio",
		},
	},
	"net": {
		allow: set("ParseMAC", "ParseIP", "ParseCIDR", "IPv4", "IPv4Mask",
			"CIDRMask", "JoinHostPort", "SplitHostPort"),
		other: "network",
	},
	// curl reads the responses of HTTP with net/http, from a connection
	// that the part Sockets of the host opened (D64). The client, the
	// transport and the server of net/http reach the network and the
	// environment by themselves, so an applet uses only the functions
	// that read the bytes that it hands them.
	"net/http": {
		deny: map[string]string{
			"DefaultClient":    "network",
			"DefaultTransport": "network",
		},
		allow: set("ReadResponse", "ReadRequest", "ParseTime",
			"CanonicalHeaderKey", "StatusText", "ParseHTTPVersion"),
		other: "network",
	},
	// dig, drill and nslookup read the messages of DNS with this module
	// (D89), and send them over a connection that the part Sockets of the
	// host opened. The clients and the servers of the module open their own
	// connections, and its reader of zone files opens files.
	"codeberg.org/miekg/dns": {
		allow: set("New", "RRToType"),
		other: "network",
	},
	// git opens each repository on a file system that it makes from vfs
	// (D124). These functions of go-git open the files of the system by
	// themselves.
	"github.com/go-git/go-git/v6": {
		deny: map[string]string{
			"PlainInit":            "files",
			"PlainOpen":            "files",
			"PlainOpenWithOptions": "files",
			"PlainClone":           "files",
			"PlainCloneContext":    "files",
		},
	},
	"github.com/xo/ox": {
		deny: map[string]string{
			"Run":                       "process",
			"RunContext":                "process",
			"RunError":                  "process",
			"AppFrom":                   "process",
			"NewContext":                "process",
			"UserStateDir":              "env",
			"RegisterConfigLoader":      "state",
			"RegisterConfigLoaderOrder": "state",
			"RegisterConfigFormat":      "state",
		},
	},
	// an applet uses the types and the constants of proc, such as the
	// settings of a wrapper, and runs a program only through inv.Runner
	"github.com/xo/hail/proc": {
		other: "exec",
	},
	// hail nano reads its section of config.yaml (D58). It finds the file
	// with PathFrom, from the environment of its invocation, reads it
	// through inv.FS, and decodes it with Section. Dir reads the
	// environment of the process, and Load reads a file through os.
	"github.com/xo/hail/env": {
		deny: map[string]string{
			"Dir":  "env",
			"Load": "files",
		},
		allow: set("PathFrom", "Section"),
		other: "files",
	},
}

// sysPolicy is the policy of syscall and golang.org/x/sys/unix.
var sysPolicy = memberPolicy{
	deny: map[string]string{
		"Exit":              "exit",
		"Stdin":             "stdio",
		"Stdout":            "stdio",
		"Stderr":            "stdio",
		"Dup":               "stdio",
		"Dup2":              "stdio",
		"Dup3":              "stdio",
		"Getenv":            "env",
		"Setenv":            "env",
		"Unsetenv":          "env",
		"Clearenv":          "env",
		"Environ":           "env",
		"Getwd":             "dir",
		"Chdir":             "dir",
		"Fchdir":            "dir",
		"Umask":             "umask",
		"Setuid":            "privilege",
		"Setgid":            "privilege",
		"Setreuid":          "privilege",
		"Setregid":          "privilege",
		"Setresuid":         "privilege",
		"Setresgid":         "privilege",
		"Seteuid":           "privilege",
		"Setegid":           "privilege",
		"Setfsuid":          "privilege",
		"Setfsgid":          "privilege",
		"Setgroups":         "privilege",
		"Chroot":            "privilege",
		"Setrlimit":         "privilege",
		"Prlimit":           "privilege",
		"Setpriority":       "privilege",
		"Setsid":            "privilege",
		"Setpgid":           "privilege",
		"Capset":            "privilege",
		"Prctl":             "privilege",
		"Unshare":           "privilege",
		"Setns":             "privilege",
		"SchedSetAttr":      "privilege",
		"Exec":              "exec",
		"ForkExec":          "exec",
		"StartProcess":      "exec",
		"Getpid":            "process",
		"Getppid":           "process",
		"Getuid":            "process",
		"Geteuid":           "process",
		"Getgid":            "process",
		"Getegid":           "process",
		"Getgroups":         "process",
		"Syscall":           "system",
		"Syscall6":          "system",
		"RawSyscall":        "system",
		"RawSyscall6":       "system",
		"RawSyscallNoError": "system",
	},
	allow: set("Getpagesize", "ByteSliceToString", "ByteSliceFromString",
		"BytePtrFromString", "BytePtrToString", "Major", "Minor", "Mkdev",
		"ErrnoName", "SignalName", "SignalNum"),
	other: "system",
}

// methods maps the full name of a method to the rule that its use breaks.
var methods = map[string]string{
	"(*os.File).Chdir": "dir",
	// the client and the transport of net/http dial by themselves
	"(*net/http.Client).Do":             "network",
	"(*net/http.Client).Get":            "network",
	"(*net/http.Client).Head":           "network",
	"(*net/http.Client).Post":           "network",
	"(*net/http.Client).PostForm":       "network",
	"(*net/http.Transport).RoundTrip":   "network",
	"(*net/http.Server).ListenAndServe": "network",
}

// builtins maps a builtin function to the rule that its use breaks.
var builtins = map[string]string{
	"print":   "stdio",
	"println": "stdio",
}

// denyImports maps an import to the rule that it breaks.
var denyImports = map[string]string{
	"unsafe":        "unsafe",
	"flag":          "flag",
	"os/signal":     "signal",
	"os/exec":       "exec",
	"log":           "stdio",
	"log/slog":      "stdio",
	"os/user":       "system",
	"runtime/debug": "system",
	"plugin":        "system",
	"math/rand":     "state",
}

// allowImports holds the packages that an applet may import, besides the
// packages that the analyzer checks and the packages of members. Each
// package of the standard library here computes, or reaches the system
// only through what an applet hands it, such as an io.Reader.
var allowImports = set(
	// the standard library
	"archive/tar", "archive/zip", "bufio", "bytes", "cmp",
	"compress/bzip2", "compress/flate", "compress/gzip", "compress/lzw",
	"compress/zlib", "container/heap", "container/list", "container/ring",
	"context", "crypto/aes", "crypto/cipher", "crypto/md5", "crypto/rand",
	"crypto/sha1", "crypto/sha256",
	"crypto/sha3", "crypto/sha512", "encoding", "encoding/ascii85",
	"encoding/base32", "encoding/base64", "encoding/binary", "encoding/csv",
	"encoding/hex", "encoding/json", "errors", "hash", "hash/adler32",
	"hash/crc32", "hash/crc64", "hash/fnv", "html", "io", "io/fs", "iter",
	"maps", "math", "math/big", "math/bits", "math/cmplx", "math/rand/v2",
	"net/netip", "net/url", "path", "regexp", "regexp/syntax", "slices", "sort",
	"strconv", "strings", "sync", "sync/atomic", "text/tabwriter",
	"unicode", "unicode/utf16", "unicode/utf8",
	// embed puts a file into the build, and reads no file of the system. The
	// names of the ports of IANA are such a file (D93).
	"embed",
	// the packages of hail that the applets share, which follow the rules
	// of AGENTS.md
	"github.com/xo/hail/vfs", "github.com/xo/hail/regex",
	"github.com/xo/hail/pattern", "github.com/xo/hail/internal/cformat",
	"github.com/xo/hail/internal/errtext",
	"github.com/xo/hail/internal/idlist", "github.com/xo/hail/internal/ldouble",
	"github.com/xo/hail/internal/numeric",
	"github.com/xo/hail/internal/ptrsort",
	"github.com/xo/hail/internal/terminals",
	"github.com/xo/hail/internal/winprio",
	// modules of the go.mod of hail, read on 2026-12-07
	"github.com/xo/terminfo", "github.com/xo/magic",
	"github.com/xo/magic/compress/bzip2", "github.com/xo/magic/compress/xz",
	"github.com/xo/magic/compress/zlib", "github.com/xo/magic/compress/zstd",
	"github.com/ulikunitz/xz", "github.com/ulikunitz/xz/lzma",
	// the format RAR, for the applets rar and unrar, read on 2026-12-25. Its
	// functions read and write only what the applet hands them. The applet
	// always gives TempFile, so the package makes no file by itself.
	"github.com/xo/magic/compress/rar",
	// the coder of brotli, read on 2026-12-25. Its functions for net/http
	// are not used.
	"github.com/andybalholm/brotli",
	"golang.org/x/crypto/blake2b",
	// the data of the records of DNS and the buffers of the module, for dig,
	// drill and nslookup, read on 2026-12-26. They only compute.
	"codeberg.org/miekg/dns/rdata", "codeberg.org/miekg/dns/pkg/pool",
	"crypto/subtle",
	// the list of public suffixes, for the cookies of curl, read on
	// 2026-12-25. It only looks up a name in a table of the build.
	"golang.org/x/net/publicsuffix",
	// the old algorithms of OpenPGP, for gpgv, read on 2026-12-27. They only
	// compute. RIPEMD-160 has no Clone, so package pgp copies its state with
	// reflect.
	"crypto/dsa", "golang.org/x/crypto/ripemd160", "reflect",
	// the checksum MD4 of old versions of the protocol of rsync, read on
	// 2026-12-30. It only computes.
	"golang.org/x/crypto/md4",
	// the names of IDN in the form of ASCII, for whois, read on 2026-12-26.
	// It computes with tables of the build.
	"golang.org/x/net/idna",
	// the format of Zstandard, for the applets zstd, unzstd and zstdcat,
	// read on 2026-12-25. It starts no goroutine with a concurrency of 1,
	// and reads no file and no environment.
	"github.com/klauspost/compress/zstd",
	// the protocol of SSH, for the applets ssh and sshd. The packages work
	// on a connection that the applet gives them. The applets do not call
	// knownhosts.New, which opens files.
	"crypto/hmac", "crypto/rsa", "golang.org/x/crypto/ssh",
	// the reader of a key in a build by TinyGo (sshconf)
	"crypto/ecdsa", "crypto/ed25519", "crypto/elliptic", "encoding/pem",
	"golang.org/x/crypto/ssh/agent", "golang.org/x/crypto/ssh/knownhosts",
	// the library of Git, for the applet git (D124), read on 2026-12-27.
	// It reads and writes files through the billy.Filesystem that the
	// applet makes from vfs. The applet gives it the connection or the
	// dialer of each transport, and does not use its transport of SSH,
	// which opens the files of the user.
	"github.com/go-git/gcfg/v2", "github.com/go-git/go-billy/v6",
	"github.com/go-git/go-billy/v6/util", "github.com/go-git/go-git/v6",
	"github.com/go-git/go-git/v6/config",
	"github.com/go-git/go-git/v6/plumbing",
	"github.com/go-git/go-git/v6/plumbing/cache",
	"github.com/go-git/go-git/v6/plumbing/client",
	"github.com/go-git/go-git/v6/plumbing/filemode",
	"github.com/go-git/go-git/v6/plumbing/format/config",
	"github.com/go-git/go-git/v6/plumbing/format/gitattributes",
	"github.com/go-git/go-git/v6/plumbing/format/gitignore",
	"github.com/go-git/go-git/v6/plumbing/format/idxfile",
	"github.com/go-git/go-git/v6/plumbing/format/index",
	"github.com/go-git/go-git/v6/plumbing/format/packfile",
	"github.com/go-git/go-git/v6/plumbing/format/revfile",
	"github.com/go-git/go-git/v6/plumbing/object",
	"github.com/go-git/go-git/v6/plumbing/storer",
	"github.com/go-git/go-git/v6/plumbing/transport",
	"github.com/go-git/go-git/v6/plumbing/transport/file",
	"github.com/go-git/go-git/v6/plumbing/transport/git",
	"github.com/go-git/go-git/v6/plumbing/transport/http",
	"github.com/go-git/go-git/v6/storage",
	"github.com/go-git/go-git/v6/storage/filesystem",
	"github.com/go-git/go-git/v6/storage/filesystem/dotgit",
	"github.com/go-git/go-git/v6/storage/memory",
	"github.com/go-git/go-git/v6/utils/diff",
	"github.com/go-git/go-git/v6/utils/merkletrie",
	"github.com/go-git/go-git/v6/x/plugin",
	"github.com/sergi/go-diff/diffmatchpatch",
	// the widths of characters on a terminal, for hail nano (D58). The
	// module is in every build of hail through rline. Its init reads
	// RUNEWIDTH_EASTASIAN and the locale of the process, so an applet
	// makes a Condition of its own and does not use the defaults.
	"github.com/mattn/go-runewidth",
	// gojq and its package of time formats, for the applet jq (D62). gojq
	// reads the environment, the modules and the input only through the
	// options that the applet gives it. Its functions now, localtime,
	// strflocaltime and strptime read the clock or the zone of the
	// process, and the applet hides each one with a function that reads
	// the invocation. The applet calls timefmt only with a zone.
	"github.com/itchyny/gojq", "github.com/itchyny/timefmt-go",
	// the decompositions of Unicode, for iconv (W327). The package is in
	// every build of hail through net/http, and only computes.
	"golang.org/x/text/unicode/norm",
	// the keys, the certificates and the agent of OpenSSH, for ssh-keygen,
	// ssh-add and ssh-agent. Each package only computes, and takes its
	// randomness from crypto/rand.
	"crypto", "crypto/aes", "crypto/cipher", "crypto/ecdsa",
	"crypto/ed25519", "crypto/elliptic", "crypto/hmac", "crypto/pbkdf2",
	"crypto/rsa", "crypto/x509", "crypto/x509/pkix", "encoding/asn1",
	"encoding/pem", "golang.org/x/crypto/blowfish",
	"golang.org/x/crypto/ssh",
)

// set returns a set of the strings s.
func set(s ...string) map[string]bool {
	m := make(map[string]bool, len(s))
	for _, v := range s {
		m[v] = true
	}
	return m
}
