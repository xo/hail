/*
 * Prints the version of utf8proc, and then the ranges of characters whose
 * width is not 1: the first, the last and the width. The width is the one of
 * utf8proc_wcwidth in compat/utf8proc.c of tmux.
 */
#include <stdio.h>
#include <utf8proc.h>

static int
width(int wc)
{
	if (utf8proc_category(wc) == UTF8PROC_CATEGORY_CO)
		return (1);
	return (utf8proc_charwidth(wc));
}

int
main(void)
{
	int	first = 0, last, w = width(0), next;

	printf("%s\n", utf8proc_version());
	for (last = 0; last <= 0x10ffff; last++) {
		next = last == 0x10ffff ? -1 : width(last + 1);
		if (next == w)
			continue;
		if (w != 1)
			printf("%x %x %d\n", first, last, w);
		first = last + 1;
		w = next;
	}
	return (0);
}
