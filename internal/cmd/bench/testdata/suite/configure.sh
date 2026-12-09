# A script in the style of a configure script: probe for programs and
# features, log each test, write a header of definitions, and fill in a
# makefile from a template.
exec 5> config.log
log() { echo "configure: $*" >&5; }
result() { echo "$1"; log "result: $1"; }

for prog in cat cp mkdir rm sort tr grep find xargs head tail wc cut nosuchprogram-x; do
	printf 'checking for %s... ' "$prog"
	if command -v "$prog" > /dev/null 2>&1; then
		result yes
		eval "have_${prog//[^a-z]/_}=yes"
	else
		result no
		eval "have_${prog//[^a-z]/_}=no"
	fi
done

: > confdefs.h
define() { printf '#define %s %s\n' "$1" "$2" >> confdefs.h; log "defined $1"; }
check_header() {
	local h=$1 var
	var=HAVE_$(printf '%s' "$h" | tr 'a-z./' 'A-Z__')
	printf 'checking for %s... ' "$h"
	mkdir -p sysroot/usr/include/sys
	if [ -f "sysroot/usr/include/$h" ]; then
		result yes
		define "$var" 1
	else
		result no
	fi
}
mkdir -p sysroot/usr/include/sys
for h in stdio.h stdlib.h string.h unistd.h sys/types.h sys/stat.h; do
	echo "/* $h */" > "sysroot/usr/include/$h"
done
for h in stdio.h stdlib.h string.h unistd.h sys/types.h sys/stat.h sys/epoll.h linux/io_uring.h dlfcn.h; do
	check_header "$h"
done

check_size() {
	local type=$1 size
	case $type in
	char) size=1 ;;
	short) size=2 ;;
	int | float) size=4 ;;
	long | 'long long' | double | 'void *') size=8 ;;
	*) size=0 ;;
	esac
	printf 'checking size of %s... %d\n' "$type" "$size"
	define "SIZEOF_$(echo "$type" | tr 'a-z *' 'A-Z_P')" "$size"
}
for t in char short int long 'long long' float double 'void *'; do
	check_size "$t"
done

for opt in --prefix=/opt/app --enable-shared --disable-static --with-zlib=/usr --without-ssl --enable-debug=no; do
	case $opt in
	--prefix=*) prefix=${opt#*=} ;;
	--enable-*=no | --disable-*)
		f=${opt#--enable-}
		f=${f#--disable-}
		f=${f%=no}
		eval "enable_${f//-/_}=no"
		;;
	--enable-*) f=${opt#--enable-}; eval "enable_${f//-/_}=yes" ;;
	--with-*=*) f=${opt#--with-}; f=${f%%=*}; eval "with_${f//-/_}=\${opt#*=}" ;;
	--without-*) f=${opt#--without-}; eval "with_${f//-/_}=no" ;;
	esac
done
echo "prefix=$prefix shared=$enable_shared static=$enable_static debug=$enable_debug zlib=$with_zlib ssl=$with_ssl"
define PREFIX "\"$prefix\""
[ "$enable_shared" = yes ] && define ENABLE_SHARED 1

cat > Makefile.in <<'TEMPLATE'
prefix = @prefix@
CC = @CC@
CFLAGS = @CFLAGS@
LIBS = @LIBS@
all: app
app: main.o util.o
	$(CC) $(CFLAGS) -o $@ $^ $(LIBS)
install:
	cp app $(DESTDIR)@prefix@/bin
TEMPLATE
CC=cc CFLAGS="-O2 -g" LIBS="-lz"
while IFS= read -r line; do
	line=${line//@prefix@/$prefix}
	line=${line//@CC@/$CC}
	line=${line//@CFLAGS@/$CFLAGS}
	line=${line//@LIBS@/$LIBS}
	printf '%s\n' "$line"
done < Makefile.in > Makefile
echo "--- confdefs.h"
cat confdefs.h
echo "--- Makefile"
cat Makefile
echo "--- config.log: $(wc -l < config.log) lines, $(grep -c 'result: yes' config.log) yes"
echo "configure: warning: ssl support is disabled" >&2
