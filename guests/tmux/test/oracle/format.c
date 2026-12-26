/*
 * format.c answers questions about the formats of tmux, one for each line of
 * the input. The test of internal/format compares its answers with these (D108).
 * It links with the objects of the reference. A text is in hexadecimal, or "-"
 * when it is empty.
 *
 *   set NAME VALUE         sets an option of the user, or a variable of the
 *                          tree when NAME starts with a +
 *   cluster VALUE          sets unicode-cluster-width
 *   expand FLAGS TIME TEXT expands a text, with strftime when TIME is 1. The
 *                          answer is the result and the lines of the log
 *   width TEXT             format_width
 *   left LIMIT TEXT        format_trim_left
 *   right LIMIT TEXT       format_trim_right
 *   draw FLAGS SX X WIDTH HEIGHT FG BG TEXT
 *                          format_draw at the column X of the second row of a
 *                          screen, or format_draw_lines when HEIGHT is not 0.
 *                          The answer is the screen and the ranges
 *
 * The clock stands still, so that no limit of time counts.
 */
#include <sys/types.h>

#include <locale.h>
#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

#include "tmux.h"

#define NOW 1785600000

static char	*lines;
static size_t	 lines_size;
static FILE	*out;

/* These take the place of the functions of tmux and of the C library. */
time_t
time(time_t *t)
{
	if (t != NULL)
		*t = NOW;
	return (NOW);
}

uint64_t
get_timer(void)
{
	return ((uint64_t)NOW * 1000);
}

int
gethostname(char *name, size_t len)
{
	snprintf(name, len, "host.example");
	return (0);
}

int
log_get_level(void)
{
	return (1);
}

void
log_dodebug(const char *msg, ...)
{
	va_list		 ap;
	const char	*from, *line;

	/* Only format_log1 has this format, and a name of these functions. */
	if (out == NULL || strcmp(msg, "%s: %s") != 0)
		return;
	va_start(ap, msg);
	from = va_arg(ap, const char *);
	line = va_arg(ap, const char *);
	if (strncmp(from, "format_", 7) == 0 &&
	    strncmp(from, "format_draw", 11) != 0)
		fprintf(out, "%s\n", line);
	va_end(ap);
}

static char *
unhex(char *s)
{
	static const char	 digits[] = "0123456789abcdef";
	size_t			 n = 0;

	if (strcmp(s, "-") != 0) {
		for (; s[n * 2] != '\0'; n++) {
			s[n] = (strchr(digits, s[n * 2]) - digits) << 4 |
			    (strchr(digits, s[n * 2 + 1]) - digits);
		}
	}
	s[n] = '\0';
	return (s);
}

static void
hex(const char *s)
{
	if (*s == '\0')
		printf("-");
	else {
		while (*s != '\0')
			printf("%02x", (u_char)*s++);
	}
}

static void
draw(void)
{
	struct screen		 s;
	struct screen_write_ctx	 ctx;
	struct grid_cell	 gc;
	struct style_ranges	 srs;
	struct style_range	*sr;
	const char		*uri;
	char			*text;
	u_int			 x, y, rows = 0;
	int			 a[7], i;

	for (i = 0; i < 7; i++)
		a[i] = atoi(strtok(NULL, " "));
	text = unhex(strtok(NULL, " "));
	memcpy(&gc, &grid_default_cell, sizeof gc);
	gc.fg = a[5];
	gc.bg = a[6];

	screen_init(&s, a[1], 6, 0);
	style_ranges_init(&srs);
	screen_write_start(&ctx, &s);
	screen_write_cursormove(&ctx, a[2], 1, 0);
	if (a[4] == 0)
		format_draw(&ctx, &gc, a[3], text, &srs, a[0]);
	else {
		rows = format_draw_lines(&ctx, &gc, a[2], a[3], a[4], text,
		    &srs, a[0]);
	}
	screen_write_stop(&ctx);

	printf("%u:%u,%u", rows, s.cx, s.cy);
	for (y = 0; y < 6; y++) {
		printf("\\");
		for (x = 0; x < (u_int)a[1]; x++) {
			grid_view_get_cell(s.grid, x, y, &gc);
			uri = "";
			if (gc.link != 0)
				hyperlinks_get(s.hyperlinks, gc.link, &uri, NULL, NULL);
			printf("%.*s,%d,%d,%d,%d,%d,%s;", (int)gc.data.size,
			    gc.data.data, gc.attr, gc.flags, gc.fg, gc.bg,
			    gc.us, uri);
		}
	}
	TAILQ_FOREACH(sr, &srs, entry) {
		printf("|%d,%u,%s,%u,%u,%u", sr->type, sr->argument, sr->string,
		    sr->start, sr->end, sr->y);
	}
	style_ranges_free(&srs);
	screen_free(&s);
}

int
main(void)
{
	static char			 line[1 << 20];
	const struct options_table_entry *oe;
	struct format_tree		*ft, *added;
	char				*word, *name, *result;
	int				 flags, limit;

	if (setlocale(LC_CTYPE, "en_US.UTF-8") == NULL &&
	    setlocale(LC_CTYPE, "C.UTF-8") == NULL)
		return (1);
	tzset();
	global_options = options_create(NULL);
	global_s_options = options_create(NULL);
	global_w_options = options_create(NULL);
	global_environ = environ_create();
	environ_set(global_environ, "ENVIRON", 0, "%s", "of/the server");
	environ_clear(global_environ, "CLEARED");
	environ_set(global_environ, "SECRET", ENVIRON_HIDDEN, "%s", "x");
	for (oe = options_table; oe->name != NULL; oe++) {
		if (oe->scope & OPTIONS_TABLE_SERVER)
			options_default(global_options, oe);
		if (oe->scope & OPTIONS_TABLE_SESSION)
			options_default(global_s_options, oe);
		if (oe->scope & OPTIONS_TABLE_WINDOW)
			options_default(global_w_options, oe);
	}
	utf8_update_width_cache();
	RB_INIT(&sessions);
	added = format_create(NULL, NULL, 0, 0);

	while (fgets(line, sizeof line, stdin) != NULL) {
		line[strcspn(line, "\n")] = '\0';
		word = strtok(line, " ");
		if (strcmp(word, "set") == 0) {
			name = unhex(strtok(NULL, " "));
			word = unhex(strtok(NULL, " "));
			if (*name == '+')
				format_add(added, name + 1, "%s", word);
			else {
				options_set_string(global_s_options, name, 0,
				    "%s", word);
			}
		} else if (strcmp(word, "cluster") == 0) {
			options_set_number(global_options,
			    "unicode-cluster-width", atoi(strtok(NULL, " ")));
			utf8_update_width_cache();
		} else if (strcmp(word, "expand") == 0) {
			flags = atoi(strtok(NULL, " "));
			limit = atoi(strtok(NULL, " "));
			word = unhex(strtok(NULL, " "));
			ft = format_create(NULL, NULL, 0, flags);
			format_merge(ft, added);
			out = open_memstream(&lines, &lines_size);
			if (limit)
				result = format_expand_time(ft, word);
			else
				result = format_expand(ft, word);
			fclose(out);
			out = NULL;
			hex(result);
			printf(" ");
			hex(lines);
			free(lines);
			free(result);
			format_free(ft);
		} else if (strcmp(word, "width") == 0) {
			printf("%u", format_width(unhex(strtok(NULL, " "))));
		} else if (strcmp(word, "draw") == 0) {
			draw();
		} else {
			limit = atoi(strtok(NULL, " "));
			name = unhex(strtok(NULL, " "));
			if (strcmp(word, "left") == 0)
				result = format_trim_left(name, limit);
			else
				result = format_trim_right(name, limit);
			hex(result);
			free(result);
		}
		printf("\n");
	}
	return (0);
}
