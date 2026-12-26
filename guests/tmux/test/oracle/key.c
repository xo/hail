/*
 * Answers questions about the keys and the environments of C tmux, one for
 * each line of the input. The tests of internal/key and internal/environ
 * compare their answers with these (D108). A text is in hexadecimal, or "-" when
 * it is empty, and a key is a number in hexadecimal.
 *
 *   const                          prints the numbers in the order below
 *   parse TEXT                     prints the key
 *   text FLAGS KEY                 prints the name of the key
 *   input MODE FORMAT BSPACE KEY   prints the result and the bytes
 *   mouse MODE B LB TYPE SGRB X Y  prints the result and the bytes
 *   env OP...                      runs the operations on environments 0 to 2,
 *                                  and prints them and what a child gets
 */
#define main tmux_main
#include "tmux.c"
#undef main

static u_char	 written[65536];
static size_t	 nwritten;

/* This takes the place of the function of libevent. */
int
bufferevent_write(struct bufferevent *bev, const void *data, size_t size)
{
	memcpy(written + nwritten, data, size);
	nwritten += size;
	return (0);
}

static const unsigned long long constants[] = {
	KEYC_META, KEYC_CTRL, KEYC_SHIFT, KEYC_LITERAL, KEYC_KEYPAD, KEYC_CURSOR,
	KEYC_IMPLIED_META, KEYC_BUILD_MODIFIERS, KEYC_VI, KEYC_SENT, KEYC_PASTE,
	KEYC_MASK_TYPE, KEYC_MASK_MODIFIERS, KEYC_MASK_FLAGS, KEYC_MASK_KEY,
	KEYC_NUSER, KEYC_CLICK_TIMEOUT, KEYC_TYPE_NOTYPE,
	KEYC_MOUSE_LOCATION_NOWHERE, KEYC_USER, KEYC_NONE, KEYC_UNKNOWN,
	KEYC_FOCUS_IN, KEYC_FOCUS_OUT, KEYC_ANY, KEYC_PASTE_START,
	KEYC_PASTE_END, KEYC_BSPACE, KEYC_F1, KEYC_BTAB, KEYC_UP, KEYC_RIGHT,
	KEYC_KP_SLASH, KEYC_KP_PERIOD, KEYC_REPORT_DARK_THEME,
	KEYC_REPORT_LIGHT_THEME, KEYC_REPORT_CLIPBOARD, KEYC_REPORT_SYNC,
	KEYC_REPORT_KITTY_GRAPHICS, KEYC_REPORT_DA, KEYC_REPORT_DA2,
	KEYC_REPORT_XDA, KEYC_REPORT_COLOURS, KEYC_REPORT_PALETTE,
	KEYC_REPORT_WINSZ, KEYC_REPORT_PROGRAM_STATUS, KEYC_MOUSE,
	KEYC_DRAGGING, KEYC_DOUBLECLICK, KEYC_MOUSEMOVE_PANE,
	KEYC_TRIPLECLICK11_SIDE_STATUS_CONTROL9, KEYC_WHEELUP_EMPTY,
	MODE_CURSOR, MODE_INSERT, MODE_KCURSOR, MODE_KKEYPAD, MODE_WRAP,
	MODE_MOUSE_STANDARD, MODE_MOUSE_BUTTON, MODE_CURSOR_BLINKING,
	MODE_MOUSE_UTF8, MODE_MOUSE_SGR, MODE_BRACKETPASTE, MODE_FOCUSON,
	MODE_MOUSE_ALL, MODE_ORIGIN, MODE_CRLF, MODE_KEYS_EXTENDED,
	MODE_CURSOR_VERY_VISIBLE, MODE_CURSOR_BLINKING_SET,
	MODE_KEYS_EXTENDED_2, MODE_THEME_UPDATES, MODE_SYNC, ALL_MODES,
	ALL_MOUSE_MODES, MOTION_MOUSE_MODES, CURSOR_MODES, EXTENDED_KEY_MODES,
	MOUSE_MASK_BUTTONS, MOUSE_MASK_SHIFT, MOUSE_MASK_META, MOUSE_MASK_CTRL,
	MOUSE_MASK_DRAG, MOUSE_MASK_MODIFIERS, MOUSE_WHEEL_UP, MOUSE_WHEEL_DOWN,
	MOUSE_BUTTON_1, MOUSE_BUTTON_2, MOUSE_BUTTON_3, MOUSE_BUTTON_6,
	MOUSE_BUTTON_7, MOUSE_BUTTON_8, MOUSE_BUTTON_9, MOUSE_BUTTON_10,
	MOUSE_BUTTON_11, MOUSE_PARAM_MAX, MOUSE_PARAM_UTF8_MAX,
	MOUSE_PARAM_BTN_OFF, MOUSE_PARAM_POS_OFF
};

static char *
unhex(const char *s)
{
	static char	 bufs[8][4096];
	static u_int	 next;
	char		*b = bufs[next++ % 8];
	size_t		 n = 0;
	u_int		 c;

	if (strcmp(s, "-") != 0) {
		for (; sscanf(s, "%2x", &c) == 1; s += 2)
			b[n++] = c;
	}
	b[n] = '\0';
	return (b);
}

static void
hex(const void *data, size_t size)
{
	const u_char	*p = data;

	if (size == 0)
		printf("-");
	while (size-- != 0)
		printf("%02x", *p++);
}

static void
hexs(const char *s)
{
	hex(s, strlen(s));
}

static void
run_env(char *ops)
{
	struct environ			*e[3];
	struct environ			*made = NULL, *old = global_environ;
	struct environ_entry		*envent;
	const struct options_table_entry *oe;
	struct options			*oo;
	struct session			 s;
	char				*w[5], *op, *p;
	char				**real = environ;
	int				 i, n;

	for (i = 0; i < 3; i++)
		e[i] = environ_create();
	while ((op = strsep(&ops, " \n")) != NULL) {
		if (*op == '\0')
			continue;
		for (n = 0; n < 5 && (w[n] = strsep(&op, ",")) != NULL; n++)
			/* nothing */;
		i = atoi(w[1]);
		switch (*w[0]) {
		case 's':
			environ_set(e[i], unhex(w[3]), atoi(w[2]), "%s",
			    unhex(w[4]));
			break;
		case 'p':
			environ_put(e[i], unhex(w[3]), atoi(w[2]));
			break;
		case 'c':
			environ_clear(e[i], unhex(w[3]));
			break;
		case 'u':
			environ_unset(e[i], unhex(w[3]));
			break;
		case 'y':
			environ_copy(e[i], e[atoi(w[2])]);
			break;
		case 'd':
			oo = options_create(NULL);
			for (oe = options_table; oe->name != NULL; oe++) {
				if (strcmp(oe->name, "update-environment") == 0)
					break;
			}
			options_array_clear(options_default(oo, oe));
			options_array_set(options_get(oo, oe->name), "0",
			    unhex(w[3]), 0, NULL);
			options_array_set(options_get(oo, oe->name), "1",
			    unhex(w[4]), 0, NULL);
			environ_update(oo, e[i], e[atoi(w[2])]);
			options_free(oo);
			break;
		case 'f':
			memset(&s, 0, sizeof s);
			s.environ = e[1];
			s.id = 42;
			global_environ = e[0];
			socket_path = "/tmp/socket";
			made = environ_for_session(i ? &s : NULL, atoi(w[2]));
			global_environ = old;
			environ_free(e[2]);
			e[2] = made;
			/* The number of this process is not that of the test. */
			xasprintf(&p, "/tmp/socket,7,%d", i ? 42 : -1);
			envent = environ_find(made, "TMUX");
			if (strcmp(strrchr(envent->value, ','),
			    strrchr(p, ',')) == 0)
				environ_set(made, "TMUX", 0, "%s", p);
			break;
		}
	}
	for (i = 0; i < 3; i++) {
		for (envent = environ_first(e[i]); envent != NULL;
		    envent = environ_next(envent)) {
			hexs(envent->name);
			printf(",%d,", envent->flags);
			if (envent->value == NULL)
				printf("x");
			else
				hexs(envent->value);
			printf(" ");
		}
		printf("; ");
	}
	for (i = 0; i < 3; i++) {
		environ_push(e[i]);
		for (n = 0; environ[n] != NULL; n++) {
			hexs(environ[n]);
			printf(" ");
		}
		printf("; ");
		environ = real;
		environ_free(e[i]);
	}
	printf("\n");
}

int
main(void)
{
	static char			 line[65536], a[65536];
	const struct options_table_entry *oe;
	struct screen			 s;
	struct mouse_event		 m;
	unsigned long long		 k, bs;
	u_int				 mode, f, x, y, i;
	const char			*buf;
	size_t				 len;
	int				 r;

	if (setlocale(LC_CTYPE, "en_US.UTF-8") == NULL &&
	    setlocale(LC_CTYPE, "C.UTF-8") == NULL)
		return (1);
	global_options = options_create(NULL);
	global_environ = environ_create();
	for (oe = options_table; oe->name != NULL; oe++) {
		if (oe->scope & OPTIONS_TABLE_SERVER)
			options_default(global_options, oe);
	}
	utf8_update_width_cache();
	input_key_build();
	memset(&s, 0, sizeof s);

	while (fgets(line, sizeof line, stdin) != NULL) {
		nwritten = 0;
		if (strncmp(line, "const", 5) == 0) {
			for (i = 0; i < nitems(constants); i++)
				printf("%llx ", constants[i]);
		} else if (sscanf(line, "parse %65535s", a) == 1)
			printf("%llx", key_string_lookup_string(unhex(a)));
		else if (sscanf(line, "text %u %llx", &f, &k) == 2)
			hexs(key_string_lookup_key(k, f));
		else if (sscanf(line, "input %x %u %llx %llx", &mode, &f, &bs,
		    &k) == 4) {
			options_set_number(global_options,
			    "extended-keys-format", f);
			options_set_number(global_options, "backspace", bs);
			s.mode = mode;
			r = input_key(&s, NULL, k);
			printf("%d ", r);
			hex(written, nwritten);
		} else if (strncmp(line, "mouse ", 6) == 0) {
			memset(&m, 0, sizeof m);
			sscanf(line, "mouse %x %u %u %u %u %u %u", &mode, &m.b,
			    &m.lb, &m.sgr_type, &m.sgr_b, &x, &y);
			s.mode = mode;
			r = input_key_get_mouse(&s, &m, x, y, &buf, &len);
			printf("%d ", r);
			hex(buf, len);
		} else if (strncmp(line, "env ", 4) == 0) {
			run_env(line + 4);
			continue;
		} else
			return (1);
		printf("\n");
	}
	return (0);
}
