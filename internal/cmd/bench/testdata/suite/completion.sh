# A script that writes a large completion file in the style of the ones
# that generators of command line parsers write, sources it, and asks it
# for completions as bash does on a tab.
{
	echo '_tool() {'
	echo '	local cur prev words cword cmd i'
	echo '	cur=${COMP_WORDS[COMP_CWORD]}'
	echo '	prev=${COMP_WORDS[COMP_CWORD-1]}'
	echo '	cmd=tool'
	echo '	for (( i = 1; i < COMP_CWORD; i++ )); do'
	echo '		case "$cmd,${COMP_WORDS[i]}" in'
	for (( s = 0; s < 150; s++ )); do
		printf '\t\ttool,sub%d) cmd=tool__sub%d ;;\n' "$s" "$s"
	done
	echo '		esac'
	echo '	done'
	echo '	case $cmd in'
	echo '	tool) COMPREPLY=($(compgen -W "--help --version'"$(for (( s = 0; s < 150; s++ )); do printf ' sub%d' "$s"; done)"'" -- "$cur")) ;;'
	for (( s = 0; s < 150; s++ )); do
		printf '\ttool__sub%d)\n' "$s"
		printf '\t\tcase $prev in\n\t\t--output | -o) COMPREPLY=($(compgen -f -- "$cur")); return 0 ;;\n'
		printf '\t\t--level) COMPREPLY=($(compgen -W "low mid high" -- "$cur")); return 0 ;;\n\t\tesac\n'
		printf '\t\tCOMPREPLY=($(compgen -W "--help --output --level --dry-run --verbose%d --quiet%d" -- "$cur"))\n' "$s" "$s"
		printf '\t\t;;\n'
	done
	echo '	esac'
	echo '}'
	echo 'complete -F _tool tool'
	for (( s = 0; s < 150; s++ )); do
		printf '_tool_sub%d_help() {\n\tlocal -a lines=(\n' "$s"
		printf '\t\t"usage: tool sub%d [options]"\n\t\t"  --output FILE  write to FILE"\n\t\t"  --level LEVEL  set the level"\n\t)\n' "$s"
		printf '\tprintf "%%s\\n" "${lines[@]}"\n}\n'
	done
} > tool.bash
echo "completion file: $(wc -l < tool.bash) lines"
. ./tool.bash
complete -p tool
declare -F | wc -l
touch out-a.txt out-b.txt other.log
ask() {
	COMP_WORDS=("$@")
	COMP_CWORD=$(( ${#COMP_WORDS[@]} - 1 ))
	COMPREPLY=()
	_tool
	# readline sorts the replies before it shows them.
	printf '%s: %s\n' "$*" "$(printf '%s\n' "${COMPREPLY[@]}" | sort | tr '\n' ' ')"
}
ask tool --h
ask tool sub1
ask tool sub14 --
ask tool sub149 --level m
ask tool sub7 --output out
ask tool sub7 -o oth
ask tool sub99 --q
n=0
for (( k = 0; k < 150; k++ )); do
	ask tool "sub$k" --v > /dev/null
	(( n += ${#COMPREPLY[@]} ))
done
echo "replies $n"
_tool_sub42_help
