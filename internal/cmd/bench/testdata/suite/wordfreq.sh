# The classic pipeline that counts the words of a text and prints the most
# frequent ones, on a text made by a generator of numbers.
words=(a about after all also and any back because but by can come could day
	do even first for from get give go good have he her him his how if in into
	it its just know like look make me most my new no not now of on one only or
	other our out over people say see she so some take than that the their them
	then there these they think this time to two up us use want way we well what
	when which who will with work would year you your)
seed=12345
{
	for (( i = 0; i < 1500; i++ )); do
		line=
		for (( j = 0; j < 10; j++ )); do
			(( seed = (seed * 1103515245 + 12345) % 2147483648 ))
			w=${words[(seed >> 16) % ${#words[@]}]}
			(( (seed >> 4) % 11 == 0 )) && w=${w^}
			line+="$w "
		done
		echo "${line% }."
	done
} > corpus.txt
wc corpus.txt
tr -cs 'A-Za-z' '\n' < corpus.txt | tr 'A-Z' 'a-z' | sort | uniq -c | sort -k1,1nr -k2 | head -10
tr -cs 'A-Za-z' '\n' < corpus.txt | grep -c '^[A-Z]'
grep -o 'the [a-z]*' corpus.txt | sort | uniq -c | sort -k1,1nr -k2 | head -3
tr -cs 'A-Za-z' '\n' < corpus.txt | sort -u | wc -l
tr -d -c 'aeiou\n' < corpus.txt | head -2
