# Pipelines of external programs, and builtins in pipelines.
n=0
for (( i = 0; i < 300; i++ )); do
	w=$(echo "alpha beta gamma $i" | tr ' ' '\n' | sort | wc -l)
	(( n += w ))
done
echo "$n"
for (( i = 0; i < 300; i++ )); do
	printf '%s\n' c b a | sort | head -n 1
done | sort | uniq -c
