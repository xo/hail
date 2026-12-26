/*
 * Answers questions about the command language with the object files of the
 * reference. Each line of input is a question: a word, and then fields that
 * are separated by spaces. A field is hexadecimal, and - is an empty one.
 * Each answer is a line of hexadecimal.
 *
 * The functions here take the place of those in the reference that need a
 * server. The linker takes the first definition (-z muldefs).
 */
#include <sys/types.h>

#include <locale.h>
#include <pwd.h>
#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "tmux.h"

#define MAXFIELDS 20000

struct cmdq_item {
	struct cmd_find_state	target;
};

static struct cmdq_item	 item;
static char		*out;
static size_t		 outlen, outsize;

static void
addv(const char *fmt, va_list ap)
{
	char	*s;
	int	 n;

	n = vasprintf(&s, fmt, ap);
	if (outlen + n + 1 > outsize) {
		outsize = (outlen + n + 1) * 2;
		out = realloc(out, outsize);
	}
	memcpy(out + outlen, s, n + 1);
	outlen += n;
	free(s);
}

static void
add(const char *fmt, ...)
{
	va_list	 ap;

	va_start(ap, fmt);
	addv(fmt, ap);
	va_end(ap);
}

/* The replacements. */

void
cmdq_print(__unused struct cmdq_item *i, const char *fmt, ...)
{
	va_list	 ap;

	add("print ");
	va_start(ap, fmt);
	addv(fmt, ap);
	va_end(ap);
	add("\n");
}

struct cmd_find_state *
cmdq_get_target(struct cmdq_item *i)
{
	return (&i->target);
}

struct client *
cmdq_get_target_client(__unused struct cmdq_item *i)
{
	return (NULL);
}

int
cmd_find_from_client(struct cmd_find_state *fs, __unused struct client *c,
    __unused int flags)
{
	memset(fs, 0, sizeof *fs);
	return (0);
}

struct format_tree *
format_create(__unused struct client *c, __unused struct cmdq_item *i,
    __unused int tag, __unused int flags)
{
	return (NULL);
}

void
format_free(__unused struct format_tree *ft)
{
}

void
format_defaults(__unused struct format_tree *ft, __unused struct client *c,
    __unused struct session *s, __unused struct winlink *wl,
    __unused struct window_pane *wp)
{
}

/* #{NAME} is the value of a variable, or NAME. */
char *
format_expand(__unused struct format_tree *ft, const char *fmt)
{
	struct environ_entry	*e;
	char			*s;
	size_t			 n = strlen(fmt);

	add("expand %s\n", fmt);
	if (n < 3 || strncmp(fmt, "#{", 2) != 0 || fmt[n - 1] != '}')
		return (xstrdup(fmt));
	s = xstrndup(fmt + 2, n - 3);
	e = environ_find(global_environ, s);
	if (e == NULL || e->value == NULL)
		return (s);
	free(s);
	return (xstrdup(e->value));
}

char *
format_single_from_target(__unused struct cmdq_item *i, const char *fmt)
{
	return (format_expand(NULL, fmt));
}

void
environ_put(struct environ *env, const char *var, int flags)
{
	const char	*value = strchr(var, '=');
	char		*name = xstrndup(var, value - var);

	add("set %s=%s %d\n", name, value + 1, !!(flags & ENVIRON_HIDDEN));
	environ_set(env, name, flags, "%s", value + 1);
	free(name);
}

struct passwd *
getpwnam(const char *name)
{
	static struct passwd	 pw;

	if (strcmp(name, "alice") != 0)
		return (NULL);
	pw.pw_dir = (char *)"/home/alice";
	return (&pw);
}

struct passwd *
getpwuid(__unused uid_t uid)
{
	static struct passwd	 pw;

	pw.pw_dir = (char *)"/home/self";
	return (&pw);
}

/* The answers. */

static void	add_list(struct cmd_list *);

static void
add_value(struct args_value *v)
{
	if (v->type == ARGS_COMMANDS) {
		add("commands\n");
		add_list(v->cmdlist);
		add("end\n");
	} else
		add("string %s\n", v->string);
}

static void
add_list(struct cmd_list *l)
{
	struct cmd		*cmd;
	struct args		*args;
	struct args_entry	*e;
	struct args_value	*v;
	const char		*file;
	char			*s;
	u_int			 line, i;
	u_char			 flag;

	for (cmd = cmd_list_first(l); cmd != NULL; cmd = cmd_list_next(cmd)) {
		cmd_get_source(cmd, &file, &line);
		args = cmd_get_args(cmd);
		add("command %s %s:%u %d %d\n", cmd_get_entry(cmd)->name,
		    file == NULL ? "" : file, line, cmd_get_parse_flags(cmd),
		    cmd_get_flags(cmd));
		for (flag = args_first(args, &e); flag != 0;
		    flag = args_next(&e)) {
			add("flag %c %d\n", flag, args_has(args, flag));
			for (v = args_first_value(args, flag); v != NULL;
			    v = args_next_value(v))
				add_value(v);
		}
		for (i = 0; i < args_count(args); i++) {
			add_value(args_value(args, i));
			add("text %s\n", args_string(args, i));
		}
	}
	for (i = 0; i < 4; i++) {
		s = cmd_list_print(l, i);
		add("list %s\n", s);
		free(s);
	}
	for (i = 1; i < 0x80; i <<= 1)
		add("%d%d ", cmd_list_all_have(l, i), cmd_list_any_have(l, i));
	add("\n");
}

static void
add_result(struct cmd_parse_result *pr, struct cmd_parse_input *pi)
{
	if (pr->status == CMD_PARSE_ERROR) {
		add("error %s\n", pr->error);
		free(pr->error);
	} else
		add_list(pr->cmdlist);
	if (pi != NULL)
		add("line %u flags %d\n", pi->line, pi->flags);
}

static void
reset(void)
{
	if (global_environ != NULL)
		environ_free(global_environ);
	global_environ = environ_create();
	environ_set(global_environ, "HOME", 0, "/home/me");
	environ_set(global_environ, "X", 0, "value");
	environ_set(global_environ, "Y", 0, "a b;'c");
	environ_set(global_environ, "EMPTY", 0, "%s", "");
	environ_set(global_environ, "ZERO", 0, "0");
	environ_clear(global_environ, "CLEARED");
}

static size_t
unhex(char *s)
{
	size_t	 n = 0;
	u_int	 c;

	if (strcmp(s, "-") == 0) {
		*s = '\0';
		return (0);
	}
	for (; sscanf(s + n * 2, "%2x", &c) == 1; n++)
		s[n] = c;
	s[n] = '\0';
	return (n);
}

static void
answer_parse(char **f, size_t *len, int n)
{
	struct cmd_parse_input	 pi;
	struct cmd_parse_result	*pr = NULL;
	struct args_value	*values;
	FILE			*file;
	int			 i;

	memset(&pi, 0, sizeof pi);
	pi.flags = atoi(f[2]);
	pi.file = *f[3] == '\0' ? NULL : f[3];
	pi.line = atoi(f[4]);
	pi.item = &item;
	if (strcmp(f[1], "file") == 0) {
		file = tmpfile();
		fwrite(f[5], 1, len[5], file);
		rewind(file);
		pr = cmd_parse_from_file(file, &pi);
		fclose(file);
	} else if (strcmp(f[1], "buffer") == 0)
		pr = cmd_parse_from_buffer(f[5], len[5], &pi);
	else if (strcmp(f[1], "string") == 0)
		pr = cmd_parse_from_string(f[5], &pi);
	else {
		values = xcalloc(n, sizeof *values);
		for (i = 5; i < n; i++) {
			if (*f[i] == 's') {
				values[i - 5].type = ARGS_STRING;
				values[i - 5].string = f[i] + 1;
				continue;
			}
			pr = cmd_parse_from_string(f[i] + 1, NULL);
			if (pr->status == CMD_PARSE_ERROR) {
				add("error %s\n", pr->error);
				return;
			}
			values[i - 5].type = ARGS_COMMANDS;
			values[i - 5].cmdlist = pr->cmdlist;
		}
		pr = cmd_parse_from_arguments(values, n - 5, &pi);
	}
	add_result(pr, &pi);
}

/* Prepares the argument at an index of a command, and makes it twice. */
static void
answer_prepare(char **f, int n)
{
	struct cmd_parse_result		*pr;
	struct cmd_parse_input		 pi;
	struct args_command_state	*state;
	struct cmd_list			*l;
	char				*cause, *s;
	int				 i;

	memset(&pi, 0, sizeof pi);
	pi.file = "f";
	pi.line = 7;
	pr = cmd_parse_from_string(f[3], &pi);
	if (pr->status == CMD_PARSE_ERROR || cmd_list_first(pr->cmdlist) == NULL) {
		add("none\n");
		return;
	}
	l = pr->cmdlist;
	state = args_make_commands_prepare(cmd_list_first(l), &item,
	    atoi(f[1]), "display-message '%1 %%'", 0, atoi(f[2]));
	s = args_make_commands_get_command(state);
	add("name %s\n", s);
	free(s);
	for (i = 0; i < 2; i++) {
		cause = NULL;
		l = args_make_commands(state, n - 4, f + 4, &cause);
		if (l == NULL)
			add("error %s\n", cause);
		else
			add_list(l);
	}
}

static void
answer_number(char **f)
{
	struct args		*args = args_create();
	struct args_value	*v = xcalloc(1, sizeof *v);
	long long		 lo = atoll(f[2]), hi = atoll(f[3]);
	long long		 cur = atoll(f[4]), n;
	char			*cause;

	v->type = ARGS_STRING;
	v->string = xstrdup(f[1]);
	args_set(args, 'x', v, 0);
	args_set(args, 'y', NULL, 0);

#define ADD(x) do {							\
		n = x;							\
		add("%lld %s\n", n, cause == NULL ? "" : cause);	\
	} while (0)
	ADD(args_strtonum(args, 'x', lo, hi, &cause));
	ADD(args_strtonum(args, 'y', lo, hi, &cause));
	ADD(args_strtonum(args, 'z', lo, hi, &cause));
	ADD(args_strtonum_and_expand(args, 'x', lo, hi, &item, &cause));
	ADD(args_percentage(args, 'x', lo, hi, cur, &cause));
	ADD(args_percentage(args, 'y', lo, hi, cur, &cause));
	ADD(args_percentage(args, 'z', lo, hi, cur, &cause));
	ADD(args_percentage_and_expand(args, 'x', lo, hi, cur, &item, &cause));
	ADD(args_string_percentage(f[1], lo, hi, cur, &cause));
	ADD(args_string_percentage_and_expand(f[1], lo, hi, cur, &item, &cause));
}

static void
answer_table(void)
{
	extern const struct cmd_entry	*cmd_table[];
	const struct cmd_entry		*e;
	int				 i;

	for (i = 0; (e = cmd_table[i]) != NULL; i++) {
		add("%s|%s|%s|%s|%d|%d|%d|%s|%d,%d,%d|%d,%d,%d|%d\n", e->name,
		    e->description, e->alias == NULL ? "" : e->alias,
		    e->args.template, e->args.lower, e->args.upper,
		    e->args.cb != NULL, e->usage, e->source.flag,
		    e->source.type, e->source.flags, e->target.flag,
		    e->target.type, e->target.flags, e->flags);
	}
}

static void
answer(char **f, size_t *len, int n)
{
	const struct cmd_entry	 *e;
	struct cmd_parse_result	 *pr;
	char			 *s = NULL, **argv = NULL, *buf;
	int			  i;

	if (strcmp(f[0], "parse") == 0)
		answer_parse(f, len, n);
	else if (strcmp(f[0], "prepare") == 0)
		answer_prepare(f, n);
	else if (strcmp(f[0], "number") == 0)
		answer_number(f);
	else if (strcmp(f[0], "table") == 0)
		answer_table();
	else if (strcmp(f[0], "copy") == 0) {
		pr = cmd_parse_from_string(f[1], NULL);
		if (pr->status == CMD_PARSE_ERROR)
			add_result(pr, NULL);
		else
			add_list(cmd_list_copy(pr->cmdlist, n - 2, f + 2));
	} else if (strcmp(f[0], "find") == 0) {
		e = cmd_find(f[1], &s);
		add("%s", e == NULL ? s : e->name);
	} else if (strcmp(f[0], "escape") == 0)
		add("%s", args_escape(f[1]));
	else if (strcmp(f[0], "replace") == 0)
		add("%s", cmd_template_replace(f[1], f[2], atoi(f[3])));
	else if (strcmp(f[0], "join") == 0)
		add("%s", cmd_stringify_argv(n - 1, f + 1));
	else if (strcmp(f[0], "pack") == 0) {
		buf = xcalloc(1, atoi(f[1]) + 1);
		if (cmd_pack_argv(n - 2, f + 2, buf, atoi(f[1])) != 0)
			add("error");
		else {
			for (i = 0; i < atoi(f[1]); i++)
				add("%02x", (u_char)buf[i]);
		}
	} else if (strcmp(f[0], "unpack") == 0) {
		if (cmd_unpack_argv(f[2], len[2], atoi(f[1]), &argv) != 0)
			add("error");
		else {
			for (i = 0; i < atoi(f[1]); i++)
				add("%s\n", argv[i]);
		}
	} else
		add("unknown question");
}

int
main(void)
{
	const struct options_table_entry	 *oe;
	struct options_entry			 *o;
	static char				 *f[MAXFIELDS];
	static size_t				  len[MAXFIELDS];
	char					 *line = NULL, *s, key[16];
	size_t					  size = 0, i;
	ssize_t					  got;
	int					  n;
	static const char			 *aliases[] = {
		"split-pane=split-window",
		"info=show-messages -JT",
		"noequals",
		"two=set -g a b; set -g c",
		"self=self x",
		"empty=",
		"bad=set 'x' }",
		"badcommand=nothing here",
		"info=never",
		"assign=AL=1 display $X",
		"lines=display a\ndisplay",
		"ls=list-windows",
		"braces=if -F 1 { split-pane } "
	};

	if (setlocale(LC_CTYPE, "en_US.UTF-8") == NULL &&
	    setlocale(LC_CTYPE, "C.UTF-8") == NULL)
		return (1);

	reset();
	global_options = options_create(NULL);
	for (oe = options_table; oe->name != NULL; oe++) {
		if (oe->scope & OPTIONS_TABLE_SERVER)
			options_default(global_options, oe);
	}
	o = options_get_only(global_options, "command-alias");
	options_array_clear(o);
	for (i = 0; i < sizeof aliases / sizeof aliases[0]; i++) {
		snprintf(key, sizeof key, "%zu", i);
		if (options_array_set(o, key, aliases[i], 0, NULL) != 0)
			return (1);
	}

	while ((got = getline(&line, &size, stdin)) > 0) {
		line[got - 1] = '\0';
		n = 0;
		for (s = strtok(line, " "); s != NULL; s = strtok(NULL, " ")) {
			if (n == MAXFIELDS)
				return (1);
			f[n] = s;
			if (n != 0)
				len[n] = unhex(s);
			n++;
		}
		reset();
		outlen = 0;
		add("%s", "");
		answer(f, len, n);
		for (i = 0; i < outlen; i++)
			printf("%02x", (u_char)out[i]);
		printf("\n");
	}
	return (0);
}
