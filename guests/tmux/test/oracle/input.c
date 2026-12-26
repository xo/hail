/*
 * Runs the parser of C tmux, one operation for each line of the input. The
 * tests of internal/input compare their answers with these (D108). It has the
 * code of input.c and links with the other objects of the reference. It has
 * functions of its own for the terminals, the images and the timers.
 *
 * There are three parsers: 0 and 1 are of the panes of a window, and 2 has no
 * pane. A text is in hexadecimal, or "-" when it is empty.
 *
 *   new SX SY HISTORY      makes everything again
 *   parse I TEXT           gives output to a parser
 *   reset I CLEAR          input_reset
 *   free I                 input_free and then a new parser
 *   wait MS                lets the time go by and runs the timers
 *   server NAME NUMBER     sets an option of the server
 *   window NAME NUMBER     sets a global option of the windows
 *   mode I ON              the pane shows a mode, or its own screen
 *   terminal I ON          the pane has a program
 *   client C ON ACTIVITY   the client shows the window, with this activity
 *   colours C FG BG THEME  what the terminal of the client told
 *   palette C N COLOUR     the terminal answers a question
 *   clipboard C CLIP TEXT  the same for the clipboard
 *   cancel C               the client goes away
 *   dump I                 prints the screen
 *
 * The answer has the calls to the functions here and to the events, and then
 * the state of the parser and a hash of its screen.
 */
/* The quotes would find this file. */
#include <input.c>

#include <locale.h>
#include <stdio.h>

#include "tmux-image.h"

#define FNV_PRIME 1099511628211ULL

static struct window		*w;
static struct window_pane	*panes[2];
static struct input_ctx		*plain;
static struct screen		 plain_screen, mode_screens[2];
static struct window_mode	 mode;
static struct window_mode_entry	 entries[2];
static struct bufferevent	 terminals[2];
static struct client		 list[2];
static struct session		 session;
static uint64_t			 now = 1785600000000ULL, hash;
static int			 print;

struct timer {
	struct event	*ev;
	void		(*cb)(int, short, void *);
	void		*arg;
	int		 pending;
	uint64_t	 at, number;
};
static struct timer		*timers;
static u_int			 ntimers;
static uint64_t			 next_number;

time_t
time(time_t *t)
{
	if (t != NULL)
		*t = now / 1000;
	return (now / 1000);
}

uint64_t
get_timer(void)
{
	return (now);
}

static struct timer *
find_timer(const struct event *ev)
{
	u_int	i;

	for (i = 0; i < ntimers; i++) {
		if (timers[i].ev == ev)
			return (&timers[i]);
	}
	return (NULL);
}

int
event_initialized(const struct event *ev)
{
	return (find_timer(ev) != NULL);
}

void
event_set(struct event *ev, int fd, short events,
    void (*cb)(int, short, void *), void *arg)
{
	struct timer	*t = find_timer(ev);

	if (t == NULL) {
		timers = xreallocarray(timers, ntimers + 1, sizeof *timers);
		t = &timers[ntimers++];
	}
	memset(t, 0, sizeof *t);
	t->ev = ev;
	t->cb = cb;
	t->arg = arg;
}

int
event_pending(const struct event *ev, short events, struct timeval *tv)
{
	struct timer	*t = find_timer(ev);

	return (t != NULL && t->pending);
}

int
event_add(struct event *ev, const struct timeval *tv)
{
	struct timer	*t = find_timer(ev);

	if (t == NULL || tv == NULL)
		return (0);
	t->pending = 1;
	t->at = now + tv->tv_sec * 1000 + tv->tv_usec / 1000;
	t->number = next_number++;
	return (0);
}

int
event_del(struct event *ev)
{
	struct timer	*t = find_timer(ev);

	if (t != NULL)
		t->pending = 0;
	return (0);
}

int
event_base_once(struct event_base *base, int fd, short events,
    void (*cb)(int, short, void *), void *arg, const struct timeval *tv)
{
	return (0);
}

static void
wait_for(uint64_t ms)
{
	struct timer	*t;
	uint64_t	 end = now + ms;
	u_int		 i;

	for (;;) {
		t = NULL;
		for (i = 0; i < ntimers; i++) {
			if (!timers[i].pending || timers[i].at > end)
				continue;
			if (t == NULL || timers[i].at < t->at ||
			    (timers[i].at == t->at &&
			    timers[i].number < t->number))
				t = &timers[i];
		}
		if (t == NULL)
			break;
		now = t->at;
		t->pending = 0;
		t->cb(-1, EV_TIMEOUT, t->arg);
	}
	now = end;
}

static void
hex(const void *data, size_t len)
{
	const u_char	*s = data;

	if (len == 0)
		printf("-");
	while (len-- > 0)
		printf("%02x", *s++);
}

static void
hex_string(const char *s)
{
	hex(s, s == NULL ? 0 : strlen(s));
}

static int
digit(char c)
{
	return (c <= '9' ? c - '0' : c - 'a' + 10);
}

static size_t
unhex(char *s)
{
	size_t	n = 0;

	if (strcmp(s, "-") != 0) {
		for (; s[n * 2] != '\0'; n++)
			s[n] = digit(s[n * 2]) << 4 | digit(s[n * 2 + 1]);
	}
	s[n] = '\0';
	return (n);
}

int
bufferevent_write(struct bufferevent *bev, const void *data, size_t size)
{
	printf("reply:%d:", (int)(bev - terminals));
	hex(data, size);
	printf(" ");
	return (0);
}

/* The terminals. */
void
tty_puts(struct tty *tty, const char *s)
{
	printf("ask:%d:", tty == &list[1].tty);
	hex_string(s);
	printf(" ");
}

void
tty_putcode_ss(struct tty *tty, enum tty_code_code code, const char *a,
    const char *b)
{
	printf("ask:%d:%s:%s:%s ", tty == &list[1].tty,
	    code == TTYC_MS ? "Ms" : "?", a, b);
}

int
session_has(struct session *s, struct window *win)
{
	return (1);
}

void
tty_write(void (*cmd)(struct tty *, const struct tty_ctx *),
    struct tty_ctx *c)
{
	const char	*name = "?";

	if (c->set_client_cb == NULL)
		return;
#define IS(f, s) else if (cmd == f) name = s;
	if (0)
		;
	IS(tty_cmd_syncstart, "0")
	IS(tty_cmd_cell, "1")
	IS(tty_cmd_cells, "2")
	IS(tty_cmd_redrawline, "3")
	IS(tty_cmd_insertcharacter, "4")
	IS(tty_cmd_deletecharacter, "5")
	IS(tty_cmd_clearcharacter, "6")
	IS(tty_cmd_insertline, "7")
	IS(tty_cmd_deleteline, "8")
	IS(tty_cmd_reverseindex, "9")
	IS(tty_cmd_scrollup, "10")
	IS(tty_cmd_scrolldown, "11")
	IS(tty_cmd_clearendofscreen, "12")
	IS(tty_cmd_clearstartofscreen, "13")
	IS(tty_cmd_clearscreen, "14")
	IS(tty_cmd_alignmenttest, "15")
	IS(tty_cmd_setselection, "16")
	IS(tty_cmd_rawstring, "17")
	printf("draw:%s:%u:%u", name, c->ocx, c->ocy);
	if (cmd == tty_cmd_cells || cmd == tty_cmd_rawstring) {
		printf(":%d:", !!(c->flags & TTY_CTX_INVISIBLE_PANES));
		hex(c->data.data, c->data.size);
	}
	if (cmd == tty_cmd_setselection) {
		printf(":%s:", c->sel.clip);
		hex(c->sel.data, c->sel.size);
	}
	printf(" ");
}

/* The window. */
int
window_pane_floating_overlaps(struct window_pane *a, struct window_pane *b)
{
	return (0);
}

struct visible_ranges *
window_visible_ranges(struct window_pane *p, int px, int py, u_int width,
    struct visible_ranges *unused)
{
	static struct visible_range	 range;
	static struct visible_ranges	 r = { &range, 1, 1 };

	range.px = px;
	range.nx = width;
	return (&r);
}

void
redraw_damage_window(struct window *win, u_int x, u_int y, u_int sx, u_int sy)
{
	printf("damage:%u:%u:%u:%u ", x, y, sx, sy);
}

int window_pane_scrollbar_overlay_visible(struct window_pane *p)
{
	return (0);
}

int
layout_fix_panes(struct window *win, struct window_pane *p)
{
	printf("alternate ");
	return (0);
}

void window_pane_scrollbar_redraw(struct window_pane *p) { }
void server_client_program_status_changed(struct window_pane *p) { }
void server_redraw_window_borders(struct window *win) { }

void
server_status_window(struct window *win)
{
	printf("info ");
}

void
alerts_queue(struct window *win, int flags)
{
	if (flags & WINDOW_BELL)
		printf("alert ");
}

/* The images. */
struct sixel_image *
sixel_parse(const char *buf, size_t len, u_int p2, u_int xpixel, u_int ypixel)
{
	printf("sixel:%u:", p2);
	hex(buf, len);
	return ((struct sixel_image *)1);
}

void
sixel_write(struct screen_write_ctx *ctx, struct sixel_image *si, u_int bg)
{
	printf(":%d ", (int)bg);
}

void
kitty_parse_input(struct input_ctx *ictx, struct window_pane *wp,
    struct screen_write_ctx *ctx, u_int bg, void **state, const u_char *buf,
    size_t len)
{
	printf("kitty:");
	hex(buf, len);
	printf(":%d ", (int)bg);
	if (len % 2 != 0)
		input_reply(ictx, "kitty%zu", len);
}

void kitty_free_state(void *state) { }

static void
event(const char *name, struct event_payload *ep, void *data)
{
	const char	*s;
	int		 n;
	time_t		 t;
	u_int		 u;

	printf("%s", name);
	if ((s = event_payload_get_string(ep, "new_title")) != NULL) {
		printf(":");
		hex_string(s);
	}
	if ((s = event_payload_get_string(ep, "command_line")) != NULL) {
		printf(":line=");
		hex_string(s);
	}
	if (event_payload_get_int(ep, "command_status", &n) == 0)
		printf(":status=%d", n);
	if (event_payload_get_uint(ep, "command_duration", &u) == 0)
		printf(":duration=%u", u);
	printf(" ");
}

static void
make(u_int sx, u_int sy, u_int history)
{
	struct client	*c;
	int		 i;

	if (plain != NULL) {
		for (i = 0; i < 2; i++)
			input_free(panes[i]->ictx);
		input_free(plain);
	}
	ntimers = 0;

	w = window_create(sx, sy, 7, 13);
	w->name = xstrdup("window");
	window_add_ref(w, __func__);
	for (i = 0; i < 2; i++) {
		panes[i] = window_add_pane(w, NULL, history, 0);
		if (i == 0)
			w->active = panes[0];
		panes[i]->event = &terminals[i];
		panes[i]->ictx = input_init(panes[i], &panes[i]->palette);
		screen_set_title(&panes[i]->base, "title", 0);
		screen_init(&mode_screens[i], sx, sy, 0);
	}
	plain = input_init(NULL, NULL);
	screen_init(&plain_screen, sx, sy, history);

	TAILQ_INIT(&clients);
	for (i = 0; i < 2; i++) {
		c = &list[i];
		memset(c, 0, sizeof *c);
		TAILQ_INIT(&c->input_requests);
		c->flags = CLIENT_DEAD;
		c->session = &session;
		c->tty.flags = TTY_STARTED;
		c->tty.fg = c->tty.bg = -1;
		TAILQ_INSERT_TAIL(&clients, c, entry);
	}
}

static void
emit(u_int v)
{
	hash = (hash ^ v) * FNV_PRIME;
	if (print)
		printf("%x ", v);
}

static void
walk(struct grid *gd)
{
	struct grid_line	*gl;
	struct grid_cell	 gc;
	u_int			 x, y, i;

	emit(gd->sx);
	emit(gd->sy);
	emit(gd->hscrolled);
	emit(gd->hsize);
	emit(gd->flags & GRID_HISTORY);
	for (y = 0; y < gd->hsize + gd->sy; y++) {
		gl = &gd->linedata[y];
		if (print)
			printf("/%u: ", y);
		emit(gl->cellused);
		emit(gl->cellsize);
		emit(gl->flags);
		emit(gl->osc133_data.prompt_col);
		emit(gl->osc133_data.cmd_col);
		emit(gl->osc133_data.out_start_col);
		emit(gl->osc133_data.out_end_col);
		emit(gl->osc133_data.exit_status);
		for (x = 0; x < gl->cellsize; x++) {
			grid_get_cell(gd, x, y, &gc);
			for (i = 0; i < gc.data.size; i++)
				emit(gc.data.data[i]);
			emit(gc.data.width);
			emit(gc.attr);
			emit(gc.flags);
			emit(gc.fg);
			emit(gc.bg);
			emit(gc.us);
			emit(gc.link);
		}
	}
}

static void
print_screen(struct screen *s)
{
	u_int	i;

	printf("%u:%u:%x:%u:%u:%d:%d:%d:%d:", s->cx, s->cy, s->mode, s->rupper,
	    s->rlower, s->cstyle, s->ccolour, s->progress_bar.state,
	    s->progress_bar.progress);
	hex_string(s->title);
	printf(":");
	hex_string(s->path);
	printf(":");
	for (i = 0; i < screen_size_x(s); i++)
		printf("%d", !!bit_test(s->tabs, i));
	hash = 14695981039346656037ULL;
	walk(s->grid);
	emit(s->saved_cx);
	emit(s->saved_cy);
	if (SCREEN_IS_ALTERNATE(s))
		walk(s->saved_grid);
	printf(" %llx ", (unsigned long long)hash);
}

static void
print_pane(int i)
{
	struct window_pane	*wp = panes[i];
	struct options_entry	*o;
	struct paste_buffer	*pb;
	const char		*data;
	size_t			 len;
	int			 n;

	printf("%d:", !!(wp->flags & PANE_THEMECHANGED));
	hex_string(wp->program_state);
	printf(":");
	hex_string(wp->program_kind);
	printf(":");
	hex_string(wp->program_name);
	printf(":");
	hex_string(wp->program_message);
	printf(" ");
	hex_string(w->name);
	o = options_get_only(w->options, "automatic-rename");
	printf(":%d:", o == NULL ? -1 :
	    (int)options_get_number(w->options, "automatic-rename"));
	if ((pb = paste_get_top(NULL)) != NULL) {
		data = paste_buffer_data(pb, &len);
		hex(data, len);
	}

	hash = 14695981039346656037ULL;
	emit(wp->palette.fg);
	emit(wp->palette.bg);
	for (n = 0; n < 256; n++)
		emit(colour_palette_get(&wp->palette, n | COLOUR_FLAG_256));
	printf(" %llx", (unsigned long long)hash);
}

static int
number(void)
{
	return (atoi(strtok(NULL, " \n")));
}

int
main(void)
{
	static char				 line[4000000];
	static const char			*names[] = { "pane-bell",
	    "pane-title-changed", "pane-shell-prompt", "pane-command-started",
	    "pane-command-finished", "pane-set-clipboard",
	    "paste-buffer-changed" };
	const struct options_table_entry	*oe;
	struct input_request_palette_data	 pd;
	struct input_request_clipboard_data	 cd;
	struct input_ctx			*ictx;
	struct window_pane			*wp;
	struct screen				*s;
	struct client				*c;
	char					*op, *text;
	const char				*pending;
	size_t					 len;
	int					 i, n, m;

	if (setlocale(LC_CTYPE, "en_US.UTF-8") == NULL &&
	    setlocale(LC_CTYPE, "C.UTF-8") == NULL)
		return (1);
	global_environ = environ_create();
	global_options = options_create(NULL);
	global_s_options = options_create(NULL);
	global_w_options = options_create(NULL);
	for (oe = options_table; oe->name != NULL; oe++) {
		if (oe->scope & OPTIONS_TABLE_SERVER)
			options_default(global_options, oe);
		if (oe->scope & OPTIONS_TABLE_SESSION)
			options_default(global_s_options, oe);
		if (oe->scope & OPTIONS_TABLE_WINDOW)
			options_default(global_w_options, oe);
	}
	utf8_update_width_cache();
	RB_INIT(&windows);
	RB_INIT(&all_window_panes);
	RB_INIT(&sessions);
	for (i = 0; i < (int)nitems(names); i++)
		events_add_sink(names[i], event, NULL);

#define OP(name) (strcmp(op, name) == 0)
	while (fgets(line, sizeof line, stdin) != NULL) {
		op = strtok(line, " \n");
		i = 0;
		if (w != NULL) {
			panes[0]->flags &= ~(PANE_REDRAW|PANE_DROP);
			panes[1]->flags &= ~(PANE_REDRAW|PANE_DROP);
		}
		if (OP("new")) {
			n = number();
			m = number();
			make(n, m, number());
		} else if (OP("parse")) {
			i = number();
			text = strtok(NULL, " \n");
			len = unhex(text);
			if (i < 2)
				input_parse_buffer(panes[i], text, len);
			else {
				input_parse_screen(plain, &plain_screen, NULL,
				    NULL, text, len);
			}
		} else if (OP("reset")) {
			i = number();
			n = number();
			input_reset(i < 2 ? panes[i]->ictx : plain, n);
		} else if (OP("free")) {
			i = number();
			if (i < 2) {
				input_free(panes[i]->ictx);
				panes[i]->ictx = input_init(panes[i],
				    &panes[i]->palette);
			} else {
				input_free(plain);
				plain = input_init(NULL, NULL);
			}
		} else if (OP("wait"))
			wait_for(number());
		else if (OP("server") || OP("window")) {
			text = strtok(NULL, " \n");
			n = number();
			options_set_number(OP("server") ? global_options :
			    global_w_options, text, n);
			if (strcmp(text, "input-buffer-size") == 0)
				input_set_buffer_size(n);
		} else if (OP("mode")) {
			i = number();
			wp = panes[i];
			TAILQ_INIT(&wp->modes);
			wp->screen = &wp->base;
			if (number()) {
				entries[i].wp = wp;
				entries[i].mode = &mode;
				entries[i].screen = &mode_screens[i];
				TAILQ_INSERT_HEAD(&wp->modes, &entries[i],
				    entry);
				wp->screen = &mode_screens[i];
			}
		} else if (OP("terminal")) {
			i = number();
			panes[i]->event = number() ? &terminals[i] : NULL;
		} else if (OP("client")) {
			c = &list[number()];
			c->flags = number() ? 0 : CLIENT_DEAD;
			c->activity_time.tv_sec = number();
		} else if (OP("colours")) {
			c = &list[number()];
			c->tty.fg = number();
			c->tty.bg = number();
			c->theme = number();
			panes[0]->flags |= PANE_THEMECHANGED;
		} else if (OP("palette")) {
			c = &list[number()];
			pd.idx = number();
			pd.c = number();
			input_request_reply(c, INPUT_REQUEST_PALETTE, &pd);
		} else if (OP("clipboard")) {
			c = &list[number()];
			cd.clip = number();
			cd.buf = strtok(NULL, " \n");
			cd.len = unhex(cd.buf);
			input_request_reply(c, INPUT_REQUEST_CLIPBOARD, &cd);
		} else if (OP("cancel"))
			input_cancel_requests(&list[number()]);
		else if (OP("dump")) {
			i = number();
			print = 1;
		} else {
			fprintf(stderr, "unknown operation %s\n", op);
			return (1);
		}

		ictx = (i < 2 ? panes[i]->ictx : plain);
		s = (i < 2 ? &panes[i]->base : &plain_screen);
		printf("| ");
		print_screen(s);
		pending = input_pending(ictx, &len);
		if (len > 100) {
			printf("%zu:", len);
			pending += len - 100;
			len = 100;
		}
		hex(pending, len);
		printf(" ");
		if (i < 2)
			print_pane(i);
		printf("\n");
		print = 0;
	}
	return (0);
}
