package compat

import (
	"path/filepath"
	"slices"
	"testing"
)

// TestHostLimits checks that HostLimits puts the limits of the process in
// the answers of the cases that hostLimitCases names, and in no other part
// of them, and leaves the answer of another case as it is.
func TestHostLimits(t *testing.T) {
	t.Parallel()
	nproc, ok := hostLimit('u')
	if !ok {
		t.Skip("the limits of the host are not known here")
	}
	sigpending, _ := hostLimit('i')
	const file = "compat/builtins/ulimit.yaml"
	if got := string(HostLimits(file, "ulimit -u", []byte("12345\n"))); got != nproc+"\n" {
		t.Errorf("ulimit -u: got %q, want %q", got, nproc+"\n")
	}
	all := "pending signals                     (-i) 12345\n" +
		"open files                          (-n) 1024\n" +
		"max user processes                  (-u) unlimited\n"
	want := "pending signals                     (-i) " + sigpending + "\n" +
		"open files                          (-n) 1024\n" +
		"max user processes                  (-u) " + nproc + "\n"
	if got := string(HostLimits(file, "ulimit -a lists every limit", []byte(all))); got != want {
		t.Errorf("ulimit -a: got %q, want %q", got, want)
	}
	if got := string(HostLimits(file, "ulimit -n", []byte("12345\n"))); got != "12345\n" {
		t.Errorf("ulimit -n: got %q, want it as it was", got)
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
			if alone != 0 {
				holds = aloneLine.Match(stdout)
			}
			if !holds {
				t.Errorf("the golden answer of %s: %q holds no limit for HostLimits: %q", file, name, stdout)
			}
		}
	}
}
