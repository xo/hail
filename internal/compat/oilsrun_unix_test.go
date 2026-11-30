//go:build unix

package compat

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestOilsSuiteRun runs a small copy of Oils, written for this test, with
// /bin/sh as the bash, and a wrapper of /bin/sh that sets one variable as
// the shell under test. It checks the verdict of each case, and that the
// paths of the runs count as the same.
func TestOilsSuiteRun(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "spec", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	spec := `## compare_shells: bash
## legacy_tmp_dir: yes

#### same
echo hi

#### paths
echo "$SH" "$TMP" "$PWD" ${#PWD} "$REPO_ROOT"
test -d _tmp && echo legacy

#### status
exit 3

#### differs
echo ${MARK-none}

#### unstable
echo $$

#### helper
helper one

#### slow
case ${MARK-} in yes) sleep 30 ;; esac
`
	shell := filepath.Join(root, "shell")
	files := map[string]string{
		filepath.Join(root, OilsStamp):                   OilsCommit + "\n",
		filepath.Join(root, "spec", "example.test.sh"):   spec,
		filepath.Join(root, "spec", "ysh-other.test.sh"): "#### never\necho\n",
		filepath.Join(root, "spec", "bin", "helper"):     "#!/bin/sh\necho helped \"$@\"\n",
		shell: "#!/bin/sh\nMARK=yes exec /bin/sh \"$@\"\n",
	}
	for path, body := range files {
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	loaded, err := LoadOilsFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded) != 2 || loaded[0].Excluded != "" || loaded[1].Excluded == "" {
		t.Fatalf("LoadOilsFiles() = %+v, want example to run and ysh-other to be left out", loaded)
	}
	suite := OilsSuite{Root: root, Bash: "/bin/sh", Timeout: time.Second, Jobs: 2}
	results, err := suite.Run(shell, loaded)
	if err != nil {
		t.Fatal(err)
	}
	if results[1] != nil {
		t.Errorf("the excluded file has results %v", results[1])
	}
	want := map[string]OilsVerdict{
		"same":     OilsSame,
		"paths":    OilsSame,
		"status":   OilsSame,
		"differs":  OilsDiffers,
		"unstable": OilsUnstable,
		"helper":   OilsSame,
		"slow":     OilsTimedOut,
	}
	for i, c := range loaded[0].Cases {
		r := results[0][i]
		if v, why := r.Verdict(true); v != want[c.Name] {
			t.Errorf("%s: Verdict() = %v, %q, want %v", c.Name, v, why, want[c.Name])
		}
		switch c.Name {
		case "status":
			if r.Got.Status != 3 {
				t.Errorf("status: the status is %d, want 3", r.Got.Status)
			}
		case "paths":
			want := "$RUN/bin/bash $RUN/0-1/tmp $RUN/0-1/tmp "
			if got := string(r.Got.Stdout); len(got) < len(want) || got[:len(want)] != want {
				t.Errorf("paths: the output is %q, want it to start with %q", got, want)
			}
		case "helper":
			if got := string(r.Got.Stdout); got != "helped one\n" {
				t.Errorf("helper: the output is %q", got)
			}
		}
	}
}
