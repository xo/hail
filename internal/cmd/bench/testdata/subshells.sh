# Command substitution, subshells and process substitution.
n=0
for (( i = 0; i < 1000; i++ )); do
	v=$(echo "$i")
	(( n += v ))
done
for (( i = 0; i < 500; i++ )); do
	( x=$i; (( x *= 2 )); exit 0 )
done
for (( i = 0; i < 200; i++ )); do
	read -r first < <(printf '%s\n' "p$i" q)
done
echo "$n $first"
