/*
 * Drives a terminal of C tmux, with one operation for each line of the input.
 * The tests of internal/tty compare their answers with these (D108). It links
 * with the objects of the reference, and has functions of its own in the place
 * of the event loop, the system calls and the server. A text is in
 * hexadecimal, or "-" when it is empty.
 *
 * The answer to an operation is what the terminal wrote, what it told the
 * server, and its state.
 */
#include <sys/types.h>
#include <sys/ioctl.h>

#include <event.h>
#include <locale.h>
#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <termios.h>

#include "compat.h"
#include "tmux.h"

/* The header of curses has names that this program uses. */
char	*tiparm_s(int, int, const char *, ...);

#define FD 99

/* Parts of the server that this program does not need. */
static struct client	*c;
static struct session	 session;
static struct winlink	 winlink;
static struct window	 window;
static struct window_pane pane;
static struct screen	 sc;
static struct tty_style_ctx style;
static struct grid_cell	 defaults;
static struct colour_palette palette;
static struct winsize	 size;
static int		 no_size, erase, lines, side, opened;
static time_t		 now;
static char		 events[4000000], raw[65536];
static size_t		 nevents, nraw, take;

static void
event(const char *fmt, ...)
{
	va_list	ap;

	va_start(ap, fmt);
	nevents += vsnprintf(events + nevents, sizeof events - nevents, fmt,
	    ap);
	va_end(ap);
}

static void
event_hex(const void *data, size_t n)
{
	const u_char	*p = data;

	if (n == 0)
		event("-");
	while (n-- != 0)
		event("%02x", *p++);
}

/* The event loop. A timer runs when an operation says so. */
static struct {
	struct event	*ev;
	int		 on;
	long		 ms;
} slots[16];

static int
slot(const struct event *ev)
{
	int	i;

	for (i = 0; i < nitems(slots); i++) {
		if (slots[i].ev == ev || slots[i].ev == NULL) {
			slots[i].ev = (struct event *)ev;
			return (i);
		}
	}
	abort();
}

int
event_add(struct event *ev, const struct timeval *tv)
{
	int	i = slot(ev);

	slots[i].on = 1;
	slots[i].ms = tv == NULL ? 0 : tv->tv_sec * 1000 + tv->tv_usec / 1000;
	return (0);
}

int
event_del(struct event *ev)
{
	slots[slot(ev)].on = 0;
	return (0);
}

int
event_pending(const struct event *ev, short what, struct timeval *tv)
{
	return (slots[slot(ev)].on);
}

static void
fire(struct event *ev)
{
	int	i = slot(ev);

	if (!slots[i].on)
		return;
	slots[i].on = 0;
	event_get_callback(ev)(-1, 0, event_get_callback_arg(ev));
}

static long
delay(struct event *ev)
{
	int	i = slot(ev);

	return (slots[i].on ? slots[i].ms : -1);
}

int
evbuffer_write(struct evbuffer *buf, int fd)
{
	size_t	n = take;

	if (n > evbuffer_get_length(buf))
		n = evbuffer_get_length(buf);
	evbuffer_drain(buf, n);
	return (n);
}

/* The system. */
time_t
time(time_t *t)
{
	if (t != NULL)
		*t = now;
	return (now);
}

int
isatty(int fd)
{
	return (1);
}

int
tcgetattr(int fd, struct termios *tio)
{
	memset(tio, 0, sizeof *tio);
	tio->c_cc[VERASE] = erase;
	return (0);
}

int
tcsetattr(int fd, int when, const struct termios *tio)
{
	return (0);
}

int
tcflush(int fd, int queue)
{
	return (0);
}

int
ioctl(int fd, unsigned long what, ...)
{
	va_list	ap;

	if (no_size)
		return (-1);
	va_start(ap, what);
	*va_arg(ap, struct winsize *) = size;
	va_end(ap);
	return (0);
}

ssize_t
write(int fd, const void *data, size_t n)
{
	if (fd != FD)
		abort();
	memcpy(raw + nraw, data, n);
	nraw += n;
	return (n);
}

void
setblocking(int fd, int state)
{
}

/* The server. */
int
server_client_handle_key(struct client *c, struct key_event *e)
{
	struct mouse_event	*m = &e->m;

	event("K%llx,%u,%u,%u,%u,%u,%u,%u,%u,", (unsigned long long)e->key,
	    m->x, m->y, m->b, m->lx, m->ly, m->lb, m->sgr_type, m->sgr_b);
	event_hex(e->buf, e->len);
	event(";");
	return (0);
}

void
input_request_reply(struct client *c, enum input_request_type type, void *data)
{
	struct input_request_palette_data	*pd = data;
	struct input_request_clipboard_data	*cd = data;

	if (type == INPUT_REQUEST_PALETTE)
		event("P%d,%d;", pd->idx, pd->c);
	else {
		event("C%d,%d,", (u_char)cd->clip,
		    !!(c->tty.flags & TTY_OSC52QUERY));
		event_hex(cd->buf, cd->len);
		event(";");
	}
}

void
paste_add(const char *prefix, char *data, size_t n)
{
	free(data);
}

void
server_client_set_program_status(struct client *c)
{
	event("M;");
}

void
server_client_size_changed(struct client *c, u_int sx, u_int sy)
{
	event("Z%u,%u;", sx, sy);
}

void
server_client_update_theme_colours(struct client *c)
{
	event("B;");
}

void
server_redraw_client(struct client *c)
{
	c->flags |= CLIENT_ALLREDRAWFLAGS;
}

void
session_theme_changed(struct session *s)
{
	event("T;");
}

void
recalculate_sizes(void)
{
	event("X;");
}

void
window_update_focus(struct window *w)
{
}

void
events_fire_client(const char *name, struct client *c)
{
	event("F%d;", strcmp(name, "client-focus-in") == 0);
}

u_int
status_line_size(struct client *c)
{
	return (lines);
}

u_int
status_side_size(struct client *c)
{
	return (side);
}

void
redraw_scroll_result(struct tty *tty, const struct tty_ctx *ctx, int failed)
{
	event("S%d;", failed);
}

static void
redraw(const struct tty_ctx *ctx, u_int y, u_int n)
{
	event("D%u,%u;", y, n);
}

/* The tests have no images. */
int
image_tty_update(struct tty *tty)
{
	return (0);
}

void
image_tty_free(struct tty *tty, int send)
{
}

void
image_tty_size_changed(struct tty *tty)
{
}

void
image_scroll(struct tty *tty, u_int x, u_int y, u_int sx, u_int sy, int n)
{
	event("I%u,%u,%u,%u,%d;", x, y, sx, sy, n);
}

const struct grid_cell *
image_map_cell(struct tty *tty, struct grid *gd, u_int x, u_int y,
    const struct grid_cell *gc, struct grid_cell *out, int *empty)
{
	return (gc);
}

/* Reading of the operations. */
static char *
word(void)
{
	char	*s = strtok(NULL, " \n");

	if (s == NULL)
		abort();
	return (s);
}

static int
number(void)
{
	return (strtoll(word(), NULL, 10));
}

static char *
text(size_t *n)
{
	static char	*bufs[4];
	static int	 next;
	char		*s = word(), *b;
	unsigned int	 v;

	next = (next + 1) % 4;
	b = bufs[next] = realloc(bufs[next], strlen(s) + 1);
	*n = 0;
	if (strcmp(s, "-") != 0) {
		for (; sscanf(s, "%2x", &v) == 1; s += 2)
			b[(*n)++] = v;
	}
	b[*n] = '\0';
	return (b);
}

static void
read_cell(struct grid_cell *gc)
{
	char	*s;
	size_t	 n, i;
	int	 tab;

	memcpy(gc, &grid_default_cell, sizeof *gc);
	tab = number();
	s = text(&n);
	if (n == 1)
		utf8_set(&gc->data, *s);
	else {
		utf8_open(&gc->data, *s);
		for (i = 1; i < n; i++)
			utf8_append(&gc->data, s[i]);
	}
	if (tab != 0)
		grid_set_tab(gc, tab);
	gc->attr = number();
	gc->flags |= number();
	gc->fg = number();
	gc->bg = number();
	gc->us = number();
	gc->link = number();
}

static void
read_array(const char *name)
{
	struct options_entry	*o = options_get(global_options, name);
	char			*cause = NULL, key[16];
	size_t			 n;
	u_int			 i;
	int			 count = number(), idx;

	options_array_clear(o);
	for (i = 0; i < count; i++) {
		idx = number();
		snprintf(key, sizeof key, "%d", idx);
		if (options_array_set(o, key, text(&n), 0, &cause) != 0)
			abort();
	}
}

static void
do_open(void)
{
	struct tty	*tty = &c->tty;
	char		*cause = NULL, *s;
	size_t		 n;
	u_int		 i, count;

	if (opened) {
		tty_close(tty);
		opened = nraw = 0;
	}
	memset(slots, 0, sizeof slots);
	c->flags = CLIENT_TERMINAL;
	c->redraw = 0;
	c->paste_time = 0;
	c->written = c->discarded = 0;
	c->pan_window = NULL;
	c->theme = THEME_UNKNOWN;
	free(c->term_type);
	c->term_type = NULL;
	for (i = 0; i < COLOUR_THEME_COUNT; i++)
		c->theme_colours[i] = 8;

	c->term_name = xstrdup(text(&n));
	s = text(&n);
	c->environ = environ_create();
	if (n != 0)
		environ_set(c->environ, "COLORTERM", 0, "%s", s);
	size.ws_col = number();
	size.ws_row = number();
	size.ws_xpixel = size.ws_ypixel = 0;
	no_size = 0;
	if (number())
		c->flags |= CLIENT_UTF8;
	erase = number();
	options_set_number(global_options, "clear-on-attach", number());
	options_set_number(global_options, "extended-keys", number());
	options_set_number(global_options, "focus-events", number());
	options_set_number(global_options, "disable-backoff", number());
	options_set_number(global_options, "escape-time", number());
	options_set_string(global_options, "default-terminal", 0, "%s",
	    text(&n));
	c->term_features = c->term_nofeatures = 0;
	tty_parse_client_features(c, text(&n), ",");
	read_array("terminal-overrides");
	read_array("terminal-features");
	read_array("user-keys");

	count = number();
	c->term_caps = xcalloc(count + 1, sizeof *c->term_caps);
	c->term_ncaps = count;
	for (i = 0; i < count; i++)
		c->term_caps[i] = xstrdup(text(&n));

	if (tty_init(tty, c) != 0)
		abort();
	tty_resize(tty);
	if (tty_open(tty, &cause) != 0)
		event("E%s;", cause);
	else
		opened = 1;
}

/* Set up what tty_write and its callers do in tmux. */
static void
do_command(void)
{
	static const struct {
		const char	*name;
		void	       (*fn)(struct tty *, const struct tty_ctx *);
	} table[] = {
		{ "syncstart", tty_cmd_syncstart },
		{ "cell", tty_cmd_cell },
		{ "cells", tty_cmd_cells },
		{ "redrawline", tty_cmd_redrawline },
		{ "insertcharacter", tty_cmd_insertcharacter },
		{ "deletecharacter", tty_cmd_deletecharacter },
		{ "clearcharacter", tty_cmd_clearcharacter },
		{ "insertline", tty_cmd_insertline },
		{ "deleteline", tty_cmd_deleteline },
		{ "reverseindex", tty_cmd_reverseindex },
		{ "scrollup", tty_cmd_scrollup },
		{ "scrolldown", tty_cmd_scrolldown },
		{ "clearendofscreen", tty_cmd_clearendofscreen },
		{ "clearstartofscreen", tty_cmd_clearstartofscreen },
		{ "clearscreen", tty_cmd_clearscreen },
		{ "alignmenttest", tty_cmd_alignmenttest },
		{ "setselection", tty_cmd_setselection },
		{ "rawstring", tty_cmd_rawstring },
	};
	struct tty		*tty = &c->tty;
	struct tty_ctx		 ctx = { 0 };
	struct grid_cell	 gc;
	char			*name = word(), *data, *clip;
	size_t			 n, nclip;
	u_int			 i;

	ctx.s = &sc;
	ctx.redraw_cb = redraw;
	ctx.arg = &pane;
	ctx.flags = number();
	ctx.ocx = number();
	ctx.ocy = number();
	ctx.orupper = number();
	ctx.orlower = number();
	i = number();
	ctx.bg = number();
	ctx.rxoff = number();
	ctx.ryoff = number();
	ctx.yoff = ctx.ryoff + number();
	ctx.xoff = ctx.rxoff + number();
	read_cell(&gc);
	ctx.cell = &gc;
	clip = text(&nclip);
	data = text(&n);

	ctx.sx = screen_size_x(&sc);
	ctx.sy = screen_size_y(&sc);
	memcpy(&ctx.defaults, &defaults, sizeof defaults);
	ctx.style_ctx = style;
	ctx.style_ctx.defaults = &ctx.defaults;
	ctx.style_ctx.hyperlinks = sc.hyperlinks;
	if (tty_window_offset(tty, &ctx.wox, &ctx.woy, &ctx.wsx, &ctx.wsy))
		ctx.flags |= TTY_CTX_WINDOW_BIGGER;

	if (strcmp(name, "setselection") == 0) {
		ctx.sel.clip = clip;
		ctx.sel.data = data;
		ctx.sel.size = n;
	} else if (strcmp(name, "cells") == 0 ||
	    strcmp(name, "rawstring") == 0) {
		ctx.data.data = data;
		ctx.data.size = n;
	} else
		ctx.n = i;
	for (i = 0; i < nitems(table); i++) {
		if (strcmp(table[i].name, name) == 0) {
			table[i].fn(tty, &ctx);
			return;
		}
	}
	abort();
}

static void
print_cell(const struct grid_cell *gc)
{
	printf(" %x,%d,%d,%d,%u", gc->attr, gc->fg, gc->bg, gc->us, gc->link);
}

static void
print_hex(const u_char *data, size_t n)
{
	if (n == 0)
		printf("-");
	while (n-- != 0)
		printf("%02x", *data++);
	printf(" ");
}

static void
answer(int hold)
{
	struct tty	*tty = &c->tty;
	size_t		 n = 0;

	if (opened)
		n = EVBUFFER_LENGTH(tty->out);
	if (hold)
		printf("%zu ", n);
	else if (n == 0)
		printf("- ");
	else {
		print_hex(EVBUFFER_DATA(tty->out), n);
		evbuffer_drain(tty->out, n);
	}
	print_hex(raw, nraw);
	if (c->flags & CLIENT_ALLREDRAWFLAGS)
		event("R;");
	c->flags &= ~CLIENT_ALLREDRAWFLAGS;
	events[nevents] = '\0';
	printf("%s", nevents == 0 ? "-" : events);
	nevents = nraw = 0;
	printf(" %x", tty->flags);
	if (opened) {
		printf(" %d,%d %d,%d %d,%d", tty->cx, tty->cy, tty->rupper,
		    tty->rlower, tty->rleft, tty->rright);
		print_cell(&tty->cell);
		print_cell(&tty->last_cell);
		printf(" %x %d,%d %u,%u,%u,%u %d,%d %ld,%ld,%ld,%ld",
		    tty->mode, tty->fg, tty->bg, tty->sx, tty->sy, tty->xpixel,
		    tty->ypixel, tty->cstyle, tty->ccolour,
		    delay(&tty->key_timer), delay(&tty->start_timer),
		    delay(&tty->clipboard_timer), delay(&tty->timer));
		printf(" %d %x %x %x %zu,%zu",
		    !!(c->flags & CLIENT_BRACKETPASTE), c->term_features,
		    c->term_nofeatures, tty->term->flags, c->written,
		    c->discarded);
		printf(" %d,%u,%u,%u,%u", tty->oflag, tty->oox, tty->ooy,
		    tty->osx, tty->osy);
		printf(" %s", c->term_type == NULL ? "" : c->term_type);
	}
}

int
main(void)
{
	static char				 line[8000000];
	const struct options_table_entry	*oe;
	struct tty				*tty;
	struct grid_cell			 gc;
	char					*op, *s, *id;
	size_t					 n;
	int					 v[8], i, hold = 0;

	if (setlocale(LC_CTYPE, "en_US.UTF-8") == NULL &&
	    setlocale(LC_CTYPE, "C.UTF-8") == NULL)
		return (1);
	global_options = options_create(NULL);
	for (oe = options_table; oe->name != NULL; oe++) {
		if (oe->scope & OPTIONS_TABLE_SERVER)
			options_default(global_options, oe);
	}
	utf8_update_width_cache();
	now = 1000000000;

	c = xcalloc(1, sizeof *c);
	c->name = xstrdup("c");
	c->fd = FD;
	c->session = &session;
	session.curw = &winlink;
	winlink.window = &window;
	window.active = &pane;
	pane.window = &window;
	pane.screen = &sc;
	TAILQ_INIT(&c->input_requests);
	tty = &c->tty;
	screen_init(&sc, 1, 1, 0);
	memcpy(&defaults, &grid_default_cell, sizeof defaults);
	style.defaults = &defaults;
	colour_palette_init(&palette);

#define OP(name) (strcmp(op, name) == 0)
	while (fgets(line, sizeof line, stdin) != NULL) {
		op = strtok(line, " \n");
		if (OP("open"))
			do_open();
		else if (OP("screen")) {
			v[0] = number();
			v[1] = number();
			screen_free(&sc);
			screen_init(&sc, v[0], v[1], 0);
			sc.hyperlinks = hyperlinks_init();
		} else if (OP("link")) {
			s = text(&n);
			id = text(&n);
			hyperlinks_put(sc.hyperlinks, s, id);
		} else if (OP("set")) {
			v[0] = number();
			v[1] = number();
			read_cell(&gc);
			grid_view_set_cell(sc.grid, v[0], v[1], &gc);
			for (i = 1; i < gc.data.width; i++) {
				if (gc.flags & GRID_FLAG_TAB)
					break;
				grid_view_set_padding(sc.grid, v[0] + i, v[1],
				    8);
			}
		} else if (OP("clear")) {
			for (i = 0; i < 5; i++)
				v[i] = number();
			grid_view_clear(sc.grid, v[0], v[1], v[2], v[3], v[4]);
		} else if (OP("wrap")) {
			grid_get_line(sc.grid, sc.grid->hsize +
			    number())->flags |= GRID_LINE_WRAPPED;
		} else if (OP("select")) {
			read_cell(&gc);
			screen_set_selection(&sc, 0, 0, 1000, 1000, 0,
			    MODEKEY_VI, &gc);
		} else if (OP("style")) {
			defaults.fg = number();
			defaults.bg = number();
			style.dim = number();
			style.palette = number() ? &palette : NULL;
		} else if (OP("palette")) {
			i = number();
			colour_palette_set(&palette, i, number());
		} else if (OP("theme")) {
			c->theme = number();
			for (i = 0; i < COLOUR_THEME_COUNT; i++)
				c->theme_colours[i] = number();
		} else if (OP("hold"))
			hold = number();
		else if (OP("time"))
			now += number();
		else if (OP("options")) {
			lines = number();
			side = number();
			/* Nothing looks at the request itself. */
			c->input_requests.tqh_first = number() ?
			    (struct input_request *)&window : NULL;
			c->session = number() ? &session : NULL;
		} else if (OP("expand")) {
			s = text(&n);
			v[0] = number();
			switch (v[0]) {
			case 1:
				i = number();
				s = tiparm_s(1, 0, s, i);
				break;
			case 2:
				v[1] = number();
				s = tiparm_s(2, 0, s, v[1], number());
				break;
			case 3:
				v[1] = number();
				v[2] = number();
				s = tiparm_s(3, 0, s, v[1], v[2], number());
				break;
			case 4:
				s = tiparm_s(1, 1, s, text(&n));
				break;
			case 5:
				id = text(&n);
				s = tiparm_s(2, 3, s, id, text(&n));
				break;
			}
			print_hex(s, s == NULL ? 0 : strlen(s));
			printf("\n");
			continue;
		} else if (OP("borders")) {
			for (i = 1; i < 13; i++) {
				event_hex(tty_acs_double_borders(i)->data,
				    tty_acs_double_borders(i)->size);
				event_hex(tty_acs_heavy_borders(i)->data,
				    tty_acs_heavy_borders(i)->size);
				event_hex(tty_acs_rounded_borders(i)->data,
				    tty_acs_rounded_borders(i)->size);
			}
			events[nevents] = '\0';
			nevents = 0;
			printf("%s\n", events);
			continue;
		} else if (OP("unvis")) {
			s = text(&n);
			id = xmalloc(strlen(s) + 1);
			i = strunvis(id, s);
			printf("%d ", i != -1);
			if (i != -1)
				print_hex(id, strlen(id));
			printf("\n");
			free(id);
			continue;
		} else if (!opened) {
			printf("closed\n");
			continue;
		} else if (OP("describe")) {
			for (i = 0; i < tty_term_ncodes(); i++)
				printf("%s|", tty_term_describe(tty->term, i));
			printf("\n");
			continue;
		} else if (OP("acs")) {
			for (i = 0; i < 256; i++) {
				s = (char *)tty_acs_get(tty, i);
				if (s != NULL)
					printf("%d=%s;", i, s);
			}
			printf("\n");
			continue;
		} else if (OP("present")) {
			while ((s = strtok(NULL, " \n")) != NULL) {
				printf("%d",
				    tty_feature_present(tty->term, s));
			}
			printf("\n");
			continue;
		} else if (OP("input")) {
			s = text(&n);
			evbuffer_add(tty->in, s, n);
			while (tty_keys_next(tty))
				;
		} else if (OP("fire")) {
			switch (number()) {
			case 0:
				fire(&tty->key_timer);
				break;
			case 1:
				fire(&tty->start_timer);
				break;
			case 2:
				fire(&tty->clipboard_timer);
				break;
			case 3:
				fire(&tty->timer);
				break;
			}
		} else if (OP("sent")) {
			take = number();
			fire(&tty->event_out);
		} else if (OP("redrawn"))
			c->redraw = EVBUFFER_LENGTH(tty->out);
		else if (OP("requests"))
			tty_send_requests(tty);
		else if (OP("repeat"))
			tty_repeat_requests(tty, number());
		else if (OP("querysize"))
			tty_size_query(tty);
		else if (OP("queryclipboard"))
			tty_clipboard_query(tty);
		else if (OP("resize")) {
			no_size = number();
			size.ws_col = number();
			size.ws_row = number();
			size.ws_xpixel = number();
			size.ws_ypixel = number();
			tty_resize(tty);
		} else if (OP("start")) {
			tty_start_tty(tty);
		} else if (OP("stop")) {
			no_size = number();
			tty_stop_tty(tty);
			no_size = 0;
		} else if (OP("mode")) {
			i = number();
			v[0] = number();
			sc.cstyle = number();
			sc.default_cstyle = number();
			sc.ccolour = number();
			sc.default_ccolour = number();
			sc.default_mode = number();
			tty_update_mode(tty, i, v[0] ? &sc : NULL);
		} else if (OP("cursor")) {
			v[0] = number();
			v[1] = number();
			tty_cursor(tty, v[0], v[1]);
		} else if (OP("reset"))
			tty_reset(tty);
		else if (OP("invalidate"))
			tty_invalidate(tty);
		else if (OP("regionoff")) {
			tty_region_off(tty);
			tty_margin_off(tty);
		} else if (OP("text")) {
			tty_puts(tty, text(&n));
			tty_invalidate(tty);
		} else if (OP("syncend"))
			tty_sync_end(tty);
		else if (OP("title"))
			tty_set_title(tty, text(&n));
		else if (OP("path"))
			tty_set_path(tty, text(&n));
		else if (OP("pointer"))
			tty_set_pointer(tty, text(&n));
		else if (OP("resetpointer"))
			tty_reset_pointer(tty);
		else if (OP("progress")) {
			sc.progress_bar.state = number();
			sc.progress_bar.progress = number();
			tty_set_progress_bar(tty, &sc.progress_bar);
		} else if (OP("status")) {
			pane.program_state = xstrdup(text(&n));
			pane.program_kind = xstrdup(text(&n));
			if (n == 0)
				pane.program_kind = NULL;
			i = number();
			pane.program_name = xstrdup(text(&n));
			pane.program_message = xstrdup(text(&n));
			if (~i & 1)
				pane.program_name = NULL;
			if (~i & 2)
				pane.program_message = NULL;
			tty_set_program_status(tty, i & 4 ? NULL : &pane);
		} else if (OP("spaces"))
			tty_repeat_space(tty, number());
		else if (OP("cell")) {
			read_cell(&gc);
			style.hyperlinks = sc.hyperlinks;
			tty_cell(tty, &gc, &style);
		} else if (OP("line")) {
			for (i = 0; i < 6; i++)
				v[i] = number();
			style.hyperlinks = sc.hyperlinks;
			tty_draw_line(tty, &sc, v[0], v[1], v[2], v[3], v[4],
			    v[5] ? &style : NULL);
		} else if (OP("view")) {
			window.sx = number();
			window.sy = number();
			i = number();
			pane.xoff = pane.yoff = 0;
			sc.mode = i ? MODE_CURSOR : 0;
			sc.cx = number();
			sc.cy = number();
			c->pan_window = number() ? &window : NULL;
			c->pan_ox = number();
			c->pan_oy = number();
			tty_update_client_offset(c);
			if (c->pan_window != NULL)
				event("O%u,%u;", c->pan_ox, c->pan_oy);
		} else if (OP("cmd"))
			do_command();
		else
			abort();
		answer(hold);
		printf("\n");
	}
	return (0);
}
