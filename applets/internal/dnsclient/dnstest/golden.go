//go:build !tinygo && !js && !wasip1

package dnstest

import (
	"bytes"
	"context"
	"flag"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// record asks [Golden] to run the reference and to write its answers.
var record = flag.Bool("record", false, "record the answers of the reference program")

// Case is a run of an applet and of its reference. The words @S and PORT of
// Run stand for the server on 127.0.0.1 and for its port. TLSPORT, HTTPSPORT
// and HTTPPORT are the ports of [Secure], whose authority is in the file
// ca.pem.
type Case struct {
	// Run is the command line, in words that the shell splits.
	Run string `yaml:"run"`
	// Stdin is the standard input.
	Stdin string `yaml:"stdin,omitempty"`
	// Conf is the text of /etc/resolv.conf. The reference sees it in a
	// namespace of its own. Without it the file names 127.0.0.1.
	Conf string `yaml:"conf,omitempty"`
	// Files holds the files that the command line names, by name.
	Files map[string]string `yaml:"files,omitempty"`
	// Linux says that the answer comes from the sockets of Linux, and so the
	// case runs there only.
	Linux bool `yaml:"linux,omitempty"`
	// Differs says why the applet gives another answer than the reference.
	// The golden file holds the answer of the reference. The answer of the
	// applet has New in place of Old, or is Want.
	Differs string `yaml:"differs,omitempty"`
	Old     string `yaml:"old,omitempty"`
	New     string `yaml:"new,omitempty"`
	Want    string `yaml:"want,omitempty"`
}

// input returns the field Input of the answer to c.
func (c Case) input() string {
	if c.Stdin == "" && c.Conf == "" {
		return ""
	}
	return strconv.Quote(c.Stdin) + " " + strconv.Quote(c.Conf)
}

// Answer is what a run gives, with the parts that change from run to run
// masked.
type Answer struct {
	Run string `yaml:"run"`
	// Input holds the fields Stdin and Conf of the case as quoted text.
	Input  string `yaml:"input,omitempty"`
	Stdout string `yaml:"stdout"`
	Stderr string `yaml:"stderr,omitempty"`
	Status int    `yaml:"status"`
}

// Golden runs each case of testdata/cases.yaml with the applet cmd, and
// compares the answer with the one of the reference in testdata/golden.yaml.
// Each case has a server of its own. With the flag -record it first runs the
// reference, which must be on PATH, and writes the golden file. The flag is
// for Linux, because a case with a resolv.conf needs unshare(1).
func Golden(t *testing.T, cmd *applet.Command) {
	t.Helper()
	var cases []Case
	read(t, "cases.yaml", &cases)
	if *record {
		recordAll(t, cases)
	}
	var answers []Answer
	read(t, "golden.yaml", &answers)
	want := make(map[[2]string]Answer)
	for _, a := range answers {
		want[[2]string{a.Run, a.Input}] = a
	}
	for _, c := range cases {
		t.Run(c.Run, func(t *testing.T) {
			t.Parallel()
			if c.Linux && runtime.GOOS != "linux" {
				t.Skip("the case is for the sockets of Linux")
			}
			w, ok := want[[2]string{c.Run, c.input()}]
			if !ok {
				t.Fatalf("no answer of the reference: run go test -run %s -record", "TestGolden")
			}
			got := run(t, cmd, c)
			if c.Old != "" {
				if !strings.Contains(w.Stdout, c.Old) {
					t.Errorf("the reference does not print %q any more", c.Old)
				}
				w.Stdout = strings.Replace(w.Stdout, c.Old, c.New, 1)
			} else if c.Differs != "" {
				if got.Stdout+got.Stderr != c.Want {
					t.Errorf("got\n%s\nwant\n%s", got.Stdout+got.Stderr, c.Want)
				}
				return
			}
			if got.Stdout != w.Stdout {
				t.Errorf("standard output\n%s", diff(got.Stdout, w.Stdout))
			}
			if got.Stderr != w.Stderr {
				t.Errorf("standard error\n%s", diff(got.Stderr, w.Stderr))
			}
			if got.Status != w.Status {
				t.Errorf("status %d, want %d", got.Status, w.Status)
			}
		})
	}
}

// read reads a file of testdata.
func read(t *testing.T, name string, to any) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.UnmarshalWithOptions(b, to, yaml.Strict()); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

// recordAll runs each case with the reference and writes the golden file.
func recordAll(t *testing.T, cases []Case) {
	t.Helper()
	answers := make([]Answer, len(cases))
	t.Run("record", func(t *testing.T) {
		for i, c := range cases {
			t.Run(c.Run, func(t *testing.T) {
				t.Parallel()
				answers[i] = run(t, nil, c)
				// nslookup of BIND 9.20.32 can lose lines of its input when
				// the host is busy, or abort. The longest answer is whole.
				for range 9 {
					if c.Stdin == "" {
						break
					}
					if a := run(t, nil, c); a.Status < 128 && len(a.Stdout) >= len(answers[i].Stdout) || answers[i].Status >= 128 {
						answers[i] = a
					}
				}
			})
		}
	})
	b, err := yaml.MarshalWithOptions(answers, yaml.UseLiteralStyleIfMultiline(true))
	if err != nil {
		t.Fatal(err)
	}
	// The module writes a text of one line feed as an empty text.
	b = bytes.ReplaceAll(b, []byte("stdout: |\n\n  "), []byte("stdout: \"\\n\"\n  "))
	if err := os.WriteFile(filepath.Join("testdata", "golden.yaml"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// limit bounds the time of a case.
const limit = 40 * time.Second

// run runs the case c with the applet cmd, or with the reference when cmd is
// nil.
func run(t *testing.T, cmd *applet.Command, c Case) Answer {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	s, err := Start(ctx, applet.SystemHost().Sockets, 0)
	if err != nil {
		t.Fatal(err)
	}
	args, err := applet.ShellWords(c.Run)
	if err != nil {
		t.Fatal(err)
	}
	// The longer names come first.
	ports := []string{"PORT", strconv.Itoa(s.Port)}
	var ca []byte
	if strings.Contains(c.Run, "TLSPORT") || strings.Contains(c.Run, "HTTPSPORT") || strings.Contains(c.Run, "HTTPPORT") {
		x, err := s.StartSecure(ctx, applet.SystemHost().Sockets)
		if err != nil {
			t.Fatal(err)
		}
		ca = x.CA
		ports = append([]string{
			"TLSPORT", strconv.Itoa(x.TLS), "HTTPSPORT", strconv.Itoa(x.HTTPS), "HTTPPORT", strconv.Itoa(x.HTTP),
		}, ports...)
	}
	words := strings.NewReplacer(append([]string{"@S", "@127.0.0.1"}, ports...)...)
	for i := range args {
		args[i] = words.Replace(args[i])
	}
	mask := func(s string) string {
		for i := 0; i < len(ports); i += 2 {
			// A number of an answer, such as a key tag, can equal the port. So a
			// port counts only after "#", "-p" or a word that ends in "port".
			s = regexp.MustCompile(`(#|-p |[pP]ort[:=\s]+)`+ports[i+1]+`\b`).ReplaceAllString(s, "${1}"+ports[i])
		}
		return mask(s)
	}
	conf := c.Conf
	if conf == "" {
		conf = "nameserver 127.0.0.1\n"
	}
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: args, Stdin: strings.NewReader(c.Stdin), Stdout: &stdout, Stderr: &stderr,
		Env: applet.Environ{"LC_ALL=C.UTF-8", "TZ=UTC", "PATH=" + os.Getenv("PATH")}, Umask: 0o22, Host: applet.SystemHost(),
	}
	var res applet.Result
	if cmd != nil {
		inv.Applet = cmd.Name
		inv.FS, inv.Dir = memFS(t, conf, ca, c.Files), "/"
		inv.Host.NameServers, inv.Host.Resolver = nil, resolver{}
		res = cmd.Run(ctx, inv)
	} else {
		inv.FS, inv.Dir = vfs.OS(), t.TempDir()
		f := filepath.Join(inv.Dir, "resolv.conf")
		if err := os.WriteFile(f, []byte(conf), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(inv.Dir, "ca.pem"), ca, 0o644); err != nil {
			t.Fatal(err)
		}
		for name, text := range c.Files {
			if err := os.WriteFile(filepath.Join(inv.Dir, name), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		// The reference reads its input from a file.
		in := filepath.Join(inv.Dir, "stdin")
		if err := os.WriteFile(in, []byte(c.Stdin), 0o644); err != nil {
			t.Fatal(err)
		}
		file, err := os.Open(in)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		inv.Stdin = file
		h := filepath.Join(inv.Dir, "hosts")
		if err := os.WriteFile(h, []byte("127.0.0.1 localhost\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		args = append([]string{"unshare", "-rm", "sh", "-c",
			`mount --bind "$0" /etc/resolv.conf && mount --bind "$1" /etc/hosts && shift && exec "$@"`, f, h}, args...)
		inv.Runner = &applet.ProcessRunner{Umask: 0o22}
		if res, err = inv.Runner.Run(ctx, inv, args); err != nil {
			t.Fatal(err)
		}
	}
	if ctx.Err() != nil {
		t.Fatalf("the run did not end in %s: %q", limit, stdout.String()+stderr.String())
	}
	return Answer{Run: c.Run, Input: c.input(), Stdout: mask(stdout.String()), Stderr: mask(stderr.String()), Status: res.Status}
}

// resolver knows localhost alone, so that no case asks a server of the host.
type resolver struct{}

// Lookup returns the address of localhost.
func (resolver) Lookup(_ context.Context, network, host string) ([]string, error) {
	if host != "localhost" {
		return nil, &net.DNSError{Err: "no answer", Name: host, IsNotFound: strings.ContainsAny(host, ":#")}
	}
	if network == "ip6" {
		return []string{"::1"}, nil
	}
	return []string{"127.0.0.1"}, nil
}

// memFS returns a file system in memory with the text conf as
// /etc/resolv.conf, with the authority ca, and with files.
func memFS(t *testing.T, conf string, ca []byte, files map[string]string) vfs.Namespace {
	t.Helper()
	tree := []applettest.File{
		{Path: "etc", Dir: true}, {Path: "etc/resolv.conf", Data: conf}, {Path: "ca.pem", Data: string(ca)},
	}
	for name, text := range files {
		tree = append(tree, applettest.File{Path: name, Data: text})
	}
	m := vfs.NewMem()
	if err := applettest.MakeTree(m, ".", tree, 0o22); err != nil {
		t.Fatal(err)
	}
	return m
}

// masks holds the parts of an output that change from run to run.
var masks = []struct {
	re *regexp.Regexp
	to string
}{
	{regexp.MustCompile(`\bid: \d+`), "id: ID"},
	{regexp.MustCompile(`expected ID \d+, got \d+`), "expected ID ID, got ID"},
	{regexp.MustCompile(`Query time: \d+ (msec|usec)`), "Query time: N $1"},
	{regexp.MustCompile(`in \d+ (ms|us)\b`), "in N $1"},
	{regexp.MustCompile(`WHEN: .*`), "WHEN: TIME"},
	{regexp.MustCompile(`!!timestamp \S+`), "!!timestamp TIME"},
	{regexp.MustCompile(`(COOKIE: |CLIENT: )[0-9a-f]{16}`), "${1}COOKIE"},
	// The first bytes of a packet are its ID.
	{regexp.MustCompile(`(?m)( bytes\n)[0-9a-f]{2} [0-9a-f]{2} (.{51}).{2}`), "${1}ID ID ${2}ID"},
	// The lines of usage of an applet are its own (D53).
	{regexp.MustCompile(`(?s)Usage:\s.*`), "USAGE\n"},
}

// mask masks the parts of s that change from run to run.
func mask(s string) string {
	for _, m := range masks {
		s = m.re.ReplaceAllString(s, m.to)
	}
	return s
}

// diff returns the lines of got and want that differ, with a few lines
// around them.
func diff(got, want string) string {
	g, w := strings.SplitAfter(got, "\n"), strings.SplitAfter(want, "\n")
	i := 0
	for i < len(g) && i < len(w) && g[i] == w[i] {
		i++
	}
	j := 0
	for j < len(g)-i && j < len(w)-i && g[len(g)-1-j] == w[len(w)-1-j] {
		j++
	}
	from := max(0, i-2)
	return "  " + strings.Join(g[from:i], "  ") + "- got:\n  " + strings.Join(g[i:len(g)-j], "  ") +
		"- want:\n  " + strings.Join(w[i:len(w)-j], "  ")
}
