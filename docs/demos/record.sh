#!/bin/bash
# record.sh makes the recordings in docs/demos again from the tape files,
# with vhs (https://github.com/charmbracelet/vhs):
#
#   docs/demos/record.sh              # every tape
#   docs/demos/record.sh jobs.tape    # one tape
#
# vhs, ttyd, ffmpeg and Chrome must be on the path. CONTRIBUTING.md says
# how to install them. The script builds hail, and runs each tape in a new
# home directory in a temporary folder, with a fixed environment, so that
# no file, name or history of the person who records reaches a recording.
# config.tape also gets config.yaml from this folder.
#
# vhs runs inside contrib/contain.sh, so that hail and every program that
# it starts run inside limits of processes and memory (AGENTS.md, rule 15).
set -euo pipefail

demos=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$demos/../.." && pwd)

for tool in vhs ttyd ffmpeg; do
	command -v "$tool" > /dev/null || {
		echo "record.sh: $tool is not on the path" >&2
		exit 1
	}
done

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/bin" "$work/out"
(cd "$root" && CGO_ENABLED=0 go build -o "$work/bin/hail" .)

# The folders of the tools, so that the fixed environment finds them.
path=$work/bin
for tool in vhs ttyd ffmpeg google-chrome-stable chromium; do
	if p=$(command -v "$tool"); then
		path=$path:$(dirname "$p")
	fi
done
path=$path:/usr/bin:/bin

if [ $# -eq 0 ]; then
	set -- "$demos"/*.tape
fi
for tape in "$@"; do
	[ -f "$tape" ] || tape=$demos/$tape
	name=$(basename "$tape" .tape)
	home=$work/home/$name
	mkdir -p "$home/projects/hail" "$home/projects/website" "$home/.config"
	printf 'buy milk\ncall the plumber\nwrite the report\n' > "$home/notes.txt"
	printf 'apple\nbanana\ncherry\n' > "$home/fruit.txt"
	printf '# Report\n\nAll is well.\n' > "$home/report.md"
	if [ "$name" = config ]; then
		mkdir -p "$home/.config/hail"
		cp "$demos/config.yaml" "$home/.config/hail/config.yaml"
	fi
	echo "record.sh: recording $name"
	(
		cd "$work/out"
		HAIL_TASKS=${HAIL_TASKS:-4096} HAIL_MEMORY=${HAIL_MEMORY:-8G} \
			"$root/contrib/contain.sh" env -i \
			HOME="$home" \
			USER=demo \
			PATH="$path" \
			TERM=xterm-256color \
			COLORTERM=truecolor \
			LANG=C.UTF-8 \
			XDG_CONFIG_HOME="$home/.config" \
			INPUTRC="$home/.inputrc" \
			HISTFILE="$home/.hail_history" \
			PS1='\[\e[1;34m\]\W\[\e[0m\] \$ ' \
			vhs "$tape"
	)
done
mv "$work/out"/*.gif "$work/out"/*.png "$demos/" 2> /dev/null || true
ls -l "$demos"/*.gif "$demos"/*.png
