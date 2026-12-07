#!/bin/bash
# contain.sh runs a command inside limits of processes and memory, for a run
# of a build of hail that no test has passed yet:
#
#   contrib/contain.sh ./hail -c 'echo hi'
#   contrib/contain.sh go test ./interp
#
# A shell can start copies of itself without end, through "$BASH" in a
# script, and fill the process table and the memory of the host within
# seconds. On 2026-11-28 a build of hail did this during a run of the YAML
# cases. internal/cmd/compat and internal/cmd/golden contain themselves. Use
# this for every other run.
#
# With a systemd user manager, the command runs in a scope with TasksMax and
# MemoryMax. Without one, it runs with a lower limit of processes
# (ulimit -u), which counts every process of the user and does not limit
# memory. HAIL_TASKS and HAIL_MEMORY change the limits. When AGENT_SLICE
# names a slice, the scope goes in that slice, so that the limits of the
# slice also apply. Otherwise systemd puts it in app.slice.
#
# Without --expand-environment=no, systemd-run expands $ in the arguments, so
# that $$ arrives as $. A systemd older than 254 does not know the flag, and
# then the command runs under ulimit -u.
set -euo pipefail

tasks=${HAIL_TASKS:-1024}
memory=${HAIL_MEMORY:-4G}

[ $# -gt 0 ] || {
	echo "usage: contain.sh COMMAND [ARGS]" >&2
	exit 2
}

if command -v systemd-run > /dev/null && systemd-run --user --scope --quiet --expand-environment=no true 2> /dev/null; then
	exec systemd-run --user --scope --quiet --expand-environment=no \
		${AGENT_SLICE:+--slice="$AGENT_SLICE"} -p TasksMax="$tasks" -p MemoryMax="$memory" -p MemorySwapMax=0 \
		--setenv=HAIL_CONTAINED=scope -- "$@"
fi
n=$(ps -U "$(id -u)" -o pid= | wc -l)
ulimit -u $((n + tasks))
HAIL_CONTAINED=ulimit exec "$@"
