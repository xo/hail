# Arithmetic in a loop: (( )), $(( )), let and the operators of C.
i=0 sum=0 odd=0
while (( i < 100000 )); do
	(( sum += i * i % 7 ))
	if (( i & 1 )); then
		odd=$(( odd + 1 ))
	fi
	let "i += 1"
done
for (( j = 0; j < 20000; j++ )); do
	(( x = (j << 2) ^ (j >> 1), y = x > 1000 ? x % 1000 : x ))
done
echo "$sum $odd $x $y"
