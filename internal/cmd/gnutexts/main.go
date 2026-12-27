// Command gnutexts writes the texts of the help of GNU bash 5.3 into two Go
// files, for the builds of hail with the tag gnubash (D38). It asks a built
// bash for the texts: the output of bash --help, of help '*', and of help
// with no argument.
//
// The texts are under the GNU General Public License, version 3 or later.
// git does not keep the two files, and the builds without the tag do not
// hold the texts. Usage, from the root of the repository:
//
//	go run ./internal/cmd/gnutexts --bash /var/tmp/hail-bash/bash-5.3.20/install/bin/bash
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// nameMark is the name that bash runs under for --help. It stands for the
// name of the shell in the texts, and hail puts its own name there.
const nameMark = "BASHNAME"

func main() {
	bash := flag.String("bash", "/var/tmp/hail-bash/bash-5.3.20/install/bin/bash", "the bash 5.3 that gives the texts")
	dir := flag.String("dir", ".", "the root of the repository of hail")
	flag.Parse()
	if err := run(*bash, *dir); err != nil {
		fmt.Fprintln(os.Stderr, "gnutexts:", err)
		os.Exit(1)
	}
}

// run reads the texts from bash and writes the two files under dir.
func run(bash, dir string) error {
	version, err := output(bash, "", "--version")
	if err != nil {
		return err
	}
	if !strings.HasPrefix(version, "GNU bash, version 5.3.") {
		return fmt.Errorf("%s is not bash 5.3: %q", bash, firstLine(version))
	}
	usage, err := output(bash, nameMark, "--help")
	if err != nil {
		return err
	}
	core, footer, err := splitUsage(usage)
	if err != nil {
		return err
	}
	names, err := output(bash, "", "-c", "compgen -A helptopic")
	if err != nil {
		return err
	}
	all, err := output(bash, "", "-c", "help '*'")
	if err != nil {
		return err
	}
	topics, err := parseTopics(all, strings.Split(strings.TrimSuffix(names, "\n"), "\n"))
	if err != nil {
		return err
	}
	list, err := output(bash, "", "-c", "help")
	if err != nil {
		return err
	}
	header, err := listHeader(list)
	if err != nil {
		return err
	}
	one, err := output(bash, "", "-c", "help 'r*'")
	if err != nil {
		return err
	}
	two, err := output(bash, "", "-c", "help 'r*' 's*'")
	if err != nil {
		return err
	}
	manual, err := output(bash, "", "-c", "help -m :")
	if err != nil {
		return err
	}
	copyright, license, err := implementation(manual)
	if err != nil {
		return err
	}
	matching := [2]string{keywordLead(one), keywordLead(two)}
	if err := write(filepath.Join(dir, "app", "gnu_texts.go"), "app", mainFile(core, footer)); err != nil {
		return err
	}
	return write(filepath.Join(dir, "interp", "gnu_texts.go"), "interp", interpFile(topics, header, matching, copyright, license))
}

// output runs bash with args in an empty environment and the C locale,
// under the name argv0 when it is not empty, and returns its standard
// output.
func output(bash, argv0 string, args ...string) (string, error) {
	cmd := exec.Command(bash, args...)
	if argv0 != "" {
		cmd.Args[0] = argv0
	}
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin"}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %q: %w: %s", bash, args, err, stderr.String())
	}
	return string(out), nil
}

// firstLine returns the text up to its first newline.
func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// splitUsage splits the output of bash --help into the usage, which bash
// also prints after an option that it does not take, and the lines that
// --help adds after it. It drops the line of the version.
func splitUsage(usage string) (string, string, error) {
	_, rest, ok := strings.Cut(usage, "\n")
	if !ok || !strings.HasPrefix(rest, "Usage:") {
		return "", "", errors.New("bash --help does not start with the version and Usage:")
	}
	i := strings.Index(rest, "\nType `")
	if i < 0 {
		return "", "", errors.New("bash --help has no line Type `")
	}
	return rest[:i+1], rest[i+1:], nil
}

// topic is the help of one builtin or keyword of bash.
type topic struct {
	name, synopsis string
	doc            []string
}

// parseTopics reads the output of help '*', which holds every topic in the
// order of the table of bash: a line "name: synopsis", then the lines of
// the long text, each indented by four spaces. names are the names of the
// topics, which tell where a name ends.
func parseTopics(all string, names []string) ([]topic, error) {
	lines := strings.Split(strings.TrimSuffix(all, "\n"), "\n")
	if len(lines) < 2 || !strings.HasPrefix(lines[0], "Shell commands matching keyword") || lines[1] != "" {
		return nil, errors.New("help '*' does not start with its heading")
	}
	// The longest name wins, so that "for ((" is not read as "for".
	slices.SortFunc(names, func(a, b string) int { return len(b) - len(a) })
	var topics []topic
	for _, line := range lines[2:] {
		if line == "" && len(topics) > 0 && len(topics[len(topics)-1].doc) > 0 {
			// A line of the long text that ends in a newline of its own,
			// as the last line of help variables does.
			t := &topics[len(topics)-1]
			t.doc[len(t.doc)-1] += "\n"
			continue
		}
		if rest, ok := strings.CutPrefix(line, "    "); ok {
			if len(topics) == 0 {
				return nil, fmt.Errorf("help '*': text before the first topic: %q", line)
			}
			t := &topics[len(topics)-1]
			t.doc = append(t.doc, rest)
			continue
		}
		found := false
		for _, name := range names {
			if synopsis, ok := strings.CutPrefix(line, name+": "); ok {
				topics = append(topics, topic{name: name, synopsis: synopsis})
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("help '*': no topic for the line %q", line)
		}
	}
	if len(topics) != len(names) {
		return nil, fmt.Errorf("help '*' gives %d topics, and compgen -A helptopic %d", len(topics), len(names))
	}
	return topics, nil
}

// listHeader returns the lines that help with no argument prints between
// the line of the version and the list of the topics.
func listHeader(list string) (string, error) {
	_, rest, _ := strings.Cut(list, "\n")
	const end = "disabled.\n\n"
	i := strings.Index(rest, end)
	if i < 0 {
		return "", errors.New("help has no line about the disabled commands")
	}
	return rest[:i+len(end)], nil
}

// keywordLead returns the text that help prints before the patterns, when
// they are patterns of a glob.
func keywordLead(s string) string {
	lead, _, _ := strings.Cut(s, "`")
	return lead + "`"
}

// implementation returns the lines of the copyright and of the license
// from the section IMPLEMENTATION of help -m.
func implementation(manual string) (string, string, error) {
	_, rest, ok := strings.Cut(manual, "IMPLEMENTATION\n")
	if !ok {
		return "", "", errors.New("help -m has no section IMPLEMENTATION")
	}
	lines := strings.Split(rest, "\n")
	if len(lines) < 3 {
		return "", "", errors.New("help -m: the section IMPLEMENTATION is short")
	}
	license := strings.TrimSpace(lines[2])
	if len(lines) > 3 && lines[3] == "" {
		// The license of bash ends in a newline of its own.
		license += "\n"
	}
	return strings.TrimSpace(lines[1]), license, nil
}

// mainFile returns the body of the file of package main.
func mainFile(core, footer string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "func init() {\n\tgnuUsage = &gnuUsageText{\n\t\tusage: %s,\n\t\tfooter: %s,\n\t}\n}\n",
		strconv.Quote(core), strconv.Quote(footer))
	return b.String()
}

// interpFile returns the body of the file of package interp.
func interpFile(topics []topic, header string, matching [2]string, copyright, license string) string {
	var b strings.Builder
	b.WriteString("func init() {\n\tgnuHelp = &gnuHelpSet{\n")
	fmt.Fprintf(&b, "\t\theader: %s,\n", strconv.Quote(header))
	fmt.Fprintf(&b, "\t\tmatching: [2]string{%s, %s},\n", strconv.Quote(matching[0]), strconv.Quote(matching[1]))
	fmt.Fprintf(&b, "\t\tcopyright: %s,\n\t\tlicense: %s,\n", strconv.Quote(copyright), strconv.Quote(license))
	b.WriteString("\t\ttopics: []gnuTopic{\n")
	for _, t := range topics {
		fmt.Fprintf(&b, "\t\t\t{name: %s, synopsis: %s, doc: []string{\n", strconv.Quote(t.name), strconv.Quote(t.synopsis))
		for _, line := range t.doc {
			fmt.Fprintf(&b, "\t\t\t\t%s,\n", strconv.Quote(line))
		}
		b.WriteString("\t\t\t}},\n")
	}
	b.WriteString("\t\t},\n\t}\n}\n")
	return b.String()
}

// write writes a generated file of package pkg with body to path.
func write(path, pkg, body string) error {
	src := "// Code generated by internal/cmd/gnutexts from GNU bash 5.3. DO NOT EDIT.\n" +
		"//\n" +
		"// The texts in this file come from GNU bash, and are under the GNU General\n" +
		"// Public License, version 3 or later. git does not keep this file (D38).\n\n" +
		"//go:build gnubash\n\n" +
		"package " + pkg + "\n\n" +
		"// gnuTextsGenerated tells the build that this file is there.\n" +
		"const gnuTextsGenerated = true\n\n" + body
	out, err := format.Source([]byte(src))
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return os.WriteFile(path, out, 0o644)
}
