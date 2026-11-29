// Package compat reads the YAML cases of brush and the golden files that hold
// the answers of bash to them (D25). The recorder of golden files,
// internal/cmd/golden, and the harness of W5 both use it. It is not part of
// hail.
//
// Shell.Run runs one case as the harness of brush runs it: on pipes, or on a
// pseudo-terminal for a case that sets pty (W26). Each case runs in a session
// of its own, and Run kills what the case leaves running in it. Compare
// compares an answer with a golden answer, and compares the parts that hold
// the time of the recording by their form (ClockParts). LoadSuite puts the
// facts of the host in the golden answers, such as the limits of resources
// and the paths of programs, in place of those of the host of the
// recording (HostFacts).
package compat

// This file ports the types of src/testcase.rs of brush-test-harness, at the
// release that docs/PORT.md pins.

import (
	"fmt"
	"os"

	"github.com/goccy/go-yaml"
)

// CaseSet is one YAML file of cases.
type CaseSet struct {
	// Name is the name of the set.
	Name string `yaml:"name"`
	// Cases are the cases of the set, in the order of the file.
	Cases []Case `yaml:"cases"`
	// CommonTestFiles are files that every case of the set gets.
	CommonTestFiles []TestFile `yaml:"common_test_files"`
	// IncompatibleConfigs names the oracles that no case of the set runs
	// under, such as "bash" or "sh".
	IncompatibleConfigs []string `yaml:"incompatible_configs"`
	// IncompatiblePlatforms names the platforms that no case of the set runs
	// on, such as "linux" or "wasi".
	IncompatiblePlatforms []string `yaml:"incompatible_platforms"`
}

// Case is one case: a script, how to start the shell, and what to compare.
type Case struct {
	// Name is the name of the case.
	Name string `yaml:"name"`
	// Invocation says how the harness starts the shell. Empty means that it
	// runs the shell with the arguments of the case.
	Invocation string `yaml:"invocation"`
	// Args are the arguments of the shell, after the default ones.
	Args []string `yaml:"args"`
	// AdditionalTestArgs are arguments for brush only, when it is the shell
	// under test. They name flags of brush, so no shell of hail gets them.
	AdditionalTestArgs []string `yaml:"additional_test_args"`
	// RemovedDefaultArgs are default arguments that the case does not want.
	RemovedDefaultArgs []string `yaml:"removed_default_args"`
	// Env holds variables to set, after the harness clears the environment.
	Env map[string]string `yaml:"env"`
	// HomeDir is the value of HOME. A relative path is relative to the
	// directory of the case.
	HomeDir string `yaml:"home_dir"`
	// Skip is true for a case that never runs.
	Skip bool `yaml:"skip"`
	// Pty is true for a case that needs a pseudo-terminal.
	Pty bool `yaml:"pty"`
	// Stdin is the standard input of the shell. Nil means no input.
	Stdin *string `yaml:"stdin"`
	// IgnoreExitStatus, IgnoreStderr and IgnoreStdout drop a part from the
	// comparison.
	IgnoreExitStatus bool `yaml:"ignore_exit_status"`
	IgnoreStderr     bool `yaml:"ignore_stderr"`
	IgnoreStdout     bool `yaml:"ignore_stdout"`
	// IgnoreWhitespace compares output with each run of white space as one
	// space.
	IgnoreWhitespace bool `yaml:"ignore_whitespace"`
	// TestFiles are files to make in the directory of the case first.
	TestFiles []TestFile `yaml:"test_files"`
	// KnownFailure is true for a case that brush fails.
	KnownFailure bool `yaml:"known_failure"`
	// KnownFailurePlatforms names the platforms on which brush fails it.
	KnownFailurePlatforms []string `yaml:"known_failure_platforms"`
	// IncompatibleConfigs names the oracles that the case does not run
	// under.
	IncompatibleConfigs []string `yaml:"incompatible_configs"`
	// IncompatibleOS names the IDs of /etc/os-release on which the case does
	// not run.
	IncompatibleOS []string `yaml:"incompatible_os"`
	// IncompatiblePlatforms names the platforms that the case does not run
	// on.
	IncompatiblePlatforms []string `yaml:"incompatible_platforms"`
	// MinOracleVersion and MaxOracleVersion limit the releases of bash that
	// the case runs under.
	MinOracleVersion string `yaml:"min_oracle_version"`
	MaxOracleVersion string `yaml:"max_oracle_version"`
	// TimeoutInSeconds is how long the case can run. Zero means
	// DefaultTimeoutInSeconds.
	TimeoutInSeconds int `yaml:"timeout_in_seconds"`
	// ExpectedStdout, ExpectedStderr and ExpectedExitCode give the answer of
	// a case that runs with no oracle.
	ExpectedStdout   *string `yaml:"expected_stdout"`
	ExpectedStderr   *string `yaml:"expected_stderr"`
	ExpectedExitCode *int    `yaml:"expected_exit_code"`
}

// TestFile is a file that a case makes before it runs.
type TestFile struct {
	// Path is the path of the file, relative to the directory of the case.
	Path string `yaml:"path"`
	// Contents is the text of the file.
	Contents string `yaml:"contents"`
	// SourcePath, when set, names a file, relative to the YAML file, whose
	// text the file gets.
	SourcePath string `yaml:"source_path"`
	// Executable is true for a file that gets the executable bits.
	Executable bool `yaml:"executable"`
}

// DefaultTimeoutInSeconds is how long a case runs when it sets no timeout,
// as in brush-test-harness.
const DefaultTimeoutInSeconds = 15

// DefaultArgs are the arguments that the harness of brush gives bash, before
// the arguments of a case.
var DefaultArgs = []string{"--norc", "--noprofile"}

// ReadCaseSet reads one YAML file of cases.
func ReadCaseSet(path string) (*CaseSet, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	set := new(CaseSet)
	if err := yaml.Unmarshal(body, set); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	return set, nil
}
