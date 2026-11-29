# printf into variables and read from here-strings.
out=
for (( i = 0; i < 10000; i++ )); do
	printf -v line '%05d|%-8s|%x|%s' "$i" "n$i" "$i" "$(( i % 3 ))"
	IFS='|' read -r a b c d <<< "$line"
	if (( i % 2000 == 0 )); then
		out+="$a,$b,$c,$d "
	fi
done
printf '%s\n' "$out"
