/*
 * Answers questions about the styles of C tmux, one for each line of the input.
 * The test of internal/style compares its answers with these (D108). It links
 * with the objects of the reference. A text is in hexadecimal, or "-" when it
 * is empty.
 *
 *   parse FG BG US ATTR FLAGS TEXT...   parses each text on top of the one
 *                                       before it, with this base
 *   colour FG TEXT                      style_parse_colour
 *   scrollbar TEXT                      the style of a scrollbar
 */
#include <sys/types.h>

#include <locale.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "tmux.h"

static char *
unhex(char *s)
{
	size_t	 n = 0;
	u_int	 c;

	if (strcmp(s, "-") != 0) {
		for (; sscanf(s + n * 2, "%2x", &c) == 1; n++)
			s[n] = c;
	}
	s[n] = '\0';
	return (s);
}

static void
hex(const char *s)
{
	if (s == NULL || *s == '\0')
		printf("-");
	else {
		while (*s != '\0')
			printf("%02x", (u_char)*s++);
	}
}

static void
print(int result, struct style *sy)
{
	printf("%d:%d,%d,%d,%d,%d:%d,%d,%d,%d:%d,%d,%d:%d,%u,", result,
	    sy->gc.fg, sy->gc.bg, sy->gc.us, sy->gc.attr, sy->gc.flags,
	    sy->fill, sy->dim, sy->ignore, sy->nl, sy->align, sy->list,
	    sy->default_type, sy->range_type, sy->range_argument);
	hex(sy->range_string);
	printf(":%d,%d,%d:", sy->width, sy->width_percentage, sy->pad);
	hex(style_link(sy));
	printf(":");
	hex(style_tostring(sy));
	printf(" ");
}

int
main(void)
{
	static char			 line[1 << 20];
	const struct options_table_entry *oe;
	struct options			*oo;
	struct grid_cell		 base;
	struct style			 sy;
	char				*word;
	int				 result;

	if (setlocale(LC_CTYPE, "en_US.UTF-8") == NULL &&
	    setlocale(LC_CTYPE, "C.UTF-8") == NULL)
		return (1);
	global_options = options_create(NULL);
	global_s_options = options_create(NULL);
	global_w_options = options_create(NULL);
	global_environ = environ_create();
	for (oe = options_table; oe->name != NULL; oe++) {
		if (oe->scope & OPTIONS_TABLE_SERVER)
			options_default(global_options, oe);
		if (oe->scope & OPTIONS_TABLE_SESSION)
			options_default(global_s_options, oe);
		if (oe->scope & OPTIONS_TABLE_WINDOW)
			options_default(global_w_options, oe);
	}
	utf8_update_width_cache();

	while (fgets(line, sizeof line, stdin) != NULL) {
		line[strcspn(line, "\n")] = '\0';
		memcpy(&base, &grid_default_cell, sizeof base);
		word = strtok(line, " ");
		if (strcmp(word, "parse") == 0) {
			base.fg = atoi(strtok(NULL, " "));
			base.bg = atoi(strtok(NULL, " "));
			base.us = atoi(strtok(NULL, " "));
			base.attr = atoi(strtok(NULL, " "));
			base.flags = atoi(strtok(NULL, " "));
			style_set(&sy, &grid_default_cell);
			while ((word = strtok(NULL, " ")) != NULL) {
				result = style_parse(&sy, &base, unhex(word));
				print(result, &sy);
			}
		} else if (strcmp(word, "colour") == 0) {
			base.fg = atoi(strtok(NULL, " "));
			result = style_parse_colour(&sy, &base,
			    unhex(strtok(NULL, " ")));
			print(result, &sy);
		} else if (strcmp(word, "scrollbar") == 0) {
			oo = options_create(global_w_options);
			options_set_string(oo, "pane-scrollbars-style", 0, "%s",
			    unhex(strtok(NULL, " ")));
			style_set_scrollbar_style_from_option(&sy, oo);
			options_free(oo);
			print(0, &sy);
		} else
			return (1);
		printf("\n");
	}
	return (0);
}
