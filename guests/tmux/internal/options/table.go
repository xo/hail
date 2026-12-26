/*
 * Copyright (c) 2011 Nicholas Marriott <nicholas.marriott@gmail.com>
 *
 * Permission to use, copy, modify, and distribute this software for any
 * purpose with or without fee is hereby granted, provided that the above
 * copyright notice and this permission notice appear in all copies.
 *
 * THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
 * WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
 * MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
 * ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
 * WHATSOEVER RESULTING FROM LOSS OF MIND, USE, DATA OR PROFITS, WHETHER
 * IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING
 * OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
 */

// This file has the table of the options, from options-table.c of tmux (D107).

package options

import (
	"iter"
	"math"
	"runtime"

	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/key"
)

// Type is the type of the value of an option.
type Type uint8

// The types of a value.
const (
	TypeString Type = iota
	TypeNumber
	TypeKey
	TypeColour
	TypeFlag
	TypeChoice
	TypeCommand
)

// Scope is a set of places that can have an option.
type Scope uint8

// The places of an option. ScopeNone is the result of an error.
const (
	ScopeNone   Scope = 0
	ScopeServer Scope = 1 << (iota - 1)
	ScopeSession
	ScopeWindow
	ScopePane
)

// Flags is a set of properties of an option.
type Flags uint8

// The properties of an option.
const (
	IsArray Flags = 1 << iota
	IsHook
	// IsStyle says that the text is a style, and IsColour a colour.
	IsStyle
	IsColour
)

// Definition describes an option of the table.
type Definition struct {
	Name  string
	Type  Type
	Scope Scope
	Flags Flags

	// Minimum and Maximum limit the value of TypeNumber.
	Minimum, Maximum int64
	// Choices are the names of the values of TypeChoice, which are numbers
	// from 0.
	Choices []string

	// Default is the first value of a text, a command or an array.
	Default string
	// DefaultNumber is the first value of every other type.
	DefaultNumber int64
	// DefaultArray are the first items of an array without a Default.
	DefaultArray []string

	// Separator goes before a text that is added to the value. For an array,
	// each of its characters ends an item, and without it a text is one item.
	Separator string
	// Pattern is what a text must match, or empty.
	Pattern string

	// Text describes the option for the user.
	Text string
	// Unit is the unit of a number, or empty.
	Unit string
}

// Definitions returns the options of the table in order. The caller must not
// change them.
func Definitions() iter.Seq[*Definition] {
	return func(yield func(*Definition) bool) {
		for i := range table {
			if table[i].exists() && !yield(&table[i]) {
				return
			}
		}
	}
}

// exists reports whether this system has the option. A C tmux without utempter
// has no option utmp (D112), and Windows has no list of the users.
func (d *Definition) exists() bool { return d.Name != "utmp" || runtime.GOOS != "windows" }

// Lookup returns the option with exactly this name, or nil.
func Lookup(name string) *Definition {
	for i := range table {
		if table[i].Name == name && table[i].exists() {
			return &table[i]
		}
	}
	return nil
}

// otherNames holds the old names of options.
var otherNames = [...]struct{ from, to string }{
	{"display-panes-color", "display-panes-colour"},
	{"display-panes-active-color", "display-panes-active-colour"},
	{"clock-mode-color", "clock-mode-colour"},
	{"cursor-color", "cursor-colour"},
	{"copy-mode-cursor-color", "copy-mode-cursor-colour"},
	{"prompt-cursor-color", "prompt-cursor-colour"},
	{"prompt-command-cursor-color", "prompt-command-cursor-colour"},
	{"pane-colors", "pane-colours"},
}

// table holds the options in the order of C. A script made it from the reference,
// and a test compares the two.
var table = [...]Definition{
	// Server options.
	{
		Name:          "ambiguous-width",
		Type:          TypeNumber,
		Scope:         ScopeServer,
		Minimum:       1,
		Maximum:       2,
		DefaultNumber: 1,
		Text:          "Width of characters with ambiguous East Asian width.",
	},
	{
		Name:          "backspace",
		Type:          TypeKey,
		Scope:         ScopeServer,
		DefaultNumber: 0x7f,
		Text:          "The key to send for backspace.",
	},
	{
		Name:          "buffer-limit",
		Type:          TypeNumber,
		Scope:         ScopeServer,
		Minimum:       1,
		Maximum:       math.MaxInt32,
		DefaultNumber: 50,
		Text:          "The maximum number of automatic buffers. When this is reached, the oldest buffer is deleted.",
	},
	{
		Name:          "clear-on-attach",
		Type:          TypeFlag,
		Scope:         ScopeServer,
		DefaultNumber: 1,
		Text: "Whether to use the alternate screen and clear it when a client is attached. When disabled, " +
			"tmux does not enter the alternate screen on attach so terminal content before tmux remains in " +
			"scrollback.",
	},
	{
		Name:  "command-alias",
		Type:  TypeString,
		Scope: ScopeServer,
		Flags: IsArray,
		Default: "split-pane=split-window,splitp=split-window,server-info=show-messages -JT,info=show-messages " +
			"-JT,choose-window=choose-tree -w,choose-session=choose-tree -s,help=list-commands -h",
		Separator: ",",
		Text:      "Array of command aliases. Each entry is an alias and a command separated by '='.",
	},
	{
		Name:      "codepoint-widths",
		Type:      TypeString,
		Scope:     ScopeServer,
		Flags:     IsArray,
		Separator: ",",
		Text:      "Array of override widths for Unicode codepoints.",
	},
	{
		Name:  "copy-command",
		Type:  TypeString,
		Scope: ScopeServer,
		Text:  "Shell command run when text is copied. If empty, no command is run.",
	},
	{
		Name:  "cursor-colour",
		Type:  TypeString,
		Scope: ScopeWindow | ScopePane,
		Flags: IsColour,
		Text:  "Colour of the cursor.",
	},
	{
		Name:    "cursor-style",
		Type:    TypeChoice,
		Scope:   ScopeWindow | ScopePane,
		Choices: []string{"default", "blinking-block", "block", "blinking-underline", "underline", "blinking-bar", "bar"},
		Text:    "Style of the cursor.",
	},
	{
		Name:    "default-client-command",
		Type:    TypeCommand,
		Scope:   ScopeServer,
		Default: "new-session",
		Text:    "Default command to run when tmux is run without a command.",
	},
	{
		Name:    "default-terminal",
		Type:    TypeString,
		Scope:   ScopeServer,
		Default: "tmux-256color",
		Text:    "Default for the 'TERM' environment variable.",
	},
	{
		Name:  "disable-backoff",
		Type:  TypeFlag,
		Scope: ScopeServer,
		Text:  "Whether to disable output backoff for slow clients.",
	},
	{
		Name:    "editor",
		Type:    TypeString,
		Scope:   ScopeServer,
		Default: "/usr/bin/vi",
		Text:    "Editor run to edit files.",
	},
	{
		Name:          "escape-time",
		Type:          TypeNumber,
		Scope:         ScopeServer,
		Minimum:       0,
		Maximum:       math.MaxInt32,
		DefaultNumber: 10,
		Text:          "Time to wait before assuming a key is Escape.",
		Unit:          "milliseconds",
	},
	{
		Name:          "exit-empty",
		Type:          TypeFlag,
		Scope:         ScopeServer,
		DefaultNumber: 1,
		Text:          "Whether the server should exit if there are no sessions.",
	},
	{
		Name:  "exit-unattached",
		Type:  TypeFlag,
		Scope: ScopeServer,
		Text:  "Whether the server should exit if there are no attached clients.",
	},
	{
		Name:    "extended-keys",
		Type:    TypeChoice,
		Scope:   ScopeServer,
		Choices: []string{"off", "on", "always"},
		Text:    "Whether to request extended key sequences from terminals that support it.",
	},
	{
		Name:          "extended-keys-format",
		Type:          TypeChoice,
		Scope:         ScopeServer,
		Choices:       []string{"csi-u", "xterm"},
		DefaultNumber: 1,
		Text:          "The format of emitted extended key sequences.",
	},
	{
		Name:  "focus-events",
		Type:  TypeFlag,
		Scope: ScopeServer,
		Text:  "Whether to send focus events to applications.",
	},
	{
		Name:          "get-clipboard",
		Type:          TypeChoice,
		Scope:         ScopeServer,
		Choices:       []string{"off", "buffer", "request", "both"},
		DefaultNumber: 1,
		Text: "When an application requests the clipboard, whether to ignore the request ('off'); respond " +
			"with the newest buffer ('buffer'); request the clipboard from the most recently used terminal " +
			"('request'); or to request the clipboard, create a buffer, and send it to the application " +
			"('both').",
	},
	{
		Name:  "history-file",
		Type:  TypeString,
		Scope: ScopeServer,
		Text:  "Location of the command prompt history file. Empty does not write a history file.",
	},
	{
		Name:          "image-size-limit",
		Type:          TypeNumber,
		Scope:         ScopeServer,
		Minimum:       1,
		Maximum:       math.MaxUint32,
		DefaultNumber: 67108864,
		Text:          "Maximum size of an uploaded or decoded image.",
		Unit:          "bytes",
	},
	{
		Name:          "image-total-count-limit",
		Type:          TypeNumber,
		Scope:         ScopeServer,
		Minimum:       1,
		Maximum:       math.MaxInt32,
		DefaultNumber: 1000,
		Text:          "Maximum number of stored images.",
	},
	{
		Name:          "image-total-size-limit",
		Type:          TypeNumber,
		Scope:         ScopeServer,
		Minimum:       1,
		Maximum:       math.MaxUint32,
		DefaultNumber: 1073741824,
		Text:          "Maximum total image pixel memory.",
		Unit:          "bytes",
	},
	{
		Name:          "input-buffer-size",
		Type:          TypeNumber,
		Scope:         ScopeServer,
		Minimum:       1048576,
		Maximum:       math.MaxUint32,
		DefaultNumber: 1048576,
		Text:          "Number of bytes accepted in a single input before dropping.",
	},
	{
		Name:      "menu-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "bg=themedarkgrey,fg=themewhite",
		Separator: ",",
		Text:      "Default style of menu.",
	},
	{
		Name:      "menu-selected-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "bg=themeyellow,fg=themeblack",
		Separator: ",",
		Text:      "Default style of selected menu item.",
	},
	{
		Name:      "menu-border-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "bg=themedarkgrey,fg=themelightgrey",
		Separator: ",",
		Text:      "Default style of menu borders.",
	},
	{
		Name:    "menu-border-lines",
		Type:    TypeChoice,
		Scope:   ScopeWindow,
		Choices: []string{"single", "double", "heavy", "simple", "rounded", "padded", "none"},
		Text: "Type of characters used to draw menu border lines. Some of these are only supported on " +
			"terminals with UTF-8 support.",
	},
	{
		Name:          "message-limit",
		Type:          TypeNumber,
		Scope:         ScopeServer,
		Minimum:       0,
		Maximum:       math.MaxInt32,
		DefaultNumber: 1000,
		Text:          "Maximum number of server messages to keep.",
	},
	{
		Name:    "prefix-timeout",
		Type:    TypeNumber,
		Scope:   ScopeServer,
		Minimum: 0,
		Maximum: math.MaxInt32,
		Text:    "The timeout for the prefix key if no subsequent key is pressed. Zero means disabled.",
		Unit:    "milliseconds",
	},
	{
		Name:          "prompt-history-limit",
		Type:          TypeNumber,
		Scope:         ScopeServer,
		Minimum:       0,
		Maximum:       math.MaxInt32,
		DefaultNumber: 100,
		Text:          "Maximum number of commands to keep in history.",
	},
	{
		Name:          "set-clipboard",
		Type:          TypeChoice,
		Scope:         ScopeServer,
		Choices:       []string{"off", "external", "on"},
		DefaultNumber: 1,
		Text: "Whether to attempt to set the system clipboard ('on' or 'external') and whether to allow " +
			"applications to create paste buffers with an escape sequence ('on' only).",
	},
	{
		Name:      "terminal-overrides",
		Type:      TypeString,
		Scope:     ScopeServer,
		Flags:     IsArray,
		Default:   "linux*:AX@",
		Separator: ",",
		Text:      "List of terminal capabilities overrides.",
	},
	{
		Name:      "terminal-features",
		Type:      TypeString,
		Scope:     ScopeServer,
		Flags:     IsArray,
		Default:   "xterm*:clipboard:ccolour:cstyle:focus:title,screen*:title,rxvt*:ignorefkeys",
		Separator: ",",
		Text:      "List of terminal features, used if they cannot be automatically detected.",
	},
	{
		Name:    "theme",
		Type:    TypeChoice,
		Scope:   ScopeServer,
		Choices: []string{"detect", "terminal", "light", "dark"},
		Text:    "Whether tmux should detect the terminal theme, use terminal ANSI colours, or force the light or dark theme.",
	},
	{
		Name:    "dark-theme-black",
		Type:    TypeString,
		Scope:   ScopeServer,
		Flags:   IsColour,
		Default: "#{?#{e|>=:#{client_colours},256},gray5,black}",
		Text:    "Dark theme colour for black.",
	},
	{
		Name:    "dark-theme-white",
		Type:    TypeString,
		Scope:   ScopeServer,
		Flags:   IsColour,
		Default: "#{?#{e|>=:#{client_colours},256},gray90,white}",
		Text:    "Dark theme colour for white.",
	},
	{
		Name:    "dark-theme-light-grey",
		Type:    TypeString,
		Scope:   ScopeServer,
		Flags:   IsColour,
		Default: "#{?#{e|>=:#{client_colours},256},gray70,white}",
		Text:    "Dark theme colour for light grey.",
	},
	{
		Name:    "dark-theme-dark-grey",
		Type:    TypeString,
		Scope:   ScopeServer,
		Flags:   IsColour,
		Default: "#{?#{e|>=:#{client_colours},256},gray15,black}",
		Text:    "Dark theme colour for dark grey.",
	},
	{
		Name:    "dark-theme-green",
		Type:    TypeString,
		Scope:   ScopeServer,
		Flags:   IsColour,
		Default: "#{?#{e|>=:#{client_colours},256},yellowgreen,green}",
		Text:    "Dark theme colour for green.",
	},
	{
		Name:    "dark-theme-yellow",
		Type:    TypeString,
		Scope:   ScopeServer,
		Flags:   IsColour,
		Default: "#{?#{e|>=:#{client_colours},256},darkgoldenrod,yellow}",
		Text:    "Dark theme colour for yellow.",
	},
	{
		Name:    "dark-theme-red",
		Type:    TypeString,
		Scope:   ScopeServer,
		Flags:   IsColour,
		Default: "#{?#{e|>=:#{client_colours},256},indianred,red}",
		Text:    "Dark theme colour for red.",
	},
	{
		Name:    "dark-theme-blue",
		Type:    TypeString,
		Scope:   ScopeServer,
		Flags:   IsColour,
		Default: "#{?#{e|>=:#{client_colours},256},skyblue3,blue}",
		Text:    "Dark theme colour for blue.",
	},
	{
		Name:    "dark-theme-cyan",
		Type:    TypeString,
		Scope:   ScopeServer,
		Flags:   IsColour,
		Default: "#{?#{e|>=:#{client_colours},256},cadetblue,cyan}",
		Text:    "Dark theme colour for cyan.",
	},
	{
		Name:    "dark-theme-magenta",
		Type:    TypeString,
		Scope:   ScopeServer,
		Flags:   IsColour,
		Default: "#{?#{e|>=:#{client_colours},256},mediumpurple,magenta}",
		Text:    "Dark theme colour for magenta.",
	},
	{
		Name:    "light-theme-black",
		Type:    TypeString,
		Scope:   ScopeServer,
		Flags:   IsColour,
		Default: "#{?#{e|>=:#{client_colours},256},gray95,black}",
		Text:    "Light theme colour for black.",
	},
	{
		Name:    "light-theme-white",
		Type:    TypeString,
		Scope:   ScopeServer,
		Flags:   IsColour,
		Default: "#{?#{e|>=:#{client_colours},256},gray10,white}",
		Text:    "Light theme colour for white.",
	},
	{
		Name:    "light-theme-light-grey",
		Type:    TypeString,
		Scope:   ScopeServer,
		Flags:   IsColour,
		Default: "#{?#{e|>=:#{client_colours},256},gray80,white}",
		Text:    "Light theme colour for light grey.",
	},
	{
		Name:    "light-theme-dark-grey",
		Type:    TypeString,
		Scope:   ScopeServer,
		Flags:   IsColour,
		Default: "#{?#{e|>=:#{client_colours},256},gray45,black}",
		Text:    "Light theme colour for dark grey.",
	},
	{
		Name:    "light-theme-green",
		Type:    TypeString,
		Scope:   ScopeServer,
		Flags:   IsColour,
		Default: "#{?#{e|>=:#{client_colours},256},seagreen,green}",
		Text:    "Light theme colour for green.",
	},
	{
		Name:    "light-theme-yellow",
		Type:    TypeString,
		Scope:   ScopeServer,
		Flags:   IsColour,
		Default: "#{?#{e|>=:#{client_colours},256},darkgoldenrod,yellow}",
		Text:    "Light theme colour for yellow.",
	},
	{
		Name:    "light-theme-red",
		Type:    TypeString,
		Scope:   ScopeServer,
		Flags:   IsColour,
		Default: "#{?#{e|>=:#{client_colours},256},indianred4,red}",
		Text:    "Light theme colour for red.",
	},
	{
		Name:    "light-theme-blue",
		Type:    TypeString,
		Scope:   ScopeServer,
		Flags:   IsColour,
		Default: "#{?#{e|>=:#{client_colours},256},steelblue,blue}",
		Text:    "Light theme colour for blue.",
	},
	{
		Name:    "light-theme-cyan",
		Type:    TypeString,
		Scope:   ScopeServer,
		Flags:   IsColour,
		Default: "#{?#{e|>=:#{client_colours},256},darkcyan,cyan}",
		Text:    "Light theme colour for cyan.",
	},
	{
		Name:    "light-theme-magenta",
		Type:    TypeString,
		Scope:   ScopeServer,
		Flags:   IsColour,
		Default: "#{?#{e|>=:#{client_colours},256},purple4,magenta}",
		Text:    "Light theme colour for magenta.",
	},
	{
		Name:          "unicode-cluster-width",
		Type:          TypeChoice,
		Scope:         ScopeServer,
		Choices:       []string{"1", "2", "separate"},
		DefaultNumber: 2,
		Text: "How to handle Unicode clusters such as Indic conjuncts: joined and one or two columns wide, or " +
			"each character separately.",
	},
	{
		Name:      "user-keys",
		Type:      TypeString,
		Scope:     ScopeServer,
		Flags:     IsArray,
		Separator: ",",
		Text:      "User key assignments. Each sequence in the list is translated into a key: 'User0', 'User1' and so on.",
	},
	// C has this option only when it is built with utempter, which the reference
	// is not. The port has it on each system but Windows (D112).
	{
		Name:          "utmp",
		Type:          TypeFlag,
		Scope:         ScopeServer,
		DefaultNumber: 1,
		Text:          "Whether to maintain utmp records.",
	},
	{
		Name:          "variation-selector-always-wide",
		Type:          TypeFlag,
		Scope:         ScopeServer,
		DefaultNumber: 1,
		Text:          "If the Unicode VS16 codepoint should always be treated as a wide character.",
	},
	// Session options.
	{
		Name:          "activity-action",
		Type:          TypeChoice,
		Scope:         ScopeSession,
		Choices:       []string{"none", "any", "current", "other"},
		DefaultNumber: 3,
		Text:          "Action to take on an activity alert.",
	},
	{
		Name:          "assume-paste-time",
		Type:          TypeNumber,
		Scope:         ScopeSession,
		Minimum:       0,
		Maximum:       math.MaxInt32,
		DefaultNumber: 1,
		Text:          "Maximum time between input to assume it is pasting rather than typing.",
		Unit:          "milliseconds",
	},
	{
		Name:    "base-index",
		Type:    TypeNumber,
		Scope:   ScopeSession,
		Minimum: 0,
		Maximum: math.MaxInt32,
		Text:    "Default index of the first window in each session.",
	},
	{
		Name:          "bell-action",
		Type:          TypeChoice,
		Scope:         ScopeSession,
		Choices:       []string{"none", "any", "current", "other"},
		DefaultNumber: 1,
		Text:          "Action to take on a bell alert.",
	},
	{
		Name:  "default-command",
		Type:  TypeString,
		Scope: ScopeSession,
		Text:  "Default command to run in new panes. If empty, a shell is started.",
	},
	{
		Name:    "default-shell",
		Type:    TypeString,
		Scope:   ScopeSession,
		Default: "/bin/sh",
		Text:    "Location of default shell.",
	},
	{
		Name:    "default-size",
		Type:    TypeString,
		Scope:   ScopeSession,
		Default: "80x24",
		Pattern: "[0-9]*x[0-9]*",
		Text:    "Initial size of new sessions.",
	},
	{
		Name:    "destroy-unattached",
		Type:    TypeChoice,
		Scope:   ScopeSession,
		Choices: []string{"off", "on", "keep-last", "keep-group"},
		Text:    "Whether to destroy sessions when they have no attached clients, or keep the last session whether in the group.",
	},
	{
		Name:          "detach-on-destroy",
		Type:          TypeChoice,
		Scope:         ScopeSession,
		Choices:       []string{"off", "on", "no-detached", "previous", "next"},
		DefaultNumber: 1,
		Text:          "Whether to detach when a session is destroyed, or switch the client to another session if any exist.",
	},
	{
		Name:          "display-time",
		Type:          TypeNumber,
		Scope:         ScopeSession,
		Minimum:       0,
		Maximum:       math.MaxInt32,
		DefaultNumber: 750,
		Text:          "Time for which status line messages should appear.",
		Unit:          "milliseconds",
	},
	{
		Name:  "focus-follows-mouse",
		Type:  TypeFlag,
		Scope: ScopeSession,
		Text:  "Whether moving the mouse into a pane selects it.",
	},
	{
		Name:          "history-limit",
		Type:          TypeNumber,
		Scope:         ScopeSession,
		Minimum:       0,
		Maximum:       math.MaxInt32,
		DefaultNumber: 2000,
		Text: "Maximum number of lines to keep in the history for each pane. If changed, the new value " +
			"applies only to new panes.",
		Unit: "lines",
	},
	{
		Name:    "initial-repeat-time",
		Type:    TypeNumber,
		Scope:   ScopeSession,
		Minimum: 0,
		Maximum: 2000000,
		Text: "Time to wait for a key binding to repeat the first time the key is pressed, if it is bound " +
			"with the '-r' flag. Subsequent presses use the 'repeat-time' option.",
		Unit: "milliseconds",
	},
	{
		Name:    "key-table",
		Type:    TypeString,
		Scope:   ScopeSession,
		Default: "root",
		Text:    "Default key table. Key presses are first looked up in this table.",
	},
	{
		Name:    "lock-after-time",
		Type:    TypeNumber,
		Scope:   ScopeSession,
		Minimum: 0,
		Maximum: math.MaxInt32,
		Text:    "Time after which a client is locked if not used.",
		Unit:    "seconds",
	},
	{
		Name:    "lock-command",
		Type:    TypeString,
		Scope:   ScopeSession,
		Default: lockCommand,
		Text:    "Shell command to run to lock a client.",
	},
	{
		Name:      "message-command-style",
		Type:      TypeString,
		Scope:     ScopeSession,
		Flags:     IsStyle,
		Default:   "bg=themeblack,fg=themeyellow,#{?#{m/r:(^|#,)IS(PANE|MODE)($|#,),#{prompt_flags}},,fill=themeblack}",
		Separator: ",",
		Text:      "Style of the command prompt when in command mode, if 'status-keys' is set to 'vi'.",
	},
	{
		Name:    "message-format",
		Type:    TypeString,
		Scope:   ScopeSession,
		Default: "#[#{?#{command_prompt},#{E:message-command-style},#{E:message-style}}]#{message}",
		Text:    "Format string for the prompt and message area. The '#{message}' placeholder is replaced with the content.",
	},
	{
		Name:    "message-line",
		Type:    TypeChoice,
		Scope:   ScopeSession,
		Choices: []string{"0", "1", "2", "3", "4"},
		Text:    "Position (line) of messages and the command prompt.",
	},
	{
		Name:      "message-style",
		Type:      TypeString,
		Scope:     ScopeSession,
		Flags:     IsStyle,
		Default:   "bg=themeyellow,fg=themeblack,#{?#{m/r:(^|#,)IS(PANE|MODE)($|#,),#{prompt_flags}},,fill=themeyellow}",
		Separator: ",",
		Text: "Style of messages and the command prompt. A 'fill' attribute controls background clearing and " +
			"a 'width' attribute (fixed or percentage) constrains the prompt area width.",
	},
	{
		Name:          "mouse",
		Type:          TypeFlag,
		Scope:         ScopeSession,
		DefaultNumber: 1,
		Text: "Whether the mouse is recognised and mouse key bindings are executed. Applications inside panes " +
			"can use the mouse even when 'off'.",
	},
	{
		Name:  "mouse-pointer",
		Type:  TypeFlag,
		Scope: ScopeSession,
		Text:  "Whether to change the mouse pointer shape on terminals that support it.",
	},
	{
		Name:          "prefix",
		Type:          TypeKey,
		Scope:         ScopeSession,
		DefaultNumber: int64(key.Ctrl | 'b'),
		Text:          "The prefix key.",
	},
	{
		Name:          "prefix2",
		Type:          TypeKey,
		Scope:         ScopeSession,
		DefaultNumber: int64(key.None),
		Text:          "A second prefix key.",
	},
	{
		Name:  "renumber-windows",
		Type:  TypeFlag,
		Scope: ScopeSession,
		Text:  "Whether windows are automatically renumbered rather than leaving gaps.",
	},
	{
		Name:          "repeat-time",
		Type:          TypeNumber,
		Scope:         ScopeSession,
		Minimum:       0,
		Maximum:       2000000,
		DefaultNumber: 500,
		Text:          "Time to wait for a key binding to repeat, if it is bound with the '-r' flag.",
		Unit:          "milliseconds",
	},
	{
		Name:  "set-titles",
		Type:  TypeFlag,
		Scope: ScopeSession,
		Text:  "Whether to set the terminal title, if supported.",
	},
	{
		Name:    "set-titles-string",
		Type:    TypeString,
		Scope:   ScopeSession,
		Default: "#S:#I:#W - \"#T\" #{session_alerts}",
		Text:    "Format of the terminal title to set.",
	},
	{
		Name:    "side-status",
		Type:    TypeChoice,
		Scope:   ScopeSession,
		Choices: []string{"off", "left", "right"},
		Text:    "Whether to draw a vertical status line at the left or right of the terminal.",
	},
	{
		Name:  "side-status-format",
		Type:  TypeString,
		Scope: ScopeSession,
		Default: "#[list=on]#[list=left-marker]#[acs]-#[noacs]#[nl]#[list=right-marker]#[acs].#[noacs]#[nl]" +
			"#{?#{e|>:#{server_sessions},1},#{S:#[range=session|#{session_id}]#{session_name}#[norange]#[nl]" +
			"#{?#{==:#{session_name},#{client_session}},#{W:#[acs fg=themelightgrey]" +
			"#{?window_end_flag,mq,tq}+#[noacs default] #[range=window|#{window_index} " +
			"#{E:window-status-style}]#I:#W#{?window_flags,#{window_flags}, }#[norange default]#[nl]," +
			"#[acs fg=themelightgrey]#{?window_end_flag,mq,tq}+#[noacs default] " +
			"#[range=window|#{window_index} list=focus #{?#{!=:#{E:window-status-current-style},default}," +
			"#{E:window-status-current-style},#{E:window-status-style}}]#I:#W" +
			"#{?window_flags,#{window_flags}, }#[norange list=on default]#[nl]},}},#{W:" +
			"#[range=window|#{window_index} #{E:window-status-style}]#I:#W#{?window_flags,#{window_flags}, }" +
			"#[norange default]#[nl],#[range=window|#{window_index} list=focus #{?#{!=:" +
			"#{E:window-status-current-style},default},#{E:window-status-current-style}," +
			"#{E:window-status-style}}]#I:#W#{?window_flags,#{window_flags}, }#[norange list=on default]" +
			"#[nl]}}",
		Text: "Format for the side status line.",
	},
	{
		Name:      "side-status-style",
		Type:      TypeString,
		Scope:     ScopeSession,
		Flags:     IsStyle,
		Default:   "fg=themegreen",
		Separator: ",",
		Text:      "Style of the side status line.",
	},
	{
		Name:          "side-status-width",
		Type:          TypeNumber,
		Scope:         ScopeSession,
		Minimum:       1,
		Maximum:       math.MaxInt16,
		DefaultNumber: 14,
		Text:          "Width of the side status line.",
	},
	{
		Name:          "silence-action",
		Type:          TypeChoice,
		Scope:         ScopeSession,
		Choices:       []string{"none", "any", "current", "other"},
		DefaultNumber: 3,
		Text:          "Action to take on a silence alert.",
	},
	{
		Name:          "status",
		Type:          TypeChoice,
		Scope:         ScopeSession,
		Choices:       []string{"off", "on", "2", "3", "4", "5"},
		DefaultNumber: 1,
		Text:          "Number of lines in the status line.",
	},
	{
		Name:          "status-bg",
		Type:          TypeColour,
		Scope:         ScopeSession,
		DefaultNumber: int64(colour.Default),
		Text:          "Background colour of the status line. This option is deprecated, use 'status-style' instead.",
	},
	{
		Name:          "status-fg",
		Type:          TypeColour,
		Scope:         ScopeSession,
		DefaultNumber: int64(colour.Default),
		Text:          "Foreground colour of the status line. This option is deprecated, use 'status-style' instead.",
	},
	{
		Name:  "status-format",
		Type:  TypeString,
		Scope: ScopeSession,
		Flags: IsArray,
		DefaultArray: []string{
			"#[align=left range=left #{E:status-left-style}]" +
				"#[push-default]#{T;=/#{status-left-length}:status-left}#[pop-default]#[norange default]" +
				"#[list=on align=#{status-justify}]#[list=left-marker]<#[list=right-marker]>#[list=on]#{W:" +
				"#[range=window|#{window_index} #{E:window-status-style}#{?#{&&:#{window_last_flag},#{!=:" +
				"#{E:window-status-last-style},default}}, #{E:window-status-last-style},}" +
				"#{?#{&&:#{window_bell_flag},#{!=:#{E:window-status-bell-style},default}}, " +
				"#{E:window-status-bell-style}," +
				"#{?#{&&:#{||:#{window_activity_flag},#{window_silence_flag}},#{!=:" +
				"#{E:window-status-activity-style},default}}, #{E:window-status-activity-style},}}]" +
				"#[push-default]#{T:window-status-format}#[pop-default]#[norange default]#{?loop_last_flag,," +
				"#{E:window-status-separator}},#[range=window|#{window_index} list=focus #{?#{!=:" +
				"#{E:window-status-current-style},default},#{E:window-status-current-style}," +
				"#{E:window-status-style}}#{?#{&&:#{window_last_flag},#{!=:" +
				"#{E:window-status-last-style},default}}, #{E:window-status-last-style},}" +
				"#{?#{&&:#{window_bell_flag},#{!=:#{E:window-status-bell-style},default}}, " +
				"#{E:window-status-bell-style}," +
				"#{?#{&&:#{||:#{window_activity_flag},#{window_silence_flag}},#{!=:" +
				"#{E:window-status-activity-style},default}}, #{E:window-status-activity-style},}}]" +
				"#[push-default]#{T:window-status-current-format}#[pop-default]#[norange list=on default]" +
				"#{?loop_last_flag,,#{E:window-status-separator}}}#[nolist align=right range=right " +
				"#{E:status-right-style}]#[push-default]#{T;=/#{status-right-length}:status-right}#[pop-default]" +
				"#[norange default]",
			"#[align=left]#{R: ,#{e|-:#{w;T;=/#{status-left-length}:status-left},3}}P: #[norange default]" +
				"#[list=on align=#{status-justify}]#[list=left-marker]<#[list=right-marker]>#[list=on]#{P:" +
				"#[range=pane|#{pane_id} #{E:pane-status-style}]#[push-default]#{T:window-pane-status-format}" +
				"#[pop-default]#[norange list=on default]#{?loop_last_flag,,#{E:window-status-separator}}," +
				"#[range=pane|#{pane_id} list=focus #{?#{!=:#{E:pane-status-current-style},default}," +
				"#{E:pane-status-current-style},#{E:pane-status-style}}]" +
				"#[push-default]#{T:window-pane-current-status-format}#[pop-default]#[norange list=on default]" +
				"#{?loop_last_flag,,#{E:window-status-separator}}}",
			"#[align=left]#{R: ,#{e|-:#{w;T;=/#{status-left-length}:status-left},3}}S: #[norange default]" +
				"#[list=on align=#{status-justify}]#[list=left-marker]<#[list=right-marker]>#[list=on]#{S:" +
				"#[range=session|#{session_id} #{E:session-status-style}]#[push-default]#S#{q/h:session_alert}" +
				"#[pop-default]#[norange list=on default]  ,#[range=session|#{session_id} list=focus #{?#{!=:" +
				"#{E:session-status-current-style},default},#{E:session-status-current-style}," +
				"#{E:session-status-style}}]#[push-default]#S*#{q/h:session_alert}#[pop-default]" +
				"#[norange list=on default] }",
		},
		Separator: " ,",
		Text: "Formats for the status lines. Each array member is the format for one status line. The default " +
			"status line is made up of several components which may be configured individually with other " +
			"options such as 'status-left'.",
	},
	{
		Name:          "status-interval",
		Type:          TypeNumber,
		Scope:         ScopeSession,
		Minimum:       0,
		Maximum:       math.MaxInt32,
		DefaultNumber: 15,
		Text:          "Number of seconds between status line updates.",
		Unit:          "seconds",
	},
	{
		Name:    "status-justify",
		Type:    TypeChoice,
		Scope:   ScopeSession,
		Choices: []string{"left", "centre", "right", "absolute-centre"},
		Text:    "Position of the window list in the status line.",
	},
	{
		Name:    "status-keys",
		Type:    TypeChoice,
		Scope:   ScopeSession,
		Choices: []string{"emacs", "vi"},
		Text:    "Key set to use at the command prompt.",
	},
	{
		Name:    "status-left",
		Type:    TypeString,
		Scope:   ScopeSession,
		Default: "[#{session_name}] ",
		Text:    "Contents of the left side of the status line.",
	},
	{
		Name:          "status-left-length",
		Type:          TypeNumber,
		Scope:         ScopeSession,
		Minimum:       0,
		Maximum:       math.MaxInt16,
		DefaultNumber: 10,
		Text:          "Maximum width of the left side of the status line.",
	},
	{
		Name:      "status-left-style",
		Type:      TypeString,
		Scope:     ScopeSession,
		Flags:     IsStyle,
		Default:   "default",
		Separator: ",",
		Text:      "Style of the left side of the status line.",
	},
	{
		Name:          "status-position",
		Type:          TypeChoice,
		Scope:         ScopeSession,
		Choices:       []string{"top", "bottom"},
		DefaultNumber: 1,
		Text:          "Position of the status line.",
	},
	{
		Name:    "status-right",
		Type:    TypeString,
		Scope:   ScopeSession,
		Default: "#{?window_bigger,[#{window_offset_x}#,#{window_offset_y}] ,}\"#{=21:pane_title}\" %H:%M %d-%b-%y",
		Text:    "Contents of the right side of the status line.",
	},
	{
		Name:          "status-right-length",
		Type:          TypeNumber,
		Scope:         ScopeSession,
		Minimum:       0,
		Maximum:       math.MaxInt16,
		DefaultNumber: 40,
		Text:          "Maximum width of the right side of the status line.",
	},
	{
		Name:      "status-right-style",
		Type:      TypeString,
		Scope:     ScopeSession,
		Flags:     IsStyle,
		Default:   "default",
		Separator: ",",
		Text:      "Style of the right side of the status line.",
	},
	{
		Name:      "status-style",
		Type:      TypeString,
		Scope:     ScopeSession,
		Flags:     IsStyle,
		Default:   "bg=themegreen,fg=themeblack",
		Separator: ",",
		Text:      "Style of the status line.",
	},
	{
		Name:      "pane-status-current-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "underscore",
		Separator: ",",
		Text:      "Style of the current pane in the status line.",
	},
	{
		Name:      "pane-status-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "default",
		Separator: ",",
		Text:      "Style of panes in the status line, except the current pane.",
	},
	{
		Name:  "prompt-completion-format",
		Type:  TypeString,
		Scope: ScopeSession,
		Default: "#[dim]#{?is_selected,#[reverse],}#{q/e:completion_prefix}#[default,bold,underscore]" +
			"#{?is_selected,#[reverse],}#{q/e:completion_suffix}",
		Text: "Format of each inline command prompt completion.",
	},
	{
		Name:  "prompt-cursor-colour",
		Type:  TypeString,
		Scope: ScopeSession,
		Flags: IsColour,
		Text:  "Colour of the cursor when in the command prompt.",
	},
	{
		Name:  "prompt-command-cursor-colour",
		Type:  TypeString,
		Scope: ScopeSession,
		Flags: IsColour,
		Text:  "Colour of the cursor in the command prompt when in command mode, if 'status-keys' is set to 'vi'.",
	},
	{
		Name:    "prompt-cursor-style",
		Type:    TypeChoice,
		Scope:   ScopeSession,
		Choices: []string{"default", "blinking-block", "block", "blinking-underline", "underline", "blinking-bar", "bar"},
		Text:    "Style of the cursor when in the command prompt.",
	},
	{
		Name:    "prompt-command-cursor-style",
		Type:    TypeChoice,
		Scope:   ScopeSession,
		Choices: []string{"default", "blinking-block", "block", "blinking-underline", "underline", "blinking-bar", "bar"},
		Text:    "Style of the cursor in the command prompt when in command mode, if 'status-keys' is set to 'vi'.",
	},
	{
		Name:      "session-status-current-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "underscore",
		Separator: ",",
		Text:      "Style of the current session in the status line.",
	},
	{
		Name:      "session-status-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "default",
		Separator: ",",
		Text:      "Style of sessions in the status line, except the current session.",
	},
	{
		Name:  "update-environment",
		Type:  TypeString,
		Scope: ScopeSession,
		Flags: IsArray,
		Default: "DISPLAY KRB5CCNAME MSYSTEM SSH_ASKPASS SSH_AUTH_SOCK SSH_AGENT_PID SSH_CONNECTION " +
			"WAYLAND_DISPLAY WINDOWID XAUTHORITY XDG_CURRENT_DESKTOP XDG_SESSION_DESKTOP XDG_SESSION_TYPE",
		Separator: " ,",
		Text:      "List of environment variables to update in the session environment when a client is attached.",
	},
	{
		Name:    "visual-activity",
		Type:    TypeChoice,
		Scope:   ScopeSession,
		Choices: []string{"off", "on", "both"},
		Text:    "How activity alerts should be shown: a message ('on'), a message and a bell ('both') or nothing ('off').",
	},
	{
		Name:    "visual-bell",
		Type:    TypeChoice,
		Scope:   ScopeSession,
		Choices: []string{"off", "on", "both"},
		Text:    "How bell alerts should be shown: a message ('on'), a message and a bell ('both') or nothing ('off').",
	},
	{
		Name:    "visual-silence",
		Type:    TypeChoice,
		Scope:   ScopeSession,
		Choices: []string{"off", "on", "both"},
		Text:    "How silence alerts should be shown: a message ('on'), a message and a bell ('both') or nothing ('off').",
	},
	{
		Name:    "word-separators",
		Type:    TypeString,
		Scope:   ScopeSession,
		Default: "!\"#$%&'()*+,-./:;<=>?@[\\]^`{|}~",
		Text:    "Characters considered to separate words; a space matches any character with the Unicode White_Space property.",
	},
	// Window options.
	{
		Name:  "aggressive-resize",
		Type:  TypeFlag,
		Scope: ScopeWindow,
		Text: "When 'window-size' is 'smallest', whether the maximum size of a window is the smallest " +
			"attached session where it is the current window ('on') or the smallest session it is linked to " +
			"('off').",
	},
	{
		Name:    "allow-passthrough",
		Type:    TypeChoice,
		Scope:   ScopeWindow | ScopePane,
		Choices: []string{"off", "on", "all"},
		Text: "Whether applications are allowed to use the escape sequence to bypass tmux. Can be 'off' " +
			"(disallowed), 'on' (allowed if the pane is visible), or 'all' (allowed even if the pane is " +
			"invisible).",
	},
	{
		Name:  "allow-rename",
		Type:  TypeFlag,
		Scope: ScopeWindow | ScopePane,
		Text:  "Whether applications are allowed to use the escape sequence to rename windows.",
	},
	{
		Name:          "allow-set-title",
		Type:          TypeFlag,
		Scope:         ScopeWindow | ScopePane,
		DefaultNumber: 1,
		Text:          "Whether applications are allowed to use the escape sequence to set the pane title.",
	},
	{
		Name:          "alternate-screen",
		Type:          TypeFlag,
		Scope:         ScopeWindow | ScopePane,
		DefaultNumber: 1,
		Text:          "Whether applications are allowed to use the alternate screen.",
	},
	{
		Name:          "automatic-rename",
		Type:          TypeFlag,
		Scope:         ScopeWindow,
		DefaultNumber: 1,
		Text:          "Whether windows are automatically renamed.",
	},
	{
		Name:    "automatic-rename-format",
		Type:    TypeString,
		Scope:   ScopeWindow,
		Default: "#{?pane_in_mode,[tmux],#{pane_current_command}}#{?pane_dead,[dead],}",
		Text:    "Format used to automatically rename windows.",
	},
	{
		Name:    "clock-mode-colour",
		Type:    TypeString,
		Scope:   ScopeWindow,
		Flags:   IsColour,
		Default: "themeblue",
		Text:    "Colour of the clock in clock mode.",
	},
	{
		Name:          "clock-mode-style",
		Type:          TypeChoice,
		Scope:         ScopeWindow,
		Choices:       []string{"12", "24", "12-with-seconds", "24-with-seconds"},
		DefaultNumber: 1,
		Text:          "Time format of the clock in clock mode.",
	},
	{
		Name:    "display-panes-active-colour",
		Type:    TypeString,
		Scope:   ScopeWindow,
		Flags:   IsColour,
		Default: "themered",
		Text:    "Colour of the active pane for 'display-panes'.",
	},
	{
		Name:      "display-panes-border-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "bg=themedarkgrey,fg=themelightgrey",
		Separator: ",",
		Text:      "Style of the pane borders in 'display-panes'.",
	},
	{
		Name:    "display-panes-colour",
		Type:    TypeString,
		Scope:   ScopeWindow,
		Flags:   IsColour,
		Default: "themeblue",
		Text:    "Colour of not active panes for 'display-panes'.",
	},
	{
		Name:    "display-panes-format",
		Type:    TypeString,
		Scope:   ScopeWindow,
		Default: "#[align=right]#{pane_unzoomed_width}x#{pane_unzoomed_height}",
		Text:    "Format of text shown by 'display-panes', expanded for each pane.",
	},
	{
		Name:          "display-panes-time",
		Type:          TypeNumber,
		Scope:         ScopeWindow,
		Minimum:       1,
		Maximum:       math.MaxInt32,
		DefaultNumber: 1000,
		Text:          "Time for which 'display-panes' should show pane numbers.",
		Unit:          "milliseconds",
	},
	{
		Name:  "copy-mode-cursor-colour",
		Type:  TypeString,
		Scope: ScopeWindow,
		Flags: IsColour,
		Text:  "Colour of the cursor in copy mode.",
	},
	{
		Name:    "copy-mode-cursor-style",
		Type:    TypeChoice,
		Scope:   ScopeWindow,
		Choices: []string{"inherit", "default", "blinking-block", "block", "blinking-underline", "underline", "blinking-bar", "bar"},
		Text:    "Style of the cursor in copy mode.",
	},
	{
		Name:      "copy-mode-match-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "bg=themecyan,fg=themeblack",
		Separator: ",",
		Text:      "Style of search matches in copy mode.",
	},
	{
		Name:      "copy-mode-current-match-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "bg=thememagenta,fg=themeblack",
		Separator: ",",
		Text:      "Style of the current search match in copy mode.",
	},
	{
		Name:      "copy-mode-mark-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "bg=themeyellow,fg=themeblack",
		Separator: ",",
		Text:      "Style of the marked line in copy mode.",
	},
	{
		Name:    "copy-mode-pointer-shape",
		Type:    TypeString,
		Scope:   ScopeWindow | ScopePane,
		Default: "xterm",
		Text:    "Format of the mouse pointer shape in copy mode.",
	},
	{
		Name:  "copy-mode-position-format",
		Type:  TypeString,
		Scope: ScopeWindow | ScopePane,
		Default: "#[align=right]#{t/p:top_line_time}" +
			"#{?#{e|>:#{top_line_time},0}, ,}[#{copy_position}/#{copy_position_limit}]" +
			"#{?search_timed_out, (timed out),#{?search_count_present, (" +
			"#{?#{==:#{search_count},0},0 matches,#{?search_count_partial,#{search_count}+ matches," +
			"#{?#{==:#{search_count},1},1 of 1 match," +
			"#{?search_count_current,#{search_count_current} of #{search_count} matches,#{search_count} matches}}}}),}}",
		Text: "Format of the position indicator in copy mode.",
	},
	{
		Name:      "copy-mode-position-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "#{E:mode-style}",
		Separator: ",",
		Text:      "Style of position indicator in copy mode.",
	},
	{
		Name:      "copy-mode-selection-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "#{E:mode-style}",
		Separator: ",",
		Text:      "Style of selection in copy mode.",
	},
	{
		Name:      "copy-mode-current-line-number-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "fg=themeyellow",
		Separator: ",",
		Text:      "Style of current line number in copy mode.",
	},
	{
		Name:      "copy-mode-current-line-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "default",
		Separator: ",",
		Text:      "Style of the line containing the cursor in copy mode.",
	},
	{
		Name:      "copy-mode-line-number-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "fg=themelightgrey,dim",
		Separator: ",",
		Text:      "Style of line numbers in copy mode.",
	},
	{
		Name:    "copy-mode-line-numbers",
		Type:    TypeChoice,
		Scope:   ScopeWindow,
		Choices: []string{"off", "default", "absolute", "relative", "hybrid"},
		Text:    "Line number mode in copy mode.",
	},
	{
		Name:  "copy-mode-keep-column",
		Type:  TypeFlag,
		Scope: ScopeWindow,
		Text:  "Keep the cursor column when moving vertically in copy mode.",
	},
	{
		Name:    "fill-character",
		Type:    TypeString,
		Scope:   ScopeWindow,
		Default: "#{?is_inside,#[bg=themedarkgrey] ,#[fg=themelightgrey]#[acs]~}",
		Text:    "Format used to fill unused parts of window.",
	},
	{
		Name:    "main-pane-height",
		Type:    TypeString,
		Scope:   ScopeWindow,
		Default: "24",
		Text:    "Height of the main pane in the 'main-horizontal' layout. This may be a percentage, for example '10%'.",
	},
	{
		Name:    "main-pane-width",
		Type:    TypeString,
		Scope:   ScopeWindow,
		Default: "80",
		Text:    "Width of the main pane in the 'main-vertical' layout. This may be a percentage, for example '10%'.",
	},
	{
		Name:    "mode-keys",
		Type:    TypeChoice,
		Scope:   ScopeWindow,
		Choices: []string{"emacs", "vi"},
		Text:    "Key set used in copy mode.",
	},
	{
		Name:      "mode-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "noattr,bg=themeyellow,fg=themeblack",
		Separator: ",",
		Text:      "Style of indicators and highlighting in modes.",
	},
	{
		Name:  "monitor-activity",
		Type:  TypeFlag,
		Scope: ScopeWindow,
		Text:  "Whether an alert is triggered by activity.",
	},
	{
		Name:          "monitor-bell",
		Type:          TypeFlag,
		Scope:         ScopeWindow,
		DefaultNumber: 1,
		Text:          "Whether an alert is triggered by a bell.",
	},
	{
		Name:    "monitor-silence",
		Type:    TypeNumber,
		Scope:   ScopeWindow,
		Minimum: 0,
		Maximum: math.MaxInt32,
		Text:    "Time after which an alert is triggered by silence. Zero means no alert.",
	},
	{
		Name:    "other-pane-height",
		Type:    TypeString,
		Scope:   ScopeWindow,
		Default: "0",
		Text:    "Height of the other panes in the 'main-horizontal' layout. This may be a percentage, for example '10%'.",
	},
	{
		Name:    "other-pane-width",
		Type:    TypeString,
		Scope:   ScopeWindow,
		Default: "0",
		Text:    "Height of the other panes in the 'main-vertical' layout. This may be a percentage, for example '10%'.",
	},
	{
		Name:  "pane-active-border-style",
		Type:  TypeString,
		Scope: ScopeWindow | ScopePane,
		Flags: IsStyle,
		Default: "fg=#{?pane_modal_flag,themeblue,#{?pane_marked,thememagenta,#{?synchronize-panes,themered," +
			"#{?pane_in_mode,themeyellow,themegreen}}}}",
		Separator: ",",
		Text:      "Style of the active pane border.",
	},
	{
		Name:    "pane-base-index",
		Type:    TypeNumber,
		Scope:   ScopeWindow,
		Minimum: 0,
		Maximum: math.MaxUint16,
		Text:    "Index of the first pane in each window.",
	},
	{
		Name:  "pane-border-format",
		Type:  TypeString,
		Scope: ScopeWindow | ScopePane,
		Default: "#{?pane_active,#[reverse],}#{pane_index}#[default] \"#{pane_title}\"#{?#{mouse},#[align=right]" +
			"#[range=control|7][#{?#{pane_floating_flag},t,f}]#[norange]#[range=control|8][" +
			"#{?#{window_zoomed_flag},u,z}]#[norange]#[range=control|9][x]#[norange],}",
		Text: "Format of text in the pane status lines.",
	},
	{
		Name:          "pane-border-indicators",
		Type:          TypeChoice,
		Scope:         ScopeWindow,
		Choices:       []string{"off", "colour", "arrows", "both"},
		DefaultNumber: 1,
		Text:          "Whether to indicate the active pane by colouring border or displaying arrow markers.",
	},
	{
		Name:    "pane-border-lines",
		Type:    TypeChoice,
		Scope:   ScopeWindow | ScopePane,
		Choices: []string{"single", "double", "heavy", "simple", "number", "spaces", "none", "rounded"},
		Text: "Type of characters used to draw pane border lines. Some of these are only supported on " +
			"terminals with UTF-8 support.",
	},
	{
		Name:    "pane-border-status",
		Type:    TypeChoice,
		Scope:   ScopeWindow | ScopePane,
		Choices: []string{"off", "top", "bottom", "top-floating", "bottom-floating"},
		Text:    "Position of the pane status lines.",
	},
	{
		Name:      "pane-border-style",
		Type:      TypeString,
		Scope:     ScopeWindow | ScopePane,
		Flags:     IsStyle,
		Default:   "fg=themelightgrey",
		Separator: ",",
		Text:      "Style of the pane status lines.",
	},
	{
		Name:    "pane-border-type",
		Type:    TypeChoice,
		Scope:   ScopeWindow,
		Choices: []string{"joined", "separate", "separate-active"},
		Text: "How pane borders are drawn: 'joined' shares borders between adjacent panes, 'separate' draws a " +
			"full border around each pane, 'separate-active' uses the same layout but only draws the border " +
			"around the active pane.",
	},
	{
		Name:      "pane-colours",
		Type:      TypeColour,
		Scope:     ScopeWindow | ScopePane,
		Flags:     IsArray,
		Separator: " ,",
		Text:      "The default colour palette for colours zero to 255.",
	},
	{
		Name:    "pane-scrollbars",
		Type:    TypeChoice,
		Scope:   ScopeWindow,
		Choices: []string{"off", "modal", "on", "auto-hide"},
		Text:    "Pane scrollbar state: off, on, modal, or auto-hide.",
	},
	{
		Name:          "pane-scrollbars-timeout",
		Type:          TypeNumber,
		Scope:         ScopeWindow,
		Minimum:       0,
		Maximum:       math.MaxInt32,
		DefaultNumber: 500,
		Text:          "Time before modal and auto-hide pane scrollbars disappear.",
		Unit:          "milliseconds",
	},
	{
		Name:      "pane-scrollbars-style",
		Type:      TypeString,
		Scope:     ScopeWindow | ScopePane,
		Flags:     IsStyle,
		Default:   "bg=themedarkgrey,fg=themelightgrey,width=1,pad=0",
		Separator: ",",
		Text:      "Style of the pane scrollbar.",
	},
	{
		Name:    "pane-scrollbars-position",
		Type:    TypeChoice,
		Scope:   ScopeWindow,
		Choices: []string{"right", "left"},
		Text:    "Pane scrollbar position.",
	},
	{
		Name:  "pointer-shape",
		Type:  TypeString,
		Scope: ScopeWindow | ScopePane,
		Default: "#{?#{&&:#{border_side},#{||:#{==:#{mouse_location},Border},#{==:#{mouse_location},SideStatusBorder}}}," +
			"#{?#{&&:#{pane_floating_flag},#{==:#{border_side},Top}},fleur," +
			"#{?#{||:#{==:#{border_side},Left},#{==:#{border_side},Right}},sb_h_double_arrow,sb_v_double_arrow}}," +
			"#{?#{&&:#{==:#{mouse_location},Pane},#{&&:#{mouse_meta},#{pane_floating_flag}}},fleur,left_ptr}}",
		Text: "Format of the mouse pointer shape.",
	},
	{
		Name:    "remain-on-exit",
		Type:    TypeChoice,
		Scope:   ScopeWindow | ScopePane,
		Choices: []string{"off", "on", "failed", "key", "failed-key"},
		Text: "Whether panes should remain ('on'), remain until a key is pressed after any exit ('key') or " +
			"after a failure ('failed-key'), or be automatically killed ('off' or 'failed') when the " +
			"program inside exits.",
	},
	{
		Name:  "remain-on-exit-format",
		Type:  TypeString,
		Scope: ScopeWindow | ScopePane,
		Default: "Pane is dead (#{?#{!=:#{pane_dead_status},},status #{pane_dead_status},}" +
			"#{?#{!=:#{pane_dead_signal},},signal #{pane_dead_signal},}, #{t:pane_dead_time})",
		Text: "Message shown after the program in a pane has exited, if remain-on-exit is enabled.",
	},
	{
		Name:          "scroll-on-clear",
		Type:          TypeFlag,
		Scope:         ScopeWindow | ScopePane,
		DefaultNumber: 1,
		Text:          "Whether the contents of the screen should be scrolled intohistory when clearing the whole screen.",
	},
	{
		Name:      "switch-mode-match-style",
		Type:      TypeString,
		Scope:     ScopeWindow | ScopePane,
		Flags:     IsStyle,
		Default:   "bg=cyan fg=black",
		Separator: ",",
		Text:      "Style of matched characters in switch mode.",
	},
	{
		Name:  "synchronize-panes",
		Type:  TypeFlag,
		Scope: ScopeWindow | ScopePane,
		Text:  "Whether typing should be sent to all panes simultaneously.",
	},
	{
		Name:          "tiled-layout-min-columns",
		Type:          TypeNumber,
		Scope:         ScopeWindow,
		Minimum:       1,
		Maximum:       math.MaxUint16,
		DefaultNumber: 1,
		Text:          "Minimum number of columns in the 'tiled' layout. ",
	},
	{
		Name:    "tiled-layout-max-columns",
		Type:    TypeNumber,
		Scope:   ScopeWindow,
		Minimum: 0,
		Maximum: math.MaxUint16,
		Text:    "Maximum number of columns in the 'tiled' layout. A value of 0 means no limit.",
	},
	{
		Name:      "tree-mode-border-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "bg=themedarkgrey,fg=themelightgrey",
		Separator: ",",
		Text:      "Style of borders in tree mode.",
	},
	{
		Name:    "tree-mode-preview-format",
		Type:    TypeString,
		Scope:   ScopeWindow | ScopePane,
		Default: "#{?pane_format,#{pane_index}:#{pane_title},#{window_index}:#{window_name}}",
		Text:    "Format of the preview indicator in tree mode.",
	},
	{
		Name:      "tree-mode-preview-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "fg=#{?#{||:#{&&:#{pane_format},#{pane_active}},#{&&:#{window_format},#{window_active}}},themered,themeblue}",
		Separator: ",",
		Text:      "Style of preview indicator in tree mode.",
	},
	{
		Name:      "tree-mode-selection-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "#{E:mode-style}",
		Separator: ",",
		Text:      "Style of the selected line in tree mode.",
	},
	{
		Name:      "window-active-style",
		Type:      TypeString,
		Scope:     ScopeWindow | ScopePane,
		Flags:     IsStyle,
		Default:   "default",
		Separator: ",",
		Text:      "Default style of the active pane.",
	},
	{
		Name:  "window-default-command",
		Type:  TypeString,
		Scope: ScopeWindow,
		Text:  "Default command to run in new panes. If set, overrides 'default-command'.",
	},
	{
		Name:    "window-pane-current-status-format",
		Type:    TypeString,
		Scope:   ScopeWindow,
		Default: "#P:[#T]#{?pane_flags,#{pane_flags}, }",
		Text:    "Format of the current window pane in the status line.",
	},
	{
		Name:    "window-pane-status-format",
		Type:    TypeString,
		Scope:   ScopeWindow,
		Default: "#P:[#T]#{?pane_flags,#{pane_flags}, }",
		Text:    "Format of window panes in the status line, except the current pane.",
	},
	{
		Name:          "window-size",
		Type:          TypeChoice,
		Scope:         ScopeWindow,
		Choices:       []string{"largest", "smallest", "manual", "latest"},
		DefaultNumber: 3,
		Text: "How window size is calculated. 'latest' uses the size of the most recently used client, " +
			"'largest' the largest client, 'smallest' the smallest client and 'manual' a size set by the " +
			"'resize-window' command.",
	},
	{
		Name:      "window-style",
		Type:      TypeString,
		Scope:     ScopeWindow | ScopePane,
		Flags:     IsStyle,
		Default:   "default",
		Separator: ",",
		Text:      "Default style of panes that are not the active pane.",
	},
	{
		Name:      "window-status-activity-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "reverse",
		Separator: ",",
		Text:      "Style of windows in the status line with an activity alert.",
	},
	{
		Name:      "window-status-bell-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "reverse",
		Separator: ",",
		Text:      "Style of windows in the status line with a bell alert.",
	},
	{
		Name:    "window-status-current-format",
		Type:    TypeString,
		Scope:   ScopeWindow,
		Default: "#I:#W#{?window_flags,#{window_flags}, }",
		Text:    "Format of the current window in the status line.",
	},
	{
		Name:      "window-status-current-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "underscore",
		Separator: ",",
		Text:      "Style of the current window in the status line.",
	},
	{
		Name:    "window-status-format",
		Type:    TypeString,
		Scope:   ScopeWindow,
		Default: "#I:#W#{?window_flags,#{window_flags}, }",
		Text:    "Format of windows in the status line, except the current window.",
	},
	{
		Name:      "window-status-last-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "default",
		Separator: ",",
		Text:      "Style of the last window in the status line.",
	},
	{
		Name:    "window-status-separator",
		Type:    TypeString,
		Scope:   ScopeWindow,
		Default: " ",
		Text:    "Separator between windows in the status line.",
	},
	{
		Name:      "window-status-style",
		Type:      TypeString,
		Scope:     ScopeWindow,
		Flags:     IsStyle,
		Default:   "default",
		Separator: ",",
		Text:      "Style of windows in the status line, except the current and last windows.",
	},
	{
		Name:          "wrap-search",
		Type:          TypeFlag,
		Scope:         ScopeWindow,
		DefaultNumber: 1,
		Text:          "Whether searching in copy mode should wrap at the top or bottom.",
	},
	{
		Name:          "xterm-keys",
		Type:          TypeFlag,
		Scope:         ScopeWindow,
		DefaultNumber: 1,
		Text:          "Whether xterm-style function key sequences should be sent. This option is no longer used.",
	},
	// Hook options.
	{
		Name:  "after-bind-key",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the bind-key command completes.",
	},
	{
		Name:  "after-capture-pane",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the capture-pane command completes.",
	},
	{
		Name:  "after-copy-mode",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the copy-mode command completes.",
	},
	{
		Name:  "after-display-message",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the display-message command completes.",
	},
	{
		Name:  "after-display-panes",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the display-panes command completes.",
	},
	{
		Name:  "after-kill-pane",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the kill-pane command completes.",
	},
	{
		Name:  "after-list-buffers",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the list-buffers command completes.",
	},
	{
		Name:  "after-list-clients",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the list-clients command completes.",
	},
	{
		Name:  "after-list-keys",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the list-keys command completes.",
	},
	{
		Name:  "after-list-panes",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the list-panes command completes.",
	},
	{
		Name:  "after-list-sessions",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the list-sessions command completes.",
	},
	{
		Name:  "after-list-windows",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the list-windows command completes.",
	},
	{
		Name:  "after-load-buffer",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the load-buffer command completes.",
	},
	{
		Name:  "after-lock-server",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the lock-server command completes.",
	},
	{
		Name:  "after-new-session",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the new-session command completes.",
	},
	{
		Name:  "after-new-window",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the new-window command completes.",
	},
	{
		Name:  "after-paste-buffer",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the paste-buffer command completes.",
	},
	{
		Name:  "after-pipe-pane",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the pipe-pane command completes.",
	},
	{
		Name:  "after-refresh-client",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the refresh-client command completes.",
	},
	{
		Name:  "after-rename-session",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the rename-session command completes.",
	},
	{
		Name:  "after-rename-window",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the rename-window command completes.",
	},
	{
		Name:  "after-resize-pane",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the resize-pane command completes.",
	},
	{
		Name:  "after-resize-window",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the resize-window command completes.",
	},
	{
		Name:  "after-save-buffer",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the save-buffer command completes.",
	},
	{
		Name:  "after-select-layout",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the select-layout command completes.",
	},
	{
		Name:  "after-select-pane",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the select-pane command completes.",
	},
	{
		Name:  "after-select-window",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the select-window command completes.",
	},
	{
		Name:  "after-send-keys",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the send-keys command completes.",
	},
	{
		Name:  "after-set-buffer",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the set-buffer command completes.",
	},
	{
		Name:  "after-set-environment",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the set-environment command completes.",
	},
	{
		Name:  "after-set-hook",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the set-hook command completes.",
	},
	{
		Name:  "after-set-option",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the set-option command completes.",
	},
	{
		Name:  "after-show-environment",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the show-environment command completes.",
	},
	{
		Name:  "after-show-messages",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the show-messages command completes.",
	},
	{
		Name:  "after-show-options",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the show-options command completes.",
	},
	{
		Name:  "after-split-window",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the split-window command completes.",
	},
	{
		Name:  "after-swap-window",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the swap-window command completes.",
	},
	{
		Name:  "after-unbind-key",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run after the unbind-key command completes.",
	},
	{
		Name:  "alert-activity",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when a window has activity.",
	},
	{
		Name:  "alert-bell",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when a window has received a bell.",
	},
	{
		Name:  "alert-silence",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when a window has been silent.",
	},
	{
		Name:  "client-active",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when a client becomes the latest active client of its session.",
	},
	{
		Name:  "client-attached",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when a client is attached.",
	},
	{
		Name:  "client-created",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when a client is created.",
	},
	{
		Name:  "client-closed",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when a client is closed.",
	},
	{
		Name:  "client-detached",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when a client is detached.",
	},
	{
		Name:  "client-focus-in",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when focus enters a client.",
	},
	{
		Name:  "client-focus-out",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when focus exits a client.",
	},
	{
		Name:  "client-resized",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when a client is resized.",
	},
	{
		Name:  "client-session-changed",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when a client's attached session is changed.",
	},
	{
		Name:  "client-light-theme",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when a client switches to a light theme.",
	},
	{
		Name:  "client-dark-theme",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when a client switches to a dark theme.",
	},
	{
		Name:  "command-error",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when a command fails.",
	},
	{
		Name:  "key-table-changed",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when a client's key table is changed.",
	},
	{
		Name:  "marked-pane-changed",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when the marked pane is set or cleared.",
	},
	{
		Name:  "pane-activity",
		Type:  TypeCommand,
		Scope: ScopeWindow | ScopePane,
		Flags: IsArray | IsHook,
		Text:  "Run when there is new output in a pane.",
	},
	{
		Name:  "pane-bell",
		Type:  TypeCommand,
		Scope: ScopeWindow | ScopePane,
		Flags: IsArray | IsHook,
		Text:  "Run when a pane receives a bell.",
	},
	{
		Name:  "pane-command-finished",
		Type:  TypeCommand,
		Scope: ScopeWindow | ScopePane,
		Flags: IsArray | IsHook,
		Text:  "Run when an OSC 133 command finishes in a pane.",
	},
	{
		Name:  "pane-command-started",
		Type:  TypeCommand,
		Scope: ScopeWindow | ScopePane,
		Flags: IsArray | IsHook,
		Text:  "Run when an OSC 133 command starts in a pane.",
	},
	{
		Name:  "pane-created",
		Type:  TypeCommand,
		Scope: ScopeWindow | ScopePane,
		Flags: IsArray | IsHook,
		Text:  "Run when a pane is created or respawned.",
	},
	{
		Name:  "pane-died",
		Type:  TypeCommand,
		Scope: ScopeWindow | ScopePane,
		Flags: IsArray | IsHook,
		Text:  "Run when the program running in a pane exits, but remain-on-exit is on so the pane has not closed.",
	},
	{
		Name:  "pane-exited",
		Type:  TypeCommand,
		Scope: ScopeWindow | ScopePane,
		Flags: IsArray | IsHook,
		Text:  "Run when the program running in a pane exits.",
	},
	{
		Name:  "pane-focus-in",
		Type:  TypeCommand,
		Scope: ScopeWindow | ScopePane,
		Flags: IsArray | IsHook,
		Text:  "Run when the focus enters a pane, if the focus-events option is on.",
	},
	{
		Name:  "pane-focus-out",
		Type:  TypeCommand,
		Scope: ScopeWindow | ScopePane,
		Flags: IsArray | IsHook,
		Text:  "Run when the focus exits a pane, if the focus-events option is on.",
	},
	{
		Name:  "pane-invisible",
		Type:  TypeCommand,
		Scope: ScopeWindow | ScopePane,
		Flags: IsArray | IsHook,
		Text:  "Run when a pane is no longer visible on any attached client.",
	},
	{
		Name:  "pane-mode-changed",
		Type:  TypeCommand,
		Scope: ScopeWindow | ScopePane,
		Flags: IsArray | IsHook,
		Text:  "Run when a pane changes mode.",
	},
	{
		Name:  "pane-mode-entered",
		Type:  TypeCommand,
		Scope: ScopeWindow | ScopePane,
		Flags: IsArray | IsHook,
		Text:  "Run when a pane enters a mode.",
	},
	{
		Name:  "pane-mode-exited",
		Type:  TypeCommand,
		Scope: ScopeWindow | ScopePane,
		Flags: IsArray | IsHook,
		Text:  "Run when a pane exits a mode.",
	},
	{
		Name:  "pane-moved",
		Type:  TypeCommand,
		Scope: ScopeWindow | ScopePane,
		Flags: IsArray | IsHook,
		Text:  "Run when a pane is moved to another window.",
	},
	{
		Name:  "pane-prompt-closed",
		Type:  TypeCommand,
		Scope: ScopeWindow | ScopePane,
		Flags: IsArray | IsHook,
		Text:  "Run when a prompt in a pane is closed.",
	},
	{
		Name:  "pane-prompt-opened",
		Type:  TypeCommand,
		Scope: ScopeWindow | ScopePane,
		Flags: IsArray | IsHook,
		Text:  "Run when a prompt is opened in a pane.",
	},
	{
		Name:  "pane-resized",
		Type:  TypeCommand,
		Scope: ScopeWindow | ScopePane,
		Flags: IsArray | IsHook,
		Text:  "Run when a pane is resized.",
	},
	{
		Name:  "pane-set-clipboard",
		Type:  TypeCommand,
		Scope: ScopeWindow | ScopePane,
		Flags: IsArray | IsHook,
		Text:  "Run when the terminal clipboard is set using the xterm escape sequence.",
	},
	{
		Name:  "pane-shell-prompt",
		Type:  TypeCommand,
		Scope: ScopeWindow | ScopePane,
		Flags: IsArray | IsHook,
		Text:  "Run when an OSC 133 shell prompt starts in a pane.",
	},
	{
		Name:  "pane-title-changed",
		Type:  TypeCommand,
		Scope: ScopeWindow | ScopePane,
		Flags: IsArray | IsHook,
		Text:  "Run when a pane title is changed.",
	},
	{
		Name:  "pane-visible",
		Type:  TypeCommand,
		Scope: ScopeWindow | ScopePane,
		Flags: IsArray | IsHook,
		Text:  "Run when a pane becomes visible on an attached client.",
	},
	{
		Name:  "session-closed",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when a session is closed.",
	},
	{
		Name:  "session-created",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when a new session is created.",
	},
	{
		Name:  "session-added-to-group",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when a session is added to a session group.",
	},
	{
		Name:  "session-renamed",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when a session is renamed.",
	},
	{
		Name:  "session-removed-from-group",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when a session is removed from a session group.",
	},
	{
		Name:  "session-window-changed",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when a session changes its active window.",
	},
	{
		Name:  "window-created",
		Type:  TypeCommand,
		Scope: ScopeWindow,
		Flags: IsArray | IsHook,
		Text:  "Run when a window is created.",
	},
	{
		Name:  "window-closed",
		Type:  TypeCommand,
		Scope: ScopeWindow,
		Flags: IsArray | IsHook,
		Text:  "Run when a window is closed.",
	},
	{
		Name:  "window-layout-changed",
		Type:  TypeCommand,
		Scope: ScopeWindow,
		Flags: IsArray | IsHook,
		Text:  "Run when a window layout is changed.",
	},
	{
		Name:  "window-linked",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when a window is linked into a session.",
	},
	{
		Name:  "window-pane-changed",
		Type:  TypeCommand,
		Scope: ScopeWindow,
		Flags: IsArray | IsHook,
		Text:  "Run when a window changes its active pane.",
	},
	{
		Name:  "window-renamed",
		Type:  TypeCommand,
		Scope: ScopeWindow,
		Flags: IsArray | IsHook,
		Text:  "Run when a window is renamed.",
	},
	{
		Name:  "window-resized",
		Type:  TypeCommand,
		Scope: ScopeWindow,
		Flags: IsArray | IsHook,
		Text:  "Run when a window is resized. This may be after the client-resized hook is run.",
	},
	{
		Name:  "window-unzoomed",
		Type:  TypeCommand,
		Scope: ScopeWindow,
		Flags: IsArray | IsHook,
		Text:  "Run when a window is unzoomed.",
	},
	{
		Name:  "window-zoomed",
		Type:  TypeCommand,
		Scope: ScopeWindow,
		Flags: IsArray | IsHook,
		Text:  "Run when a window is zoomed.",
	},
	{
		Name:  "window-unlinked",
		Type:  TypeCommand,
		Scope: ScopeSession,
		Flags: IsArray | IsHook,
		Text:  "Run when a window is unlinked from a session.",
	},
}
