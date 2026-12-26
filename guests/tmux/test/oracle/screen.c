/*
 * Runs operations on screens of C tmux, one for each line of the input. The
 * tests of internal/screen compare their answers with these (D108). It links
 * with the objects of the reference, and has functions of its own for what the
 * window, the terminals and the timers do.
 *
 * There are three screens: 0 is the base screen of a pane, 1 the screen of a
 * mode in the pane, and 2 a screen without a pane. The answer has the calls to
 * the functions here and a hash of the screen. The operation "dump" prints the
 * numbers that go into the hash.
 *
 * An argument is a number, a text after "=" in hexadecimal, or a cell after
 * "c": DATA:WIDTH:ATTR:FLAGS:FG:BG:US:LINK.
 */
#include <sys/types.h>

#include <locale.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "compat.h"
#include "tmux.h"

#define FNV_PRIME 1099511628211ULL

/* These are private to screen-write.c. */
struct screen_write_citem {
	u_int				x;
	int				wrapped;

	enum { TEXT, CLEAR, REDRAW }	type;
	u_int				used;
	u_int				bg;

	struct grid_cell		gc;

	TAILQ_ENTRY(screen_write_citem) entry;
};
TAILQ_HEAD(screen_write_citems, screen_write_citem);
struct screen_write_cline {
	char				*data;
	struct screen_write_citems	 items;
};

static struct window		 w;
static struct window_pane	 wp, other;
static struct screen		 mode_screen, plain_screen;
static struct screen		*screens[3] = { &wp.base, &mode_screen,
				    &plain_screen };
static int			 selected[3];
static struct grid_cell		 defaults;
static struct screen_write_ctx	 ctx;
static struct grid_cell		 saved;
static uint64_t			 hash;
static int			 print, moved, overlay, noscroll, trip, dim;
static u_int			 rx, ry, rw, rh;	/* what covers the pane */

struct timer {
	struct event	*ev;
	void		(*cb)(int, short, void *);
	void		*arg;
	int		 pending;
};
static struct timer		 timers[8];
static u_int			 ntimers;

static int
is_selected(struct screen *s)
{
	int	i;

	for (i = 0; i < 3; i++) {
		if (screens[i] == s)
			return (selected[i]);
	}
	return (0);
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

	if (t == NULL)
		t = &timers[ntimers++];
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

	t->pending = 1;
	if (ev == &w.offset_timer)
		printf("moved ");
	else {
		printf("start:%d:%ld ", ev == &wp.sync_timer,
		    tv->tv_sec * 1000 + tv->tv_usec / 1000);
	}
	return (0);
}

int
event_del(struct event *ev)
{
	struct timer	*t = find_timer(ev);

	if (t != NULL && t->pending) {
		t->pending = 0;
		printf("stop:%d ", ev == &wp.sync_timer);
	}
	return (0);
}

/* The menu is what covers the pane. */
u_int menu_x(struct menu_data *md) { return (rx); }
u_int menu_y(struct menu_data *md) { return (ry); }
u_int menu_width(struct menu_data *md) { return (rw); }
u_int menu_height(struct menu_data *md) { return (rh); }

int
window_pane_floating_overlaps(struct window_pane *a, struct window_pane *b)
{
	return (0);
}

static void
add_range(struct visible_ranges *r, int from, int to)
{
	if (from < to) {
		r->ranges[r->used].px = from;
		r->ranges[r->used++].nx = to - from;
	}
}

struct visible_ranges *
window_visible_ranges(struct window_pane *p, int px, int py, u_int width,
    struct visible_ranges *unused)
{
	static struct visible_range	 ranges[2];
	static struct visible_ranges	 r = { ranges, 0, 2 };
	int				 end = px + (int)width;

	r.used = 0;
	if (p == NULL) {
		add_range(&r, px, end);
		return (&r);
	}
	if (px < 0)
		px = 0;
	if (end > (int)w.sx)
		end = w.sx;
	if (py < 0 || py >= (int)w.sy)
		return (&r);
	if (w.menu != NULL && py >= (int)ry && py < (int)(ry + rh)) {
		add_range(&r, px, end < (int)rx ? end : (int)rx);
		add_range(&r, px > (int)(rx + rw) ? px : (int)(rx + rw), end);
	} else
		add_range(&r, px, end);
	return (&r);
}

void
redraw_damage_window(struct window *win, u_int x, u_int y, u_int sx, u_int sy)
{
	printf("damage:%u:%u:%u:%u ", x, y, sx, sy);
}

int
window_pane_scrollbar_overlay_visible(struct window_pane *p)
{
	return (overlay);
}

void
window_pane_scrollbar_redraw(struct window_pane *p)
{
	printf("scrollbar ");
}

int
layout_fix_panes(struct window *win, struct window_pane *p)
{
	printf("alternate ");
	return (0);
}

void server_redraw_window_borders(struct window *win) { }
void window_pane_clear_resizes(struct window_pane *p,
    struct window_pane_resize *r) { }
void window_pane_send_resize(struct window_pane *p, u_int sx, u_int sy) { }
void tty_update_window_offset(struct window *win) { }

void
tty_default_colours(struct grid_cell *gc, struct window_pane *p, u_int *d)
{
	*gc = defaults;
	*d = dim;
}

void
format_draw(struct screen_write_ctx *c, const struct grid_cell *base,
    u_int available, const char *s, struct style_ranges *srs, int flags)
{
	if ((int)available > 0)
		screen_write_nputs(c, available, base, "%s", s);
}

static void
print_cell(const struct grid_cell *gc)
{
	u_int	i;

	for (i = 0; i < gc->data.size; i++)
		printf("%02x", gc->data.data[i]);
	printf(":%d:%d:%d:%d:%d:%d:%u", gc->data.width, gc->attr, gc->flags,
	    gc->fg, gc->bg, gc->us, gc->link);
}

static void
print_text(const char *s, size_t n)
{
	printf(":=");
	while (n-- > 0)
		printf("%02x", (u_char)*s++);
}

void
tty_write(void (*cmd)(struct tty *, const struct tty_ctx *),
    struct tty_ctx *c)
{
	struct grid_cell	 gc;
	const char		*name = "?";
	int			 n = 0, bg = 0, scroll = 0;

	if (c->set_client_cb == NULL)
		return;
	if (cmd == tty_cmd_syncstart) {
		printf("sync:%d ", !!(c->flags & TTY_CTX_SYNC));
		return;
	}
#define IS(f, s, a, b, d) \
	else if (cmd == f) { name = s; n = a; bg = b; scroll = d; }
	if (0)
		;
	IS(tty_cmd_cell, "cell", 0, 0, 0)
	IS(tty_cmd_cells, "cells", 0, 0, 0)
	IS(tty_cmd_redrawline, "redrawline", 1, 0, 0)
	IS(tty_cmd_insertcharacter, "insertcharacter", 1, 1, 0)
	IS(tty_cmd_deletecharacter, "deletecharacter", 1, 1, 0)
	IS(tty_cmd_clearcharacter, "clearcharacter", 1, 1, 0)
	IS(tty_cmd_insertline, "insertline", 1, 1, 1)
	IS(tty_cmd_deleteline, "deleteline", 1, 1, 1)
	IS(tty_cmd_reverseindex, "reverseindex", 0, 1, 1)
	IS(tty_cmd_scrollup, "scrollup", 1, 1, 1)
	IS(tty_cmd_scrolldown, "scrolldown", 1, 1, 1)
	IS(tty_cmd_clearendofscreen, "clearendofscreen", 0, 1, 0)
	IS(tty_cmd_clearstartofscreen, "clearstartofscreen", 0, 1, 0)
	IS(tty_cmd_clearscreen, "clearscreen", 0, 1, 0)
	IS(tty_cmd_alignmenttest, "alignmenttest", 0, 0, 0)
	IS(tty_cmd_setselection, "setselection", 0, 0, 0)
	IS(tty_cmd_rawstring, "rawstring", 0, 0, 0)

	printf("%s:%d%d%d%d:%u:%u:%u:%u:%u:%u:%d:%d:%d", name,
	    !!(c->flags & TTY_CTX_WRAPPED),
	    !!(c->flags & TTY_CTX_CELL_INVALIDATE),
	    !!(c->flags & TTY_CTX_PANE_OBSCURED),
	    !!(c->flags & TTY_CTX_INVISIBLE_PANES), c->ocx, c->ocy,
	    c->orupper, c->orlower, c->sx, c->sy, c->defaults.fg,
	    c->defaults.bg, c->style_ctx.dim);
	if (n)
		printf(":n%u", c->n);
	if (bg)
		printf(":b%d", (int)c->bg);
	if (cmd == tty_cmd_cell || cmd == tty_cmd_cells) {
		gc = *c->cell;
		if (cmd == tty_cmd_cell && c->ocx < c->sx && c->ocy < c->sy &&
		    !is_selected(c->s)) {
			/*
			 * C tmux draws a cell that was not set when the grid
			 * has a selected cell and the selection is gone.
			 */
			grid_view_get_cell(c->s->grid, c->ocx, c->ocy, &gc);
			if (~gc.flags & GRID_FLAG_SELECTED)
				gc = *c->cell;
		}
		printf(":");
		print_cell(&gc);
	}
	if (cmd == tty_cmd_cells || cmd == tty_cmd_rawstring)
		print_text(c->data.data, c->data.size);
	if (cmd == tty_cmd_setselection) {
		print_text(c->sel.clip, strlen(c->sel.clip));
		print_text(c->sel.data, c->sel.size);
	}
	printf(" ");
	if (scroll && noscroll) {
		c->redraw_cb(c, c->orupper, c->orlower - c->orupper + 1);
	}
	if (trip > 0 && --trip == 0)
		wp.flags |= PANE_REDRAW;
}

static void
emit(u_int v)
{
	hash = (hash ^ v) * FNV_PRIME;
	if (print)
		printf("%x ", v);
}

static void
emit_cell(const struct grid_cell *gc)
{
	u_int	i;

	emit(gc->data.width);
	for (i = 0; i < gc->data.size; i++)
		emit(gc->data.data[i]);
	emit(gc->attr);
	emit(gc->flags);
	emit(gc->fg);
	emit(gc->bg);
	emit(gc->us);
	emit(gc->link);
}

static void
emit_grid(struct grid *gd)
{
	struct grid_line	*gl;
	struct grid_cell	 gc;
	u_int			 x, y;

	emit(gd->sx);
	emit(gd->sy);
	emit(gd->hsize);
	emit(gd->hscrolled);
	emit(gd->hlimit);
	emit(gd->flags & GRID_HISTORY);
	emit(gd->scroll_added);
	emit(gd->scroll_collected);
	emit(gd->scroll_generation);
	emit(gd->resize_generation);
	for (y = 0; y < gd->hsize + gd->sy; y++) {
		if (print)
			printf("/%u: ", y);
		gl = &gd->linedata[y];
		emit(gl->cellused);
		emit(gl->cellsize);
		emit(gl->extdalloc);
		emit(gl->flags);
		emit(gl->osc133_data.prompt_col);
		for (x = 0; x < gl->cellsize; x++) {
			emit(gl->celldata[x].flags & GRID_FLAG_EXTENDED);
			grid_get_cell(gd, x, y, &gc);
			emit_cell(&gc);
		}
	}
}

static void
walk(int i)
{
	struct screen			*s = screens[i];
	struct screen_write_citem	*ci;
	const char			*cp;
	u_int				 x, y;

	hash = 14695981039346656037ULL;
	emit(s->cx);
	emit(s->cy);
	emit(s->rupper);
	emit(s->rlower);
	emit(s->mode);
	emit(s->default_mode);
	emit(s->cstyle);
	emit(s->default_cstyle);
	emit(s->default_ccolour);
	emit(s->saved_cx);
	emit(s->saved_cy);
	emit(s->ntitles);
	for (cp = s->title; *cp != '\0'; cp++)
		emit((u_char)*cp);
	emit(s->progress_bar.state);
	emit(s->progress_bar.progress);
	for (x = 0; x < screen_size_x(s); x++)
		emit(!!bit_test(s->tabs, x));
	emit(s->write_start);
	emit(s->write_end);
	emit(s->scroll_lines);
	if (s->scroll_lines != 0) {
		emit(s->scroll_type);
		emit(s->write_rupper);
		emit(s->write_rlower);
		emit(s->write_bg);
		if (s->scroll_type != SCREEN_SCROLL_UP)
			emit(s->scroll_y);
	}
	for (y = 0; s->write_list != NULL && y < screen_size_y(s); y++) {
		if (print)
			printf("/items %u: ", y);
		TAILQ_FOREACH(ci, &s->write_list[y]->items, entry) {
			emit(ci->type);
			emit(ci->x);
			emit(ci->used);
			emit(ci->wrapped);
			if (ci->type == CLEAR)
				emit(ci->bg);
			if (ci->type != TEXT)
				continue;
			emit(ci->gc.attr);
			emit(ci->gc.flags);
			emit(ci->gc.fg);
			emit(ci->gc.bg);
			emit(ci->gc.us);
			emit(ci->gc.link);
			for (x = ci->x; x < ci->x + ci->used; x++)
				emit((u_char)s->write_list[y]->data[x]);
		}
	}
	if (print)
		printf("/grid ");
	emit_grid(s->grid);
	if (print)
		printf("/saved ");
	if (s->saved_grid != NULL)
		emit_grid(s->saved_grid);
}

static size_t
unhex(const char *s, char *b)
{
	size_t		 n = 0;
	unsigned int	 c;

	for (; sscanf(s, "%2x", &c) == 1; s += 2)
		b[n++] = c;
	b[n] = '\0';
	return (n);
}

static void
read_cell(char *s, struct grid_cell *gc)
{
	char	 b[256], *next = strchr(s, ':');
	int	 v[7], i;
	size_t	 n;

	*next++ = '\0';
	n = unhex(s, b);
	for (i = 0; i < 7; i++)
		v[i] = strtol(next, &next, 10), next++;
	memset(gc, 0, sizeof *gc);
	memcpy(gc->data.data, b, n);
	gc->data.have = gc->data.size = n;
	gc->data.width = v[0];
	gc->attr = v[1];
	gc->flags = v[2];
	gc->fg = v[3];
	gc->bg = v[4];
	gc->us = v[5];
	gc->link = v[6];
	if (gc->flags & GRID_FLAG_TAB)
		grid_set_tab(gc, v[0]);
}

static void
create(u_int sx, u_int sy, u_int limit)
{
	int	i;

	for (i = 0; i < 3; i++) {
		if (screens[i]->grid != NULL)
			screen_free(screens[i]);
		selected[i] = 0;
		screen_init(screens[i], sx, sy, i == 1 ? 0 : limit);
	}
	for (i = 0; i < (int)ntimers; i++)
		timers[i].pending = 0;
	wp.flags = 0;
	wp.screen = &wp.base;
	wp.sx = sx;
	wp.sy = sy;
	wp.prompt = NULL;
	w.active = &wp;
	w.menu = NULL;
	defaults = grid_default_cell;
	dim = trip = overlay = noscroll = 0;
}

int
main(void)
{
	static char				 line[300000], text[100000];
	const struct options_table_entry	*oe;
	struct grid_cell			 gc[3];
	struct screen				*s;
	struct timer				*t;
	struct menu				 menu;
	struct menu_item			 items[3];
	char					*op, *a;
	int					 v[16], n, ncells, cur = 0, i;
	size_t					 len;

	if (setlocale(LC_CTYPE, "en_US.UTF-8") == NULL &&
	    setlocale(LC_CTYPE, "C.UTF-8") == NULL)
		return (1);
	global_options = options_create(NULL);
	global_w_options = options_create(NULL);
	for (oe = options_table; oe->name != NULL; oe++) {
		if (oe->scope & OPTIONS_TABLE_SERVER)
			options_default(global_options, oe);
		if (oe->scope & OPTIONS_TABLE_WINDOW)
			options_default(global_w_options, oe);
	}
	utf8_update_width_cache();
	start_time.tv_sec = 1000000000;

	TAILQ_INIT(&w.panes);
	TAILQ_INIT(&w.z_index);
	TAILQ_INIT(&wp.resize_queue);
	TAILQ_INIT(&wp.modes);
	TAILQ_INSERT_TAIL(&w.panes, &wp, entry);
	TAILQ_INSERT_TAIL(&w.z_index, &wp, zentry);
	wp.window = &w;
	wp.options = options_create(global_w_options);
	defaults = grid_default_cell;

#define OP(name) (strcmp(op, name) == 0)
	while (fgets(line, sizeof line, stdin) != NULL) {
		op = strtok(line, " \n");
		memset(v, 0, sizeof v);
		len = n = ncells = 0;
		while ((a = strtok(NULL, " \n")) != NULL) {
			if (*a == '=')
				len = unhex(a + 1, text);
			else if (*a == 'c')
				read_cell(a + 1, &gc[ncells++]);
			else
				v[n++] = atoi(a);
		}
		s = screens[cur];

		/* What does not need a writer. */
		if (OP("new")) {
			cur = 0;
			create(v[0], v[1], v[2]);
		} else if (OP("screen"))
			cur = v[0];
		else if (OP("window")) {
			w.sx = v[0];
			w.sy = v[1];
			wp.xoff = v[2];
			wp.yoff = v[3];
		} else if (OP("cover")) {
			rx = v[0];
			ry = v[1];
			rw = v[2];
			rh = v[3];
			w.menu = rw == 0 ? NULL : (void *)&rx;
		} else if (OP("state")) {
			w.active = v[0] ? &wp : &other;
			wp.prompt = v[1] ? (void *)&rx : NULL;
			overlay = v[2];
			noscroll = v[3];
			wp.flags &= ~(PANE_REDRAW|PANE_DROP);
			if (v[4])
				wp.flags |= PANE_REDRAW;
			trip = v[5];
			defaults.fg = v[6];
			defaults.bg = v[7];
			dim = v[8];
		} else if (OP("option")) {
			options_set_number(global_options, "extended-keys",
			    v[0] ? 2 : 1);
			options_set_number(global_options,
			    "variation-selector-always-wide", v[1]);
			options_set_number(wp.options, "scroll-on-clear", v[2]);
			options_set_number(wp.options, "alternate-screen",
			    v[3]);
			options_set_number(global_options, "ambiguous-width",
			    v[4] ? 2 : 1);
			options_set_number(global_options,
			    "unicode-cluster-width", v[5]);
			utf8_update_width_cache();
		} else if (OP("shown"))
			wp.screen = v[0] ? screens[1] : screens[0];
		else if (OP("expire")) {
			t = NULL;
			if (v[0] == 2)
				t = find_timer(&w.offset_timer);
			else
				t = find_timer(v[0] ? &wp.sync_timer :
				    &wp.write_timer);
			if (t != NULL && t->pending) {
				t->pending = 0;
				if (v[0] != 2)
					t->cb(-1, 0, t->arg);
			}
		} else if (OP("startsync"))
			screen_write_start_sync(&wp);
		else if (OP("stopsync"))
			screen_write_stop_sync(&wp);
		else if (OP("flushbatch"))
			screen_write_flush_batch(&wp);
		else if (OP("clearpending"))
			screen_write_clear_pending(&wp);
		else if (OP("resize")) {
			for (i = 0; i < 3; i++) {
				screen_resize_cursor(screens[i], v[0], v[1],
				    v[2], v[3], v[4]);
			}
			wp.sx = v[0];
			wp.sy = v[1];
		} else if (OP("select")) {
			selected[cur] = 1;
			screen_set_selection(s, v[0], v[1], v[2], v[3], v[4],
			    v[5] ? MODEKEY_EMACS : MODEKEY_VI, &gc[0]);
			screen_set_selection_offset(s, v[6], v[7]);
		} else if (OP("hide")) {
			selected[cur] = 0;
			screen_hide_selection(s);
		} else if (OP("unselect")) {
			selected[cur] = 0;
			screen_clear_selection(s);
		} else if (OP("reinit")) {
			selected[cur] = 0;
			screen_reinit(s);
		} else if (OP("title"))
			printf("%d ", screen_set_title(s, text,
			    v[0] ? CLEAN_UNTRUSTED : 0));
		else if (OP("push"))
			screen_push_title(s);
		else if (OP("pop"))
			screen_pop_title(s);
		else if (OP("tab"))
			v[1] ? bit_set(s->tabs, v[0]) : bit_clear(s->tabs, v[0]);
		else if (OP("cursorstyle")) {
			screen_set_cursor_style(v[0], &s->cstyle, &s->mode);
			options_set_number(global_w_options, "cursor-style",
			    v[1]);
			options_set_number(wp.options, "cursor-style", v[1]);
			options_set_number(wp.options,
			    "copy-mode-cursor-style", v[2]);
			if (v[3])
				screen_set_copy_cursor(s, wp.options);
			else
				screen_set_default_cursor(s, wp.options);
		} else if (OP("progress"))
			screen_set_progress_bar(s, v[0], v[1]);
		else if (OP("mark")) {
			struct grid_line *gl = grid_get_line(s->grid,
			    s->grid->hsize + s->cy);
			gl->flags |= GRID_LINE_START_PROMPT;
			gl->osc133_data.prompt_col = v[0];
		} else if (OP("mode"))
			printf("%s ", screen_mode_to_string(v[0]));
		else if (OP("print")) {
			const char *cp = screen_print(s, v[0]);
			print_text(cp, strlen(cp));
			printf(" ");
		} else if (OP("strlen"))
			printf("%zu ", screen_write_strlen("%s", text));
		else if (OP("dump")) {
			print = 1;
			walk(cur);
			print = 0;
			printf("\n");
			continue;
		}

		/* The writer. */
		else if (OP("start")) {
			if (cur == 2)
				screen_write_start(&ctx, s);
			else
				screen_write_start_pane(&ctx, &wp, s);
			if (v[0])
				ctx.flags |= SCREEN_WRITE_INPUT;
		} else if (OP("plain")) {
			screen_write_start(&ctx, s);
			if (v[0])
				ctx.flags |= SCREEN_WRITE_INPUT;
		} else if (OP("stop"))
			screen_write_stop(&ctx);
		else if (OP("add"))
			screen_write_collect_add(&ctx, &gc[0]);
		else if (OP("addtext"))
			printf("%zu ", screen_write_collect_multiple(&ctx,
			    &gc[0], text, len));
		else if (OP("end"))
			screen_write_collect_end(&ctx);
		else if (OP("flush"))
			screen_write_flush(&ctx);
		else if (OP("cell"))
			screen_write_cell(&ctx, &gc[0]);
		else if (OP("reset"))
			screen_write_reset(&ctx);
		else if (OP("puts"))
			screen_write_nputs(&ctx, v[0], &gc[0], "%s", text);
		else if (OP("text"))
			printf("%d ", screen_write_text(&ctx, v[0], v[1], v[2],
			    v[3], &gc[0], "%s", text));
		else if (OP("copy"))
			screen_write_fast_copy(&ctx, screens[v[0]], v[1], v[2],
			    v[3], v[4]);
		else if (OP("preview"))
			screen_write_preview(&ctx, screens[v[0]], v[1], v[2]);
		else if (OP("hline"))
			screen_write_hline(&ctx, v[0], v[1], v[2], v[3],
			    ncells ? &gc[0] : NULL);
		else if (OP("vline"))
			screen_write_vline(&ctx, v[0], v[1], v[2],
			    ncells ? &gc[0] : NULL);
		else if (OP("box"))
			screen_write_box(&ctx, v[0], v[1], v[2],
			    ncells ? &gc[0] : NULL, len ? text : NULL);
		else if (OP("menu")) {
			memset(&menu, 0, sizeof menu);
			memset(items, 0, sizeof items);
			items[0].name = "one";
			items[1].name = v[4] ? NULL : "-off";
			items[2].name = "th\303\251";
			menu.title = "title";
			menu.items = items;
			menu.count = 3;
			menu.width = v[2];
			menu.item_width = v[3];
			screen_write_menu(&ctx, &menu, v[0], v[1], &gc[0],
			    &gc[1], &gc[2]);
		} else if (OP("setmode"))
			screen_write_mode_set(&ctx, v[0]);
		else if (OP("clearmode"))
			screen_write_mode_clear(&ctx, v[0]);
		else if (OP("endsync"))
			screen_write_end_sync(&ctx);
		else if (OP("up"))
			screen_write_cursorup(&ctx, v[0]);
		else if (OP("down"))
			screen_write_cursordown(&ctx, v[0]);
		else if (OP("right"))
			screen_write_cursorright(&ctx, v[0]);
		else if (OP("left"))
			screen_write_cursorleft(&ctx, v[0]);
		else if (OP("backspace"))
			screen_write_backspace(&ctx);
		else if (OP("alignment"))
			screen_write_alignmenttest(&ctx);
		else if (OP("insertcharacter"))
			screen_write_insertcharacter(&ctx, v[0], v[1]);
		else if (OP("deletecharacter"))
			screen_write_deletecharacter(&ctx, v[0], v[1]);
		else if (OP("clearcharacter"))
			screen_write_clearcharacter(&ctx, v[0], v[1]);
		else if (OP("insertline"))
			screen_write_insertline(&ctx, v[0], v[1]);
		else if (OP("deleteline"))
			screen_write_deleteline(&ctx, v[0], v[1]);
		else if (OP("clearline"))
			screen_write_clearline(&ctx, v[0]);
		else if (OP("clearendofline"))
			screen_write_clearendofline(&ctx, v[0]);
		else if (OP("clearstartofline"))
			screen_write_clearstartofline(&ctx, v[0]);
		else if (OP("move"))
			screen_write_cursormove(&ctx, v[0], v[1], v[2]);
		else if (OP("reverseindex"))
			screen_write_reverseindex(&ctx, v[0]);
		else if (OP("region"))
			screen_write_scrollregion(&ctx, v[0], v[1]);
		else if (OP("linefeed"))
			screen_write_linefeed(&ctx, v[0], v[1]);
		else if (OP("scrollup"))
			screen_write_scrollup(&ctx, v[0], v[1]);
		else if (OP("scrolldown"))
			screen_write_scrolldown(&ctx, v[0], v[1]);
		else if (OP("return"))
			screen_write_carriagereturn(&ctx);
		else if (OP("clearendofscreen"))
			screen_write_clearendofscreen(&ctx, v[0]);
		else if (OP("clearstartofscreen"))
			screen_write_clearstartofscreen(&ctx, v[0]);
		else if (OP("clearscreen"))
			screen_write_clearscreen(&ctx, v[0]);
		else if (OP("clearhistory"))
			screen_write_clearhistory(&ctx);
		else if (OP("fullredraw"))
			screen_write_fullredraw(&ctx);
		else if (OP("setselection"))
			screen_write_setselection(&ctx, "p", text, len);
		else if (OP("rawstring"))
			screen_write_rawstring(&ctx, text, len, v[0]);
		else if (OP("alternateon"))
			screen_write_alternateon(&ctx, &gc[0], v[0]);
		else if (OP("alternateoff")) {
			saved = grid_default_cell;
			screen_write_alternateoff(&ctx, &saved, v[0]);
			print_cell(&saved);
			printf(" ");
		} else {
			fprintf(stderr, "unknown operation %s\n", op);
			return (1);
		}
		if (screens[cur]->grid != NULL)
			walk(cur);
		printf("redraw:%d %llx\n", !!(wp.flags & PANE_REDRAW),
		    (unsigned long long)hash);
	}
	return (0);
}
