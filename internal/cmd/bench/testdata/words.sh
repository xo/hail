# A script that processes text: make a text from a list of words with a
# generator of numbers, count the words, and print the most frequent.
words=(the quick brown fox jumps over lazy dog shell script word count text hail bash brush)
seed=42
{
	for (( i = 0; i < 4000; i++ )); do
		line=
		for (( j = 0; j < 8; j++ )); do
			(( seed = (seed * 1103515245 + 12345) % 2147483648 ))
			line+="${words[(seed >> 16) % ${#words[@]}]} "
		done
		echo "${line% }"
	done
} > text.txt
declare -A freq
while read -r -a ws; do
	for w in "${ws[@]}"; do
		(( freq[$w]++ ))
	done
done < text.txt
for w in "${!freq[@]}"; do
	printf '%d %s\n' "${freq[$w]}" "$w"
done | sort -k1,1nr -k2 | head -n 5
