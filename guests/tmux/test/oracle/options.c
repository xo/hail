/*
 * Answers questions about the options of C tmux, one for each line of the
 * input. The test of internal/options compares its answers with these (D108). It
 * links with the objects of the reference. A text is in hexadecimal, "-" when
 * it is empty and "~" when there is none. The trees are numbers: the options of
 * the server, the global ones of the sessions and of the windows, and then
 * those of one session, one window and one pane. They keep their values from
 * one question to the next.
 *
 *   table                             every entry of the table
 *   names                             the map of the old names
 *   reset                             gives every tree its first values
 *   match TEXT                        options_match
 *   from TREE NAME VALUE APPEND       options_from_string
 *   user TREE NAME VALUE APPEND       options_set_string
 *   set TREE NAME KEY VALUE APPEND    options_array_set
 *   assign TREE NAME VALUE APPEND     options_array_assign, as set-option does
 *   remove TREE NAME KEY              options_remove_or_default
 *   get TREE TEXT ONLY                options_parse_get and the values
 *   dump TREE                         every option of a tree
 *   style TREE NAME                   options_string_to_style, two times
 *   scope NAME FLAGS WINDOW TARGET HAVE
 *                                     options_scope_from_name, or
 *                                     options_scope_from_flags without a name
 */
#include <sys/types.h>

#include <locale.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "tmux.h"

static struct options	*trees[6];

static char *
unhex(char *s)
{
	size_t	 n = 0;
	u_int	 c;

	if (s == NULL || strcmp(s, "~") == 0)
		return (NULL);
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
	if (s == NULL)
		printf("~");
	else if (*s == '\0')
		printf("-");
	else {
		while (*s != '\0')
			printf("%02x", (u_char)*s++);
	}
	printf(" ");
}

static void
reset(void)
{
	const struct options_table_entry	*oe;
	int					 i;

	for (i = 5; i >= 0; i--) {
		if (trees[i] != NULL)
			options_free(trees[i]);
	}
	for (i = 0; i < 3; i++)
		trees[i] = options_create(NULL);
	global_options = trees[0];
	global_s_options = trees[1];
	global_w_options = trees[2];
	for (oe = options_table; oe->name != NULL; oe++) {
		if (oe->scope & OPTIONS_TABLE_SERVER)
			options_default(global_options, oe);
		if (oe->scope & OPTIONS_TABLE_SESSION)
			options_default(global_s_options, oe);
		if (oe->scope & OPTIONS_TABLE_WINDOW)
			options_default(global_w_options, oe);
	}
	trees[3] = options_create(global_s_options);
	trees[4] = options_create(global_w_options);
	trees[5] = options_create(trees[4]);
}

static int
tree(struct options *oo)
{
	int	i;

	for (i = 0; i < 6; i++) {
		if (trees[i] == oo)
			return (i);
	}
	return (-1);
}

static void
table(void)
{
	const struct options_table_entry	*oe;
	const char				**s;

	for (oe = options_table; oe->name != NULL; oe++) {
		hex(oe->name);
		printf("%d %d %d %u %u %lld ", oe->type, oe->scope, oe->flags,
		    oe->minimum, oe->maximum, oe->default_num);
		hex(oe->default_str);
		hex(oe->separator);
		hex(oe->pattern);
		hex(oe->text);
		hex(oe->unit);
		for (s = oe->choices; s != NULL && *s != NULL; s++)
			hex(*s);
		printf("/ ");
		for (s = oe->default_arr; s != NULL && *s != NULL; s++)
			hex(*s);
		printf("; ");
	}
}

/* Prints an option with every value in each of its forms. */
static void
print(struct options_entry *o)
{
	struct options_array_item	*a;

	if (o == NULL) {
		printf("none ");
		return;
	}
	printf("%d ", tree(options_owner(o)));
	hex(options_name(o));
	printf("%d%d ", options_is_array(o), options_is_string(o));
	hex(options_to_string(o, NULL, 0));
	hex(options_to_string(o, NULL, 1));
	for (a = options_array_first(o); a != NULL; a = options_array_next(a)) {
		hex(options_array_item_key(a));
		hex(options_to_string(o, options_array_item_key(a), 0));
	}
}

static void
style(struct options *oo, const char *name)
{
	struct style	*sy;
	int		 i;

	for (i = 0; i < 2; i++) {
		sy = options_string_to_style(oo, name, NULL);
		hex(sy == NULL ? NULL : style_tostring(sy));
	}
}

static void
scope(char **f)
{
	struct cmd_find_state	 fs = { 0 };
	struct session		 s = { 0 };
	struct winlink		 wl = { 0 };
	struct window		 w = { 0 };
	struct window_pane	 wp = { 0 };
	struct args		*args = args_create();
	struct args_value	*v;
	struct options		*oo = NULL;
	char			*cause = NULL, *name = unhex(f[1]), *cp;
	int			 have = atoi(f[5]), result;

	for (cp = f[2]; *cp != '\0'; cp++) {
		if (*cp != '-')
			args_set(args, *cp, NULL, 0);
	}
	if (unhex(f[4]) != NULL) {
		v = xcalloc(1, sizeof *v);
		v->type = ARGS_STRING;
		v->string = xstrdup(f[4]);
		args_set(args, 't', v, 0);
	}
	s.options = trees[3];
	w.options = trees[4];
	wl.window = &w;
	wp.options = trees[5];
	if (have & 1)
		fs.s = &s;
	if (have & 2)
		fs.wl = &wl;
	if (have & 4)
		fs.wp = &wp;
	if (name != NULL) {
		result = options_scope_from_name(args, atoi(f[3]), name, &fs,
		    &oo, &cause);
	} else {
		result = options_scope_from_flags(args, atoi(f[3]), &fs, &oo,
		    &cause);
	}
	printf("%d %d ", result, result == 0 ? -1 : tree(oo));
	hex(cause);
}

static void
answer(char **f)
{
	const struct options_name_map	*map;
	struct options			*oo = NULL;
	struct options_entry		*o;
	char				*name, *key = NULL, *value;
	char				*cause = NULL;
	int				 n, result;

	if (f[1] != NULL && strlen(f[1]) == 1 && *f[1] >= '0' && *f[1] <= '5')
		oo = trees[atoi(f[1])];

	if (strcmp(f[0], "table") == 0)
		table();
	else if (strcmp(f[0], "names") == 0) {
		for (map = options_other_names; map->from != NULL; map++) {
			hex(map->from);
			hex(map->to);
		}
	} else if (strcmp(f[0], "reset") == 0)
		reset();
	else if (strcmp(f[0], "match") == 0) {
		name = options_match(unhex(f[1]), &key, &n);
		printf("%d ", n);
		hex(name);
		hex(name == NULL ? NULL : key);
	} else if (strcmp(f[0], "from") == 0) {
		name = unhex(f[2]);
		result = options_from_string(oo, options_search(name), name,
		    unhex(f[3]), atoi(f[4]), &cause);
		printf("%d ", result);
		hex(cause);
		print(options_get_only(oo, name));
	} else if (strcmp(f[0], "user") == 0) {
		print(options_set_string(oo, unhex(f[2]), atoi(f[4]), "%s",
		    unhex(f[3])));
	} else if (strcmp(f[0], "set") == 0 || strcmp(f[0], "assign") == 0) {
		name = unhex(f[2]);
		o = options_get_only(oo, name);
		if (o == NULL)
			o = options_empty(oo, options_search(name));
		if (*f[0] == 's') {
			key = unhex(f[3]);
			value = unhex(f[4]);
			result = options_array_set(o, key, value, atoi(f[5]),
			    &cause);
		} else {
			if (!atoi(f[4]))
				options_array_clear(o);
			result = options_array_assign(o, unhex(f[3]), &cause);
		}
		printf("%d ", result);
		hex(cause);
		print(o);
	} else if (strcmp(f[0], "remove") == 0) {
		name = unhex(f[2]);
		o = options_get_only(oo, name);
		if (o != NULL) {
			result = options_remove_or_default(o, unhex(f[3]),
			    &cause);
			printf("%d ", result);
			hex(cause);
		}
		print(options_get_only(oo, name));
	} else if (strcmp(f[0], "get") == 0) {
		o = options_parse_get(oo, unhex(f[2]), &key, atoi(f[3]));
		print(o);
		if (o != NULL) {
			hex(key);
			hex(options_to_string(o, key, 0));
			hex(options_to_string(o, key, 1));
			if (options_table_entry(o) != NULL &&
			    options_table_entry(o)->default_arr == NULL) {
				hex(options_default_to_string(
				    options_table_entry(o)));
			}
		}
	} else if (strcmp(f[0], "dump") == 0) {
		for (o = options_first(oo); o != NULL; o = options_next(o))
			print(o);
	} else if (strcmp(f[0], "style") == 0)
		style(oo, unhex(f[2]));
	else if (strcmp(f[0], "scope") == 0)
		scope(f);
	else
		exit(1);
}

int
main(void)
{
	static char	 line[1 << 20];
	char		*f[8], *s;
	int		 n;

	if (setlocale(LC_CTYPE, "en_US.UTF-8") == NULL &&
	    setlocale(LC_CTYPE, "C.UTF-8") == NULL)
		return (1);
	setvbuf(stdout, NULL, _IOFBF, 1 << 16);
	global_environ = environ_create();
	reset();
	utf8_update_width_cache();

	while (fgets(line, sizeof line, stdin) != NULL) {
		line[strcspn(line, "\n")] = '\0';
		memset(f, 0, sizeof f);
		n = 0;
		for (s = strtok(line, " "); s != NULL && n < 7;
		    s = strtok(NULL, " "))
			f[n++] = s;
		if (n == 0)
			return (1);
		answer(f);
		printf("\n");
	}
	return (0);
}
