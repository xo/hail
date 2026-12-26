#!/bin/bash
# fetch.sh gets the regression scripts of C tmux, for a host that does not
# build it:
#
#   test/regress/fetch.sh FOLDER
#
# FOLDER must not exist. The scripts are those of the commit that
# docs/upstream/upstreams.tsv names: matched, or base while matched is empty.
set -euo pipefail

[ $# -eq 1 ] || {
	echo "usage: fetch.sh FOLDER" >&2
	exit 2
}
table=$(dirname "$0")/../../docs/upstream/upstreams.tsv
url=$(awk -F'\t' '$1 == "tmux" { print $2 }' "$table")
commit=$(awk -F'\t' '$1 == "tmux" { print ($8 != "" ? $8 : $7) }' "$table")

mkdir "$1"
git -C "$1" init --quiet
git -C "$1" fetch --quiet --depth 1 "$url" "$commit"
git -C "$1" checkout --quiet FETCH_HEAD
echo "$1: the scripts of $commit"
