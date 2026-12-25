package turtle_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/all"
	"github.com/xo/hail/internal/turtle"
	"github.com/xo/hail/vfs"
)

// TestPin fails when contrib/fetch-turtle.sh fetches another commit than
// turtle.Commit.
func TestPin(t *testing.T) {
	buf, err := os.ReadFile(filepath.Join("..", "..", "contrib", "fetch-turtle.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(buf), "commit="+turtle.Commit+"\n") {
		t.Errorf("contrib/fetch-turtle.sh does not name the commit %s", turtle.Commit)
	}
}

// TestText passes strings that are not UTF-8 through JSON.
func TestText(t *testing.T) {
	for _, want := range []turtle.Text{"", "a\x00é�", "a\xffb"} {
		buf, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		var got turtle.Text
		if err := json.Unmarshal(buf, &got); err != nil || got != want {
			t.Errorf("%q came back from %s as %q, %v", want, buf, got, err)
		}
	}
}

// TestKnown reads the list of the known differences.
func TestKnown(t *testing.T) {
	if _, err := turtle.ReadKnown(filepath.Join("testdata", "known.yaml")); err != nil {
		t.Fatal(err)
	}
}

// counts holds the results of the cases of one program.
type counts struct {
	// cases counts the cases, and skipped those with no meaning outside
	// the test of turtle.
	cases, skipped int
	// turtle counts the cases with an answer of turtle, and sameTurtle
	// those where hail gives that answer.
	turtle, sameTurtle int
	// ref, sameRef and turtleRef count the cases with an answer of the
	// reference, those where hail gives it, and those where turtle does.
	ref, sameRef, turtleRef int
	// both and neither count the cases with two answers where hail gives
	// both or none.
	both, neither int
}

// TestTurtle runs the cases of the tests of turtle under hail, in memory.
// It fails on a case where hail differs from the reference and that
// testdata/known.yaml does not hold, and on a case of that file that agrees
// now. It skips when appletgolden -turtle did not write the cases.
//
// HAIL_TURTLE_CASES names the folder of the cases, and HAIL_TURTLE_OUT a
// file for a line on each difference, with the answer of hail as JSON, and a
// table of the counts.
func TestTurtle(t *testing.T) {
	dir := os.Getenv("HAIL_TURTLE_CASES")
	if dir == "" {
		dir = turtle.DefaultCases
	}
	suites, err := turtle.Read(dir)
	if errors.Is(err, fs.ErrNotExist) {
		t.Skipf("no cases of turtle in %s: see \"Running the tests of turtle\" in CONTRIBUTING.md", dir)
	}
	if err != nil {
		t.Fatal(err)
	}
	known, err := turtle.ReadKnown(filepath.Join("testdata", "known.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var report strings.Builder
	// A wrapper such as xargs finds only the programs of the cases. Other
	// applets, such as kill, act on the host.
	programs := applettest.Programs{}
	for _, s := range suites {
		if cmd := all.Lookup(s.Program); cmd != nil {
			programs[s.Program] = harmless(cmd)
		}
	}
	total := make(map[string]*counts)
	for _, s := range suites {
		cmd := programs[s.Program]
		if cmd == nil {
			t.Logf("%s: hail has no such applet, %d cases", s.Program, len(s.Cases))
			fmt.Fprintf(&report, "NOAPPLET %s %d\n", s.Program, len(s.Cases))
			continue
		}
		if s.Reference == "" {
			t.Logf("%s: the host that recorded the answers had no reference", s.Program)
		}
		n := new(counts)
		total[s.Program] = n
		t.Run(s.Program, func(t *testing.T) {
			runSuite(t, &s, cmd, programs, known[s.Program], n, &report)
		})
	}
	report.WriteString("| Program | Cases | Not run | hail = turtle | hail = reference | turtle = reference | Both | Neither |\n")
	report.WriteString("| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |\n")
	sum := new(counts)
	row := func(name string, n *counts) {
		fmt.Fprintf(&report, "| %s | %d | %d | %d of %d | %d of %d | %d of %d | %d | %d |\n", name, n.cases, n.skipped,
			n.sameTurtle, n.turtle, n.sameRef, n.ref, n.turtleRef, n.ref, n.both, n.neither)
	}
	for _, name := range slices.Sorted(maps.Keys(total)) {
		n := total[name]
		row("`"+name+"`", n)
		sum.cases += n.cases
		sum.skipped += n.skipped
		sum.turtle += n.turtle
		sum.sameTurtle += n.sameTurtle
		sum.ref += n.ref
		sum.sameRef += n.sameRef
		sum.turtleRef += n.turtleRef
		sum.both += n.both
		sum.neither += n.neither
	}
	row("All", sum)
	if p := os.Getenv("HAIL_TURTLE_OUT"); p != "" {
		if err := os.WriteFile(p, []byte(report.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("%d cases, %d not run, hail gives %d of %d answers of the references and %d of %d of turtle",
		sum.cases, sum.skipped, sum.sameRef, sum.ref, sum.sameTurtle, sum.turtle)
}

// harmless returns the applet cmd without the parts of the host that act on
// it, such as the one that sends signals. A case names any argument, and the
// files of a run are in memory.
func harmless(cmd *applet.Command) *applet.Command {
	return &applet.Command{Name: cmd.Name, Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		h := inv.Host
		inv.Host = applet.Host{
			Clock: h.Clock, System: h.System, Users: h.Users, Procs: h.Procs,
			Locks: h.Locks, Priority: h.Priority, Terms: h.Terms,
		}
		// The writer of a terminal stays, so that the applet knows it.
		if !inv.IsTerminal(1) {
			inv.Stdout = &capped{w: inv.Stdout}
		}
		if !inv.IsTerminal(2) {
			inv.Stderr = &capped{w: inv.Stderr}
		}
		// An empty file does for /dev/null.
		if fsys, name, err := inv.FS.Resolve("/dev/null"); err == nil {
			_ = vfs.Mkdir(fsys, path.Dir(name), 0o755)
			if f, err := vfs.OpenFile(fsys, name, vfs.O_WRONLY|vfs.O_CREATE, 0o666); err == nil {
				_ = f.Close()
			}
		}
		return cmd.Run(ctx, inv)
	}}
}

// maxOutput is the most bytes that a run writes, so that yes ends. It is
// more than the recorder of the references keeps.
const maxOutput = 2 << 20

// capped is a pipe whose reader ends after maxOutput bytes.
type capped struct {
	w io.Writer
	n int
}

// Write implements [io.Writer].
func (c *capped) Write(p []byte) (int, error) {
	if c.n += len(p); c.n > maxOutput {
		return 0, syscall.EPIPE
	}
	return c.w.Write(p)
}

// runSuite runs the cases of the suite s under the applet cmd.
func runSuite(t *testing.T, s *turtle.Suite, cmd *applet.Command, programs applettest.Programs, known map[string]*turtle.Class, n *counts, report *strings.Builder) {
	ran := make(map[string]bool)
	for i := range s.Cases {
		c := &s.Cases[i]
		n.cases++
		if c.Skip != "" {
			n.skipped++
			fmt.Fprintf(report, "SKIP %s %s\n", s.Program, c.Skip)
			continue
		}
		hasTurtle := c.Turtle != nil && c.SkipTurtle == ""
		hasRef := c.Ref != nil && !c.Unstable && c.Ref.Error == ""
		got := runCase(cmd, c, programs)
		// The reference ran at the time of the system, so its answer counts
		// only where the answer of hail does not follow the clock.
		if c.Now != "" && c.Ref != nil {
			later := *c
			later.Now = "2031-11-17T21:43:58Z"
			hasRef = hasRef && len(turtle.Diff(runCase(cmd, &later, programs), got)) == 0
		}
		var sameTurtle, sameRef bool
		if hasTurtle {
			n.turtle++
			if sameTurtle = len(turtle.DiffTurtle(got, c.Turtle)) == 0; sameTurtle {
				n.sameTurtle++
			}
		}
		if !hasRef {
			if hasTurtle && !sameTurtle {
				fmt.Fprintf(report, "NOREF %s %s %s\n", s.Program, c.ID, strings.Join(turtle.DiffTurtle(got, c.Turtle), ","))
			}
			continue
		}
		n.ref++
		ran[c.ID] = true
		diffs := turtle.Diff(got, c.Ref)
		sameRef = len(diffs) == 0
		if sameRef {
			n.sameRef++
		}
		if hasTurtle {
			if len(turtle.DiffTurtle(c.Turtle, c.Ref)) == 0 {
				n.turtleRef++
			}
			switch {
			case sameTurtle && sameRef:
				n.both++
			case !sameTurtle && !sameRef:
				n.neither++
			}
		}
		class, name := known[c.ID], ""
		if class != nil {
			name = class.Name
		}
		switch {
		case !sameRef:
			answer, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(report, "DIFF %s %s %s %q %s\n", s.Program, c.ID, strings.Join(diffs, ","), name, answer)
			if class == nil {
				t.Errorf("%s %s %s: %s differ from the reference\n%s", s.Program, c.ID, c.Test, strings.Join(diffs, ", "), describe(c, got))
			}
		case class != nil && !class.Varies:
			t.Errorf("%s %s %s agrees with the reference now: remove it from the class %q of testdata/known.yaml", s.Program, c.ID, c.Test, name)
		}
	}
	for id, class := range known {
		if !ran[id] && !class.Varies {
			t.Errorf("%s has no case %s: remove it from testdata/known.yaml", s.Program, id)
		}
	}
}

// runCase runs the case c under the applet cmd in memory.
func runCase(cmd *applet.Command, c *turtle.Case, programs applettest.Programs) *turtle.Answer {
	if c.Now != "" {
		now, err := time.Parse(time.RFC3339Nano, c.Now)
		if err != nil {
			return &turtle.Answer{Error: err.Error()}
		}
		inner := cmd
		cmd = &applet.Command{Name: inner.Name, Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
			inv.Host.Clock = fixedClock{inv.Host.Clock, now}
			return inner.Run(ctx, inv)
		}}
	}
	if c.Program == "sleep" {
		inner := cmd
		cmd = &applet.Command{Name: inner.Name, Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
			inv.Host.Clock = noSleep{inv.Host.Clock}
			return inner.Run(ctx, inv)
		}}
	}
	a, err := applettest.RunWith(cmd, c.Golden(), programs)
	if err != nil {
		return &turtle.Answer{Error: err.Error()}
	}
	r, err := turtle.FromGolden(a)
	if err != nil {
		return &turtle.Answer{Error: err.Error()}
	}
	return r
}

// fixedClock is a clock that always gives the same time.
type fixedClock struct {
	applet.Clock
	now time.Time
}

// Now implements [applet.Clock].
func (c fixedClock) Now() time.Time {
	return c.now
}

// noSleep is a clock whose sleep ends at once, as in the tests of turtle.
type noSleep struct {
	applet.Clock
}

// Sleep implements [applet.Clock].
func (noSleep) Sleep(ctx context.Context, _ time.Duration) error {
	return ctx.Err()
}

// describe returns the input of c and the answers as text.
func describe(c *turtle.Case, got *turtle.Answer) string {
	var b strings.Builder
	fmt.Fprintf(&b, "  %s\n  env %q umask %o dir %q stdin %s\n", c, c.Env, c.Umask, c.Dir, short(string(c.Stdin)))
	for _, f := range c.Files {
		fmt.Fprintf(&b, "  file %s\n", fileText(f))
	}
	for _, a := range []struct {
		name string
		*turtle.Answer
	}{{"hail", got}, {"reference", c.Ref}, {"turtle", c.Turtle}} {
		if a.Answer == nil {
			continue
		}
		fmt.Fprintf(&b, "  %s: status %d signal %d error %q\n    stdout %s\n    stderr %s\n", a.name, a.Status, a.Signal, a.Error, short(string(a.Stdout)), short(string(a.Stderr)))
		if a.name != "reference" && slices.Equal(a.Files, c.Ref.Files) {
			continue
		}
		for _, f := range a.Files {
			fmt.Fprintf(&b, "    after %s\n", fileText(f))
		}
	}
	return b.String()
}

func fileText(f turtle.File) string {
	switch {
	case f.Link != "":
		return fmt.Sprintf("%s -> %s", f.Path, f.Link)
	case f.Dir:
		return fmt.Sprintf("%s/ %o", f.Path, f.Mode)
	}
	return fmt.Sprintf("%s %o %s %s", f.Path, f.Mode, short(string(f.Data)), f.Mtime)
}

// short returns s quoted, and cut to 1000 bytes.
func short(s string) string {
	if len(s) > 1000 {
		return fmt.Sprintf("%q... (%d bytes)", s[:1000], len(s))
	}
	return fmt.Sprintf("%q", s)
}
