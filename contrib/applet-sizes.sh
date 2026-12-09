#!/bin/bash
# applet-sizes.sh prints the size of each program in the folders that it
# gets, as built and without its symbols, and the smallest, the median, the
# largest and the sum of each folder (W88):
#
#   go run ./internal/cmd/appletgolden -build go -dir /var/tmp/hail-applets/go
#   contrib/applet-sizes.sh /var/tmp/hail-applets/go
#
# It skips links, and strips a copy of each program with strip of binutils,
# which removes what -ldflags='-s -w' of Go and -no-debug of TinyGo remove.
# The sizes are in bytes.
set -euo pipefail

[ $# -gt 0 ] || {
	echo "usage: applet-sizes.sh DIR..." >&2
	exit 2
}
tmp=$(mktemp -d "${TMPDIR:-/tmp}/applet-sizes.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

for dir in "$@"; do
	echo "# $dir: name, size, size without symbols"
	for f in "$dir"/*; do
		[ -f "$f" ] && [ ! -L "$f" ] && [ -x "$f" ] || continue
		strip -o "$tmp/s" "$f" 2> /dev/null || cp "$f" "$tmp/s"
		printf '%s\t%s\t%s\n' "${f##*/}" "$(stat -c %s "$f")" "$(stat -c %s "$tmp/s")"
	done | sort -t $'\t' -k2,2n | tee "$tmp/list"
	sort -t $'\t' -k3,3n "$tmp/list" | awk -F '\t' '
		{ size[NR] = $2; strip[NR] = $3; total += $2; totals += $3 }
		END {
			if (NR == 0) exit
			asort(size)
			printf "# %d programs. Smallest %.2f MB, median %.2f MB, largest %.2f MB, sum %.1f MB.\n",
				NR, size[1] / 1e6, size[int((NR + 1) / 2)] / 1e6, size[NR] / 1e6, total / 1e6
			printf "# Without symbols: smallest %.2f MB, median %.2f MB, largest %.2f MB, sum %.1f MB.\n",
				strip[1] / 1e6, strip[int((NR + 1) / 2)] / 1e6, strip[NR] / 1e6, totals / 1e6
		}'
done
