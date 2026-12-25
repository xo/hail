/*
 * Answers questions about the C library, one for each line of the input. The
 * tests of internal/fnmatch and internal/strftime compare their answers with
 * these (D108). A field is the text in hexadecimal, or "-" when it is empty.
 *
 *   fnmatch FLAGS PATTERN TEXT   prints 1 or 0
 *   strftime SECONDS FORMAT      prints the text in hexadecimal
 */
#define _GNU_SOURCE
#include <fnmatch.h>
#include <locale.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

static char *
unhex(const char *s)
{
	static char	 bufs[2][65536];
	static int	 next;
	char		*b = bufs[next = !next];
	size_t		 n = 0;
	unsigned int	 c;

	if (strcmp(s, "-") != 0) {
		for (; sscanf(s, "%2x", &c) == 1; s += 2)
			b[n++] = c;
	}
	b[n] = '\0';
	return (b);
}

int
main(void)
{
	static char	 line[300000], a[131072], b[131072], out[65536];
	int		 flags;
	long long	 sec;
	time_t		 t;
	size_t		 i, n;

	if (setlocale(LC_CTYPE, "en_US.UTF-8") == NULL &&
	    setlocale(LC_CTYPE, "C.UTF-8") == NULL)
		return (1);
	while (fgets(line, sizeof line, stdin) != NULL) {
		if (sscanf(line, "fnmatch %d %131071s %131071s", &flags, a, b) == 3) {
			printf("%d\n", fnmatch(unhex(a), unhex(b),
			    flags ? FNM_CASEFOLD : 0) == 0);
		} else if (sscanf(line, "strftime %lld %131071s", &sec, a) == 2) {
			t = sec;
			n = strftime(out, sizeof out, unhex(a), localtime(&t));
			for (i = 0; i < n; i++)
				printf("%02x", (unsigned char)out[i]);
			printf("\n");
		} else
			return (1);
	}
	return (0);
}
