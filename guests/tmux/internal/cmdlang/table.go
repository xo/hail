/*
 * Copyright (c) 2007 Nicholas Marriott <nicholas.marriott@gmail.com>
 * Copyright (c) 2008 Nicholas Marriott <nicholas.marriott@gmail.com>
 * Copyright (c) 2008 Tiago Cunha <me@tiagocunha.org>
 * Copyright (c) 2009 Jonathan Alvarado <radobobo@users.sourceforge.net>
 * Copyright (c) 2009 Nicholas Marriott <nicholas.marriott@gmail.com>
 * Copyright (c) 2009 Nicholas Marriott <nicm@openbsd.org>
 * Copyright (c) 2009 Tiago Cunha <me@tiagocunha.org>
 * Copyright (c) 2011 George Nachman <tmux@georgester.com>
 * Copyright (c) 2011 Marcel P. Partap <mpartap@gmx.net>
 * Copyright (c) 2012 Thomas Adam <thomas@xteddy.org>
 * Copyright (c) 2013 Nicholas Marriott <nicholas.marriott@gmail.com>
 * Copyright (c) 2013 Thiago de Arruda <tpadilha84@gmail.com>
 * Copyright (c) 2018 Nicholas Marriott <nicholas.marriott@gmail.com>
 * Copyright (c) 2019 Nicholas Marriott <nicholas.marriott@gmail.com>
 * Copyright (c) 2021 Anindya Mukherjee <anindya49@hotmail.com>
 * Copyright (c) 2021 Dallas Lyons <dallasdlyons@gmail.com>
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

// This file has the table of the commands, from cmd_table in cmd.c and the
// entries in the files cmd-*.c of tmux (D107).

package cmdlang

import "iter"

// CommandFlags say what a command needs, and when it can run.
type CommandFlags uint8

// The flags of a command.
const (
	// StartServer starts a server when there is none.
	StartServer CommandFlags = 1 << iota
	// ReadOnly is for a command that a client without write access can run.
	ReadOnly
	// AfterHook runs the hook after-NAME after the command.
	AfterHook
	// ClientCFlag takes the target client from the flag -c.
	ClientCFlag
	// ClientTFlag takes the target client from the flag -t.
	ClientTFlag
	// ClientCanFail lets the command run without a target client.
	ClientCanFail
	// DeferGuard holds back the line %begin, for a client in control mode,
	// until the command has output or ends.
	DeferGuard
)

// FindType is what a target names.
type FindType uint8

// The types of a target.
const (
	FindPane FindType = iota
	FindWindow
	FindSession
)

// FindFlags change how a server finds a target.
type FindFlags uint8

// The flags of a target.
const (
	FindPreferUnattached FindFlags = 1 << iota
	FindQuiet
	FindWindowIndex
	FindDefaultMarked
	FindExactSession
	FindExactWindow
	FindCanFail
	FindBestWindow
)

// Target describes a flag that names a target. Its Flag is 0 when the command
// has none, or when the command finds the target on its own.
type Target struct {
	Flag  byte
	Type  FindType
	Flags FindFlags
}

// Entry describes a command.
type Entry struct {
	Name        string
	Description string
	// Alias is a second name, or empty.
	Alias string

	Args  ArgSpec
	Usage string

	Source Target
	Target Target

	Flags CommandFlags
}

// Entries returns the commands in order. The caller must not change them.
func Entries() iter.Seq[*Entry] {
	return func(yield func(*Entry) bool) {
		for i := range table {
			if !yield(&table[i]) {
				return
			}
		}
	}
}

// acceptCommands takes commands or a string at each place.
func acceptCommands(*Args, int) Accept {
	return AcceptCommandsOrString
}

// acceptMenu takes commands in the last of the three arguments of each item.
// An item with an empty name is a line, and has only that argument.
func acceptMenu(args *Args, index int) Accept {
	for i := 0; i < index; i++ {
		if name, _ := args.Text(i); name == "" {
			continue
		}
		switch index - i {
		case 1:
			return AcceptString
		case 2:
			return AcceptCommandsOrString
		}
		i += 2
	}
	return AcceptString
}

// acceptIfShell takes commands after the condition.
func acceptIfShell(_ *Args, index int) Accept {
	if index == 1 || index == 2 {
		return AcceptCommandsOrString
	}
	return AcceptString
}

// acceptRunShell takes commands with the flag -C.
func acceptRunShell(args *Args, _ int) Accept {
	if args.Has('C') {
		return AcceptCommandsOrString
	}
	return AcceptString
}

// acceptSetOption takes commands as the value of an option.
func acceptSetOption(args *Args, index int) Accept {
	if index == 1 || args.Has('B') {
		return AcceptCommandsOrString
	}
	return AcceptString
}

// table holds the commands in the order in which tmux looks for them.
var table = [...]Entry{
	{
		Name:        "attach-session",
		Description: "Attach to an existing session.",
		Alias:       "attach",
		Args:        ArgSpec{Flags: "c:dEf:rt:x", Min: 0, Max: 0},
		Usage:       "[-dErx] [-c working-directory] [-f flags] [-t target-session]",
		Flags:       StartServer | ReadOnly,
	},
	{
		Name:        "bind-key",
		Description: "Bind a key to one or more commands.",
		Alias:       "bind",
		Args:        ArgSpec{Flags: "nrN:T:", Min: 1, Max: -1, Accept: acceptCommands},
		Usage:       "[-nr] [-T key-table] [-N note] key [command [argument ...]]",
		Flags:       AfterHook,
	},
	{
		Name:        "break-pane",
		Description: "Move a pane into its own window or make it floating.",
		Alias:       "breakp",
		Args:        ArgSpec{Flags: "abdPF:n:s:t:Wx:X:y:Y:", Min: 0, Max: 0},
		Usage:       "[-abdPW] [-F format] [-n window-name] [-s src-pane] [-t dst-window] [-x width] [-y height] [-X x-position] [-Y y-position]",
		Source:      Target{Flag: 's', Type: FindPane},
		Target:      Target{Flag: 't', Type: FindWindow, Flags: FindWindowIndex},
	},
	{
		Name:        "capture-pane",
		Description: "Capture pane content.",
		Alias:       "capturep",
		Args:        ArgSpec{Flags: "ab:CeE:FHIJLMNpPqRS:Tt:", Min: 0, Max: 0},
		Usage:       "[-aCeFHIJLMNpPqRT] [-b buffer-name] [-E end-line] [-S start-line] [-t target-pane]",
		Target:      Target{Flag: 't', Type: FindPane},
		Flags:       AfterHook,
	},
	{
		Name:        "choose-buffer",
		Description: "Choose a paste buffer interactively.",
		Args:        ArgSpec{Flags: "F:f:K:kNO:rt:yZ", Min: 0, Max: 1, Accept: acceptCommands},
		Usage:       "[-kNryZ] [-F format] [-f filter] [-K key-format] [-O sort-order] [-t target-pane] [template]",
		Target:      Target{Flag: 't', Type: FindPane},
	},
	{
		Name:        "choose-client",
		Description: "Choose a client interactively.",
		Args:        ArgSpec{Flags: "F:f:hiK:kNO:rt:yZ", Min: 0, Max: 1, Accept: acceptCommands},
		Usage:       "[-hikNryZ] [-F format] [-f filter] [-K key-format] [-O sort-order] [-t target-pane] [template]",
		Target:      Target{Flag: 't', Type: FindPane},
	},
	{
		Name:        "choose-tree",
		Description: "Browse sessions and windows interactively.",
		Args:        ArgSpec{Flags: "F:f:GhiK:kNO:rst:wyZ", Min: 0, Max: 1, Accept: acceptCommands},
		Usage:       "[-GhikNrswyZ] [-F format] [-f filter] [-K key-format] [-O sort-order] [-t target-pane] [template]",
		Target:      Target{Flag: 't', Type: FindPane},
	},
	{
		Name:        "clear-history",
		Description: "Clear a pane's history.",
		Alias:       "clearhist",
		Args:        ArgSpec{Flags: "Hl::t:", Min: 0, Max: 0},
		Usage:       "[-H] [-l [lines]] [-t target-pane]",
		Target:      Target{Flag: 't', Type: FindPane},
		Flags:       AfterHook,
	},
	{
		Name:        "clear-prompt-history",
		Description: "Clear interactive prompt history.",
		Alias:       "clearphist",
		Args:        ArgSpec{Flags: "T:", Min: 0, Max: 0},
		Usage:       "[-T prompt-type]",
		Flags:       AfterHook,
	},
	{
		Name:        "clock-mode",
		Description: "Show a large clock in a pane.",
		Args:        ArgSpec{Flags: "t:", Min: 0, Max: 0},
		Usage:       "[-t target-pane]",
		Target:      Target{Flag: 't', Type: FindPane},
		Flags:       AfterHook,
	},
	{
		Name:        "command-prompt",
		Description: "Open an interactive command prompt.",
		Args:        ArgSpec{Flags: "1CbeFiklI:NPp:t:T:", Min: 0, Max: 1, Accept: acceptCommands},
		Usage:       "[-1CbeFiklNP] [-I inputs] [-p prompts] [-t target-client] [-T prompt-type] [template]",
		Flags:       ClientTFlag,
	},
	{
		Name:        "confirm-before",
		Description: "Ask for confirmation before a command.",
		Alias:       "confirm",
		Args:        ArgSpec{Flags: "bc:p:t:y", Min: 1, Max: 1, Accept: acceptCommands},
		Usage:       "[-by] [-c confirm-key] [-p prompt] [-t target-client] command",
		Flags:       ClientTFlag,
	},
	{
		Name:        "copy-mode",
		Description: "Enter copy mode.",
		Args:        ArgSpec{Flags: "dekHMqSs:t:u", Min: 0, Max: 0},
		Usage:       "[-dekHMqSu] [-s src-pane] [-t target-pane]",
		Source:      Target{Flag: 's', Type: FindPane},
		Target:      Target{Flag: 't', Type: FindPane},
		Flags:       AfterHook | ReadOnly,
	},
	{
		Name:        "customize-mode",
		Description: "Browse and edit options and key bindings.",
		Args:        ArgSpec{Flags: "F:f:kNt:yZ", Min: 0, Max: 0},
		Usage:       "[-kNyZ] [-F format] [-f filter] [-t target-pane]",
		Target:      Target{Flag: 't', Type: FindPane},
	},
	{
		Name:        "delete-buffer",
		Description: "Delete a paste buffer.",
		Alias:       "deleteb",
		Args:        ArgSpec{Flags: "b:", Min: 0, Max: 0},
		Usage:       "[-b buffer-name]",
		Flags:       AfterHook,
	},
	{
		Name:        "detach-client",
		Description: "Detach one or more clients.",
		Alias:       "detach",
		Args:        ArgSpec{Flags: "aE:s:t:P", Min: 0, Max: 0},
		Usage:       "[-aP] [-E shell-command] [-s target-session] [-t target-client]",
		Source:      Target{Flag: 's', Type: FindSession, Flags: FindCanFail},
		Flags:       ReadOnly | ClientTFlag,
	},
	{
		Name:        "display-menu",
		Description: "Display an interactive menu.",
		Alias:       "menu",
		Args:        ArgSpec{Flags: "b:c:C:H:s:S:MOt:T:x:y:", Min: 1, Max: -1, Accept: acceptMenu},
		Usage:       "[-MO] [-b border-lines] [-c target-client] [-C starting-choice] [-H selected-style] [-s style] [-S border-style] [-t target-pane] [-T title] [-x position] [-y position] name [key] [command] ...",
		Target:      Target{Flag: 't', Type: FindPane},
		Flags:       AfterHook | ClientCFlag,
	},
	{
		Name:        "display-message",
		Description: "Display a message or expand formats.",
		Alias:       "display",
		Args:        ArgSpec{Flags: "aCc:d:jlINpt:F:v", Min: 0, Max: 1},
		Usage:       "[-aCIjlNpv] [-c target-client] [-d delay] [-F format] [-t target-pane] [message]",
		Target:      Target{Flag: 't', Type: FindPane, Flags: FindCanFail},
		Flags:       AfterHook | ClientCFlag | ClientCanFail,
	},
	{
		Name:        "display-popup",
		Description: "Create a floating pane (compatibility command).",
		Alias:       "popup",
		Args:        ArgSpec{Flags: "Bb:Cc:d:e:Eh:ks:S:t:T:w:x:y:", Min: 0, Max: -1},
		Usage:       "[-BCEk] [-b border-lines] [-c target-client] [-d start-directory] [-e environment] [-h height] [-s style] [-S border-style] [-t target-pane] [-T title] [-w width] [-x position] [-y position] [shell-command [argument ...]]",
		Target:      Target{Flag: 't', Type: FindPane},
		Flags:       AfterHook | ClientCFlag,
	},
	{
		Name:        "display-panes",
		Description: "Display pane numbers.",
		Alias:       "displayp",
		Args:        ArgSpec{Flags: "d:kNPs:t:Z", Min: 0, Max: 1, Accept: acceptCommands},
		Usage:       "[-kNPZ] [-d duration] [-s source-window] [-t target-pane] [template]",
		Source:      Target{Flag: 's', Type: FindWindow},
		Target:      Target{Flag: 't', Type: FindPane},
		Flags:       AfterHook,
	},
	{
		Name:        "find-window",
		Description: "Find windows by content or name.",
		Alias:       "findw",
		Args:        ArgSpec{Flags: "CiNrt:TZ", Min: 1, Max: 1},
		Usage:       "[-CiNrTZ] [-t target-pane] match-string",
		Target:      Target{Flag: 't', Type: FindPane},
	},
	{
		Name:        "has-session",
		Description: "Check whether a session exists.",
		Alias:       "has",
		Args:        ArgSpec{Flags: "t:", Min: 0, Max: 0},
		Usage:       "[-t target-session]",
		Target:      Target{Flag: 't', Type: FindSession},
	},
	{
		Name:        "if-shell",
		Description: "Run a command conditionally.",
		Alias:       "if",
		Args:        ArgSpec{Flags: "bFt:", Min: 2, Max: 3, Accept: acceptIfShell},
		Usage:       "[-bF] [-t target-pane] shell-command command [command]",
		Target:      Target{Flag: 't', Type: FindPane, Flags: FindCanFail},
	},
	{
		Name:        "join-pane",
		Description: "Move a pane into another window.",
		Alias:       "joinp",
		Args:        ArgSpec{Flags: "Abdfhl:p:s:t:vWx:X:y:Y:", Min: 0, Max: 0},
		Usage:       "[-AbdfhvW] [-l size] [-s src-pane] [-t dst-pane] [-x width] [-y height] [-X x-position] [-Y y-position]",
		Source:      Target{Flag: 's', Type: FindPane, Flags: FindDefaultMarked},
		Target:      Target{Flag: 't', Type: FindPane},
	},
	{
		Name:        "kill-pane",
		Description: "Destroy one or more panes.",
		Alias:       "killp",
		Args:        ArgSpec{Flags: "af:t:", Min: 0, Max: 0},
		Usage:       "[-a] [-f filter] [-t target-pane]",
		Target:      Target{Flag: 't', Type: FindPane},
		Flags:       AfterHook,
	},
	{
		Name:        "kill-server",
		Description: "Stop the tmux server.",
		Args:        ArgSpec{Min: 0, Max: 0},
	},
	{
		Name:        "kill-session",
		Description: "Destroy one or more sessions.",
		Args:        ArgSpec{Flags: "aCgf:t:", Min: 0, Max: 0},
		Usage:       "[-aCg] [-f filter] [-t target-session]",
		Target:      Target{Flag: 't', Type: FindSession},
	},
	{
		Name:        "kill-window",
		Description: "Destroy one or more windows.",
		Alias:       "killw",
		Args:        ArgSpec{Flags: "af:t:", Min: 0, Max: 0},
		Usage:       "[-a] [-f filter] [-t target-window]",
		Target:      Target{Flag: 't', Type: FindWindow},
	},
	{
		Name:        "last-pane",
		Description: "Select the previously active pane.",
		Alias:       "lastp",
		Args:        ArgSpec{Flags: "det:Z", Min: 0, Max: 0},
		Usage:       "[-deZ] [-t target-window]",
		Target:      Target{Flag: 't', Type: FindWindow},
	},
	{
		Name:        "last-window",
		Description: "Select the previously active window.",
		Alias:       "last",
		Args:        ArgSpec{Flags: "t:", Min: 0, Max: 0},
		Usage:       "[-t target-session]",
		Target:      Target{Flag: 't', Type: FindSession},
	},
	{
		Name:        "link-window",
		Description: "Link a window into another session.",
		Alias:       "linkw",
		Args:        ArgSpec{Flags: "abdks:t:", Min: 0, Max: 0},
		Usage:       "[-abdk] [-s src-window] [-t dst-window]",
		Source:      Target{Flag: 's', Type: FindWindow},
	},
	{
		Name:        "list-buffers",
		Description: "List paste buffers.",
		Alias:       "lsb",
		Args:        ArgSpec{Flags: "F:f:O:r", Min: 0, Max: 0},
		Usage:       "[-r] [-F format] [-f filter] [-O order]",
		Flags:       AfterHook,
	},
	{
		Name:        "list-clients",
		Description: "List connected clients.",
		Alias:       "lsc",
		Args:        ArgSpec{Flags: "F:f:O:rt:", Min: 0, Max: 0},
		Usage:       "[-r] [-F format] [-f filter] [-O order] [-t target-session]",
		Target:      Target{Flag: 't', Type: FindSession},
		Flags:       ReadOnly | AfterHook,
	},
	{
		Name:        "list-commands",
		Description: "List commands or show command syntax.",
		Alias:       "lscm",
		Args:        ArgSpec{Flags: "F:h", Min: 0, Max: 1},
		Usage:       "[-h] [-F format] [command]",
		Flags:       StartServer | AfterHook,
	},
	{
		Name:        "list-keys",
		Description: "List key bindings.",
		Alias:       "lsk",
		Args:        ArgSpec{Flags: "1aF:NO:P:rT:", Min: 0, Max: 1},
		Usage:       "[-1aNr] [-F format] [-O order] [-P prefix-string] [-T key-table] [key]",
		Flags:       StartServer | AfterHook,
	},
	{
		Name:        "list-panes",
		Description: "List panes and their state.",
		Alias:       "lsp",
		Args:        ArgSpec{Flags: "aF:f:O:rst:", Min: 0, Max: 0},
		Usage:       "[-asr] [-F format] [-f filter] [-O order] [-t target-window]",
		Target:      Target{Flag: 't', Type: FindWindow},
		Flags:       AfterHook,
	},
	{
		Name:        "list-sessions",
		Description: "List sessions and their state.",
		Alias:       "ls",
		Args:        ArgSpec{Flags: "F:f:O:r", Min: 0, Max: 0},
		Usage:       "[-r] [-F format] [-f filter] [-O order]",
		Flags:       AfterHook,
	},
	{
		Name:        "list-windows",
		Description: "List windows and their state.",
		Alias:       "lsw",
		Args:        ArgSpec{Flags: "aF:f:O:rt:", Min: 0, Max: 0},
		Usage:       "[-ar] [-F format] [-f filter] [-O order] [-t target-session]",
		Target:      Target{Flag: 't', Type: FindSession},
		Flags:       AfterHook,
	},
	{
		Name:        "load-buffer",
		Description: "Load a file into a paste buffer.",
		Alias:       "loadb",
		Args:        ArgSpec{Flags: "b:t:w", Min: 1, Max: 1},
		Usage:       "[-w] [-b buffer-name] [-t target-client] path",
		Flags:       AfterHook | ClientTFlag | ClientCanFail,
	},
	{
		Name:        "lock-client",
		Description: "Lock a client.",
		Alias:       "lockc",
		Args:        ArgSpec{Flags: "t:", Min: 0, Max: 0},
		Usage:       "[-t target-client]",
		Flags:       AfterHook | ClientTFlag,
	},
	{
		Name:        "lock-server",
		Description: "Lock every client.",
		Alias:       "lock",
		Args:        ArgSpec{Min: 0, Max: 0},
		Flags:       AfterHook,
	},
	{
		Name:        "lock-session",
		Description: "Lock every client attached to a session.",
		Alias:       "locks",
		Args:        ArgSpec{Flags: "t:", Min: 0, Max: 0},
		Usage:       "[-t target-session]",
		Target:      Target{Flag: 't', Type: FindSession},
		Flags:       AfterHook,
	},
	{
		Name:        "move-pane",
		Description: "Move a pane or reposition a floating pane.",
		Alias:       "movep",
		Args:        ArgSpec{Flags: "AbdD::fhl:L::MP:R::s:t:U::vWx:X:y:Y:z:", Min: 0, Max: 0},
		Usage:       "[-AbdfhMvW] [-D lines] [-l size] [-L columns] [-P position] [-R columns] [-s src-pane] [-t dst-pane] [-U lines] [-x width] [-y height] [-X x-position] [-Y y-position] [-z z-index]",
		Source:      Target{Flag: 's', Type: FindPane, Flags: FindDefaultMarked},
		Target:      Target{Flag: 't', Type: FindPane},
	},
	{
		Name:        "move-window",
		Description: "Move a window between sessions.",
		Alias:       "movew",
		Args:        ArgSpec{Flags: "abdkrs:t:", Min: 0, Max: 0},
		Usage:       "[-abdkr] [-s src-window] [-t dst-window]",
		Source:      Target{Flag: 's', Type: FindWindow},
	},
	{
		Name:        "new-pane",
		Description: "Create a floating pane.",
		Alias:       "newp",
		Args:        ArgSpec{Flags: "AbB:Cc:Dde:EfF:hIkl:KLMm:Op:PR:s:S:t:T:vWx:X:y:Y:Z", Min: 0, Max: -1},
		Usage:       "[-AbCDdEfhIkKLMOPvWZ] [-B border-lines] [-c start-directory] [-e environment] [-F format] [-l size] [-m message] [-p percentage] [-s style] [-S active-border-style] [-R inactive-border-style] [-T title] [-x width] [-y height] [-X x-position] [-Y y-position] [-t target-pane] [shell-command [argument ...]]",
		Target:      Target{Flag: 't', Type: FindPane},
	},
	{
		Name:        "new-session",
		Description: "Create a new session.",
		Alias:       "new",
		Args:        ArgSpec{Flags: "Ac:dDe:EF:f:n:Ps:t:x:Xy:", Min: 0, Max: -1},
		Usage:       "[-AdDEPX] [-c start-directory] [-e environment] [-F format] [-f flags] [-n window-name] [-s session-name] [-t target-session] [-x width] [-y height] [shell-command [argument ...]]",
		Target:      Target{Flag: 't', Type: FindSession, Flags: FindCanFail},
		Flags:       StartServer,
	},
	{
		Name:        "new-window",
		Description: "Create a window.",
		Alias:       "neww",
		Args:        ArgSpec{Flags: "abc:de:EF:kn:PSt:", Min: 0, Max: -1},
		Usage:       "[-abdEkPS] [-c start-directory] [-e environment] [-F format] [-n window-name] [-t target-window] [shell-command [argument ...]]",
		Target:      Target{Flag: 't', Type: FindWindow, Flags: FindWindowIndex},
	},
	{
		Name:        "next-layout",
		Description: "Select the next layout.",
		Alias:       "nextl",
		Args:        ArgSpec{Flags: "t:", Min: 0, Max: 0},
		Usage:       "[-t target-window]",
		Target:      Target{Flag: 't', Type: FindWindow},
		Flags:       AfterHook,
	},
	{
		Name:        "next-window",
		Description: "Select the next window.",
		Alias:       "next",
		Args:        ArgSpec{Flags: "at:", Min: 0, Max: 0},
		Usage:       "[-a] [-t target-session]",
		Target:      Target{Flag: 't', Type: FindSession},
	},
	{
		Name:        "paste-buffer",
		Description: "Paste a buffer into a pane.",
		Alias:       "pasteb",
		Args:        ArgSpec{Flags: "db:prSs:t:", Min: 0, Max: 0},
		Usage:       "[-dprS] [-s separator] [-b buffer-name] [-t target-pane]",
		Target:      Target{Flag: 't', Type: FindPane},
		Flags:       AfterHook,
	},
	{
		Name:        "pipe-pane",
		Description: "Pipe pane input or output to a command.",
		Alias:       "pipep",
		Args:        ArgSpec{Flags: "IOot:", Min: 0, Max: 1},
		Usage:       "[-IOo] [-t target-pane] [shell-command]",
		Target:      Target{Flag: 't', Type: FindPane},
		Flags:       AfterHook,
	},
	{
		Name:        "previous-layout",
		Description: "Select the previous layout.",
		Alias:       "prevl",
		Args:        ArgSpec{Flags: "t:", Min: 0, Max: 0},
		Usage:       "[-t target-window]",
		Target:      Target{Flag: 't', Type: FindWindow},
		Flags:       AfterHook,
	},
	{
		Name:        "previous-window",
		Description: "Select the previous window.",
		Alias:       "prev",
		Args:        ArgSpec{Flags: "at:", Min: 0, Max: 0},
		Usage:       "[-a] [-t target-session]",
		Target:      Target{Flag: 't', Type: FindSession},
	},
	{
		Name:        "refresh-client",
		Description: "Refresh or resize a client.",
		Alias:       "refresh",
		Args:        ArgSpec{Flags: "A:B:cC:Df:r:F:lLqRSt:U", Min: 0, Max: 1},
		Usage:       "[-cDlLqRSU] [-A pane:state] [-B name:what:format] [-C XxY] [-f flags] [-r pane:report] [-t target-client] [adjustment]",
		Flags:       AfterHook | ClientTFlag,
	},
	{
		Name:        "rename-session",
		Description: "Rename a session.",
		Alias:       "rename",
		Args:        ArgSpec{Flags: "nt:", Min: 1, Max: 1},
		Usage:       "[-n] [-t target-session] new-name",
		Target:      Target{Flag: 't', Type: FindSession},
		Flags:       AfterHook,
	},
	{
		Name:        "rename-window",
		Description: "Rename a window.",
		Alias:       "renamew",
		Args:        ArgSpec{Flags: "nt:", Min: 1, Max: 1},
		Usage:       "[-n] [-t target-window] new-name",
		Target:      Target{Flag: 't', Type: FindWindow},
		Flags:       AfterHook,
	},
	{
		Name:        "resize-pane",
		Description: "Resize or zoom a pane.",
		Alias:       "resizep",
		Args:        ArgSpec{Flags: "D::L::MR::Tt:U::x:y:Z", Min: 0, Max: 1},
		Usage:       "[-MTZ] [-D lines] [-L columns] [-R columns] [-U lines] [-x width] [-y height] [-t target-pane]",
		Target:      Target{Flag: 't', Type: FindPane},
		Flags:       AfterHook,
	},
	{
		Name:        "resize-window",
		Description: "Resize a window.",
		Alias:       "resizew",
		Args:        ArgSpec{Flags: "aADLRt:Ux:y:", Min: 0, Max: 1},
		Usage:       "[-aADLRU] [-x width] [-y height] [-t target-window] [adjustment]",
		Target:      Target{Flag: 't', Type: FindWindow},
		Flags:       AfterHook,
	},
	{
		Name:        "respawn-pane",
		Description: "Restart a pane's command.",
		Alias:       "respawnp",
		Args:        ArgSpec{Flags: "c:e:Ekt:", Min: 0, Max: -1},
		Usage:       "[-Ek] [-c start-directory] [-e environment] [-t target-pane] [shell-command [argument ...]]",
		Target:      Target{Flag: 't', Type: FindPane},
	},
	{
		Name:        "respawn-window",
		Description: "Restart every pane in a window.",
		Alias:       "respawnw",
		Args:        ArgSpec{Flags: "c:e:Ekt:", Min: 0, Max: -1},
		Usage:       "[-Ek] [-c start-directory] [-e environment] [-t target-window] [shell-command [argument ...]]",
		Target:      Target{Flag: 't', Type: FindWindow},
	},
	{
		Name:        "rotate-window",
		Description: "Rotate panes in a window.",
		Alias:       "rotatew",
		Args:        ArgSpec{Flags: "Dt:UZ", Min: 0, Max: 0},
		Usage:       "[-DUZ] [-t target-window]",
		Target:      Target{Flag: 't', Type: FindWindow},
	},
	{
		Name:        "run-shell",
		Description: "Run a shell command.",
		Alias:       "run",
		Args:        ArgSpec{Flags: "bc:Cd:En:s:t:", Min: 0, Max: -1, Accept: acceptRunShell},
		Usage:       "[-bCE] [-c start-directory] [-d delay] [-n name] [-t target-pane] [shell-command [argument ...]]",
		Target:      Target{Flag: 't', Type: FindPane, Flags: FindCanFail},
		Flags:       DeferGuard,
	},
	{
		Name:        "save-buffer",
		Description: "Save a paste buffer to a file.",
		Alias:       "saveb",
		Args:        ArgSpec{Flags: "ab:", Min: 1, Max: 1},
		Usage:       "[-a] [-b buffer-name] path",
		Flags:       AfterHook,
	},
	{
		Name:        "select-layout",
		Description: "Choose or apply a layout.",
		Alias:       "selectl",
		Args:        ArgSpec{Flags: "Enopt:", Min: 0, Max: 1},
		Usage:       "[-Enop] [-t target-pane] [layout-name]",
		Target:      Target{Flag: 't', Type: FindPane},
		Flags:       AfterHook,
	},
	{
		Name:        "select-pane",
		Description: "Select or mark a pane.",
		Alias:       "selectp",
		Args:        ArgSpec{Flags: "DdegLlMmnP:RT:t:UZ", Min: 0, Max: 0},
		Usage:       "[-DdeLlMmnRUZ] [-T title] [-t target-pane]",
		Target:      Target{Flag: 't', Type: FindPane},
	},
	{
		Name:        "select-window",
		Description: "Select a window.",
		Alias:       "selectw",
		Args:        ArgSpec{Flags: "lnpTt:", Min: 0, Max: 0},
		Usage:       "[-lnpT] [-t target-window]",
		Target:      Target{Flag: 't', Type: FindWindow},
	},
	{
		Name:        "send-keys",
		Description: "Send keys to a pane or client.",
		Alias:       "send",
		Args:        ArgSpec{Flags: "c:FHKlMN:Rt:X", Min: 0, Max: -1},
		Usage:       "[-FHKlMRX] [-c target-client] [-N repeat-count] [-t target-pane] [key ...]",
		Target:      Target{Flag: 't', Type: FindPane},
		Flags:       AfterHook | ClientCFlag | ClientCanFail | ReadOnly,
	},
	{
		Name:        "send-prefix",
		Description: "Send the prefix key to a pane.",
		Args:        ArgSpec{Flags: "2t:", Min: 0, Max: 0},
		Usage:       "[-2] [-t target-pane]",
		Target:      Target{Flag: 't', Type: FindPane},
		Flags:       AfterHook,
	},
	{
		Name:        "server-access",
		Description: "Manage access to the tmux server.",
		Args:        ArgSpec{Flags: "adglrw", Min: 0, Max: 1},
		Usage:       "[-adglrw] [-t target-pane] [user|group]",
		Flags:       ClientCanFail,
	},
	{
		Name:        "set-buffer",
		Description: "Create or modify a paste buffer.",
		Alias:       "setb",
		Args:        ArgSpec{Flags: "ab:t:n:w", Min: 0, Max: 1},
		Usage:       "[-aw] [-b buffer-name] [-n new-buffer-name] [-t target-client] [data]",
		Flags:       AfterHook | ClientTFlag | ClientCanFail,
	},
	{
		Name:        "set-environment",
		Description: "Set or remove an environment variable.",
		Alias:       "setenv",
		Args:        ArgSpec{Flags: "Fhgrt:u", Min: 1, Max: 2},
		Usage:       "[-Fhgru] [-t target-session] variable [value]",
		Target:      Target{Flag: 't', Type: FindSession, Flags: FindCanFail},
		Flags:       AfterHook,
	},
	{
		Name:        "set-hook",
		Description: "Set or remove a hook.",
		Args:        ArgSpec{Flags: "agpERTt:uB:w", Min: 0, Max: 2, Accept: acceptSetOption},
		Usage:       "[-agpERTuw] [-B name:what:format] [-t target-pane] [hook] [command]",
		Target:      Target{Flag: 't', Type: FindPane, Flags: FindCanFail},
		Flags:       AfterHook,
	},
	{
		Name:        "set-option",
		Description: "Set a server, session, or pane option.",
		Alias:       "set",
		Args:        ArgSpec{Flags: "aFgopqst:uUw", Min: 1, Max: 2, Accept: acceptSetOption},
		Usage:       "[-aFgopqsuUw] [-t target-pane] option [value]",
		Target:      Target{Flag: 't', Type: FindPane, Flags: FindCanFail},
		Flags:       AfterHook,
	},
	{
		Name:        "set-window-option",
		Description: "Set a window option.",
		Alias:       "setw",
		Args:        ArgSpec{Flags: "aFgoqt:u", Min: 1, Max: 2, Accept: acceptSetOption},
		Usage:       "[-aFgoqu] [-t target-window] option [value]",
		Target:      Target{Flag: 't', Type: FindWindow, Flags: FindCanFail},
		Flags:       AfterHook,
	},
	{
		Name:        "show-buffer",
		Description: "Print a paste buffer.",
		Alias:       "showb",
		Args:        ArgSpec{Flags: "b:", Min: 0, Max: 0},
		Usage:       "[-b buffer-name]",
		Flags:       AfterHook,
	},
	{
		Name:        "show-environment",
		Description: "Show environment variables.",
		Alias:       "showenv",
		Args:        ArgSpec{Flags: "hgst:", Min: 0, Max: 1},
		Usage:       "[-hgs] [-t target-session] [variable]",
		Target:      Target{Flag: 't', Type: FindSession, Flags: FindCanFail},
		Flags:       AfterHook,
	},
	{
		Name:        "show-hooks",
		Description: "Show hooks.",
		Args:        ArgSpec{Flags: "BF:gpt:w", Min: 0, Max: 1},
		Usage:       "[-Bgpw] [-F format] [-t target-pane] [hook]",
		Target:      Target{Flag: 't', Type: FindPane, Flags: FindCanFail},
		Flags:       AfterHook,
	},
	{
		Name:        "show-messages",
		Description: "Show server and client messages.",
		Alias:       "showmsgs",
		Args:        ArgSpec{Flags: "JTt:", Min: 0, Max: 0},
		Usage:       "[-JT] [-t target-client]",
		Flags:       AfterHook | ClientTFlag | ClientCanFail,
	},
	{
		Name:        "show-options",
		Description: "Show server, session, or pane options.",
		Alias:       "show",
		Args:        ArgSpec{Flags: "AgF:Hpqst:vw", Min: 0, Max: 1},
		Usage:       "[-AgHpqsvw] [-F format] [-t target-pane] [option]",
		Target:      Target{Flag: 't', Type: FindPane, Flags: FindCanFail},
		Flags:       AfterHook,
	},
	{
		Name:        "show-prompt-history",
		Description: "Show interactive prompt history.",
		Alias:       "showphist",
		Args:        ArgSpec{Flags: "T:", Min: 0, Max: 0},
		Usage:       "[-T prompt-type]",
		Flags:       AfterHook,
	},
	{
		Name:        "show-window-options",
		Description: "Show window options.",
		Alias:       "showw",
		Args:        ArgSpec{Flags: "F:gvt:", Min: 0, Max: 1},
		Usage:       "[-gv] [-F format] [-t target-window] [option]",
		Target:      Target{Flag: 't', Type: FindWindow, Flags: FindCanFail},
		Flags:       AfterHook,
	},
	{
		Name:        "source-file",
		Description: "Load commands from a configuration file.",
		Alias:       "source",
		Args:        ArgSpec{Flags: "t:Fnqv", Min: 1, Max: -1},
		Usage:       "[-Fnqv] [-t target-pane] path ...",
		Target:      Target{Flag: 't', Type: FindPane, Flags: FindCanFail},
	},
	{
		Name:        "split-window",
		Description: "Create a new pane by splitting a window.",
		Alias:       "splitw",
		Args:        ArgSpec{Flags: "bB:c:de:EfF:hIkl:m:p:PR:s:S:t:T:vWZ", Min: 0, Max: -1},
		Usage:       "[-bdEfhIkPvWZ] [-B border-lines] [-c start-directory] [-e environment] [-F format] [-l size] [-m message] [-p percentage] [-s style] [-S active-border-style] [-R inactive-border-style] [-T title] [-t target-pane] [shell-command [argument ...]]",
		Target:      Target{Flag: 't', Type: FindPane},
	},
	{
		Name:        "start-server",
		Description: "Start the tmux server.",
		Alias:       "start",
		Args:        ArgSpec{Min: 0, Max: 0},
		Flags:       StartServer,
	},
	{
		Name:        "suspend-client",
		Description: "Suspend a client.",
		Alias:       "suspendc",
		Args:        ArgSpec{Flags: "t:", Min: 0, Max: 0},
		Usage:       "[-t target-client]",
		Flags:       ClientTFlag,
	},
	{
		Name:        "swap-pane",
		Description: "Swap two panes.",
		Alias:       "swapp",
		Args:        ArgSpec{Flags: "dDs:t:UZ", Min: 0, Max: 0},
		Usage:       "[-dDUZ] [-s src-pane] [-t dst-pane]",
		Source:      Target{Flag: 's', Type: FindPane, Flags: FindDefaultMarked},
		Target:      Target{Flag: 't', Type: FindPane},
	},
	{
		Name:        "swap-window",
		Description: "Swap two windows.",
		Alias:       "swapw",
		Args:        ArgSpec{Flags: "ds:t:", Min: 0, Max: 0},
		Usage:       "[-d] [-s src-window] [-t dst-window]",
		Source:      Target{Flag: 's', Type: FindWindow, Flags: FindDefaultMarked},
		Target:      Target{Flag: 't', Type: FindWindow},
		Flags:       AfterHook,
	},
	{
		Name:        "switch-client",
		Description: "Switch a client to another session.",
		Alias:       "switchc",
		Args:        ArgSpec{Flags: "c:EFlnO:pt:rT:Z", Min: 0, Max: 0},
		Usage:       "[-ElnprZ] [-c target-client] [-t target-session] [-T key-table] [-O order]",
		Flags:       ReadOnly | ClientCFlag,
	},
	{
		Name:        "switch-mode",
		Description: "Switch the active pane mode.",
		Args:        ArgSpec{Flags: "F:f:kO:rst:wZ", Min: 0, Max: 1, Accept: acceptCommands},
		Usage:       "[-krsZw] [-F format] [-f path] [-O sort-order] [-t target-pane] [command]",
		Target:      Target{Flag: 't', Type: FindPane},
	},
	{
		Name:        "unbind-key",
		Description: "Remove key bindings.",
		Alias:       "unbind",
		Args:        ArgSpec{Flags: "anqT:", Min: 0, Max: 1},
		Usage:       "[-anq] [-T key-table] key",
		Flags:       AfterHook,
	},
	{
		Name:        "unlink-window",
		Description: "Unlink a window from a session.",
		Alias:       "unlinkw",
		Args:        ArgSpec{Flags: "kt:", Min: 0, Max: 0},
		Usage:       "[-k] [-t target-window]",
		Target:      Target{Flag: 't', Type: FindWindow},
	},
	{
		Name:        "wait-for",
		Description: "Wait for or signal named channels and events.",
		Alias:       "wait",
		Args:        ArgSpec{Flags: "EF:LSUlo:svw:", Min: 1, Max: 1},
		Usage:       "[-ELSUlsv] [-F filter] [-o format] [-w waiter] name",
		Flags:       DeferGuard,
	},
}
