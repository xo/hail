#!/bin/bash
# hail-vm.sh drives the VMs that test hail on Windows, FreeBSD, NetBSD and
# OpenBSD, on Linux as root, and the VM for macOS when there is one. The VMs are in a project
# of incus on the cluster of the maintainer. docs/VMS.md says how they were
# made and the rules for using them.
#
#   hail-vm.sh status
#   hail-vm.sh start win|mac|linux|freebsd|netbsd|openbsd
#   hail-vm.sh stop win|mac|linux|freebsd|netbsd|openbsd
#   hail-vm.sh exec win|mac|linux|freebsd|netbsd|openbsd COMMAND [ARGS]
#   hail-vm.sh test win|mac|linux|freebsd|netbsd|openbsd [PACKAGE...]
#   hail-vm.sh compat win|freebsd|netbsd|openbsd [FLAG...]
#
# The folder ~/.config/hail-vms, or the folder of HAIL_VM_CONFIG, holds what
# is private to the maintainer:
#
#   env         sets HAIL_VM_REMOTE, the remote of the client of incus, and
#               HAIL_VM_PROJECT, the project. A variable that is set already
#               wins.
#   ssh_config  the options of SSH for each VM, with the user and the key.
#
# `test` builds the test binary of each package for the VM on this host, with
# Go, or with TinyGo and -stack-size=8MB when TINYGO=1 (D28). It copies the
# binaries into the VM with the files of the repository that git does not
# ignore, runs each binary there in the folder of its package, and prints
# its output. In Windows and macOS the default packages are ./syntax ./vfs
# ./proc ./internal/compat. RUN=regexp passes -test.run to each binary, and
# ARGS passes more flags, with a space between two of them. No Go toolchain is
# needed in the VM. Go builds at most HAIL_VM_JOBS packages at a time, 4 by
# default.
#
# `compat` builds hail and internal/cmd/compat for the VM with Go, copies
# them into the VM with the YAML cases and the golden files, runs the cases
# there, and prints the report of compat -v. The flags go to compat, such as
# --run compat/arrays. A build of TinyGo for Windows cannot run there
# (docs/DESIGN.md), so compat uses Go.
#
# `exec` and `test` reach Windows and the BSD systems over SSH and copy files
# with scp or tar, as the user user, because the incus agent does not run in
# them (docs/VMS.md). incus still starts and stops the VM. Each command runs
# with a limit of time, HAIL_VM_TIMEOUT seconds (600 by default), after which
# it ends. In Windows, each process that it started ends with it.
#
# Each command in a BSD system runs in a shell with a limit of processes
# (ulimit -u, or -p in NetBSD and OpenBSD: the processes of the user and
# HAIL_TASKS, 1024 by default) and of the memory of each process (ulimit -v,
# or -d in OpenBSD, HAIL_MEMORY, 4G by default), as contrib/contain.sh does
# on this host without systemd. `test` copies the files of the repository
# that git does not ignore into /home/user/hail first, and by default runs
# every package that has tests. A build of TinyGo needs to work on Linux and
# WebAssembly only, so the BSD VMs test builds of Go.
#
# The VM linux runs each command as root through the incus agent, with the same
# limits and with HAIL_TEST_LOOP=1 and HAIL_TEST_MOUNT=1. So the tests that attach
# loop devices and mount file systems run there, and only there on this network.
# `test` runs the packages of those tests by default.
#
# Only one hail-vm.sh works with the VMs at a time. Each run takes the lock
# HAIL_VM_LOCK (/var/tmp/hail-vm.lock by default) with flock, waits for it at
# most HAIL_VM_LOCK_WAIT seconds (3600 by default), and gives it back when it
# ends. `status` takes no lock. The lock holds on this host only.
#
# Run one VM at a time. `start` refuses to start a VM while another VM of
# hail runs, unless ALLOW_MORE_VMS=1. Windows takes 12 GiB of memory, and
# each BSD system takes 4 GiB.
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
REPO=$(cd "$HERE/../.." && pwd)
CONFIG=${HAIL_VM_CONFIG:-$HOME/.config/hail-vms}
WIN=hail-win11
MAC=hail-macos
LINUX=hail-linux
FREEBSD=hail-freebsd
NETBSD=hail-netbsd
OPENBSD=hail-openbsd

die() {
	echo "hail-vm: $*" >&2
	exit 1
}

vm() {
	case "$1" in
		win) echo "$WIN" ;;
		mac) echo "$MAC" ;;
		linux) echo "$LINUX" ;;
		freebsd) echo "$FREEBSD" ;;
		netbsd) echo "$NETBSD" ;;
		openbsd) echo "$OPENBSD" ;;
		*) die "unknown VM $1, want win, mac, linux, freebsd, netbsd or openbsd" ;;
	esac
}

# is_bsd says whether the short name names a BSD system.
is_bsd() {
	case "$1" in
		freebsd | netbsd | openbsd) return 0 ;;
	esac
	return 1
}

# The file env gives the remote and the project, but does not replace a
# variable that is set already.
remote=${HAIL_VM_REMOTE:-} project=${HAIL_VM_PROJECT:-}
if [ -f "$CONFIG/env" ]; then
	# shellcheck source=/dev/null
	. "$CONFIG/env"
fi
REMOTE=${remote:-${HAIL_VM_REMOTE:-}}
PROJECT=${project:-${HAIL_VM_PROJECT:-}}
[ -n "$REMOTE" ] && [ -n "$PROJECT" ] || die "set HAIL_VM_REMOTE and HAIL_VM_PROJECT, or write them in $CONFIG/env"

TIMEOUT=${HAIL_VM_TIMEOUT:-600}
JOBS=${HAIL_VM_JOBS:-4}
LOCK=${HAIL_VM_LOCK:-/var/tmp/hail-vm.lock}

# lock takes the lock of the VMs until this script ends.
lock() {
	exec 9>> "$LOCK"
	flock -w "${HAIL_VM_LOCK_WAIT:-3600}" 9 || die "another hail-vm.sh holds $LOCK"
}

# vm_list prints the columns $2 of the VM with the full name in $1.
vm_list() {
	incus list "$REMOTE:" "^$1\$" --project "$PROJECT" -f csv -c "$2" < /dev/null
}

# vm_ip prints the IPv4 address of the VM with the full name in $1.
vm_ip() {
	vm_list "$1" 4 | cut -d' ' -f1
}

# vm_ssh runs ssh to the VM with the full name $1 and the address $2. The
# rest of its arguments are the command.
vm_ssh() {
	ssh -F "$CONFIG/ssh_config" -o HostName="$2" "$1" "${@:3}"
}

# win_ip prints the IPv4 address of the Windows VM.
win_ip() {
	vm_ip "$WIN"
}

# sh_quote prints its arguments for sh, each in single quotes.
sh_quote() {
	local a out=()
	for a in "$@"; do
		out+=("'${a//\'/\'\\\'\'}'")
	done
	printf '%s' "${out[*]}"
}

# bsd_sh runs the command line $2 of sh in the BSD VM $1 over SSH. Its
# standard input is that of bsd_sh.
bsd_sh() {
	local name ip
	name=$(vm "$1")
	ip=$(vm_ip "$name")
	[ -n "$ip" ] || die "$name has no address"
	vm_ssh "$name" "$ip" "$2"
}

# kbytes prints a size such as 4G or 512M in KiB, for ulimit -v.
kbytes() {
	local n=${1%[KkMmGg]}
	case "$1" in
		*[Gg]) echo $((n * 1024 * 1024)) ;;
		*[Mm]) echo $((n * 1024)) ;;
		*[Kk]) echo "$n" ;;
		*) echo $((n / 1024)) ;;
	esac
}

# bsd_guard prints the start of a command line of sh in the BSD VM $1 that
# goes to the folder $2, sets the limits of processes and of memory, and
# runs the rest of the line with the limit of time. A build of hail can
# start copies of itself without end (AGENTS.md, rule 15), and the limits
# stop it before it takes the VM. The sh of NetBSD and of OpenBSD names the
# limit of processes -p, and the sh of FreeBSD names it -u. The sh of OpenBSD
# has no limit -v, so the limit of the data segment, -d, takes its place. It
# cannot rise above the hard limit of the login class of the user.
# timeout runs as a child of the shell, because the timeout of OpenBSD fails in
# the leader of a session, which the shell of SSH is.
bsd_guard() {
	local tasks=${HAIL_TASKS:-1024} mem procs=-u vmem=-v
	[ "$1" != freebsd ] && procs=-p
	[ "$1" = openbsd ] && vmem=-d
	mem=$(kbytes "${HAIL_MEMORY:-4G}")
	printf 'cd %s && ulimit %s $(($(ps -U "$(id -u)" -o pid= | wc -l) + %d)) && ulimit %s %d && timeout -k 10 %d ' \
		"$(sh_quote "$2")" "$procs" "$tasks" "$vmem" "$mem" "$TIMEOUT"
}

# win_ps runs a PowerShell script in Windows over SSH. The script goes as
# UTF-16LE in base64, so that no shell on the way reads its quotes.
win_ps() {
	local ip enc
	ip=$(win_ip)
	[ -n "$ip" ] || die "$WIN has no address"
	enc=$(printf '$ProgressPreference="SilentlyContinue"; %s' "$1" | iconv -f utf-8 -t utf-16le | base64 -w0)
	# The default shell of SSH in hail-win11 is pwsh, which gives 1 for any
	# status but 0 unless the command line passes it on.
	vm_ssh "$WIN" "$ip" "powershell -NoProfile -NonInteractive -EncodedCommand $enc; exit \$LASTEXITCODE" < /dev/null
}

# win_copy copies the files and folders before the last argument into the
# folder of Windows that the last argument names, such as C:/hail/vfs/.
win_copy() {
	local ip
	ip=$(win_ip)
	scp -q -r -F "$CONFIG/ssh_config" -o HostName="$ip" "${@:1:$#-1}" "$WIN:${!#}" < /dev/null
}

# win_runner is the PowerShell function Run DIR PROGRAM ARGS. It runs the
# program in the folder DIR with its output on that of SSH, waits for it at
# most $TIMEOUT seconds, then ends it with each process that it started,
# and exits with its status. The programs of Git for Windows come first on
# the path, as in the CI of hail. Q quotes an argument as the C runtime of
# Microsoft reads it.
win_runner() {
	cat << EOF
function Q(\$s) {
	if (\$s -eq '') { return '""' }
	if (\$s -notmatch '[\s"]') { return \$s }
	\$r = '"'; \$n = 0
	foreach (\$c in \$s.ToCharArray()) {
		if (\$c -eq '\\') { \$n++; continue }
		if (\$c -eq '"') { \$r += ('\\' * (2 * \$n + 1)) + '"' } else { \$r += ('\\' * \$n) + \$c }
		\$n = 0
	}
	return \$r + ('\\' * (2 * \$n)) + '"'
}
function Run(\$dir, \$prog, [string[]] \$rest) {
	\$p = New-Object System.Diagnostics.Process
	\$p.StartInfo.FileName = \$prog
	\$p.StartInfo.Arguments = (\$rest | ForEach-Object { Q \$_ }) -join ' '
	\$p.StartInfo.WorkingDirectory = \$dir
	\$p.StartInfo.UseShellExecute = \$false
	\$git = 'C:\Program Files\Git\usr\bin'
	if (Test-Path \$git) { \$p.StartInfo.EnvironmentVariables['PATH'] = \$git + ';' + \$env:PATH }
	[void]\$p.Start()
	if (-not \$p.WaitForExit(${TIMEOUT}000)) {
		taskkill /T /F /PID \$p.Id | Out-Null
		[Console]::Error.WriteLine("hail-vm: the command ran out of its ${TIMEOUT}s, and was ended")
		exit 124
	}
	exit \$p.ExitCode
}
EOF
}

# win_args prints the arguments as a list of PowerShell, each in base64, so
# that no quote reaches PowerShell as text.
win_args() {
	local a out=""
	for a in "$@"; do
		out+="[Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('$(printf '%s' "$a" | base64 -w0)')),"
	done
	printf '@(%s)' "${out%,}"
}

# run runs a command in the VM, with standard input closed: over SSH in
# Windows and the BSD systems, within the limit of time, and through the
# incus agent in macOS and Linux. In a BSD system, the command runs in
# /home/user/hail, or in the folder of HAIL_VM_DIR, within the limits of
# bsd_guard.
run() {
	local which=$1 name
	name=$(vm "$1")
	shift
	case "$which" in
		win)
			local dir=${HAIL_VM_DIR:-C:\\hail}
			win_ps "$(win_runner); \$a = $(win_args "$@"); \$r = @(); if (\$a.Length -gt 1) { \$r = \$a[1..(\$a.Length - 1)] }; Run '$dir' \$a[0] \$r"
			;;
		freebsd | netbsd | openbsd)
			bsd_sh "$which" "mkdir -p hail && $(bsd_guard "$which" "${HAIL_VM_DIR:-/home/user/hail}")$(sh_quote "$@"); exit \$?" < /dev/null
			;;
		linux)
			incus exec "$REMOTE:$name" --project "$PROJECT" --cwd "${HAIL_VM_DIR:-/root}" \
				--env HAIL_TEST_LOOP=1 --env HAIL_TEST_MOUNT=1 -- bash -c \
				"$(printf 'ulimit -u %d -v %d && exec timeout -k 10 %d "$@"' "${HAIL_TASKS:-4096}" "$(kbytes "${HAIL_MEMORY:-4G}")" "$TIMEOUT")" \
				bash "$@" < /dev/null
			;;
		*) incus exec "$REMOTE:$name" --project "$PROJECT" -- "$@" < /dev/null ;;
	esac
}

# wait_agent waits until the VM answers: SSH for Windows and the BSD
# systems, and the incus agent for macOS and Linux.
wait_agent() {
	local name
	name=$(vm "$1")
	for _ in $(seq 1 120); do
		case "$1" in
			win) [ -n "$(win_ip)" ] && win_ps 'exit 0' > /dev/null 2>&1 && return 0 ;;
			mac | linux) incus exec "$REMOTE:$name" --project "$PROJECT" -- true < /dev/null > /dev/null 2>&1 && return 0 ;;
			freebsd | netbsd | openbsd) [ -n "$(vm_ip "$name")" ] && bsd_sh "$1" true < /dev/null > /dev/null 2>&1 && return 0 ;;
		esac
		sleep 5
	done
	die "$name did not answer"
}

status() {
	incus list "$REMOTE:" '^hail-' --project "$PROJECT" -f table -c nst4S < /dev/null
}

start() {
	local name others state
	name=$(vm "$1")
	state=$(vm_list "$name" s)
	[ -n "$state" ] || die "there is no VM $name (docs/VMS.md)"
	if [ "$state" != RUNNING ]; then
		# Three VMs at a time once took all the memory of a host and stopped
		# it, so start a VM only when no other VM of hail runs.
		others=$(incus list "$REMOTE:" '^hail-' status=running --project "$PROJECT" -f csv -c n < /dev/null | tr '\n' ' ')
		if [ -n "$others" ] && [ "${ALLOW_MORE_VMS:-}" != 1 ]; then
			die "other VMs run ($others), so $name does not start. Stop them, or set ALLOW_MORE_VMS=1"
		fi
		incus start "$REMOTE:$name" --project "$PROJECT" < /dev/null
	fi
	wait_agent "$1"
	echo "$name is running"
}

stop() {
	local name
	name=$(vm "$1")
	if [ "$(vm_list "$name" s)" = STOPPED ]; then
		echo "$name is stopped"
		return 0
	fi
	case "$1" in
		win) win_ps 'shutdown /s /t 0' 2> /dev/null || true ;;
		mac) run mac shutdown -h now 2> /dev/null || true ;;
		linux) run linux systemctl poweroff 2> /dev/null || true ;;
		freebsd | netbsd | openbsd) bsd_sh "$1" 'sudo -n /sbin/shutdown -p now || doas -n /sbin/shutdown -p now' < /dev/null > /dev/null 2>&1 || true ;;
	esac
	for _ in $(seq 1 60); do
		if [ "$(vm_list "$name" s)" = STOPPED ]; then
			echo "$name is stopped"
			return 0
		fi
		sleep 5
	done
	# Fast Startup is off in hail-win11, so Windows shuts down on the ACPI
	# request when SSH does not answer.
	if incus stop "$REMOTE:$name" --project "$PROJECT" --timeout 120 < /dev/null; then
		echo "$name is stopped, through ACPI"
		return 0
	fi
	incus stop --force "$REMOTE:$name" --project "$PROJECT" < /dev/null
	echo "$name is stopped, by force"
}

# bsd_push copies the files of the repository that git does not ignore
# into /home/user/hail in the BSD VM $1, in place of what was there. Some
# tests read files outside their package, such as the documents.
bsd_push() {
	(cd "$REPO" && git ls-files -co --exclude-standard -z |
		while IFS= read -r -d '' f; do [ -e "$f" ] && printf '%s\0' "$f"; done |
		tar --null -czf - -T -) |
		bsd_sh "$1" 'rm -rf hail && mkdir hail && tar -xzf - -C hail'
}

# test_bsd builds, copies and runs the test binaries of the packages in a
# BSD system, in their folders in a copy of the repository.
test_bsd() {
	local which=$1 name goos tmp
	shift
	name=$(vm "$which")
	goos=$which
	[ "${TINYGO:-}" = 1 ] && die "a build of TinyGo needs to work only on Linux and WebAssembly, so $name tests builds of Go"
	local pkgs=("$@")
	if [ ${#pkgs[@]} -eq 0 ]; then
		mapfile -t pkgs < <(cd "$REPO" && GOOS=$goos go list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.Dir}}{{end}}' ./... | sed "s|^$REPO|.|")
	fi
	start "$which"
	tmp=$(mktemp -d)
	# The trap removes itself, so that it does not run again when test_vm
	# returns, after tmp is gone.
	trap 'rm -rf "$tmp"; trap - RETURN' RETURN
	local pkg rel bin built=()
	for pkg in "${pkgs[@]}"; do
		rel=${pkg#./}
		[ "$rel" = . ] && rel=
		bin=$(basename "${rel:-hail}").test
		mkdir -p "$tmp/hail/$rel"
		(cd "$REPO" && GOOS=$goos GOARCH=amd64 CGO_ENABLED=0 go test -p "$JOBS" -c -o "$tmp/hail/$rel/$bin" "$pkg")
		[ -f "$tmp/hail/$rel/$bin" ] && built+=("$pkg")
	done
	bsd_push "$which"
	(cd "$tmp" && tar -czf - hail) | bsd_sh "$which" 'tar -xzf -'
	local failed=0 args extra
	for pkg in "${built[@]}"; do
		rel=${pkg#./}
		[ "$rel" = . ] && rel=
		bin=$(basename "${rel:-hail}").test
		echo "== go test $pkg on $name"
		# The test binary ends itself before the limit of time of run, so
		# that it prints where each test waits.
		args=(-test.v -test.timeout="$((TIMEOUT > 60 ? TIMEOUT - 30 : TIMEOUT))s")
		[ -n "${RUN:-}" ] && args+=(-test.run="$RUN")
		read -ra extra <<< "${ARGS:-}"
		args+=("${extra[@]}")
		if ! HAIL_VM_DIR=/home/user/hail/$rel run "$which" "./$bin" "${args[@]}"; then
			failed=$((failed + 1))
		fi
	done
	echo "== $failed of ${#built[@]} packages failed on $name"
	[ "$failed" = 0 ]
}

# repo_tar writes to standard output a tar archive, compressed with gzip, of
# the files of the repository that git does not ignore, and of the files in
# the folder $1, which go to the same paths. Some tests read files outside
# their package, such as the documents, bundled.go of repl and the YAML
# cases of brush.
repo_tar() {
	local list
	list=$(mktemp)
	(cd "$REPO" && git ls-files -co --exclude-standard -z |
		while IFS= read -r -d '' f; do [ -e "$f" ] && printf '%s\0' "$f"; done) > "$list"
	(cd "$REPO" && tar --null -cf - -T "$list") > "$1.tar"
	rm -f "$list"
	tar -rf "$1.tar" -C "$1" .
	gzip -c "$1.tar"
	rm -f "$1.tar"
}

# test builds, copies and runs the test binaries of the packages in the VM.
# In Windows and macOS, the files of the repository and the binaries go
# into C:\hail or /Users/user/hail, in place of what was there, and each
# binary runs in the folder of its package, as in test_bsd.
test_vm() {
	local which=$1 name goos dir sep exe build tmp
	shift
	if is_bsd "$which"; then
		test_bsd "$which" "$@"
		return
	fi
	name=$(vm "$which")
	case "$which" in
		win) goos=windows dir='C:\hail' sep='\' exe=.exe ;;
		mac) goos=darwin dir=/Users/user/hail sep=/ exe= ;;
		linux) goos=linux dir=/root/hail sep=/ exe= ;;
	esac
	local pkgs=("$@")
	if [ ${#pkgs[@]} -eq 0 ]; then
		pkgs=(./syntax ./vfs ./proc ./internal/compat)
		[ "$which" = linux ] && pkgs=(./proc ./applets/losetup ./applets/mount ./applets/lsblk ./applets/blkid ./applets/findmnt ./applets/nsenter ./applets/unshare)
	fi
	# A build of TinyGo needs a stack of 8 MB for each goroutine (D28).
	local flags=()
	build=go
	if [ "${TINYGO:-}" = 1 ]; then
		build=tinygo
		flags=(-stack-size=8MB -tags noasm)
	fi
	start "$which"
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' RETURN
	local pkg rel bin vmdir built=()
	mkdir -p "$tmp/bin"
	for pkg in "${pkgs[@]}"; do
		rel=${pkg#./}
		[ "$rel" = . ] && rel=
		bin=$(basename "${rel:-hail}").test$exe
		mkdir -p "$tmp/bin/$rel"
		if (cd "$REPO" && GOOS=$goos GOARCH=amd64 CGO_ENABLED=0 $build test "${flags[@]}" -c -o "$tmp/bin/$rel/$bin" "$pkg"); then
			[ -f "$tmp/bin/$rel/$bin" ] && built+=("$pkg")
		fi
	done
	repo_tar "$tmp/bin" > "$tmp/hail.tgz"
	case "$which" in
		win)
			win_ps "Remove-Item -Recurse -Force -ErrorAction SilentlyContinue '$dir'; New-Item -ItemType Directory -Force '$dir' | Out-Null"
			win_copy "$tmp/hail.tgz" C:/hail/
			win_ps "tar -xzf C:\hail\hail.tgz -C C:\hail; exit \$LASTEXITCODE"
			;;
		mac | linux)
			run "$which" sh -c "rm -rf '$dir' && mkdir -p '$dir'"
			incus file push "$tmp/hail.tgz" "$REMOTE:$name$dir/hail.tgz" --project "$PROJECT" < /dev/null > /dev/null
			run "$which" tar -xzf "$dir/hail.tgz" -C "$dir"
			;;
	esac
	local failed=0
	for pkg in "${built[@]}"; do
		rel=${pkg#./}
		[ "$rel" = . ] && rel=
		bin=$(basename "${rel:-hail}").test$exe
		vmdir="$dir${rel:+$sep${rel//\//$sep}}"
		echo "== $build test $pkg on $name"
		# A test binary of TinyGo has no -test.timeout. The limit of time
		# of run holds for it.
		local args=(-test.v) extra
		[ "$build" = go ] && args+=(-test.timeout="${TIMEOUT}s")
		[ -n "${RUN:-}" ] && args+=(-test.run="$RUN")
		read -ra extra <<< "${ARGS:-}"
		args+=("${extra[@]}")
		case "$which" in
			win)
				if ! HAIL_VM_DIR=$vmdir run win "$vmdir$sep$bin" "${args[@]}"; then
					failed=$((failed + 1))
				fi
				;;
			linux)
				if ! HAIL_VM_DIR=$vmdir run linux "./$bin" "${args[@]}"; then
					failed=$((failed + 1))
				fi
				;;
			mac)
				if ! incus exec "$REMOTE:$name" --project "$PROJECT" --cwd "$vmdir" -- "$vmdir$sep$bin" "${args[@]}" < /dev/null; then
					failed=$((failed + 1))
				fi
				;;
		esac
	done
	failed=$((failed + ${#pkgs[@]} - ${#built[@]}))
	echo "== $failed of ${#pkgs[@]} packages failed on $name"
	[ "$failed" = 0 ]
}

# compat_bsd runs the YAML cases in a BSD system, in /home/user/compat,
# against hail, or against the shell that a flag --shell names, such as the
# bash of the system. compat contains itself with a limit of processes, and
# bsd_guard adds the limit of memory and of time.
compat_bsd() {
	local which=$1 goos=$1 tmp
	shift
	start "$which"
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"; trap - RETURN' RETURN
	mkdir -p "$tmp/compat/internal/compat"
	(cd "$REPO" && GOOS=$goos GOARCH=amd64 CGO_ENABLED=0 go build -p "$JOBS" -o "$tmp/compat/hail" .)
	(cd "$REPO" && GOOS=$goos GOARCH=amd64 CGO_ENABLED=0 go build -p "$JOBS" -o "$tmp/compat/compat" ./internal/cmd/compat)
	cp -r "$REPO/internal/compat/testdata" "$tmp/compat/internal/compat/"
	rm -rf "$tmp/compat/internal/compat/testdata/bash"
	(cd "$tmp" && tar -czf - compat) | bsd_sh "$which" 'rm -rf compat && tar -xzf -'
	local shell=(--shell /home/user/compat/hail) a
	for a in "$@"; do
		case "$a" in
			--shell | --shell=*) shell=() ;;
		esac
	done
	# The cases take longer than the default limit of time.
	TIMEOUT=${HAIL_VM_TIMEOUT:-1800}
	HAIL_VM_DIR=/home/user/compat run "$which" ./compat "${shell[@]}" -v "$@"
}

# compat_vm runs the YAML cases in Windows against hail.exe, or in a BSD
# system (compat_bsd).
compat_vm() {
	local which=${1:?win, freebsd, netbsd or openbsd} tmp
	shift
	if is_bsd "$which"; then
		compat_bsd "$which" "$@"
		return
	fi
	[ "$which" = win ] || die "compat runs only in win, freebsd, netbsd and openbsd"
	start win
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' RETURN
	(cd "$REPO" && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -p "$JOBS" -o "$tmp/hail.exe" .)
	(cd "$REPO" && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -p "$JOBS" -o "$tmp/compat.exe" ./internal/cmd/compat)
	(cd "$REPO/internal/compat" && tar -czf "$tmp/data.tgz" testdata)
	win_ps "Remove-Item -Recurse -Force -ErrorAction SilentlyContinue 'C:\hail\compat'; New-Item -ItemType Directory -Force 'C:\hail\compat\internal\compat' | Out-Null"
	win_copy "$tmp/hail.exe" "$tmp/compat.exe" "$tmp/data.tgz" C:/hail/compat/
	win_ps "tar -xzf C:\hail\compat\data.tgz -C C:\hail\compat\internal\compat"
	# The cases take longer than the default limit of time.
	TIMEOUT=${HAIL_VM_TIMEOUT:-1800}
	HAIL_VM_DIR='C:\hail\compat' run win 'C:\hail\compat\compat.exe' --shell 'C:\hail\compat\hail.exe' -v "$@"
}

cmd=${1:-}
shift || true
VMS='win, mac, linux, freebsd, netbsd or openbsd'
case "$cmd" in
	start | stop | exec | test | compat) lock ;;
esac
case "$cmd" in
	status) status ;;
	start) start "${1:?$VMS}" ;;
	stop) stop "${1:?$VMS}" ;;
	exec)
		which=${1:?$VMS}
		shift
		run "$which" "$@"
		;;
	test) test_vm "$@" ;;
	compat) compat_vm "$@" ;;
	*) die "usage: hail-vm.sh status, start|stop VM, exec VM COMMAND, test VM [PACKAGE...], or compat VM [FLAG...], where VM is $VMS" ;;
esac
