/*
 * Copyright (c) 2007 Nicholas Marriott <nicholas.marriott@gmail.com>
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

package server

import "github.com/xo/hail/guests/tmux/internal/cmdlang"

// commandFunc returns the function that runs a command.
func commandFunc(name string) func(*item, *cmdlang.Args) result {
	switch name {
	case "attach-session":
		return (*item).cmdAttachSession
	case "bind-key":
		return (*item).cmdBindKey
	case "break-pane":
		return (*item).cmdBreakPane
	case "capture-pane":
		return (*item).cmdCapturePane
	case "choose-buffer":
		return (*item).cmdChooseBuffer
	case "choose-client":
		return (*item).cmdChooseClient
	case "choose-tree":
		return (*item).cmdChooseTree
	case "clear-history":
		return (*item).cmdClearHistory
	case "clear-prompt-history":
		return (*item).cmdClearPromptHistory
	case "clock-mode":
		return (*item).cmdClockMode
	case "command-prompt":
		return (*item).cmdCommandPrompt
	case "confirm-before":
		return (*item).cmdConfirmBefore
	case "copy-mode":
		return (*item).cmdCopyMode
	case "customize-mode":
		return (*item).cmdCustomizeMode
	case "delete-buffer":
		return (*item).cmdDeleteBuffer
	case "detach-client":
		return (*item).cmdDetachClient
	case "display-menu":
		return (*item).cmdDisplayMenu
	case "display-message":
		return (*item).cmdDisplayMessage
	case "display-popup":
		return (*item).cmdDisplayPopup
	case "display-panes":
		return (*item).cmdDisplayPanes
	case "find-window":
		return (*item).cmdFindWindow
	case "has-session":
		return (*item).cmdHasSession
	case "if-shell":
		return (*item).cmdIfShell
	case "join-pane":
		return (*item).cmdJoinPane
	case "kill-pane":
		return (*item).cmdKillPane
	case "kill-server":
		return (*item).cmdKillServer
	case "kill-session":
		return (*item).cmdKillSession
	case "kill-window":
		return (*item).cmdKillWindow
	case "last-pane":
		return (*item).cmdLastPane
	case "last-window":
		return (*item).cmdLastWindow
	case "link-window":
		return (*item).cmdLinkWindow
	case "list-buffers":
		return (*item).cmdListBuffers
	case "list-clients":
		return (*item).cmdListClients
	case "list-commands":
		return (*item).cmdListCommands
	case "list-keys":
		return (*item).cmdListKeys
	case "list-panes":
		return (*item).cmdListPanes
	case "list-sessions":
		return (*item).cmdListSessions
	case "list-windows":
		return (*item).cmdListWindows
	case "load-buffer":
		return (*item).cmdLoadBuffer
	case "lock-client":
		return (*item).cmdLockClient
	case "lock-server":
		return (*item).cmdLockServer
	case "lock-session":
		return (*item).cmdLockSession
	case "move-pane":
		return (*item).cmdMovePane
	case "move-window":
		return (*item).cmdMoveWindow
	case "new-pane":
		return (*item).cmdNewPane
	case "new-session":
		return (*item).cmdNewSession
	case "new-window":
		return (*item).cmdNewWindow
	case "next-layout":
		return (*item).cmdNextLayout
	case "next-window":
		return (*item).cmdNextWindow
	case "paste-buffer":
		return (*item).cmdPasteBuffer
	case "pipe-pane":
		return (*item).cmdPipePane
	case "previous-layout":
		return (*item).cmdPreviousLayout
	case "previous-window":
		return (*item).cmdPreviousWindow
	case "refresh-client":
		return (*item).cmdRefreshClient
	case "rename-session":
		return (*item).cmdRenameSession
	case "rename-window":
		return (*item).cmdRenameWindow
	case "resize-pane":
		return (*item).cmdResizePane
	case "resize-window":
		return (*item).cmdResizeWindow
	case "respawn-pane":
		return (*item).cmdRespawnPane
	case "respawn-window":
		return (*item).cmdRespawnWindow
	case "rotate-window":
		return (*item).cmdRotateWindow
	case "run-shell":
		return (*item).cmdRunShell
	case "save-buffer":
		return (*item).cmdSaveBuffer
	case "select-layout":
		return (*item).cmdSelectLayout
	case "select-pane":
		return (*item).cmdSelectPane
	case "select-window":
		return (*item).cmdSelectWindow
	case "send-keys":
		return (*item).cmdSendKeys
	case "send-prefix":
		return (*item).cmdSendPrefix
	case "server-access":
		return (*item).cmdServerAccess
	case "set-buffer":
		return (*item).cmdSetBuffer
	case "set-environment":
		return (*item).cmdSetEnvironment
	case "set-hook":
		return (*item).cmdSetHook
	case "set-option":
		return (*item).cmdSetOption
	case "set-window-option":
		return (*item).cmdSetWindowOption
	case "show-buffer":
		return (*item).cmdShowBuffer
	case "show-environment":
		return (*item).cmdShowEnvironment
	case "show-hooks":
		return (*item).cmdShowHooks
	case "show-messages":
		return (*item).cmdShowMessages
	case "show-options":
		return (*item).cmdShowOptions
	case "show-prompt-history":
		return (*item).cmdShowPromptHistory
	case "show-window-options":
		return (*item).cmdShowWindowOptions
	case "source-file":
		return (*item).cmdSourceFile
	case "split-window":
		return (*item).cmdSplitWindow
	case "start-server":
		return (*item).cmdStartServer
	case "suspend-client":
		return (*item).cmdSuspendClient
	case "swap-pane":
		return (*item).cmdSwapPane
	case "swap-window":
		return (*item).cmdSwapWindow
	case "switch-client":
		return (*item).cmdSwitchClient
	case "switch-mode":
		return (*item).cmdSwitchMode
	case "unbind-key":
		return (*item).cmdUnbindKey
	case "unlink-window":
		return (*item).cmdUnlinkWindow
	case "wait-for":
		return (*item).cmdWaitFor
	}
	return nil
}
