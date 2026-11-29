#!/bin/bash
# hail-vm.sh drives the two VMs that test hail on Windows and macOS, on the
# local incus. The VMs are in the incus project hail: hail-win11 (Windows 11)
# and hail-macos (macOS 15 on Intel). docs/VMS.md says how they were made and
# the rules for using them.
#
#   hail-vm.sh status
#   hail-vm.sh start win|mac
#   hail-vm.sh stop win|mac
#   hail-vm.sh exec win|mac COMMAND [ARGS]
#   hail-vm.sh test win|mac [PACKAGE...]
#   hail-vm.sh compat win [FLAG...]
#
# `test` builds the test binary of each package for the VM on this host, with
# Go, or with TinyGo and -stack-size=8MB when TINYGO=1 (D28). It copies each
# binary into the VM with the testdata folder of its package, runs it there in
# the folder of the package, and prints its output. The default packages are
# ./syntax ./vfs ./proc ./internal/compat. RUN=regexp passes -test.run to each
# binary. No Go toolchain is needed in the VM.
#
# `compat` builds hail and internal/cmd/compat for Windows with Go, copies
# them into the VM with the YAML cases and the golden files, runs the cases
# there, and prints the report of compat -v. The flags go to compat, such as
# --run compat/arrays. A build of TinyGo for Windows cannot run there
# (docs/DESIGN.md), so compat uses Go.
#
# The incus agent of Windows stops answering after a few calls (docs/VMS.md),
# so `exec` and `test` reach Windows over SSH and copy files with scp, as
# the user user, with the key in HAIL_VM_KEY (~/.ssh/id_ed25519 by default).
# incus still starts and stops the VM. Each command in Windows runs with a
# limit of time, HAIL_VM_TIMEOUT seconds (600 by default), after which it
# ends with every process that it started.
#
# Run one VM at a time. `start` refuses to start a VM while another VM runs,
# in any project, unless ALLOW_MORE_VMS=1. Windows takes 12 GiB of memory and
# macOS takes 8 GiB.
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
REPO=$(cd "$HERE/../.." && pwd)
PROJECT=${PROJECT:-hail}
WIN=hail-win11
MAC=hail-macos

die() {
	echo "hail-vm: $*" >&2
	exit 1
}

vm() {
	case "$1" in
		win) echo "$WIN" ;;
		mac) echo "$MAC" ;;
		*) die "unknown VM $1, want win or mac" ;;
	esac
}

KEY=${HAIL_VM_KEY:-$HOME/.ssh/id_ed25519}
TIMEOUT=${HAIL_VM_TIMEOUT:-600}
SSH_OPTS=(-i "$KEY" -o BatchMode=yes -o ConnectTimeout=10 -o LogLevel=ERROR -o StrictHostKeyChecking=accept-new)

# win_ip prints the IPv4 address of the Windows VM.
win_ip() {
	incus list "$WIN" --project "$PROJECT" -f csv -c 4 < /dev/null | cut -d' ' -f1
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
	ssh "${SSH_OPTS[@]}" user@"$ip" "powershell -NoProfile -NonInteractive -EncodedCommand $enc; exit \$LASTEXITCODE" < /dev/null
}

# win_copy copies the files and folders before the last argument into the
# folder of Windows that the last argument names, such as C:/hail/vfs/.
win_copy() {
	local ip
	ip=$(win_ip)
	scp -q -r "${SSH_OPTS[@]}" "${@:1:$#-1}" user@"$ip":"${!#}" < /dev/null
}

# win_runner is the PowerShell function Run DIR PROGRAM ARGS. It runs the
# program in the folder DIR with its output on that of SSH, waits for it at
# most $TIMEOUT seconds, then ends it with each process that it started,
# and exits with its status. Q quotes an argument as the C runtime of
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
# Windows, within the limit of time, and through the incus agent in macOS.
run() {
	local name
	name=$(vm "$1")
	shift
	case "$name" in
		"$WIN")
			local dir=${HAIL_VM_DIR:-C:\\hail}
			win_ps "$(win_runner); \$a = $(win_args "$@"); \$r = @(); if (\$a.Length -gt 1) { \$r = \$a[1..(\$a.Length - 1)] }; Run '$dir' \$a[0] \$r"
			;;
		*) incus exec "$name" --project "$PROJECT" -- "$@" < /dev/null ;;
	esac
}

# wait_agent waits until the VM answers: SSH for Windows, and the incus
# agent for macOS.
wait_agent() {
	local name
	name=$(vm "$1")
	for _ in $(seq 1 120); do
		case "$1" in
			win) [ -n "$(win_ip)" ] && win_ps 'exit 0' > /dev/null 2>&1 && return 0 ;;
			mac) incus exec "$name" --project "$PROJECT" -- true < /dev/null > /dev/null 2>&1 && return 0 ;;
		esac
		sleep 5
	done
	die "$name did not answer"
}

status() {
	incus list --project "$PROJECT" -f table -c nsP
	echo "running in any project: $(incus list --all-projects status=running -f csv -c en < /dev/null | tr '\n' ' ')"
}

start() {
	local name others
	name=$(vm "$1")
	if [ "$(incus list "$name" --project "$PROJECT" -f csv -c s)" != RUNNING ]; then
		# Three VMs at a time once took all the memory of a host and stopped
		# it, so start a VM only when no other VM runs, in any project.
		others=$(incus list --all-projects type=virtual-machine status=running -f csv -c en < /dev/null | tr '\n' ' ')
		if [ -n "$others" ] && [ "${ALLOW_MORE_VMS:-}" != 1 ]; then
			die "other VMs run ($others), so $name does not start. Stop them, or set ALLOW_MORE_VMS=1"
		fi
		incus start "$name" --project "$PROJECT" < /dev/null
	fi
	wait_agent "$1"
	echo "$name is running"
}

stop() {
	local name
	name=$(vm "$1")
	if [ "$(incus list "$name" --project "$PROJECT" -f csv -c s)" = STOPPED ]; then
		echo "$name is stopped"
		return 0
	fi
	case "$1" in
		win) win_ps 'shutdown /s /t 0' 2> /dev/null || true ;;
		mac) run mac shutdown -h now 2> /dev/null || true ;;
	esac
	for _ in $(seq 1 60); do
		if [ "$(incus list "$name" --project "$PROJECT" -f csv -c s)" = STOPPED ]; then
			echo "$name is stopped"
			return 0
		fi
		sleep 5
	done
	# Fast Startup is off in hail-win11, so Windows shuts down on the ACPI
	# request when SSH does not answer.
	if incus stop "$name" --project "$PROJECT" --timeout 120 < /dev/null; then
		echo "$name is stopped, through ACPI"
		return 0
	fi
	incus stop --force "$name" --project "$PROJECT" < /dev/null
	echo "$name is stopped, by force"
}

# test builds, copies and runs the test binaries of the packages in the VM.
test_vm() {
	local which=$1 name goos dir sep exe build tmp
	shift
	name=$(vm "$which")
	case "$which" in
		win) goos=windows dir='C:\hail' sep='\' exe=.exe ;;
		mac) goos=darwin dir=/Users/user/hail sep=/ exe= ;;
	esac
	local pkgs=("$@")
	[ ${#pkgs[@]} -eq 0 ] && pkgs=(./syntax ./vfs ./proc ./internal/compat)
	# A build of TinyGo needs a stack of 8 MB for each goroutine (D28).
	local flags=()
	build=go
	if [ "${TINYGO:-}" = 1 ]; then
		build=tinygo
		flags=(-stack-size=8MB)
	fi
	start "$which"
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' RETURN
	local failed=0 pkg rel bin vmdir
	for pkg in "${pkgs[@]}"; do
		rel=${pkg#./}
		bin=$(basename "$rel").test$exe
		mkdir -p "$tmp/$rel"
		echo "== $build test $pkg on $name"
		(cd "$REPO" && GOOS=$goos GOARCH=amd64 CGO_ENABLED=0 $build test "${flags[@]}" -c -o "$tmp/$rel/$bin" "$pkg")
		if [ -d "$REPO/$rel/testdata" ]; then
			cp -r "$REPO/$rel/testdata" "$tmp/$rel/"
		fi
		vmdir="$dir$sep${rel//\//$sep}"
		# A test binary of TinyGo has no -test.timeout. The limit of time
		# of run holds for it.
		local args=(-test.v)
		[ "$build" = go ] && args+=(-test.timeout="${TIMEOUT}s")
		[ -n "${RUN:-}" ] && args+=(-test.run="$RUN")
		case "$which" in
			win)
				win_ps "Remove-Item -Recurse -Force -ErrorAction SilentlyContinue '$vmdir'; New-Item -ItemType Directory -Force '$vmdir' | Out-Null"
				win_copy "$tmp/$rel/." "C:/hail/$rel/"
				if ! HAIL_VM_DIR=$vmdir run win "$vmdir$sep$bin" "${args[@]}"; then
					failed=$((failed + 1))
				fi
				;;
			mac)
				run mac sh -c "rm -rf '$vmdir' && mkdir -p '$vmdir'"
				incus file push -r "$tmp/$rel/." "$name$vmdir/" --project "$PROJECT" < /dev/null > /dev/null
				if ! incus exec "$name" --project "$PROJECT" --cwd "$vmdir" -- "$vmdir$sep$bin" "${args[@]}" < /dev/null; then
					failed=$((failed + 1))
				fi
				;;
		esac
	done
	echo "== $failed of ${#pkgs[@]} packages failed on $name"
	[ "$failed" = 0 ]
}

# compat_vm runs the YAML cases in Windows against hail.exe.
compat_vm() {
	local which=${1:?win} tmp
	shift
	[ "$which" = win ] || die "compat runs only in win"
	start win
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' RETURN
	(cd "$REPO" && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o "$tmp/hail.exe" .)
	(cd "$REPO" && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o "$tmp/compat.exe" ./internal/cmd/compat)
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
case "$cmd" in
	status) status ;;
	start) start "${1:?win or mac}" ;;
	stop) stop "${1:?win or mac}" ;;
	exec)
		which=${1:?win or mac}
		shift
		run "$which" "$@"
		;;
	test) test_vm "$@" ;;
	compat) compat_vm "$@" ;;
	*) die "usage: hail-vm.sh status, start|stop win|mac, exec win|mac COMMAND, test win|mac [PACKAGE...], or compat win [FLAG...]" ;;
esac
