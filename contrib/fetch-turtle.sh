#!/bin/sh
# fetch-turtle.sh fetches the source of charmbracelet/turtle at the pinned
# commit into a folder outside the repository, by default
# /var/tmp/hail-suites/turtle:
#
#   contrib/fetch-turtle.sh [DIR]
#
# "appletgolden -turtle DIR" then takes the runs of the programs out of the
# tests of turtle, and "go test ./internal/turtle" runs them under hail.
# CONTRIBUTING.md says how. The files of turtle are under the license
# Apache-2.0. The repository holds only the cases that it takes over, with
# the notice of turtle beside them.
#
# This script only unpacks the source. Do not run turtle or its tests on a
# host: the tests hold commands such as "rm -r /". appletgolden runs them in
# a container.
#
# The commit here must be the same as Commit in internal/turtle.
set -eu

commit=7b136b37f2f927c0d5672fb4590e66d07b901e74
sum=602dcfcf1b132337447979c9ad4e856e3e3a0579e7148974375de546d4f1a634
dir=${1:-/var/tmp/hail-suites/turtle}

if [ -f "$dir/HAIL-COMMIT" ] && [ "$(cat "$dir/HAIL-COMMIT")" = "$commit" ]; then
	echo "$dir already holds turtle at $commit"
	exit 0
fi
if [ -e "$dir" ]; then
	echo "fetch-turtle.sh: $dir is there and does not hold turtle at $commit. Remove it first." >&2
	exit 1
fi

tmp=$(mktemp -d "${TMPDIR:-/tmp}/hail-turtle-fetch.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
curl -fsSL -o "$tmp/turtle.tar.gz" "https://codeload.github.com/charmbracelet/turtle/tar.gz/$commit"
got=$(sha256sum "$tmp/turtle.tar.gz" | cut -d' ' -f1)
if [ "$got" != "$sum" ]; then
	echo "fetch-turtle.sh: the archive has the SHA-256 $got, and the pin is $sum" >&2
	exit 1
fi
mkdir "$tmp/src"
tar -xzf "$tmp/turtle.tar.gz" -C "$tmp/src" --strip-components=1 --no-same-owner
printf '%s\n' "$commit" >"$tmp/src/HAIL-COMMIT"
mkdir -p "$(dirname "$dir")"
mv "$tmp/src" "$dir"
echo "fetched turtle at $commit into $dir"
