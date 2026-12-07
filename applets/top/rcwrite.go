package top

import (
	"fmt"
	"path"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// rcFile holds every setting of the file toprc, so that the command W
// writes the file as top of procps-ng 4.0.7 writes it.
type rcFile struct {
	// altscr, irix and curwin are Mode_altscr, Mode_irixps and Curwin.
	altscr, irix int64
	curwin       int
	windows      [4]rcWindow
	// The settings of the last line, after the windows.
	fixedWidest, zeroSuppress, ticsScaled int64
	// inspect holds the lines after the last line: the commands of the
	// key Y.
	inspect []string
}

// rcWindow holds the settings of one window of toprc.
type rcWindow struct {
	name string
	// fields holds the codes of fieldscur=, which say the order of the
	// fields and which of them show.
	fields []int
	// The settings of the line winflags=.
	flags                                       int64
	sortIndex, maxTasks                         int
	graphCPUs, graphMems, doubleUp, combineCPUs int64
	// colors holds summclr=, msgsclr=, headclr= and taskclr=, and the rest
	// of the line follows.
	colors                         [4]int64
	taskXY, coreTypes, coresVsCPUs int64
}

// defaultFields holds the last 60 codes of fieldscur= of the windows Def,
// Job and Usr that top writes without a file.
var defaultFields = []int{
	154, 156, 158, 160, 162, 164, 166, 168, 170, 172, 174, 176, 178, 180, 182, 184, 186, 188, 190, 192,
	194, 196, 198, 200, 202, 204, 206, 208, 210, 212, 214, 216, 218, 220, 222, 224, 226, 228, 230, 232,
	234, 236, 238, 240, 242, 244, 246, 248, 250, 252, 254, 256, 258, 260, 262, 264, 266, 268, 270, 272,
}

// defaultFile returns the settings that top writes without a file.
func defaultFile() rcFile {
	window := func(name string, sortIndex int, colors [4]int64, fields ...int) rcWindow {
		if len(fields) < 100 {
			fields = append(fields, defaultFields...)
		}
		return rcWindow{name: name, fields: fields, flags: 193844, sortIndex: sortIndex, colors: colors, taskXY: colors[0]}
	}
	return rcFile{
		irix: 1,
		windows: [4]rcWindow{
			window("Def", 18, [4]int64{1, 1, 3, -1},
				75, 81, 103, 105, 119, 123, 129, 137, 111, 117, 115, 139, 76, 78, 82, 84, 86, 88, 90, 92,
				94, 96, 98, 100, 106, 108, 112, 120, 124, 126, 130, 132, 134, 140, 142, 144, 146, 148, 150, 152),
			window("Job", 0, [4]int64{6, 6, 7, -1},
				75, 77, 115, 111, 117, 80, 103, 105, 137, 119, 123, 128, 120, 79, 139, 82, 84, 86, 88, 90,
				92, 94, 96, 98, 100, 106, 108, 112, 124, 126, 130, 132, 134, 140, 142, 144, 146, 148, 150, 152),
			window("Mem", 21, [4]int64{5, 5, 4, -1},
				75, 117, 119, 120, 123, 125, 127, 129, 131, 154, 132, 156, 135, 136, 102, 104, 111, 139, 76, 78,
				80, 82, 84, 86, 88, 90, 92, 94, 96, 98, 100, 106, 108, 112, 114, 140, 142, 144, 146, 148,
				150, 152, 158, 160, 162, 164, 166, 168, 170, 172, 174, 176, 178, 180, 182, 184, 186, 188, 190, 192,
				194, 196, 198, 200, 202, 204, 206, 208, 210, 212, 214, 216, 218, 220, 222, 224, 226, 228, 230, 232,
				234, 236, 238, 240, 242, 244, 246, 248, 250, 252, 254, 256, 258, 260, 262, 264, 266, 268, 270, 272),
			window("Usr", 3, [4]int64{3, 3, 2, -1},
				75, 77, 79, 81, 85, 97, 115, 111, 117, 137, 139, 82, 86, 88, 90, 92, 94, 98, 100, 102,
				104, 106, 108, 112, 118, 120, 122, 124, 126, 128, 130, 132, 134, 140, 142, 144, 146, 148, 150, 152),
		},
	}
}

// text returns the file f as top writes it, with the delay delay, the
// unit unit of the summary and the unit taskUnit of the tasks.
func (f *rcFile) text(delay float64, unit, taskUnit int) string {
	var b strings.Builder
	b.WriteString("top's Config File (Linux processes with windows)\n")
	fmt.Fprintf(&b, "Id:n, Mode_altscr=%d, Mode_irixps=%d, Delay_time=%.3f, Curwin=%d\n", f.altscr, f.irix, delay, f.curwin)
	for _, w := range f.windows {
		fmt.Fprintf(&b, "%s\tfieldscur=", w.name)
		for i, c := range w.fields {
			if i > 0 && i%20 == 0 {
				b.WriteString("\n\t\t  ")
			}
			fmt.Fprintf(&b, "%4d ", c)
		}
		fmt.Fprintf(&b, "\n\twinflags=%d, sortindx=%d, maxtasks=%d, graph_cpus=%d, graph_mems=%d, double_up=%d, combine_cpus=%d\n",
			w.flags, w.sortIndex, w.maxTasks, w.graphCPUs, w.graphMems, w.doubleUp, w.combineCPUs)
		fmt.Fprintf(&b, "\tsummclr=%d, msgsclr=%d, headclr=%d, taskclr=%d, task_xy=%d, core_types=%d, cores_vs_cpus=%d\n",
			w.colors[0], w.colors[1], w.colors[2], w.colors[3], w.taskXY, w.coreTypes, w.coresVsCPUs)
	}
	fmt.Fprintf(&b, "Fixed_widest=%d, Summ_mscale=%d, Task_mscale=%d, Zero_suppress=%d, Tics_scaled=%d\n",
		f.fixedWidest, unit, taskUnit, f.zeroSuppress, f.ticsScaled)
	if len(f.inspect) > 0 {
		b.WriteString("\n")
		for _, l := range f.inspect {
			b.WriteString(l)
			b.WriteString("\n")
		}
	}
	return b.String()
}

// setFlag sets the bit of flags when on is true, and clears it otherwise.
func setFlag(flags, bit int64, on bool) int64 {
	if on {
		return flags | bit
	}
	return flags &^ bit
}

// rcPath returns the file that W writes: the file that top read, or else
// procps/toprc in XDG_CONFIG_HOME, or in ~/.config without it. For the
// latter, it makes the folders, as top does, and leaves an error to the
// open of the file.
func (t *topper) rcPath() string {
	if t.rc.path != "" {
		return t.rc.path
	}
	inv := t.inv
	dir := inv.Env.Get("XDG_CONFIG_HOME")
	if dir == "" {
		dir = path.Join(inv.Env.Get("HOME"), ".config")
	}
	for _, d := range []string{dir, path.Join(dir, "procps")} {
		if fsys, name, err := inv.Resolve(d); err == nil {
			_ = vfs.Mkdir(fsys, name, 0o700&^inv.Umask)
		}
	}
	return path.Join(dir, "procps", "toprc")
}

// writeRC writes the file toprc with the settings of now, for the key W.
// It returns the message that the next frame shows.
func (t *topper) writeRC() string {
	f := t.rc.file
	w := &f.windows[f.curwin]
	w.flags = setFlag(w.flags, rcCmdline, t.o.cmdline)
	w.flags = setFlag(w.flags, rcIdle, !t.o.idle)
	w.flags = setFlag(w.flags, rcDescending, !t.o.ascending)
	w.flags = setFlag(w.flags, rcCumulative, t.o.cumulative)
	// A field that hail does not show keeps its index, unless -o chose
	// another.
	if t.rc.sort != "" || t.o.sort != "%CPU" {
		for i, name := range rcFields {
			if name == t.o.sort {
				w.sortIndex = i
			}
		}
	}
	name := t.rcPath()
	out, err := t.inv.OpenFile(name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
	if err != nil {
		return fmt.Sprintf("Failed '%s' open: %s", name, applet.ErrorText(err))
	}
	_, err = out.Write([]byte(f.text(t.o.delay, t.o.unit, t.o.taskUnit)))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Sprintf("Failed '%s' open: %s", name, applet.ErrorText(err))
	}
	return fmt.Sprintf("Wrote configuration to '%s'", name)
}
