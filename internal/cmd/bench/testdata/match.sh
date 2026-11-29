# case patterns, [[ ]] with globs and regular expressions, and extglob.
shopt -s extglob
names=(main.c util.h README.md Makefile test_main.c lib.so.1 notes.txt image.PNG)
c=0 h=0 doc=0 other=0 re=0 ext=0
for (( i = 0; i < 2500; i++ )); do
	for f in "${names[@]}"; do
		case $f in
			test_*.c) (( other++ )) ;;
			*.c) (( c++ )) ;;
			*.h) (( h++ )) ;;
			*.md | *.txt) (( doc++ )) ;;
			*) (( other++ )) ;;
		esac
		if [[ $f =~ ^([a-z]+)\.([a-z]+)$ ]]; then
			(( re++ ))
		fi
		if [[ $f == @(*.so.+([0-9])|*.[A-Z][A-Z][A-Z]) ]]; then
			(( ext++ ))
		fi
	done
done
echo "$c $h $doc $other $re $ext ${BASH_REMATCH[1]}"
