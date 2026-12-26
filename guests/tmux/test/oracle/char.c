/*
 * Answers questions about the characters, colours and attributes of C tmux,
 * one for each line of the input. The tests of internal/char and
 * internal/colour compare their answers with these (D108). It links with the
 * objects of the reference. A text is in hexadecimal, or "-" when it is empty.
 */
#include <sys/types.h>

#include <locale.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "compat.h"
#include "tmux.h"

/* These are private to tty-term.c. */
enum tty_code_type {
	TTYCODE_NONE = 0,
	TTYCODE_STRING,
	TTYCODE_NUMBER,
	TTYCODE_FLAG
};
struct tty_code {
	enum tty_code_type	type;
	union {
		char 	       *string;
		int	 	number;
		int	 	flag;
	} value;
};

static char *
unhex(const char *s)
{
	static char	 bufs[4][65536];
	static int	 next;
	char		*b = bufs[next = (next + 1) % 4];
	size_t		 n = 0;
	unsigned int	 c;

	if (strcmp(s, "-") != 0) {
		for (; sscanf(s, "%2x", &c) == 1; s += 2)
			b[n++] = c;
	}
	b[n] = '\0';
	return (b);
}

static void
hex(const void *data, size_t n)
{
	const u_char	*s = data;

	if (n == 0)
		printf("-");
	while (n-- > 0)
		printf("%02x", *s++);
}

static struct utf8_data
cell(const char *s, u_int width)
{
	struct utf8_data	ud;

	memset(&ud, 0, sizeof ud);
	ud.size = ud.have = strlen(s);
	ud.width = width;
	memcpy(ud.data, s, ud.size);
	return (ud);
}

static void
set_options(int ambiguous, int cluster, char *widths)
{
	struct options_entry	*o = options_get(global_options,
				     "codepoint-widths");
	char			*cause, *s;

	options_set_number(global_options, "ambiguous-width", ambiguous);
	options_set_number(global_options, "unicode-cluster-width", cluster);
	options_array_clear(o);
	/* The option splits at a comma, and the order is the order given. */
	if (strcmp(widths, "-") != 0) {
		if (options_array_assign(o, unhex(widths), &cause) != 0)
			errx(1, "%s", cause);
	}
	utf8_update_width_cache();
}

static void
do_append(const char *s)
{
	struct utf8_data	ud;
	enum utf8_state		more;

	more = utf8_open(&ud, *s);
	printf("%d", more);
	while (more == UTF8_MORE && *++s != '\0') {
		more = utf8_append(&ud, *s);
		printf("%d", more);
	}
	if (more == UTF8_DONE)
		printf(" %u %u", ud.size, ud.width);
}

static void
do_text(const char *s)
{
	struct utf8_data	*list = utf8_fromcstr(s);
	char			*p;
	u_int			 i;

	printf("%d %u %u %zu ", utf8_isvalid(s), utf8_cstrwidth(s),
	    utf8_strwidth(list, -1), utf8_strlen(list));
	for (i = 0; list[i].size != 0; i++) {
		printf("%u:%u:%d,", list[i].size, list[i].width,
		    utf8_has_whitespace(&list[i]));
	}
	p = utf8_sanitize(s);
	printf(" ");
	hex(p, strlen(p));
	p = utf8_padcstr(s, 9);
	printf(" ");
	hex(p, strlen(p));
	p = utf8_rpadcstr(s, 9);
	printf(" ");
	hex(p, strlen(p));
	p = utf8_tocstr(list);
	printf(" ");
	hex(p, strlen(p));
}

static void
do_pair(const char *a, u_int aw, const char *b)
{
	struct utf8_data	 with = cell(a, aw), add, out;
	const char		*end = b;
	utf8_char		 uc;
	u_int			 width = 0;
	int			 joined;

	if (utf8_read(&add, &end) != UTF8_DONE)
		utf8_set(&add, *b);
	joined = utf8_join(&with, &add, &width);
	printf("%d %d %d %u %d%d%d%d ", utf8_should_combine(&with, &add),
	    hanguljamo_check_state(&with, &add), joined, width,
	    utf8_has_zwj(&with), utf8_is_zwj(&add), utf8_is_vs(&add),
	    utf8_is_hangul_filler(&add));
	printf("%d %d %d ", utf8_starts_cluster(&with),
	    utf8_has_whitespace(&with), utf8_cstrhas(b, &with));
	printf("%d ", utf8_from_data(&with, &uc));
	utf8_to_data(uc, &out);
	printf("%u %u %d %d ", out.size, out.width, utf8_get_one(uc),
	    utf8_is_one(uc, *a));
	hex(out.data, out.size);
	end = utf8_join_cluster(&with, b);
	printf(" %zu %u ", strlen(end), with.width);
	hex(with.data, with.size);
}

static void
do_rune(int wc)
{
	struct utf8_data	ud;

	printf("%d ", utf8_fromwc(wc, &ud));
	hex(ud.data, ud.size);
	printf(" %u", ud.width);
}

static void
do_widths(void)
{
	struct utf8_data	ud;
	uint64_t		h = 14695981039346656037ULL;
	int			wc;

	for (wc = 0; wc <= 0x10ffff; wc++) {
		h ^= utf8_fromwc(wc, &ud) == UTF8_DONE ? ud.width : 9;
		h *= 1099511628211ULL;
	}
	printf("%llx", (unsigned long long)h);
}

static void
do_colour(int c, int dim)
{
	static const int flags[] = {
		TERM_256COLOURS, TERM_RGBCOLOURS, 0, 0, TERM_RGBCOLOURS, 0
	};
	static const int colours[] = { 8, 8, 8, 16, -1, 8 };
	struct tty_code	*codes;
	struct tty_term	 term;
	struct client	 cl;
	const char	*s;
	u_int		 i, bg;

	printf("%s %d %d %d %d %d", colour_tostring(c), colour_force_rgb(c),
	    colour_dim(c, dim), colour_totheme(c), colour_256toRGB(c),
	    colour_256to16(c));
	memset(&cl, 0, sizeof cl);
	for (i = 0; i < COLOUR_THEME_COUNT; i++)
		cl.theme_colours[i] = (i == 3 ? 8 : (i == 4 ? 0x2123456 : 90 + i % 8));
	codes = xcalloc(tty_term_ncodes(), sizeof *codes);
	codes[TTYC_COLORS].type = TTYCODE_NUMBER;
	for (i = 0; i < 6; i++) {
		memset(&term, 0, sizeof term);
		term.codes = codes;
		term.flags = flags[i];
		codes[TTYC_COLORS].value.number = colours[i];
		cl.tty.term = &term;
		cl.tty.flags = (i == 5 ? 0 : TTY_OPENED);
		for (bg = 0; bg < 2; bg++) {
			s = colour_toescape(&cl, c, bg);
			printf(" %s", s == NULL ? "-" : s + 1);
		}
	}
	free(codes);
	for (bg = 0; bg < 2; bg++) {
		s = colour_toescape(NULL, c, bg);
		printf(" %s", s == NULL ? "-" : s + 1);
	}
}

static void
do_nearest(void)
{
	uint64_t	h = 14695981039346656037ULL;
	int		r, g, b;

	for (r = 0; r < 256; r += 3) {
		for (g = 0; g < 256; g += 3) {
			for (b = 0; b < 256; b++) {
				h ^= colour_find_rgb(r, g, b);
				h *= 1099511628211ULL;
			}
		}
	}
	printf("%llx", (unsigned long long)h);
}

/* Change or read a palette and its option. */
static void
do_palette(const char *op, int n, int c)
{
	static struct colour_palette	 p;
	static int			 ready;
	struct options_entry		*o;
	char				 key[32], *cause;

	if (!ready) {
		colour_palette_init(&p);
		ready = 1;
	}
	o = options_get(global_w_options, "pane-colours");
	if (strcmp(op, "get") == 0)
		printf("%d", colour_palette_get(&p, n));
	else if (strcmp(op, "set") == 0)
		printf("%d", colour_palette_set(&p, n, c));
	else if (strcmp(op, "clear") == 0) {
		colour_palette_clear(&p);
		printf("ok");
	} else {
		if (strcmp(op, "default") == 0) {
			snprintf(key, sizeof key, "%d", n);
			if (options_array_set(o, key, colour_tostring(c), 0,
			    &cause) != 0)
				errx(1, "%s", cause);
		} else
			options_array_clear(o);
		colour_palette_from_option(&p, global_w_options);
		printf("ok");
	}
}

int
main(void)
{
	static char				 line[300000], a[131072];
	static char				 b[131072];
	const struct options_table_entry	*oe;
	char					*s;
	int					 n, m;

	if (setlocale(LC_CTYPE, "en_US.UTF-8") == NULL &&
	    setlocale(LC_CTYPE, "C.UTF-8") == NULL)
		return (1);
	global_options = options_create(NULL);
	global_w_options = options_create(NULL);
	for (oe = options_table; oe->name != NULL; oe++) {
		if (strcmp(oe->name, "pane-colours") == 0)
			options_default(global_w_options, oe);
		if (oe->scope & OPTIONS_TABLE_SERVER)
			options_default(global_options, oe);
	}
	utf8_update_width_cache();

	while (fgets(line, sizeof line, stdin) != NULL) {
		if (sscanf(line, "set %d %d %s", &n, &m, a) == 3) {
			set_options(n, m, a);
			printf("ok");
		} else if (sscanf(line, "append %s", a) == 1)
			do_append(unhex(a));
		else if (sscanf(line, "text %s", a) == 1)
			do_text(unhex(a));
		else if (sscanf(line, "vis %d %s", &n, a) == 2) {
			utf8_stravis(&s, unhex(a), n);
			hex(s, strlen(s));
			free(s);
		} else if (sscanf(line, "pair %s %d %s", a, &n, b) == 3)
			do_pair(unhex(a), n, unhex(b));
		else if (sscanf(line, "rune %d", &n) == 1)
			do_rune(n);
		else if (strncmp(line, "widths", 6) == 0)
			do_widths();
		else if (sscanf(line, "colour %d %d", &n, &m) == 2)
			do_colour(n, m);
		else if (sscanf(line, "parseattr %s", a) == 1)
			printf("%d", attributes_fromstring(unhex(a)));
		else if (sscanf(line, "parse %s", a) == 1) {
			s = unhex(a);
			printf("%d %d %d", colour_fromstring(s),
			    colour_parseX11(s), colour_byname(s));
		} else if (sscanf(line, "palette %s %d %d", a, &n, &m) == 3)
			do_palette(a, n, m);
		else if (sscanf(line, "theme %d %d", &n, &m) == 2) {
			s = (char *)colour_theme_option(n, m);
			printf("%s %d", s == NULL ? "" : s,
			    colour_theme_terminal_colour(n));
		} else if (strncmp(line, "nearest", 7) == 0)
			do_nearest();
		else if (sscanf(line, "attr %d", &n) == 1)
			printf("%s", attributes_tostring(n));
		else
			return (1);
		printf("\n");
	}
	return (0);
}
