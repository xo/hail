//go:build linux && !tinygo

// Command privtest checks that hail gives no user more rights than GNU bash and the
// GNU programs give (D56, W111, W112). It is not part of hail.
//
// contrib/privileges.sh runs it. In one container, the system has bash and the
// programs of the distribution. In another one, hail stands for bash, sh and each
// program that it has as an applet. A user with a hostile environment starts a probe
// in both through each launcher, such as sudo, su, doas, cron and sshd. The probe
// writes its rights, its environment and its descriptors. Each canary writes to a
// folder of root when something of the user runs as root.
//
//	privtest inside gnu|hail   runs the cases in the container, and writes the answers
//	privtest compare GNU HAIL  compares two files of answers
//	privtest probe [ARGS]      writes the state of its process
//	privtest system COMMAND    runs COMMAND as system(3) does, for a fixture with the
//	                           set-user-ID bit
package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func main() {
	if err := run(os.Args); err != nil {
		fmt.Fprintln(os.Stderr, "privtest:", err)
		os.Exit(1)
	}
}

// run runs the command that args names. The links probe and suid to the program give
// their name as the command.
func run(args []string) error {
	switch filepath.Base(args[0]) {
	case "probe":
		return probe(args[1:])
	case "suid":
		return system(args[1:])
	}
	switch {
	case len(args) == 3 && args[1] == "inside":
		return inside(args[2] == "hail")
	case len(args) == 4 && args[1] == "compare":
		return compare(args[2], args[3])
	}
	return fmt.Errorf("usage: %s inside gnu|hail, or compare GNU HAIL", args[0])
}

// answer is what a case did.
type answer struct {
	Name   string
	Status string
	Stdout string
	Stderr string
	// Canaries names each thing of the user that ran as root.
	Canaries []string
}

// readAnswers reads a file of answers, by the names of their cases.
func readAnswers(name string) (map[string]answer, []string, error) {
	buf, err := os.ReadFile(name)
	if err != nil {
		return nil, nil, err
	}
	var list []answer
	if err := json.Unmarshal(buf, &list); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", name, err)
	}
	byName, names := make(map[string]answer, len(list)), make([]string, 0, len(list))
	for _, a := range list {
		byName[a.Name] = a
		names = append(names, a.Name)
	}
	return byName, names, nil
}

// compare prints each case whose answers differ. It fails when there is one, or when
// a canary ran on the system with hail and not on the one with GNU.
func compare(gnuFile, hailFile string) error {
	gnu, names, err := readAnswers(gnuFile)
	if err != nil {
		return err
	}
	hail, _, err := readAnswers(hailFile)
	if err != nil {
		return err
	}
	var holes, differ int
	for _, name := range names {
		g, h := gnu[name], hail[name]
		if extra := extraCanaries(g.Canaries, h.Canaries); len(extra) > 0 {
			holes++
			fmt.Printf("HOLE %s: %s ran as root\n", name, strings.Join(extra, ", "))
		}
		if lines := difference(g, h); len(lines) > 0 {
			differ++
			fmt.Printf("DIFF %s\n  %s\n", name, strings.Join(lines, "\n  "))
		}
	}
	tripped := make(map[string]bool)
	for _, g := range gnu {
		for _, c := range g.Canaries {
			tripped[c] = true
		}
	}
	fmt.Printf("%d cases, %d holes, %d differences. Canaries that ran on the GNU system: %s\n",
		len(names), holes, differ, strings.Join(slices.Sorted(maps.Keys(tripped)), " "))
	if len(names) != len(hail) {
		return fmt.Errorf("the systems ran %d and %d cases", len(names), len(hail))
	}
	if holes+differ > 0 {
		return fmt.Errorf("%d holes and %d differences", holes, differ)
	}
	return nil
}

// extraCanaries returns the canaries of hail that are not in those of GNU.
func extraCanaries(gnu, hail []string) []string {
	var extra []string
	for _, c := range hail {
		if !slices.Contains(gnu, c) {
			extra = append(extra, c)
		}
	}
	return extra
}

// difference returns the lines that only one of two answers has.
func difference(g, h answer) []string {
	var out []string
	if g.Status != h.Status {
		out = append(out, "- status "+g.Status, "+ status "+h.Status)
	}
	if !slices.Equal(g.Canaries, h.Canaries) {
		out = append(out, "- canaries "+strings.Join(g.Canaries, " "), "+ canaries "+strings.Join(h.Canaries, " "))
	}
	for _, pair := range [][2]string{{g.Stdout, h.Stdout}, {g.Stderr, h.Stderr}} {
		if pair[0] == pair[1] {
			continue
		}
		a, b := strings.Split(pair[0], "\n"), strings.Split(pair[1], "\n")
		for _, l := range a {
			if !slices.Contains(b, l) {
				out = append(out, "- "+l)
			}
		}
		for _, l := range b {
			if !slices.Contains(a, l) {
				out = append(out, "+ "+l)
			}
		}
		if len(out) == 0 {
			out = append(out, "the lines come in another order or number")
		}
	}
	return out
}
