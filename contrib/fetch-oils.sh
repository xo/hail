#!/bin/sh
# fetch-oils.sh fetches the spec tests of Oils at the pinned commit into a
# folder outside the repository, by default /var/tmp/hail-suites/oils:
#
#   contrib/fetch-oils.sh [DIR]
#
# internal/cmd/compat --oils-specs DIR then runs the files spec/*.test.sh
# under the pinned bash and under hail, and compares the answers. The files
# of Oils are not part of hail, and the repository never holds them.
#
# Oils marks a release with a branch, not a tag. The pin is the commit at
# the head of the branch release/0.38.0, and internal/compat/oilsspec.go
# holds the same commit (OilsCommit). The script writes the commit into the
# file HAIL-COMMIT in DIR, and the harness refuses a copy of another commit.
set -eu

release=0.38.0
commit=a681da6c12a1f6280539e2e2a068720ace54db07
dir=${1:-/var/tmp/hail-suites/oils}

if [ -f "$dir/HAIL-COMMIT" ] && [ "$(cat "$dir/HAIL-COMMIT")" = "$commit" ]; then
	echo "$dir already holds Oils $release at $commit"
	exit 0
fi
if [ -e "$dir" ]; then
	echo "fetch-oils.sh: $dir is there and does not hold Oils at $commit. Remove it first." >&2
	exit 1
fi

tmp=$(mktemp -d "${TMPDIR:-/tmp}/hail-oils-fetch.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
curl -fsSL -o "$tmp/oils.tar.gz" "https://github.com/oils-for-unix/oils/archive/$commit.tar.gz"
mkdir "$tmp/src"
tar -xzf "$tmp/oils.tar.gz" -C "$tmp/src"
# The archive of GitHub holds one folder that names the commit.
if [ ! -d "$tmp/src/oils-$commit/spec" ]; then
	echo "fetch-oils.sh: the archive holds no folder oils-$commit/spec" >&2
	exit 1
fi
mkdir -p "$(dirname "$dir")"
mv "$tmp/src/oils-$commit" "$dir"
printf '%s\n' "$commit" >"$dir/HAIL-COMMIT"
echo "fetched Oils $release at $commit into $dir"
