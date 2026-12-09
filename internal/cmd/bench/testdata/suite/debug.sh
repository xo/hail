# A script that a person debugs: set -x with a PS4 of their own, declare
# -p of the variables, name references, extended globs and globstar.
PS4='+ ${FUNCNAME[0]:-main}:${LINENO}: '
greet() {
	local who=$1
	printf 'hello %s\n' "$who"
}
set -x
greet world
count=$(( 3 + 4 ))
[[ $count -gt 5 ]] && echo big
for f in a b; do : "$f"; done
set +x
declare -a list=(one "two words" three)
declare -A map=([k1]=v1 [k2]="v 2")
declare -i num=42
declare -r ro=fixed
declare -x exported=yes
declare -p list num ro exported
declare -p map | tr ' ' '\n' | sort | tr '\n' ' '; echo
upper() { local -n ref=$1; ref=${ref^^}; }
name=mixed_Case
upper name
echo "$name"
fill() { local -n arr=$1; arr=(); local i; for (( i = 0; i < $2; i++ )); do arr+=("x$i"); done; }
fill out 4
declare -p out
shopt -s extglob globstar nullglob
mkdir -p tree/a/b tree/c
touch tree/a/one.txt tree/a/b/two.txt tree/a/b/three.log tree/c/four.txt tree/five.md
echo tree/**/*.txt
echo tree/a/!(*.txt)
echo tree/*.@(md|log)
echo tree/nothing*
files=(tree/**/*.@(txt|log))
echo "${#files[@]}"
v=abc123def
echo "${v//+([0-9])/-}"
case $v in +([a-z])+([0-9])*) echo "extglob case" ;; esac
printf '%q\n' "it's" 'a b' $'tab\there' ''
set -- "a b" c
printf '[%s]' "$@"; echo
typeset -f greet
trap 'echo bye' EXIT
trap -p EXIT
