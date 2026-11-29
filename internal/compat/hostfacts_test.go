//go:build unix || windows

package compat

import (
	"bytes"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

// TestReplaceProgramPaths checks that the paths of a program in the folders
// of the recording become the paths of the folders of this host: a list,
// as type -a prints it, becomes the list of this host, and a path alone
// becomes the first folder of this host.
func TestReplaceProgramPaths(t *testing.T) {
	t.Parallel()
	recorded := []string{"/usr/local/bin", "/usr/sbin", "/usr/bin", "/sbin", "/bin"}
	host := func(name string) []string {
		switch name {
		case "ls":
			return []string{"/usr/bin", "/bin"}
		case "env":
			return []string{"/usr/bin"}
		}
		return nil
	}
	tests := []struct {
		name, in, want string
	}{
		{"alone", "ls is /usr/sbin/ls\n", "ls is /usr/bin/ls\n"},
		{"twice on a line", "/usr/sbin/ls is /usr/sbin/ls\n", "/usr/bin/ls is /usr/bin/ls\n"},
		{
			"a list",
			"ls is /usr/sbin/ls\nls is /usr/bin/ls\nls is /sbin/ls\nls is /bin/ls\n",
			"ls is /usr/bin/ls\nls is /bin/ls\n",
		},
		{
			"a list after a path of another folder",
			"/some/ls\n/usr/sbin/ls\n/usr/bin/ls\n/sbin/ls\n/bin/ls\n",
			"/some/ls\n/usr/bin/ls\n/bin/ls\n",
		},
		{
			"two paths alone, one after the other",
			"/usr/sbin/ls\n/usr/sbin/ls\n",
			"/usr/bin/ls\n/usr/bin/ls\n",
		},
		{"after an equals sign", "_=/usr/sbin/env\n", "_=/usr/bin/env\n"},
		{"a longer name", "/usr/sbin/lsblk\n", "/usr/sbin/lsblk\n"},
		{"inside another path", "/opt/usr/sbin/ls\n", "/opt/usr/sbin/ls\n"},
		{"a program that this host lacks", "/usr/sbin/cat\n", "/usr/sbin/cat\n"},
		{"no new line at the end", "[cat]\n/usr/sbin/ls", "[cat]\n/usr/bin/ls"},
	}
	for _, tt := range tests {
		got := string(replaceProgramPaths([]byte(tt.in), recorded, []string{"ls", "env", "cat"}, host))
		if got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// TestFact checks that fact puts the facts in the first group of each match,
// in order, and leaves the output alone when the count of matches is not the
// count of facts, or when a fact is not known.
func TestFact(t *testing.T) {
	t.Parallel()
	known := func(v string) hostFact { return func() (string, bool) { return v, true } }
	unknown := func() (string, bool) { return "", false }
	tests := []struct {
		name string
		sub  substitution
		in   string
		want string
	}{
		{"one fact for each match", fact(`(?m)^UID: (\d+)$`, known("7")), "UID: 1000\nUID: 1000\n", "UID: 7\nUID: 7\n"},
		{"facts in order", fact(`'(.*) '`, known("a"), known("a.b")), "'x '\n'x '\n", "'a '\n'a.b '\n"},
		{"too few matches", fact(`'(.*) '`, known("a"), known("a.b")), "'x '\n", "'x '\n"},
		{"an unknown fact", fact(`(?m)^UID: (\d+)$`, unknown), "UID: 1000\n", "UID: 1000\n"},
	}
	for _, tt := range tests {
		want := GoldenCase{Stdout: Text(tt.in)}
		tt.sub(&want, "")
		if got := string(want.Stdout); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// TestLocalDate checks the date of the case of printf %T, which is
// 2009-02-13 23:31:30 in UTC, in the time zone of the host. Every time zone
// is less than a day from UTC.
func TestLocalDate(t *testing.T) {
	t.Parallel()
	got, ok := localDate(1234567890, "2006-01-02")()
	if !ok {
		t.Skip("the time zone of the host is not known here")
	}
	if got != "2009-02-13" && got != "2009-02-14" {
		t.Errorf("got %q, want 2009-02-13 or 2009-02-14", got)
	}
}

// TestUserIDFacts checks the facts of the user against the process.
func TestUserIDFacts(t *testing.T) {
	t.Parallel()
	uid, ok := userID()
	if !ok {
		t.Skip("the user ID is not known here")
	}
	if _, err := strconv.Atoi(uid); err != nil {
		t.Errorf("user ID %q is not a number", uid)
	}
	if u, ok := currentUser(); ok && (u.name == "" || u.home == "") {
		t.Errorf("the entry of the user has no name or no home: %+v", u)
	}
}

// TestHostFactCasesExist fails when a case that hostFactCases names is no
// longer in its YAML file, as after a copy of new cases that renamed it, or
// when its golden file does not pair it with its answer.
func TestHostFactCasesExist(t *testing.T) {
	t.Parallel()
	for file, cases := range hostFactCases {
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
		for name := range cases {
			i := slices.IndexFunc(set.Cases, func(c Case) bool { return c.Name == name })
			if i < 0 {
				t.Errorf("%s has no case %q, which hostFactCases names", file, name)
				continue
			}
			if i >= len(golden.Cases) || golden.Cases[i].Name != name {
				t.Errorf("the golden file of %s does not pair %q with its answer. Record it again", file, name)
			}
		}
	}
}

// TestHostFactsOnThisHost checks that the golden answers of the cases of
// hostFactCases hold the facts of this host after HostFacts, for the facts
// that the host of the recording and this host both know. On the host of
// the recording, HostFacts changes no answer.
func TestHostFactsOnThisHost(t *testing.T) {
	t.Parallel()
	const file = "compat/well_known_vars.yaml"
	golden, err := ReadGoldenSet(filepath.Join(goldenDir, filepath.FromSlash(file)))
	if err != nil {
		t.Fatal(err)
	}
	uid, ok := userID()
	if !ok {
		t.Skip("the user ID is not known here")
	}
	for _, want := range golden.Cases {
		if want.Name != "Static well-known variables" {
			continue
		}
		HostFacts(file, want.Name, golden.Env["PATH"], &want)
		if !bytes.Contains(want.Stdout, []byte("\nUID: "+uid+"\n")) {
			t.Errorf("got %q, want the user ID %s in it", want.Stdout, uid)
		}
		return
	}
	t.Fatal("no answer to the case Static well-known variables")
}
