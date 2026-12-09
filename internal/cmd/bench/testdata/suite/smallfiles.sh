# A script that writes and reads many small files: a spool of messages,
# a read loop over each, and a count of their sizes and their sums.
mkdir -p spool/new spool/cur
for (( i = 0; i < 400; i++ )); do
	{
		printf 'From: user%d@example.com\n' $(( i % 17 ))
		printf 'Subject: message %d\n' "$i"
		printf 'Priority: %s\n' $(( i % 3 ))
		echo
		for (( j = 0; j < i % 5 + 1; j++ )); do echo "line $j of message $i"; done
	} > "spool/new/msg.$(printf '%04d' "$i")"
done
ls spool/new | wc -l
declare -A by_sender
urgent=0
for f in spool/new/msg.*; do
	while IFS=': ' read -r key value; do
		case $key in
		From) (( by_sender[$value]++ )) ;;
		Priority) [ "$value" = 0 ] && (( urgent++ )) ;;
		'') break ;;
		esac
	done < "$f"
	mv "$f" spool/cur/
done
echo "urgent $urgent"
for s in $(printf '%s\n' "${!by_sender[@]}" | sort -t r -k2n | head -4); do echo "$s ${by_sender[$s]}"; done
ls spool/new | wc -l
cat spool/cur/* | wc -lc
wc -c spool/cur/msg.000[0-4]
md5sum spool/cur/msg.01[0-2]?
cat spool/cur/msg.02* | sha256sum
grep -l 'Priority: 2' spool/cur/* | wc -l
head -q -n 2 spool/cur/msg.000[1-3]
tail -n 1 spool/cur/msg.0399
