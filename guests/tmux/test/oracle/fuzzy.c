/*
 * Matches patterns with fuzzy_match of C tmux, one for each line of the input.
 * The test of internal/fuzzy compares its answers with these (D108). A text is in
 * hexadecimal, or "-" when it is empty.
 *
 *   fuzzy WIDTH PATTERN TEXT   prints the score and a 0 or 1 for each column,
 *                              or "none"
 */
#define main tmux_main
#include "tmux.c"
#undef main

static char *
unhex(const char *s)
{
	static char	 bufs[2][65536];
	static int	 next;
	char		*b = bufs[next = !next];
	size_t		 n = 0;
	u_int		 c;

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
	static char			 line[262144], a[131072], b[131072];
	const struct options_table_entry *oe;
	bitstr_t			*bs;
	u_int				 width, score, i;

	if (setlocale(LC_CTYPE, "en_US.UTF-8") == NULL &&
	    setlocale(LC_CTYPE, "C.UTF-8") == NULL)
		return (1);
	global_options = options_create(NULL);
	for (oe = options_table; oe->name != NULL; oe++) {
		if (oe->scope & OPTIONS_TABLE_SERVER)
			options_default(global_options, oe);
	}
	utf8_update_width_cache();

	while (fgets(line, sizeof line, stdin) != NULL) {
		if (sscanf(line, "fuzzy %u %131071s %131071s", &width, a,
		    b) != 3)
			return (1);
		bs = fuzzy_match(unhex(a), unhex(b), width, &score);
		if (bs == NULL) {
			printf("none\n");
			continue;
		}
		printf("%u ", score);
		for (i = 0; i < width; i++)
			printf("%d", bit_test(bs, i) != 0);
		printf("\n");
		free(bs);
	}
	return (0);
}
