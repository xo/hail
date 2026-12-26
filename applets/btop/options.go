package btop

import (
	"errors"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// kind is the kind of the value of an option.
type kind int

const (
	isText kind = iota
	isBool
	isNumber
)

// option is one option of btop.conf. The name, the default and the values
// are those of btop 1.4.8, so that btop and hail read one file.
type option struct {
	name string
	kind kind
	def  string
	// values holds the values that a text can have, or nil for any text.
	values []string
	// tab is the page of the menu, or "" for an option that the menu does
	// not show, because hail keeps it only for btop.
	tab string
	// help says what the option does.
	help []string
}

// The pages of the menu of options.
var tabs = []string{"general", "cpu", "mem", "net", "proc"}

// The values that several options share.
var (
	symbolNames    = []string{"braille", "block", "tty"}
	boxSymbolNames = []string{"default", "braille", "block", "tty"}
	sortNames      = []string{"pid", "program", "arguments", "threads", "user", "memory", "cpu lazy", "cpu direct"}
	cpuFieldNames  = []string{"Auto", "total", "user", "nice", "system", "idle", "iowait", "irq", "softirq", "steal", "guest", "guest_nice"}
	presetNames    = []string{"Off", "Default", "Custom", "All"}
	scaleNames     = []string{"celsius", "fahrenheit", "kelvin", "rankine"}
	freqNames      = []string{"first", "range", "lowest", "highest", "average"}
	autoNames      = []string{"Auto", "True", "False"}
)

// defaultPresets is the value of the option presets that btop gives.
const defaultPresets = "cpu:1:default,proc:0:default cpu:0:default,mem:0:default,net:0:default cpu:0:block,net:0:tty"

// defaultBoxes names the boxes that show at first.
const defaultBoxes = "cpu mem net proc"

// onlyBtop is the help of an option that hail keeps in the file and does
// not use.
var onlyBtop = []string{"The program btop uses this option.", "hail keeps it and does nothing with it."}

// options holds the options in the order of the file.
var options = []option{
	{"color_theme", isText, "Default", nil, "general", []string{
		"The theme: the name of a file .theme, or", "\"Default\" or \"TTY\" for those of hail.", "",
		"btop.conf has the folder \"themes\" beside it,", "and btop installs more in share/btop/themes."}},
	{"theme_background", isBool, "true", nil, "general", []string{
		"Draw the background color of the theme.", "", "False keeps the background of the terminal."}},
	{"truecolor", isBool, "true", nil, "general", []string{
		"Use colors of 24 bits when the terminal has", "them.", "", "False uses the 256 colors."}},
	{"force_tty", isBool, "false", nil, "general", []string{
		"Use 16 colors and simple symbols, as on the", "console of Linux."}},
	{"disable_presets", isText, "Off", presetNames, "general", []string{
		"Take presets away from the keys p and P.", "", "\"Default\" takes away preset 0, \"Custom\" the", "others, and \"All\" takes away each one."}},
	{"presets", isText, defaultPresets, nil, "general", []string{
		"The presets 1 to 9, with a space between two.", "", "A preset is a list of box:P:G with commas.", "P is 1 for the other place of the box.",
		"G is default, braille, block or tty."}},
	{"vim_keys", isBool, "false", nil, "general", []string{
		"Move in lists with h, j, k, l, g and G.", "", "Then H shows the help, and K kills."}},
	{"disable_mouse", isBool, "false", nil, "general", []string{"Leave the mouse to the terminal."}},
	{"rounded_corners", isBool, "true", nil, "general", []string{"Draw round corners on the boxes."}},
	{"terminal_sync", isBool, "true", nil, "general", []string{
		"Ask the terminal to show each frame at once.", "", "A terminal that does not know this ignores it."}},
	{"graph_symbol", isText, "braille", symbolNames, "general", []string{
		"The symbols of the graphs.", "", "\"braille\" shows most, with 8 dots in a cell.", "\"block\" shows 4 parts in a cell.",
		"\"tty\" works with every font."}},
	{"graph_symbol_cpu", isText, "default", boxSymbolNames, "cpu", []string{"The symbols of the graphs in the box cpu.", "", "\"default\" takes those of graph_symbol."}},
	{"graph_symbol_gpu", isText, "default", boxSymbolNames, "", onlyBtop},
	{"graph_symbol_mem", isText, "default", boxSymbolNames, "mem", []string{"The symbols of the graphs in the box mem.", "", "\"default\" takes those of graph_symbol."}},
	{"graph_symbol_net", isText, "default", boxSymbolNames, "net", []string{"The symbols of the graphs in the box net.", "", "\"default\" takes those of graph_symbol."}},
	{"graph_symbol_proc", isText, "default", boxSymbolNames, "proc", []string{"The symbols of the graphs in the box proc.", "", "\"default\" takes those of graph_symbol."}},
	{"shown_boxes", isText, defaultBoxes, nil, "general", []string{"The boxes that show: cpu, mem, net and proc.", "", "The keys 1 to 4 change it too."}},
	{"update_ms", isNumber, "2000", nil, "general", []string{"The time between two frames, in milliseconds,", "from 100 to 86400000."}},
	{"proc_sorting", isText, "cpu lazy", sortNames, "proc", []string{
		"The column that sorts the processes.", "", "\"cpu lazy\" sorts by the use since the start of", "a process, and puts busy processes first.",
		"\"cpu direct\" sorts by the use now."}},
	{"proc_reversed", isBool, "false", nil, "proc", []string{"Sort the processes the other way around."}},
	{"proc_tree", isBool, "false", nil, "proc", []string{"Show each process under its parent."}},
	{"proc_colors", isBool, "true", nil, "proc", []string{"Color the numbers of the processes by their", "size."}},
	{"proc_gradient", isBool, "true", nil, "proc", []string{"Make the list darker away from the process", "that is selected."}},
	{"proc_per_core", isBool, "false", nil, "proc", []string{
		"Count the use of a process in parts of one", "processor.", "", "False counts it in parts of all processors."}},
	{"proc_mem_bytes", isBool, "true", nil, "proc", []string{"Show the memory of a process in bytes.", "", "False shows its part of the memory."}},
	{"proc_cpu_graphs", isBool, "true", nil, "proc", []string{"Show a small graph for each process."}},
	{"proc_info_smaps", isBool, "false", nil, "", onlyBtop},
	{"proc_left", isBool, "false", nil, "proc", []string{"Put the box proc on the left side."}},
	{"proc_filter_kernel", isBool, "false", nil, "proc", []string{"Leave out the threads of the kernel of Linux."}},
	{"proc_follow_detailed", isBool, "true", nil, "proc", []string{"Keep the process of the details selected."}},
	{"proc_aggregate", isBool, "false", nil, "proc", []string{"Add the use of the children to each process", "in the tree."}},
	{"proc_tree_auto_collapse", isNumber, "0", nil, "proc", []string{
		"Close each process with this many children or", "more when the tree opens.", "", "0 closes none."}},
	{"keep_dead_proc_usage", isBool, "false", nil, "proc", []string{"Keep the numbers of a process that ended", "while the list is paused."}},
	{"cpu_graph_upper", isText, "Auto", cpuFieldNames, "cpu", []string{"The time that the upper graph shows.", "", "\"Auto\" is the total."}},
	{"cpu_graph_lower", isText, "Auto", cpuFieldNames, "cpu", []string{"The time that the lower graph shows.", "", "\"Auto\" is the total."}},
	{"show_gpu_info", isText, "Auto", []string{"Auto", "On", "Off"}, "", onlyBtop},
	{"cpu_invert_lower", isBool, "true", nil, "cpu", []string{"Draw the lower graph from the top down."}},
	{"cpu_single_graph", isBool, "false", nil, "cpu", []string{"Draw one graph in place of two."}},
	{"cpu_bottom", isBool, "false", nil, "cpu", []string{"Put the box cpu at the bottom."}},
	{"show_uptime", isBool, "true", nil, "cpu", []string{"Show how long the system is up."}},
	{"show_cpu_watts", isBool, "true", nil, "", onlyBtop},
	{"check_temp", isBool, "true", nil, "cpu", []string{"Show the temperature of the processors, where", "the system gives it."}},
	{"cpu_sensor", isText, "Auto", nil, "cpu", []string{"The sensor of the temperature of the", "processors."}},
	{"show_coretemp", isBool, "true", nil, "cpu", []string{"Show the temperature of each core."}},
	{"cpu_core_map", isText, "", nil, "cpu", []string{
		"Give a processor the temperature of another", "core, as in \"4:0 5:1\" for the processors 4", "and 5."}},
	{"temp_scale", isText, "celsius", scaleNames, "cpu", []string{"The scale of the temperatures."}},
	{"base_10_sizes", isBool, "false", nil, "general", []string{"Count 1 KB as 1000 bytes.", "", "False counts 1 KiB as 1024 bytes."}},
	{"show_cpu_freq", isBool, "true", nil, "cpu", []string{"Show the speed of the processors."}},
	{"freq_mode", isText, "first", freqNames, "cpu", []string{"The speed that shows when each processor has", "its own."}},
	{"clock_format", isText, "%X", nil, "general", []string{
		"The clock, in the format of strftime.", "", "/host is the name of the host, /user that of", "the user, and /uptime the time since the start.",
		"An empty text shows no clock."}},
	{"background_update", isBool, "true", nil, "general", []string{"Go on with new numbers behind a menu."}},
	{"custom_cpu_name", isText, "", nil, "cpu", []string{"A name for the processors in place of their", "own."}},
	{"disks_filter", isText, "", nil, "mem", []string{
		"The folders of the disks that show, with a", "space between two.", "", "After exclude= it names those that do not."}},
	{"mem_graphs", isBool, "true", nil, "mem", []string{"Show graphs of the memory.", "", "False shows meters."}},
	{"mem_below_net", isBool, "false", nil, "mem", []string{"Put the box mem below the box net."}},
	{"zfs_arc_cached", isBool, "true", nil, "mem", []string{"Count the cache of ZFS as cached and as", "available memory."}},
	{"show_swap", isBool, "true", nil, "mem", []string{"Show the swap."}},
	{"swap_disk", isBool, "true", nil, "mem", []string{"Show the swap as a disk."}},
	{"show_disks", isBool, "true", nil, "mem", []string{"Show the disks in the box mem."}},
	{"only_physical", isBool, "true", nil, "mem", []string{"Leave out file systems that have no disk."}},
	{"use_fstab", isBool, "true", nil, "mem", []string{"Show the disks that /etc/fstab lists.", "", "This turns off only_physical."}},
	{"zfs_hide_datasets", isBool, "false", nil, "mem", []string{"Show the pools of ZFS and not the datasets", "in them."}},
	{"disk_free_priv", isBool, "false", nil, "mem", []string{"Count the space that only root can use as", "free."}},
	{"show_io_stat", isBool, "true", nil, "mem", []string{"Show how busy each disk is."}},
	{"io_mode", isBool, "false", nil, "mem", []string{"Show large graphs of what the disks read and", "write."}},
	{"io_graph_combined", isBool, "false", nil, "mem", []string{"Draw one graph for reads and writes."}},
	{"io_graph_speeds", isText, "", nil, "mem", []string{
		"The top speed of the graphs of a disk in", "MiB/s, as in \"/:20 /boot:1\".", "", "A disk that is not in the list has 100."}},
	{"swap_upload_download", isBool, "false", nil, "net", []string{"Draw what the host sends at the top."}},
	{"net_download", isNumber, "100", nil, "net", []string{"The top of the graph of what comes in, in", "Mebibits.", "", "Only without net_auto."}},
	{"net_upload", isNumber, "100", nil, "net", []string{"The top of the graph of what goes out, in", "Mebibits.", "", "Only without net_auto."}},
	{"net_auto", isBool, "true", nil, "net", []string{"Fit the graphs to what they show."}},
	{"net_sync", isBool, "true", nil, "net", []string{"Give both graphs the same top."}},
	{"net_iface", isText, "", nil, "net", []string{"The network interface that shows at first."}},
	{"base_10_bitrate", isText, "Auto", autoNames, "net", []string{"Count 1 Kbps as 1000 bits.", "", "\"Auto\" does what base_10_sizes says."}},
	{"show_battery", isBool, "true", nil, "cpu", []string{"Show the battery, where there is one."}},
	{"selected_battery", isText, "Auto", nil, "", onlyBtop},
	{"show_battery_watts", isBool, "true", nil, "cpu", []string{"Show the power of the battery."}},
	{"log_level", isText, "WARNING", []string{"ERROR", "WARNING", "INFO", "DEBUG"}, "", onlyBtop},
	{"save_config_on_exit", isBool, "true", nil, "general", []string{"Write btop.conf at the end when an option", "changed."}},
	{"nvml_measure_pcie_speeds", isBool, "true", nil, "", onlyBtop},
	{"rsmi_measure_pcie_speeds", isBool, "true", nil, "", onlyBtop},
	{"gpu_mirror_graph", isBool, "true", nil, "", onlyBtop},
	{"shown_gpus", isText, "nvidia amd intel apple", nil, "", onlyBtop},
	{"custom_gpu_name0", isText, "", nil, "", onlyBtop},
	{"custom_gpu_name1", isText, "", nil, "", onlyBtop},
	{"custom_gpu_name2", isText, "", nil, "", onlyBtop},
	{"custom_gpu_name3", isText, "", nil, "", onlyBtop},
	{"custom_gpu_name4", isText, "", nil, "", onlyBtop},
	{"custom_gpu_name5", isText, "", nil, "", onlyBtop},
}

// The limits of the time between two frames, in milliseconds.
const (
	minUpdate = 100
	maxUpdate = 86400000
)

// header is the first line of btop.conf. btop writes the file again when the
// line names another release.
const header = "#? Config file for btop v.1.4.8"

// maxConfig is the most bytes of btop.conf or of a theme that btop reads.
const maxConfig = 1 << 20

// config holds the options and their file.
type config struct {
	inv *applet.Invocation
	// path is the file, or "" when there is no place for one.
	path string
	// own says that path is the file in the folder of btop, which btop makes
	// when it is not there.
	own  bool
	vals map[string]string
	nums map[string]int
	// unknown holds the lines of options that hail does not know, such as
	// those of a later btop.
	unknown []string
	// changed says that the file does not hold what vals holds.
	changed bool
}

// newConfig returns the default options, whose file is the file p.
func newConfig(inv *applet.Invocation, p string) *config {
	c := &config{inv: inv, path: p}
	c.reset()
	return c
}

// reset gives each option its default.
func (c *config) reset() {
	c.vals, c.nums, c.unknown = make(map[string]string, len(options)), make(map[string]int), nil
	for _, o := range options {
		c.store(o, o.def)
	}
}

// find returns the option name.
func find(name string) (option, bool) {
	i := slices.IndexFunc(options, func(o option) bool { return o.name == name })
	if i < 0 {
		return option{}, false
	}
	return options[i], true
}

// check returns the value v of the option o as btop keeps it, and whether
// it is a value of o.
func (o option) check(v string) (string, bool) {
	switch o.kind {
	case isBool:
		// btop writes true, and an older one wrote True.
		switch v {
		case "true", "True":
			return "true", true
		case "false", "False":
			return "false", true
		}
		return "", false
	case isNumber:
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return "", false
		}
		if o.name == "update_ms" {
			n = min(max(n, minUpdate), maxUpdate)
		}
		return strconv.Itoa(n), true
	}
	if o.values != nil {
		return v, slices.Contains(o.values, v)
	}
	switch o.name {
	case "shown_boxes":
		for _, b := range strings.Fields(v) {
			if !isBox(b) && !strings.HasPrefix(b, "gpu") {
				return "", false
			}
		}
	case "presets":
		if _, ok := parsePresets(v); !ok {
			return "", false
		}
	}
	// A quote would end the value in the file.
	return v, !strings.ContainsAny(v, "\"\n\r")
}

// isBox reports whether name is a box that hail has.
func isBox(name string) bool {
	return slices.Contains([]string{"cpu", "mem", "net", "proc"}, name)
}

// store keeps the value v of the option o.
func (c *config) store(o option, v string) {
	c.vals[o.name] = v
	if o.kind == isNumber {
		c.nums[o.name], _ = strconv.Atoi(v)
	}
}

// set gives the option name the value v. It returns false for a value that
// is wrong, and then changes nothing.
func (c *config) set(name, v string) bool {
	o, ok := find(name)
	if !ok {
		return false
	}
	if v, ok = o.check(v); !ok {
		return false
	}
	if c.vals[name] != v {
		c.store(o, v)
		c.changed = true
	}
	return true
}

// text, on and number return the value of the option name.
func (c *config) text(name string) string { return c.vals[name] }

func (c *config) on(name string) bool { return c.vals[name] == "true" }

func (c *config) number(name string) int { return c.nums[name] }

// flip turns the option name around.
func (c *config) flip(name string) {
	c.set(name, strconv.FormatBool(!c.on(name)))
}

// read reads the file. A file that is not there gives the defaults, and is
// written at the end. An option with a wrong value keeps its default.
func (c *config) read() error {
	c.reset()
	c.changed = true
	if c.path == "" {
		return nil
	}
	b, err := readFile(c.inv, c.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	c.parse(string(b))
	return nil
}

// parse reads the text of the file.
func (c *config) parse(text string) {
	first, _, _ := strings.Cut(text, "\n")
	c.changed = strings.TrimSpace(first) != header
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		name, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		o, known := find(name)
		if !known {
			c.unknown = append(c.unknown, line)
			continue
		}
		if v, ok := o.check(unquote(v)); ok {
			c.store(o, v)
		} else {
			c.changed = true
		}
	}
}

// unquote returns the value v of a line: the text between the quotes, or the
// first word.
func unquote(v string) string {
	v = strings.TrimSpace(v)
	if s, ok := strings.CutPrefix(v, `"`); ok {
		s, _, _ = strings.Cut(s, `"`)
		return s
	}
	if f := strings.Fields(v); len(f) > 0 {
		return f[0]
	}
	return ""
}

// format returns the text of the file. The words that explain an option are
// those of hail.
func (c *config) format() string {
	var b strings.Builder
	b.WriteString(header + "\n")
	for _, o := range options {
		b.WriteString("\n")
		for _, h := range o.help {
			if h != "" {
				b.WriteString("#* " + h + "\n")
			}
		}
		if o.values != nil {
			b.WriteString("#* The values are \"" + strings.Join(o.values, `", "`) + "\".\n")
		}
		v := c.vals[o.name]
		if o.kind == isText {
			v = `"` + v + `"`
		}
		b.WriteString(o.name + " = " + v + "\n")
	}
	for _, l := range c.unknown {
		b.WriteString("\n" + l + "\n")
	}
	return b.String()
}

// save writes the file, when it is old and the options let btop write it.
func (c *config) save() error {
	if c.path == "" || !c.changed || !c.on("save_config_on_exit") {
		return nil
	}
	if c.own {
		// The folder .config, and that of btop in it.
		for _, d := range []string{path.Dir(path.Dir(c.path)), path.Dir(c.path)} {
			if err := makeDir(c.inv, d); err != nil {
				return err
			}
		}
	}
	f, err := c.inv.OpenFile(c.path, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
	if err != nil {
		return err
	}
	_, err = f.Write([]byte(c.format()))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	c.changed = err != nil
	return err
}

// place is what a preset says about one box.
type place struct {
	box    string
	other  bool
	symbol string
}

// maxPresets is the most presets of the option presets.
const maxPresets = 9

// parsePresets reads the option presets. It returns false for a text with an
// error.
func parsePresets(s string) ([][]place, bool) {
	var list [][]place
	for _, preset := range strings.Fields(s) {
		var ps []place
		for _, item := range strings.Split(preset, ",") {
			f := strings.Split(item, ":")
			if len(f) != 3 || f[1] != "0" && f[1] != "1" || !slices.Contains(boxSymbolNames, f[2]) {
				return nil, false
			}
			if strings.HasPrefix(f[0], "gpu") {
				continue
			}
			if !isBox(f[0]) {
				return nil, false
			}
			ps = append(ps, place{f[0], f[1] == "1", f[2]})
		}
		if len(ps) > 0 {
			list = append(list, ps)
		}
	}
	return list, len(list) <= maxPresets
}

// presets returns the presets, of which the first one is that of btop with
// each box.
func (c *config) presets() [][]place {
	list, _ := parsePresets(c.text("presets"))
	return append([][]place{{{"cpu", false, "default"}, {"mem", false, "default"}, {"net", false, "default"}, {"proc", false, "default"}}}, list...)
}

// allowed reports whether the option disable_presets leaves the preset n.
func (c *config) allowed(n int) bool {
	switch c.text("disable_presets") {
	case "All":
		return false
	case "Default":
		return n != 0
	case "Custom":
		return n == 0
	}
	return true
}

// places names the option that puts each box in its other place.
var places = map[string]string{"cpu": "cpu_bottom", "mem": "mem_below_net", "proc": "proc_left"}

// apply takes the preset ps.
func (c *config) apply(ps []place) {
	var boxes []string
	for _, p := range ps {
		boxes = append(boxes, p.box)
		if name, ok := places[p.box]; ok {
			c.set(name, strconv.FormatBool(p.other))
		}
		c.set("graph_symbol_"+p.box, p.symbol)
	}
	c.set("shown_boxes", strings.Join(boxes, " "))
}

// shown reports whether the box name shows.
func (c *config) shown(name string) bool {
	return slices.Contains(strings.Fields(c.text("shown_boxes")), name)
}

// toggle shows the box name, or hides it.
func (c *config) toggle(name string) {
	boxes := strings.Fields(c.text("shown_boxes"))
	if i := slices.Index(boxes, name); i >= 0 {
		boxes = slices.Delete(boxes, i, i+1)
	} else {
		boxes = append(boxes, name)
	}
	c.set("shown_boxes", strings.Join(boxes, " "))
}

// symbols returns the symbols of the graphs of the box name.
func (c *config) symbols(name string, tty bool) string {
	if tty {
		return "tty"
	}
	if s := c.text("graph_symbol_" + name); s != "default" {
		return s
	}
	return c.text("graph_symbol")
}
