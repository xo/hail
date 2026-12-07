package top

import (
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// rc holds what top takes from its file of configuration, toprc. top of
// procps writes the file with its command W, and so does hail. hail uses
// the settings that its frames show, checks the rest of the file as far as
// it is simple, and keeps every setting for W.
type rc struct {
	// delay is the time between frames, which -d overrides.
	delay float64
	// irix divides the share of a processor of a process by the count of
	// processors when it is false.
	irix bool
	// cmdline, idle and descending come from the flags of the current
	// window: the command line in place of the name, the processes that
	// used no time, and the order of the sort. -c and -i turn the first
	// two around.
	cmdline, idle, descending bool
	// sort is the field to sort by, or "" when the file names a field
	// that hail does not show.
	sort string
	// maxTasks is the most processes to show, or 0 for every one.
	maxTasks int
	// unit is the unit of the summary of memory, which -E overrides.
	unit int
	// taskUnit is the unit of the memory of each process: 0 for
	// kilobytes up to 4 for petabytes.
	taskUnit int
	// cumulative adds the time of the children that ended to the time of
	// each process. -S turns it around.
	cumulative bool
	// path is the file that top read, or "" without one. W writes the
	// file back there.
	path string
	// file holds every setting of the file, for W.
	file rcFile
}

// The bits of the flags of a window that hail reads, as top writes them
// after winflags=.
const (
	rcDescending = 0x04
	rcIdle       = 0x20
	rcCumulative = 0x40
	rcCmdline    = 0x80
)

// rcFields names the fields that hail shows, by their index in sortindx=.
var rcFields = map[int]string{
	0: "PID", 3: "USER", 14: "PR", 15: "NI", 18: "%CPU", 20: "TIME+", 21: "%MEM",
	22: "VIRT", 24: "RES", 27: "SHR", 31: "S", 32: "COMMAND",
}

// rcLastField is the largest index of a field that top takes in sortindx=.
const rcLastField = 80

// defaultRC returns the settings of top without a file.
func defaultRC() rc {
	return rc{delay: 3, irix: true, idle: true, descending: true, sort: "%CPU", unit: 1, file: defaultFile()}
}

// rcError is a file of configuration that top refuses. top writes the
// message and ends with the status 1.
type rcError struct {
	// format is the message, with %s for the path.
	format string
	path   string
}

func (e *rcError) Error() string {
	return fmt.Sprintf(e.format, e.path)
}

// incompatible returns the error of a file whose global settings top
// refuses.
func incompatible(name string) error {
	return &rcError{"incompatible rcfile, you should delete '%s'", name}
}

// corrupt returns the error of a file whose window w, from 1, top refuses.
func corrupt(name string, w int) error {
	return &rcError{"window entry #" + strconv.Itoa(w) + " corrupt, please delete '%s'", name}
}

// readRC reads the file of configuration of top. It looks for
// procps/toprc in XDG_CONFIG_HOME, or in ~/.config without it, and then
// for ~/.toprc. Without a file that it can open, top takes the defaults.
func readRC(inv *applet.Invocation) (rc, error) {
	home := inv.Env.Get("HOME")
	dir := inv.Env.Get("XDG_CONFIG_HOME")
	if dir == "" {
		dir = path.Join(home, ".config")
	}
	name := path.Join(dir, "procps", "toprc")
	f, err := inv.Open(name)
	if err != nil {
		name = path.Join(home, ".toprc")
		if f, err = inv.Open(name); err != nil {
			return defaultRC(), nil
		}
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil {
		return rc{}, incompatible(name)
	}
	r, err := parseRC(string(buf), name)
	r.path = name
	return r, err
}

// parseRC reads the text s of the file name. The first line names the
// file and top does not check it. The second holds the global settings,
// four windows follow, and a last line holds the scales of the summary
// and of the tasks.
func parseRC(s, name string) (rc, error) {
	r := defaultRC()
	lines := strings.Split(strings.ReplaceAll(s, "\r", ""), "\n")
	if len(lines) < 2 {
		return r, incompatible(name)
	}
	v, ok := scan(lines[1], "Id:%c, Mode_altscr=%d, Mode_irixps=%d, Delay_time=%f, Curwin=%d")
	if !ok {
		return r, incompatible(name)
	}
	id := v[0].(string)
	switch {
	case id > "n" || id < "a":
		return r, incompatible(name)
	case id < "n":
		// An older top wrote the windows in another form.
		return r, corrupt(name, 1)
	}
	r.irix = v[2].(int64) != 0
	r.delay = v[3].(float64)
	cur := int(v[4].(int64))
	if r.delay <= 0 || cur < 0 || cur > 3 {
		return r, incompatible(name)
	}
	r.file.altscr, r.file.irix, r.file.curwin = v[1].(int64), v[2].(int64), cur
	i := 2
	for w := range 4 {
		win, n, ok := scanWindow(lines[i:], r.file.windows[w])
		if !ok {
			return r, corrupt(name, w+1)
		}
		r.file.windows[w] = win
		i += n
		if w == cur {
			r.cmdline = win.flags&rcCmdline != 0
			r.idle = win.flags&rcIdle != 0
			r.descending = win.flags&rcDescending != 0
			r.cumulative = win.flags&rcCumulative != 0
			r.sort = rcFields[win.sortIndex]
			r.maxTasks = win.maxTasks
		}
	}
	if i < len(lines) {
		f := &r.file
		if v, ok := scan(lines[i], "Fixed_widest=%d, Summ_mscale=%d"); ok {
			f.fixedWidest = v[0].(int64)
			r.unit = int(v[1].(int64))
			if r.unit < 0 || r.unit >= len(units) {
				r.unit = 0
			}
		}
		// top of procps-ng 4.0.7 took a unit of the tasks out of range
		// as kilobytes.
		if v, ok := scan(lines[i], "Fixed_widest=%d, Summ_mscale=%d, Task_mscale=%d"); ok {
			r.taskUnit = int(v[2].(int64))
			if r.taskUnit < 0 || r.taskUnit >= taskUnits {
				r.taskUnit = 0
			}
		}
		if v, ok := scan(lines[i], "Fixed_widest=%d, Summ_mscale=%d, Task_mscale=%d, Zero_suppress=%d, Tics_scaled=%d"); ok {
			f.zeroSuppress, f.ticsScaled = v[3].(int64), v[4].(int64)
		}
		// The lines after hold the commands of the key Y, which W
		// writes back after a blank line.
		for _, l := range lines[i+1:] {
			if l != "" {
				f.inspect = append(f.inspect, l)
			}
		}
	}
	return r, nil
}

// scanWindow reads one window from lines: a line with its name and
// fieldscur=, more lines of fields, a line of winflags= and a line of
// summclr=. It returns the window and the count of lines that it read. The
// last three settings of summclr= may be left out, and then they keep
// their values in def.
func scanWindow(lines []string, def rcWindow) (w rcWindow, n int, ok bool) {
	if len(lines) == 0 {
		return w, 0, false
	}
	label, fields, found := strings.Cut(lines[0], "\tfieldscur=")
	if !found || len(label) == 0 || len(label) > 3 {
		return w, 0, false
	}
	w = def
	w.name, w.fields = label, nil
	n = 1
	for n < len(lines) && strings.HasPrefix(lines[n], "\t\t") {
		fields += " " + lines[n]
		n++
	}
	for _, f := range strings.Fields(fields) {
		v, err := strconv.Atoi(f)
		// Each field is a code from 75 up, two for each field.
		if err != nil || v < 75 || v > 75+2*(rcLastField+20) {
			return w, 0, false
		}
		w.fields = append(w.fields, v)
	}
	if n+1 >= len(lines) {
		return w, 0, false
	}
	v, ok := scan(lines[n], "\twinflags=%d, sortindx=%d, maxtasks=%d, graph_cpus=%d, graph_mems=%d, double_up=%d, combine_cpus=%d")
	if !ok {
		return w, 0, false
	}
	w.flags, w.sortIndex, w.maxTasks = v[0].(int64), int(v[1].(int64)), int(v[2].(int64))
	w.graphCPUs, w.graphMems, w.doubleUp, w.combineCPUs = v[3].(int64), v[4].(int64), v[5].(int64), v[6].(int64)
	if w.sortIndex < 0 || w.sortIndex > rcLastField || w.maxTasks < 0 {
		return w, 0, false
	}
	v, ok = scan(lines[n+1], "\tsummclr=%d, msgsclr=%d, headclr=%d, taskclr=%d")
	if !ok {
		return w, 0, false
	}
	w.colors = [4]int64{v[0].(int64), v[1].(int64), v[2].(int64), v[3].(int64)}
	if v, ok := scan(lines[n+1], "\tsummclr=%d, msgsclr=%d, headclr=%d, taskclr=%d, task_xy=%d, core_types=%d, cores_vs_cpus=%d"); ok {
		w.taskXY, w.coreTypes, w.coresVsCPUs = v[4].(int64), v[5].(int64), v[6].(int64)
	}
	return w, n + 2, true
}

// scan reads s by the format format, as sscanf does for the verbs %c, %d
// and %f: other text must match, and a number may follow blanks. It
// returns a string for %c, an int64 for %d and a float64 for %f. Text past
// the format is left alone.
func scan(s, format string) ([]any, bool) {
	var vals []any
	for i := 0; i < len(format); i++ {
		c := format[i]
		if c != '%' || i+1 == len(format) {
			if len(s) == 0 || s[0] != c {
				return nil, false
			}
			s = s[1:]
			continue
		}
		i++
		if format[i] == 'c' {
			if len(s) == 0 {
				return nil, false
			}
			vals = append(vals, s[:1])
			s = s[1:]
			continue
		}
		s = strings.TrimLeft(s, " \t")
		end := numberEnd(s, format[i] == 'f')
		switch format[i] {
		case 'd':
			n, err := strconv.ParseInt(s[:end], 10, 64)
			if err != nil {
				return nil, false
			}
			vals = append(vals, n)
		case 'f':
			f, err := strconv.ParseFloat(s[:end], 64)
			if err != nil {
				return nil, false
			}
			vals = append(vals, f)
		}
		s = s[end:]
	}
	return vals, true
}

// numberEnd returns the length of the number at the start of s: a sign and
// digits, and with float also a point and an exponent.
func numberEnd(s string, float bool) int {
	end := 0
	if end < len(s) && (s[end] == '-' || s[end] == '+') {
		end++
	}
	for end < len(s) {
		c := s[end]
		switch {
		case c >= '0' && c <= '9':
		case float && (c == '.' || c == 'e' || c == 'E'):
		case float && (c == '-' || c == '+') && (s[end-1] == 'e' || s[end-1] == 'E'):
		default:
			return end
		}
		end++
	}
	return end
}
