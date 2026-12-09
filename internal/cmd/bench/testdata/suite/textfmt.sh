# A script that formats text: fold, fmt, nl, expand, tr, rev, tac, pr, paste
# and printf.
para="Shells read commands from a terminal or a file. Each line is split into words, the words are expanded, and the first word names a command. Pipelines connect the output of one command to the input of the next one, and lists run commands one after another."
for (( i = 0; i < 6; i++ )); do echo "$para"; echo; done > text.txt
fold -w 40 -s text.txt | head -6
fmt -w 50 text.txt | head -5
fmt -w 50 text.txt | wc -l
nl -ba text.txt | head -3
printf 'a\tb\tc\n\td\te\n' | expand -t 4
printf 'a       b\n' | unexpand -a | od -c | head -2
tr -s ' ' '\n' < text.txt | tr -d '.,' | tr A-Z a-z | sort -u | wc -l
echo "hello world" | rev
seq 5 | tac | tr '\n' ' '; echo
printf '%-10s|%5s|%-3s\n' name qty ok apple 3 yes banana 12 no
printf '%s\n' one two three four five six seven | paste - - -
seq 1 30 | pr -3 -t -w 40 | head -4
printf 'x %s\n' {1..5} | cut -c3-
tr -cs 'A-Za-z' '\n' < text.txt | grep -c '^[A-Z]'
head -c 60 text.txt | od -An -tx1 | head -2
