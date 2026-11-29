package compat

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestHostLimits checks that HostLimits puts the limits of the process in
// the answers of the cases that hostLimitCases names, and in no other part
// of them, and leaves the answer of another case as it is.
func TestHostLimits(t *testing.T) {
	t.Parallel()
	nproc, ok := hostLimit('u', false)
	if !ok {
		t.Skip("the limits of the host are not known here")
	}
	nofile, ok := hostLimit('n', false)
	if !ok {
		t.Fatal("the soft limit of open files is not known")
	}
	nofileHard, ok := hostLimit('n', true)
	if !ok {
		t.Fatal("the hard limit of open files is not known")
	}
	const file = "compat/builtins/ulimit.yaml"
	if got := string(HostLimits(file, "ulimit -u", []byte("12345\n"))); got != nproc+"\n" {
		t.Errorf("ulimit -u: got %q, want %q", got, nproc+"\n")
	}
	stack, ok := hostLimit('s', false)
	if !ok {
		t.Fatal("the limit of the stack is not known")
	}
	all := "open files                          (-n) 1024\n" +
		"pipe size                (512 bytes, -p) 7\n" +
		"stack size                  (kbytes, -s) 1\n" +
		"max user processes                  (-u) unlimited\n"
	want := "open files                          (-n) " + nofile + "\n" +
		"pipe size                (512 bytes, -p) 7\n" +
		"stack size                  (kbytes, -s) " + stack + "\n" +
		"max user processes                  (-u) " + nproc + "\n"
	if got := string(HostLimits(file, "ulimit -a lists every limit", []byte(all))); got != want {
		t.Errorf("ulimit -a: got %q, want %q", got, want)
	}
	const softHard = "ulimit -S and -H report the soft and hard limits"
	want = nofile + "\n" + nofileHard + "\n" + nofile + "\n"
	if got := string(HostLimits(file, softHard, []byte("1\n2\n3\n"))); got != want {
		t.Errorf("ulimit -Sn and -Hn: got %q, want %q", got, want)
	}
	// A count of values that is not the count of limits leaves them alone.
	if got := string(HostLimits(file, softHard, []byte("1\n2\n"))); got != "1\n2\n" {
		t.Errorf("two values for three limits: got %q, want them as they were", got)
	}
	if got := string(HostLimits(file, "ulimit -p", []byte("12345\n"))); got != "12345\n" {
		t.Errorf("ulimit -p: got %q, want it as it was", got)
	}
}

// TestChildOpenFiles checks that the soft limit of open files that a case
// gets is the limit of a child of the process, which the runtime of Go
// does not raise (D35).
func TestChildOpenFiles(t *testing.T) {
	t.Parallel()
	got, ok := hostLimit('n', false)
	if !ok {
		t.Skip("the limits of the host are not known here")
	}
	out, err := exec.Command("/bin/sh", "-c", "ulimit -Sn").Output()
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.TrimSpace(string(out)); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestHostLimitCasesExist fails when a case that hostLimitCases names is no
// longer in its YAML file, as after a copy of new cases that renamed it, or
// when its golden answer no longer holds a limit that HostLimits changes.
func TestHostLimitCasesExist(t *testing.T) {
	t.Parallel()
	for file, cases := range hostLimitCases {
		set, err := ReadCaseSet(filepath.Join(casesDir, filepath.FromSlash(file)))
		if err != nil {
			t.Error(err)
			continue
		}
		golden, err := ReadGoldenSet(filepath.Join(goldenDir, filepath.FromSlash(file)))
		if err != nil {
			t.Error(err)
			continue
		}
		for name, alone := range cases {
			i := slices.IndexFunc(set.Cases, func(c Case) bool { return c.Name == name })
			if i < 0 {
				t.Errorf("%s has no case %q, which hostLimitCases names", file, name)
				continue
			}
			if i >= len(golden.Cases) || golden.Cases[i].Name != name {
				t.Errorf("the golden file of %s does not pair %q with its answer. Record it again", file, name)
				continue
			}
			stdout := golden.Cases[i].Stdout
			holds := limitLine.Match(stdout)
			if len(alone) > 0 {
				holds = len(aloneLine.FindAllIndex(stdout, -1)) == len(alone)
			}
			if !holds {
				t.Errorf("the golden answer of %s: %q does not hold the limits that hostLimitCases names: %q", file, name, stdout)
			}
		}
	}
}
