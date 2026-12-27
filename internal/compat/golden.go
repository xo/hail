package compat

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/goccy/go-yaml"
)

// PinnedBash is the value of $BASH_VERSION of the release of bash that
// docs/PORT.md pins. Every golden file names the release that wrote it, and
// TestGoldenFilesNameThePinnedBash fails when one names another (D25).
const PinnedBash = "5.3.20(1)-release"

// GoldenHeader is the first line of every golden file.
const GoldenHeader = "# Written by internal/cmd/golden from the answers of bash. Do not edit.\n"

// GoldenSet holds the answers of bash to the cases of one YAML file, in the
// order of the file.
type GoldenSet struct {
	// Bash is the value of $BASH_VERSION of the bash that answered.
	Bash string `yaml:"bash"`
	// Env is the environment that every case started with, before the
	// variables of the case.
	Env map[string]string `yaml:"env"`
	// Cases are the answers, one for each case of the YAML file.
	Cases []GoldenCase `yaml:"cases"`
}

// GoldenCase is the answer of bash to one case.
type GoldenCase struct {
	// Name is the name of the case, to find it again.
	Name string `yaml:"name"`
	// Skipped says why the case was not run. When it is set, no other field
	// is.
	Skipped string `yaml:"skipped,omitempty"`
	// ExitCode is the exit status of bash. It is -1 when a signal ended bash.
	ExitCode int `yaml:"exit_code"`
	// Signal names the signal that ended bash, if one did.
	Signal string `yaml:"signal,omitempty"`
	// TimedOut is true when bash ran past the time limit of the case, or
	// when a job that the case started held the output of bash open past
	// it. The output up to then is recorded.
	TimedOut bool `yaml:"timed_out,omitempty"`
	// Stdout and Stderr are the output of bash.
	Stdout Text `yaml:"stdout"`
	Stderr Text `yaml:"stderr"`
	// Files are the files in the directory of the case after it ran, in
	// order of their paths.
	Files []GoldenFile `yaml:"files,omitempty"`
	// Ignored names the parts that the case tells the harness to ignore,
	// such as "stderr". The recorder leaves them empty, so that an answer
	// that changes from run to run does not change the file.
	Ignored []string `yaml:"ignored,omitempty"`
	// Unstable names the parts of the answer that differed between two runs,
	// such as "stdout". A harness does not compare them.
	Unstable []string `yaml:"unstable,omitempty"`
	// Clock names the parts of the answer that hold the date or the time of
	// the recording, such as "stdout". A harness compares them by form, with
	// the names and the numbers that depend on the clock left out
	// (ClockParts).
	Clock []string `yaml:"clock,omitempty"`
}

// GoldenFile is one file that a case left in its directory.
type GoldenFile struct {
	// Path is the path, relative to the directory of the case, with "/".
	// It is a Text, because a file name can hold any byte but "/".
	Path Text `yaml:"path"`
	// Type is "file", "dir" or "symlink".
	Type string `yaml:"type"`
	// Executable is true for a file with an executable bit.
	Executable bool `yaml:"executable,omitempty"`
	// Contents is the text of a file.
	Contents Text `yaml:"contents,omitempty"`
	// Target is not recorded for a symbolic link. The harness of brush
	// compares only that the link is there, and a target often holds the
	// path of the temporary directory of the case.
	Target Text `yaml:"target,omitempty"`
}

// binaryTag starts the string of a Text that is not valid UTF-8.
const binaryTag = "!binary:"

// Text is output that can hold any bytes. It is written as a double-quoted
// string with escapes. Text that is not valid UTF-8, or that starts with
// binaryTag, is written as base64 after the prefix binaryTag.
//
// A double-quoted string keeps every byte. The block styles of YAML do not:
// the encoder dropped a tab and a final empty line when it chose them.
type Text []byte

// MarshalYAML writes the text.
func (t Text) MarshalYAML() ([]byte, error) {
	s := string(t)
	// Text that starts with the tag is written as base64 too, so that it
	// reads back as it was.
	if !utf8.Valid(t) || strings.HasPrefix(s, binaryTag) {
		s = binaryTag + base64.StdEncoding.EncodeToString(t)
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return nil, fmt.Errorf("encoding text: %w", err)
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// UnmarshalYAML reads the text. It takes the decoded string from the
// decoder, so that the escapes of a double-quoted string are read once.
func (t *Text) UnmarshalYAML(decode func(any) error) error {
	var s string
	if err := decode(&s); err != nil {
		return err
	}
	if rest, ok := strings.CutPrefix(s, binaryTag); ok {
		dec, err := base64.StdEncoding.DecodeString(rest)
		if err != nil {
			return fmt.Errorf("decoding binary text: %w", err)
		}
		*t = dec
		return nil
	}
	*t = []byte(s)
	return nil
}

// WriteGoldenSet writes set to path.
func WriteGoldenSet(path string, set *GoldenSet) error {
	body, err := yaml.Marshal(set)
	if err != nil {
		return fmt.Errorf("encoding %s: %w", path, err)
	}
	if err := os.WriteFile(path, append([]byte(GoldenHeader), body...), 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// ReadGoldenSet reads the golden file at path.
func ReadGoldenSet(path string) (*GoldenSet, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	set := new(GoldenSet)
	if err := yaml.Unmarshal(body, set); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	return set, nil
}
