# unpack.awk writes the files of a tree into the folder root:
#
#   awk -v root=DIR -f unpack.awk samples.tree
#
# A line "PATH: TEXT" is a file with one line, and "PATH -> TARGET" a link. A
# line "-- PATH --" starts a file that goes to the next line of this form.
function create(path,   dir) {
	path = root "/" path
	dir = path
	sub(/\/[^\/]*$/, "", dir)
	if (!(dir in made)) {
		system("mkdir -p \"" dir "\"")
		made[dir] = 1
	}
	return path
}
/^-- .* --$/ {
	if (file != "") close(file)
	file = create($2)
	printf "" > file
	next
}
file != "" { print > file; next }
/^#/ { next }
$2 == "->" { system("ln -s \"" $3 "\" \"" create($1) "\""); next }
{
	i = index($0, ": ")
	out = create(substr($0, 1, i - 1))
	print substr($0, i + 2) > out
	close(out)
}
