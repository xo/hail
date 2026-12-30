// Package vidir is the applet vidir, which follows vidir of moreutils (D47,
// D51). It opens an editor on the names of files, and then renames and
// removes the files as the user changed the names.
package vidir

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"runtime"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/moreutils"
	"github.com/xo/ox"
)

// Vidir is the applet vidir.
var Vidir = &applet.Command{Name: "vidir", Run: run}

// The statuses of vidir, as the reference gives them.
const (
	statusUsage = 255
	// statusEditor is the status when the editor fails, or when its file
	// cannot be made or read.
	statusEditor = 2
	// statusTerminal is the status when "-" is an operand and there is no
	// terminal.
	statusTerminal = 6
	// statusRead is the status when a directory cannot be read.
	statusRead = 13
	// statusLine is the status when a line of the file is wrong.
	statusLine = 25
)

// run runs vidir.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	if res, ok := moreutils.Help(inv, applet.Spec{
		Usage: "edit the names of files in an editor. A name that changes renames its file, " +
			"and a line that goes removes its file. The operand - reads names from the standard input",
		Operands: "[DIRECTORY|FILE|-]...",
		Flags: ox.Flags().
			Bool("verbose", "write what vidir does", ox.Short("v")),
	}); ok {
		return res
	}
	v := &vidir{ctx: ctx, inv: inv}
	operands, ok := moreutils.Options(inv, []moreutils.Option{
		{Names: []string{"verbose", "v"}, Set: func(string) { v.verbose = true }},
	})
	if !ok {
		fmt.Fprintln(inv.Stderr, "Usage: vidir [--verbose] [directory|file|-]")
		return applet.Exit(statusUsage)
	}
	if len(operands) == 0 {
		operands = []string{"."}
	}
	stdin := false
	for _, op := range operands {
		if op == "-" {
			stdin = true
		}
		if err := v.collect(op); err != nil {
			return v.end(statusRead, err)
		}
	}
	for _, it := range v.items {
		if hasControl(it.name) {
			return v.end(statusUsage, errors.New("control characters in filenames are not supported"))
		}
	}
	lines, res, ok := v.edit(stdin)
	if !ok {
		return res
	}
	changes, err := v.parse(lines)
	if err != nil {
		return v.end(statusLine, err)
	}
	if !v.apply(changes) {
		return applet.Canceled(ctx)
	}
	return applet.Exit(v.status)
}

// item is one file.
type item struct {
	// name is the name that the file has now, and tidy the same name as
	// tidy returns it. set changes both.
	name, tidy string
	// listed is true when the edited file has a line for the item, so that
	// vidir does not remove it.
	listed bool
	// id is the key of the file of an item without a line, before vidir
	// changed a file. It is nil when the system gives none.
	id *[2]uint64
}

// set gives it the name name.
func (it *item) set(name string) { it.name, it.tidy = name, tidy(name) }

// vidir is one run of vidir.
type vidir struct {
	ctx     context.Context
	inv     *applet.Invocation
	verbose bool
	items   []item
	// seen holds the names of items.
	seen map[string]bool
	// counted is the number of names that the reference counts for the
	// width of the numbers, with "." and ".." of each directory.
	counted int
	status  int
}

// end writes err, and returns the result with the status status, or that of
// the end of the context.
func (v *vidir) end(status int, err error) applet.Result {
	if v.ctx.Err() != nil {
		return applet.Canceled(v.ctx)
	}
	v.inv.Errorf("%v", err)
	return applet.Exit(status)
}

// add adds the item name, unless it is there already.
func (v *vidir) add(name string) {
	v.counted++
	if v.seen[name] {
		return
	}
	if v.seen == nil {
		v.seen = make(map[string]bool)
	}
	v.seen[name] = true
	v.items = append(v.items, item{name: name, tidy: tidy(name)})
}

// collect adds the items of the operand op.
func (v *vidir) collect(op string) error {
	if op == "-" {
		return v.collectInput()
	}
	fi, err := v.inv.Stat(op)
	if err != nil || !fi.IsDir() {
		v.add(op)
		return nil
	}
	dir := op
	if !strings.HasSuffix(dir, "/") {
		dir += "/"
	}
	fsys, rel, err := v.inv.Resolve(op)
	if err != nil {
		return v.readError(dir, err)
	}
	entries, err := fs.ReadDir(fsys, rel)
	if err != nil {
		return v.readError(dir, err)
	}
	v.counted += 2
	for _, e := range entries {
		v.add(dir + e.Name())
	}
	return nil
}

// readError returns the error of a directory that cannot be read.
func (v *vidir) readError(dir string, err error) error {
	return fmt.Errorf("cannot read %s: %s", moreutils.Shown(v.inv, 2, dir), applet.ErrorText(err))
}

// collectInput adds the names of the lines of the standard input. It leaves
// out an empty line, which names no file.
func (v *vidir) collectInput() error {
	br := bufio.NewReader(v.inv.Stdin)
	for {
		if err := v.ctx.Err(); err != nil {
			return err
		}
		line, err := br.ReadString('\n')
		if err != nil && err != io.EOF {
			return fmt.Errorf("cannot read the standard input: %s", applet.ErrorText(err))
		}
		if name := strings.TrimSuffix(line, "\n"); name != "" {
			v.add(name)
		}
		if err == io.EOF {
			return nil
		}
	}
}

// edit gives the items to the editor, and returns the lines of the file
// after that. With terminal, the editor reads the terminal in place of the
// standard input. When edit returns false, vidir ends with res.
func (v *vidir) edit(terminal bool) (lines []string, res applet.Result, ok bool) {
	inv := v.inv
	name, f, done, err := moreutils.TempFile(inv, "dir", "")
	if err != nil {
		return nil, v.end(statusEditor, fmt.Errorf("cannot make a temporary file: %s", applet.ErrorText(err))), false
	}
	defer func() { _ = moreutils.Remove(inv, name) }()
	w := bufio.NewWriter(f)
	width := len(strconv.Itoa(max(v.counted-1, 0)))
	for i, it := range v.items {
		// Flush gives the error of a write.
		_, _ = fmt.Fprintf(w, "%0*d\t%s\n", width, i+1, it.name)
	}
	err = w.Flush()
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, v.end(statusEditor, fmt.Errorf("cannot write %s: %s", name, applet.ErrorText(err))), false
	}
	child := *inv
	if terminal {
		tty, err := moreutils.OpenTerminal(inv)
		if err != nil {
			return nil, v.end(statusTerminal, fmt.Errorf("no terminal for the editor: %s", applet.ErrorText(err))), false
		}
		defer tty.Close()
		child.Stdin = tty.In
	}
	// From here on, the file can hold the only copy of what the user wrote.
	done()
	if !moreutils.Edit(v.ctx, &child, name) {
		if v.ctx.Err() != nil {
			return nil, applet.Canceled(v.ctx), false
		}
		return nil, applet.Exit(statusEditor), false
	}
	fsys, rel, err := inv.Resolve(name)
	var data []byte
	if err == nil {
		data, err = fs.ReadFile(fsys, rel)
	}
	if err != nil {
		return nil, v.end(statusEditor, fmt.Errorf("cannot read %s: %s", name, applet.ErrorText(err))), false
	}
	return strings.Split(string(data), "\n"), res, true
}

// change is one line of the edited file: the index of an item, and the name
// that it gets.
type change struct {
	item int
	name string
}

// parse reads the lines of the edited file. It checks every line before
// vidir changes a file, so that a wrong line changes nothing.
func (v *vidir) parse(lines []string) ([]change, error) {
	var changes []change
	used := make(map[int]bool)
	for _, line := range lines {
		if runtime.GOOS == "windows" {
			line = strings.TrimSuffix(line, "\r")
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		digits := 0
		for digits < len(line) && line[digits] >= '0' && line[digits] <= '9' {
			digits++
		}
		name, tab := strings.CutPrefix(line[digits:], "\t")
		if digits == 0 || !tab && name != "" {
			return nil, fmt.Errorf("unable to parse line \"%s\", aborting", moreutils.Shown(v.inv, 2, line))
		}
		n, err := strconv.Atoi(line[:digits])
		if err != nil || n < 1 || n > len(v.items) || used[n-1] {
			return nil, fmt.Errorf("unknown item number %s", line[:digits])
		}
		if hasControl(name) {
			return nil, fmt.Errorf("the new name of item %d has a control character", n)
		}
		used[n-1] = true
		changes = append(changes, change{n - 1, name})
	}
	return changes, nil
}

// hasControl reports whether name has a control character of ASCII.
func hasControl(name string) bool {
	for i := range len(name) {
		if name[i] < ' ' || name[i] == 0x7f {
			return true
		}
	}
	return false
}
