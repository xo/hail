//go:build linux && !tinygo

package lsblk

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
	"golang.org/x/sys/unix"
)

var record = flag.Bool("record", false, "write testdata/filterNNN.out with the answers of lsblk of util-linux")

// needReference skips the test when the program lsblk on PATH is not the
// reference.
func needReference(t *testing.T) {
	t.Helper()
	if b, err := exec.Command("lsblk", "--version").Output(); err != nil || strings.TrimSpace(string(b)) != "lsblk from util-linux 2.42.4" {
		t.Skip("the program lsblk on PATH is not lsblk of util-linux 2.42.4")
	}
}

// writeTree writes the files of testdata/sysroot.yaml to a folder, and
// returns the folder.
func writeTree(t *testing.T) string {
	t.Helper()
	buf, err := os.ReadFile(filepath.Join("testdata", "sysroot.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var files []applettest.File
	if err := yaml.Unmarshal(buf, &files); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, f := range files {
		p := filepath.Join(dir, f.Path)
		switch {
		case f.Dir:
			err = os.Mkdir(p, 0o755)
		case f.Link != "":
			err = os.Symlink(f.Link, p)
		default:
			err = os.WriteFile(p, []byte(f.Data), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// runReference returns the answer of the reference to args with the variables
// env, in the form of the files caseNNN.out. With TERM in env, the output of
// the reference is a terminal.
func runReference(t *testing.T, dir string, env, args []string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "lsblk", append([]string{"--sysroot", dir}, args...)...)
	cmd.Env, cmd.Stdout, cmd.Stderr = env, &stdout, &stderr
	wait := func() {}
	if applet.Environ(env).Get("TERM") != "" {
		master, slave := openPty(t)
		cmd.Stdout = slave
		done := make(chan struct{})
		go func() {
			defer close(done)
			// The read ends with an error when the slave is closed.
			_, _ = io.Copy(&stdout, master)
		}()
		wait = func() {
			slave.Close()
			<-done
			master.Close()
		}
	}
	err := cmd.Run()
	wait()
	if ctx.Err() != nil || cmd.ProcessState == nil {
		t.Fatalf("%q: %v", args, err)
	}
	out := strings.ReplaceAll(stdout.String(), "\r\n", "\n")
	return fmt.Sprintf("%s--- status %d\n%s", out, cmd.ProcessState.ExitCode(), stderr.String())
}

// openPty opens a new pseudo-terminal with 200 columns, and returns its master
// and its slave.
func openPty(t *testing.T) (master, slave *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	fd := int(master.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Row: 24, Col: 200}); err != nil {
		t.Fatal(err)
	}
	slave, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	return master, slave
}

// TestRecordFilters writes the answers of the reference to the lines of
// testdata/filters.txt, with the flag -record.
func TestRecordFilters(t *testing.T) {
	if !*record {
		t.Skip("the flag -record is not there")
	}
	needReference(t)
	dir := writeTree(t)
	for i, line := range readLines(t, "filters.txt") {
		name := filepath.Join("testdata", fmt.Sprintf("filter%03d.out", i+1))
		env, args := splitCase(line)
		if err := os.WriteFile(name, []byte(runReference(t, dir, append([]string{"LC_ALL=C"}, env...), args)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// randomFilter returns a filter with columns of the system of the tests and
// with values that they have.
func randomFilter(r *rand.Rand, depth int) string {
	pick := func(list ...string) string { return list[r.IntN(len(list))] }
	op := func() string { return pick("==", "!=", "<", "<=", ">", ">=") }
	if depth > 0 {
		switch r.IntN(4) {
		case 0:
			return "!(" + randomFilter(r, depth-1) + ")"
		case 1:
			return randomFilter(r, depth-1) + pick(" && ", " || ") + randomFilter(r, depth-1)
		}
	}
	switch r.IntN(8) {
	case 0:
		// Any column, but those that read the nodes in /dev of the host.
		for {
			c := columns[r.IntN(len(columns))].name
			if c != "MODE" && c != "OWNER" && c != "GROUP" {
				return pick("", "!") + c + pick("", "", ` == ""`, " != 0", " =~ '[0-9]'", " == true")
			}
		}
	case 1:
		return pick("SIZE", "DISC-MAX", "DISC-GRAN", "WSAME", "ZONE-SZ") + op() + pick("0", "1G", "512M", "1.5", "238G", "1073741824", "200GiB", `"1073741824"`)
	case 2:
		return pick("MAJ", "MIN", "PARTN", "START", "RQ-SIZE", "MQ", "LOG_SEC", "DISK-SEQ", "ALIGNMENT") + op() + pick("0", "1", "2", "8", "256", "2048", "7.5", "true", `"8"`)
	case 3:
		return pick("RO", "RM", "ROTA", "HOTPLUG", "RAND", "DAX") + pick("", " == 1", " == true", " != false", ` =~ "t"`, "<1")
	case 4:
		return pick("NAME", "KNAME", "PKNAME", "PATH", "TYPE", "FSTYPE", "LABEL") + pick(" =~ ", " !~ ") + pick(`"^sd"`, `"[0-9]$"`, `"a|e"`, `"^$"`, `"dm-0"`, `"(.)\1"`)
	case 5:
		return pick("PKNAME", "KNAME", "NAME") + pick("==", "!=", "<") + pick(`"sda"`, `"sdc1"`, `"sdd1"`, `"dm-0"`, `"/dev/sda"`, "KNAME", "PKNAME")
	case 6:
		return pick("MOUNTPOINT", "MOUNTPOINTS", "FSROOTS", "MAJ:MIN", "MODEL", "FSVER", "HCTL") + pick("", ` =~ " "`, ` == "/"`, ` < "/hail-test/c"`, ` >= "8:1"`, " =~ 'SDA|0'")
	}
	return "TYPE" + pick("==", "!=") + pick(`"part"`, `"disk"`, `"lvm"`, `'raid1'`)
}

// TestReferenceFilters compares random runs with filters and counters with the
// reference.
func TestReferenceFilters(t *testing.T) {
	needReference(t)
	dir := writeTree(t)
	r := rand.New(rand.NewPCG(309, 1))
	pick := func(list ...string) string { return list[r.IntN(len(list))] }
	n := 400
	if testing.Short() {
		n = 50
	}
	seen := make(map[string]int)
	for range n {
		var args []string
		if r.IntN(4) > 0 {
			args = append(args, "-Q", randomFilter(r, 2))
		}
		env := []string{"LC_ALL=C.UTF-8"}
		args = append(args, pick("-n", "-l", "-r", "-P", "-J", "-b", "-i", "-p", "-d", "-y", "-a"), "-o")
		if r.IntN(3) == 0 {
			// The reference fits the other columns to the terminal.
			env = append(env, "TERM=xterm")
			args = append(args, pick("NAME", "NAME,LABEL", "NAME,TYPE,MOUNTPOINTS", "KNAME,PKNAME,NAME"), "--highlight", randomFilter(r, 1))
		} else {
			args = append(args, pick("NAME", "NAME,PKNAME,SIZE", "SIZE,MAJ:MIN", "NAME,TYPE,MOUNTPOINTS", "NAME,LABEL", "fsuse_pct,NAME"))
		}
		for range r.IntN(4) {
			if r.IntN(2) == 0 {
				args = append(args, "--ct-filter", randomFilter(r, 1))
			}
			args = append(args, "--ct", pick("a", "b c", "S:SIZE", "S:SIZE:sum", "m:SIZE:max", "m:START:min", "x:FSVER:sum", "r:RO:sum", "p:PARTN:sum", "n:NAME:max", "d:MAJ:max", "c:LABEL:count"))
		}
		want := runReference(t, dir, env, args)
		var stdout, stderr bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"lsblk", "--sysroot", dir}, args...), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
			FS: vfs.OS(), Dir: "/", Env: env,
		}
		if len(env) > 1 {
			inv.FS = applettest.System(inv.FS)
			inv.Host.Terms = applettest.NewTerms(applet.WinSize{Rows: 24, Cols: 200}, &stdout)
		}
		st := Lsblk.Run(t.Context(), inv).Status
		got := fmt.Sprintf("%s--- status %d\n%s", stdout.String(), st, stderr.String())
		_, end, _ := strings.Cut(want, "--- ")
		seen[strings.TrimSpace(end)]++
		// The reference gives the last error of any call as the reason.
		const failed = "lsblk: failed to apply filter: "
		if strings.HasPrefix(stderr.String(), failed) && strings.Contains(want, failed) {
			continue
		}
		if got != want {
			t.Fatalf("lsblk %q:\ngot:\n%s\nwant:\n%s", args, got, want)
		}
	}
	t.Logf("the answers of the reference: %v", seen)
}
