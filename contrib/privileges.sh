#!/bin/bash
# privileges.sh checks that hail gives no user more rights than GNU bash and the GNU
# programs give (D56, W111, W112):
#
#   contrib/privileges.sh [HAIL]
#
# It starts two containers with podman, without root and without a network. One has
# GNU bash and the programs of Ubuntu, and in the other one hail stands for them. In
# both, a user with a hostile environment starts a probe through sudo, su, doas, sshd,
# cron and a program with the set-user-ID bit. internal/cmd/privtest says what it
# compares. HAIL is a hail for Linux without cgo, and the script builds one when it is
# not given.
#
# The first run fetches the packages of the container, and builds the pinned bash for
# it from the sources that contrib/build-bash.sh keeps (D8). HAIL_BASH_DIR names their
# folder, /var/tmp/hail-bash by default. HAIL_PRIV_DIR names the folder for the builds
# and the answers, /var/tmp/hail-privileges by default.
set -euo pipefail

cd "$(dirname "$0")/.."
src=${HAIL_BASH_DIR:-/var/tmp/hail-bash}/bash-5.3.20
dir=${HAIL_PRIV_DIR:-/var/tmp/hail-privileges}
base=docker.io/library/ubuntu:24.04
image=localhost/hail-priv
mkdir -p "$dir"

if ! podman image exists "$image"; then
	podman build -q -t "$image" - << EOF
FROM $base
RUN apt-get update -qq && apt-get install -qq -y --no-install-recommends sudo opendoas cron openssh-server openssh-client libcap2-bin acl && rm -rf /var/lib/apt/lists/*
EOF
fi

if [ ! -x "$dir/bash" ]; then
	[ -d "$src" ] || contrib/build-bash.sh "$(dirname "$src")"
	podman run --rm --pids-limit 500 --memory 4g -v "$src:/src:ro" -v "$dir:/out" "$base" sh -euc '
		apt-get update -qq
		apt-get install -qq -y --no-install-recommends gcc make libc6-dev bison > /dev/null
		cp -r /src /build
		cd /build
		make distclean > /dev/null 2>&1 || true
		./configure --prefix=/usr --without-bash-malloc > /dev/null 2>&1
		make -j4 > /dev/null 2>&1
		cp bash /out/bash'
fi

export CGO_ENABLED=0
go build -o "$dir/privtest" ./internal/cmd/privtest
if [ $# -gt 0 ]; then
	cp "$1" "$dir/hail"
else
	go build -o "$dir/hail" .
fi

# The limits are those of contrib/contain.sh (rule 15 of AGENTS.md).
for system in gnu hail; do
	timeout 900 podman run --rm --network=none --pids-limit 1024 --memory 4g -v "$dir:/w:ro" "$image" \
		/w/privtest inside "$system" > "$dir/$system.json" &
done
wait
"$dir/privtest" compare "$dir/gnu.json" "$dir/hail.json"
