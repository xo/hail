// Command appletgolden records the answers of the reference program of an
// applet to the cases of the applet (D51, W87). For each name it reads
// testdata/applets/NAME.yaml, runs each case under the reference in a
// temporary folder, and writes testdata/applets/golden/NAME.yaml. Run it on
// Linux from the root of the repository:
//
//	go run ./internal/cmd/appletgolden cat head
//
// It refuses a reference whose version is not the pinned release of the
// manifest, from the first line of its --version, unless -any is given.
// appletgolden is not part of hail (rule 13 of AGENTS.md). It runs the
// reference programs, never hail.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

func main() {
	anyVersion := flag.Bool("any", false, "record with a reference of any version")
	flag.Parse()
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: appletgolden [-any] NAME...")
		os.Exit(2)
	}
	for _, name := range flag.Args() {
		if err := record(".", name, *anyVersion); err != nil {
			fmt.Fprintf(os.Stderr, "appletgolden: %s: %v\n", name, err)
			os.Exit(1)
		}
	}
}

// record records the answers to the cases of the applet name.
func record(root, name string, anyVersion bool) error {
	cases, err := applettest.ReadCases(root, name)
	if err != nil {
		return err
	}
	line, err := referenceLine(name)
	if err != nil {
		return err
	}
	want := applet.Known(name).Line
	// The line of tree names its authors after the release, as in
	// "tree v2.3.2 (c) 1996 - 2026 by ...", and the pin holds only the
	// release.
	matches := line == want || strings.HasPrefix(line, want+" ")
	if want != "" && !matches && !anyVersion {
		return fmt.Errorf("the reference says %q, and the manifest pins %q: use -any to record anyway", line, want)
	}
	g := applettest.Goldens{Reference: line}
	for _, c := range cases.Cases {
		a, err := runCase(&c)
		if err != nil {
			return fmt.Errorf("case %q: %w", c.Name, err)
		}
		g.Cases = append(g.Cases, *a)
	}
	buf, err := g.Marshal()
	if err != nil {
		return err
	}
	head := fmt.Sprintf("# The answers of %s to the cases in testdata/applets/%s.yaml,\n# recorded by internal/cmd/appletgolden. Do not edit.\n", line, name)
	p := applettest.GoldenPath(root, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, append([]byte(head), buf...), 0o644)
}

// referenceLine returns the first line that the reference of the applet
// name prints for --version, or -V for ip, on the standard output. egrep writes a
// warning to the standard error first. GNU test reads --version as a
// string, and GNU [ answers it, so the line of test comes from [.
func referenceLine(name string) (string, error) {
	prog := name
	if name == "test" {
		prog = "["
	}
	p, err := exec.LookPath(prog)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	flag := "--version"
	if name == "ip" {
		// ip of iproute2 takes only -V.
		flag = "-V"
	}
	cmd := exec.CommandContext(ctx, p, flag)
	cmd.Env = []string{"LC_ALL=C", "PATH=" + os.Getenv("PATH")}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, _ := cmd.Output()
	if len(out) == 0 {
		// A reference that writes its version to the standard error.
		out = []byte(stderr.String())
	}
	first, _, _ := strings.Cut(string(out), "\n")
	first = strings.TrimSpace(first)
	if name == "test" {
		first = "test" + strings.TrimPrefix(first, "[")
	}
	return first, nil
}

// runCase runs the case c under the reference, in a new temporary folder.
func runCase(c *applettest.Case) (*applettest.Answer, error) {
	tmp, err := os.MkdirTemp("", "appletgolden-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	umask, err := c.UmaskMode()
	if err != nil {
		return nil, err
	}
	work := filepath.Join(tmp, "w")
	if err := os.Mkdir(work, 0o755); err != nil {
		return nil, err
	}
	fsys, base, err := vfs.OS().Resolve(work)
	if err != nil {
		return nil, err
	}
	if err := applettest.MakeTree(fsys, base, c.Files, umask); err != nil {
		return nil, err
	}
	// MakeTree gives each file its mode, and the umask of the process
	// takes bits from it. chmod gives the bits back.
	for _, f := range c.Files {
		if f.Link != "" {
			continue
		}
		mode, err := f.FileMode(umask)
		if err != nil {
			return nil, err
		}
		if err := os.Chmod(filepath.Join(work, f.Path), mode); err != nil {
			return nil, err
		}
	}
	p, err := exec.LookPath(c.Args[0])
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, p)
	cmd.Args = c.Args
	cmd.Dir = work
	// A variable that names a path under the working directory, such
	// as XDG_CONFIG_HOME=/w/cfg, names it in the temporary folder.
	for _, e := range c.Environ() {
		name, v, _ := strings.Cut(e, "=")
		if v == applettest.Dir || strings.HasPrefix(v, applettest.Dir+"/") {
			v = work + strings.TrimPrefix(v, applettest.Dir)
		}
		cmd.Env = append(cmd.Env, name+"="+v)
	}
	cmd.Env = append(cmd.Env, "PATH="+os.Getenv("PATH"))
	cmd.Stdin = strings.NewReader(c.Stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	var term *terminal
	if c.Terminal != nil {
		if term, err = startTerminal(cmd, c.Terminal); err != nil {
			return nil, err
		}
	}
	old := setUmask(int(umask))
	err = cmd.Start()
	setUmask(old)
	if err == nil {
		if term != nil {
			term.started()
		}
		err = cmd.Wait()
	}
	if term != nil {
		out := term.finish()
		switch {
		case c.Terminal.Stdout:
			stdout.Reset()
			stdout.Write(out)
		case c.Terminal.Stderr:
			stderr.Reset()
			stderr.Write(out)
		}
	}
	a := &applettest.Answer{Name: c.Name}
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		if ws, ok := exit.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			a.Signal = int(ws.Signal())
			a.Status = 128 + a.Signal
		} else {
			a.Status = exit.ExitCode()
		}
	case err != nil:
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("the reference did not end in time")
	}
	a.Stdout = strings.ReplaceAll(stdout.String(), work, applettest.Dir)
	a.Stderr = strings.ReplaceAll(stderr.String(), work, applettest.Dir)
	files, err := applettest.ReadTree(fsys, base, len(c.Files) > 0)
	if err != nil {
		return nil, err
	}
	for i := range files {
		files[i].Link = strings.ReplaceAll(files[i].Link, work, applettest.Dir)
	}
	a.Files = files
	return a, nil
}

// terminal is the pseudo-terminal of a case, and the reader of its master.
type terminal struct {
	master, slave *os.File
	// out holds what the reference wrote, when done is closed.
	out  bytes.Buffer
	done chan struct{}
}

// startTerminal opens a pseudo-terminal for the case terminal t, and puts
// the descriptors of t on it in cmd.
func startTerminal(cmd *exec.Cmd, t *applettest.Terminal) (*terminal, error) {
	master, slave, err := openPTY(t)
	if err != nil {
		return nil, fmt.Errorf("opening a pseudo-terminal: %w", err)
	}
	ctty := -1
	if t.Stdin {
		cmd.Stdin = slave
		ctty = 0
	}
	if t.Stdout {
		cmd.Stdout = slave
		if ctty < 0 {
			ctty = 1
		}
	}
	if t.Stderr {
		cmd.Stderr = slave
		if ctty < 0 {
			ctty = 2
		}
	}
	if !t.Ctty {
		ctty = -1
	}
	cmd.SysProcAttr = sessionAttr(ctty)
	if t.Stdin {
		// The character of the end of file, so that a read of the
		// terminal ends. The slave is open, so it waits for a reader.
		if _, err := master.Write([]byte{4}); err != nil {
			master.Close()
			slave.Close()
			return nil, err
		}
	}
	return &terminal{master: master, slave: slave, done: make(chan struct{})}, nil
}

// started closes the slave in the recorder after the reference started, and
// reads the master until every slave is closed.
func (t *terminal) started() {
	t.slave.Close()
	t.slave = nil
	go func() {
		defer close(t.done)
		buf := make([]byte, 4096)
		for {
			n, err := t.master.Read(buf)
			t.out.Write(buf[:n])
			if err != nil {
				return
			}
		}
	}()
}

// finish waits for the reader of the master, and returns what the
// reference wrote to the terminal. A child of the reference that holds the
// slave open gets five seconds.
func (t *terminal) finish() []byte {
	if t.slave != nil {
		// The reference did not start.
		t.slave.Close()
		t.master.Close()
		return nil
	}
	select {
	case <-t.done:
	case <-time.After(5 * time.Second):
		t.master.Close()
		<-t.done
	}
	t.master.Close()
	return t.out.Bytes()
}
