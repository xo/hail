# A script that runs many small programs, one at a time, as scripts that
# take paths apart and call expr and test often do.
n=0
for (( i = 0; i < 120; i++ )); do
	p=/srv/data/project$(( i % 7 ))/module$(( i % 13 ))/file$i.tar.gz
	b=$(basename "$p")
	d=$(dirname "$p")
	s=$(basename "$p" .tar.gz)
	l=$(expr length "$s")
	m=$(expr "$s" : 'file\([0-9]*\)')
	if [ "$m" -eq "$i" ] && test -n "$d"; then n=$(( n + 1 )); fi
	[ $(( i % 30 )) -eq 0 ] && echo "$b $d $s $l $m"
done
echo "checked $n"
for (( i = 0; i < 60; i++ )); do
	echo "$i" | tr 0-9 a-j | cat > /dev/null
done
echo pipes done
total=0
for w in $(seq 1 80); do
	v=$(printf '%s' "$w" | wc -c)
	total=$(( total + v ))
done
echo "digits $total"
for f in a b c d e f g h; do
	(echo "$f" > "f.$f"; cat "f.$f") > /dev/null
done
ls f.* | wc -l
uname -s > /dev/null && echo uname ok
true | false | true; echo "pipe status ${PIPESTATUS[*]}"
