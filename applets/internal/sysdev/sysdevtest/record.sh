#!/bin/sh
# record.sh writes the answers of lspci, lsusb or lsscsi to the flags in
# applets/NAME/testdata/cases.txt, for each tree of that folder, into the
# folder golden beside them:
#
#   sh applets/internal/sysdev/sysdevtest/record.sh NAME
#
# A tree holds the files of a system, one on each line:
#
#   PATH: TEXT      a file with one line
#   PATH = HEX      a file with these bytes
#   PATH -> TARGET  a symbolic link
#   PATH/           a folder
#   -- PATH --      a file with the lines up to the line "-- end --"
#
# The script mounts sys of the tree at /sys, and its lists of names on those
# of the host, in a mount namespace of its own. So it needs Linux, unshare
# with user namespaces, the lists of hwdata, and systemd-hwdb for lsusb. It
# changes nothing outside a folder under /var/tmp.
set -eu
[ $# = 1 ] || { echo "usage: record.sh lspci|lsusb|lsscsi" >&2; exit 2; }
name=$1
case $name in
lspci) flag=--version want="lspci version 3.15.0" ;;
lsusb) flag=-V want="lsusb (usbutils) 020" ;;
lsscsi) flag=-V want="release: 0.32" ;;
*) echo "record.sh: $name has no trees" >&2; exit 2 ;;
esac
case $("$name" $flag 2>&1) in
*"$want"*) ;;
*) echo "record.sh: $name on the PATH is not $want" >&2; exit 1 ;;
esac
cd "$(dirname "$0")/../../../$name/testdata"
work=$(mktemp -d "/var/tmp/$name-golden.XXXXXX")
trap 'rm -rf "$work"' EXIT
mkdir -p golden

# The awk program writes the shell commands that make a tree.
unpack='
function quote(s) { gsub(/\047/, "\047\\\047\047", s); return "\047" s "\047" }
function above(p) {
	# A tree stays inside its folder.
	if (p ~ /^\// || p ~ /(^|\/)\.\.(\/|$)/) {
		print "record.sh: the path " p " leaves the tree" > "/dev/stderr"
		exit 1
	}
	sub(/\/[^\/]*$/, "", p)
	if (!(p in made)) { print "mkdir -p " quote(p); made[p] = 1 }
}
/^-- end --$/ { print "HAIL_END"; block = ""; next }
block != "" { print; next }
/^#/ || /^$/ { next }
/^-- .* --$/ { above($2); block = $2; print "cat > " quote($2) " <<\047HAIL_END\047"; next }
$2 == "->" { above($1); print "ln -s " quote($3) " " quote($1); next }
$2 == "=" {
	above($1)
	s = ""
	for (i = 3; i <= NF; i++) s = s $i
	out = ""
	for (i = 1; i < length(s); i += 2) {
		n = (index("0123456789abcdef", substr(s, i, 1)) - 1) * 16 + index("0123456789abcdef", substr(s, i + 1, 1)) - 1
		out = out sprintf("\\%03o", n)
	}
	print "printf " quote(out) " > " quote($1)
	next
}
/\/$/ { above($0); next }
{
	i = index($0, ": ")
	p = substr($0, 1, i - 1)
	above(p)
	print "printf \047%s\\n\047 " quote(substr($0, i + 2)) " > " quote(p)
}'

# This awk program turns usb.ids into the list of udev, which lsusb reads.
hwdb='
function out(match_, key, text) { printf "usb:%s*\n %s=%s\n\n", match_, key, text }
/^#/ || /^$/ { next }
/^[0-9a-f]/ { kind = "v"; v = toupper($1); out("v" v, "ID_VENDOR_FROM_DATABASE", substr($0, 7)); next }
/^C / { kind = "c"; c = "v*p*d*dc" toupper($2); out(c, "ID_USB_CLASS_FROM_DATABASE", substr($0, 7)); next }
/^[^\t]/ { kind = ""; next }
/^\t[^\t]/ && kind == "v" { out("v" v "p" toupper($1), "ID_MODEL_FROM_DATABASE", substr($0, 8)); next }
/^\t[^\t]/ && kind == "c" { s = c "dsc" toupper($1); out(s, "ID_USB_SUBCLASS_FROM_DATABASE", substr($0, 6)); next }
/^\t\t/ && kind == "c" { out(s "dp" toupper($1), "ID_USB_PROTOCOL_FROM_DATABASE", substr($0, 7)) }'

for tree in *.tree; do
	root=$work/${tree%.tree}
	mkdir "$root"
	awk "$unpack" "$tree" > "$root.sh"
	(cd "$root" && sh "$root.sh")
	if [ "$name" = lsusb ]; then
		mkdir -p "$root/etc/udev/hwdb.d" "$root/usr/lib/udev"
		awk "$hwdb" "$root/usr/share/hwdata/usb.ids" > "$root/etc/udev/hwdb.d/20-usb.hwdb"
		systemd-hwdb update --usr --root="$root"
	fi
	unshare -Urm sh -eu -c '
		name=$1 root=$2
		for f in usr/share/hwdata/pci.ids usr/share/hwdata/usb.ids usr/lib/udev/hwdb.bin; do
			[ ! -f "$root/$f" ] || mount --bind "$root/$f" "/$f"
		done
		exec 3>/dev/null 4</dev/null
		if [ "$name" = lsscsi ]; then
			# The device files of the host have no place in an answer.
			mkdir "$root/dev"
			mount --bind "$root/dev" /dev
		fi
		mount --bind "$root/sys" /sys
		while IFS= read -r flags; do
			echo "\$ $name $flags"
			# The flags are words without quotes.
			SYSTEMD_DEVICE_VERIFY_SYSFS=0 LC_ALL=C.UTF-8 timeout 20 "$name" $flags 2>&3 <&4 || echo "status $?"
		done' sh "$name" "$root" < cases.txt > "golden/${tree%.tree}.txt"
done
