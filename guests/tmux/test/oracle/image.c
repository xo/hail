/*
 * image.c does what the lines of the input say with the images of C tmux, and
 * answers each line with one line: what happened, and then all of the state.
 * The tests of internal/image compare the answers with their own (D108). A text
 * is in hexadecimal, or "-" when it is empty.
 *
 * The files with the images are part of this one, so that it sees their static
 * variables. The rest links with the objects of the reference. The functions
 * here take the place of those that need a server (-z muldefs).
 *
 *   new SX SY LIMIT          forget everything and make a screen
 *   opt SIZE COUNT TOTAL     the three options
 *   win X Y                  the size of a cell in the window
 *   tty T CAPS COLOURS X Y   what the terminal T can do
 *   apc P TEXT               a sequence of Kitty for the parser P
 *   end P                    the parser P goes away
 *   dcs P2 TEXT              a SIXEL
 *   cur X Y, region U L      the cursor and the scroll region
 *   grid OP A B C D          an operation on the grid
 *   alt N                    the alternate screen on or off
 *   copy X Y SX SY           an area as copy mode takes it
 *   draw T X Y SX SY         a redraw of an area
 *   text T X Y               image_map_cell
 *   scroll T X Y SX SY N, size T, release T SEND
 *   parse TEXT, png LIMIT TEXT, raw LIMIT FORMAT W H Z TEXT, base64 LIMIT TEXT
 *                            only the reader
 */
#include <image.c>
#include <image-grid.c>
#include <image-kitty.c>
#include <image-sixel.c>

#include <locale.h>
#include <stdio.h>

static struct screen		 screen;
static struct screen_write_ctx	 ctx;
static struct window		 window;
static struct window_pane	 pane;
static struct client		 ttys[2];
static struct tty_term		 terms[2];
static u_int			 colours[2];
static int			 caps[2];
static void			*parsers[2];
static long long		 options[3];
static int			 margins;

static void
hex(const void *data, size_t n)
{
	const u_char	*s = data;

	if (n == 0)
		putchar('-');
	while (n-- > 0) {
		putchar("0123456789abcdef"[*s >> 4]);
		putchar("0123456789abcdef"[*s++ & 15]);
	}
}

static u_char *
unhex(const char *s, size_t *n)
{
	size_t	 i, size = strcmp(s, "-") == 0 ? 0 : strlen(s) / 2;
	u_char	*b = malloc(size + 1);
	u_int	 c;

	for (i = 0; i < size; i++) {
		sscanf(s + i * 2, "%2x", &c);
		b[i] = c;
	}
	b[size] = 0;
	*n = size;
	return (b);
}

static uint64_t
hash(uint64_t h, const u_char *p, size_t n)
{
	while (n-- > 0)
		h = (h ^ *p++) * 1099511628211ULL;
	return (h);
}

/* The replacements. */

long long
options_get_number(__unused struct options *oo, const char *name)
{
	if (strcmp(name, "image-size-limit") == 0)
		return (options[0]);
	if (strcmp(name, "image-total-count-limit") == 0)
		return (options[1]);
	if (strcmp(name, "image-total-size-limit") == 0)
		return (options[2]);
	return (0);
}

void
screen_write_flush(__unused struct screen_write_ctx *c)
{
}

void
screen_write_scrollup(struct screen_write_ctx *c, u_int n, u_int bg)
{
	while (n-- > 0)
		grid_view_scroll_region_up(c->s->grid, c->s->rupper, c->s->rlower, bg);
}

void
screen_write_cursormove(struct screen_write_ctx *c, int x, int y, __unused int origin)
{
	struct screen	*s = c->s;

	if (x != -1)
		s->cx = (u_int)x > screen_size_x(s) - 1 ? screen_size_x(s) - 1 : x;
	if (y != -1)
		s->cy = (u_int)y > screen_size_y(s) - 1 ? screen_size_y(s) - 1 : y;
}

void
redraw_damage_window(__unused struct window *w, u_int x, u_int y, u_int sx, u_int sy)
{
	printf("damage %u %u %u %u ", x, y, sx, sy);
}

void
server_redraw_client(struct client *c)
{
	if (c == &ttys[0])
		printf("clients ");
}

void
input_reply(__unused struct input_ctx *ictx, const char *fmt, ...)
{
	va_list	 ap;
	char	*s;
	int	 n;

	va_start(ap, fmt);
	n = vasprintf(&s, fmt, ap);
	va_end(ap);
	printf("reply ");
	hex(s, n);
	putchar(' ');
	free(s);
}

void
tty_puts(__unused struct tty *tty, const char *s)
{
	printf("P ");
	hex(s, strlen(s));
	putchar(' ');
}

void
tty_raw(struct tty *tty, const char *s)
{
	tty_puts(tty, s);
}

void
tty_putn(__unused struct tty *tty, const void *data, size_t len, __unused u_int width)
{
	printf(margins ? "S " : "N ");
	margins = 0;
	hex(data, len);
	putchar(' ');
}

void
tty_cursor(__unused struct tty *tty, u_int x, u_int y)
{
	printf("C %u %u ", x, y);
}

void
tty_region_off(__unused struct tty *tty)
{
}

void
tty_margin_off(__unused struct tty *tty)
{
	margins = 1;
}

void
tty_putcode_i(__unused struct tty *tty, __unused enum tty_code_code code, int n)
{
	printf("E %d ", n);
}

void
tty_repeat_space(__unused struct tty *tty, u_int n)
{
	printf("E %u ", n);
}

int
tty_term_has(struct tty_term *term, enum tty_code_code code)
{
	return (code == TTYC_ECH || (code == TTYC_NOBR && (caps[term - terms] & 16)));
}

int
tty_term_flag(struct tty_term *term, enum tty_code_code code)
{
	return (code == TTYC_ISCRL && (caps[term - terms] & 4));
}

int
tty_term_number(struct tty_term *term, __unused enum tty_code_code code)
{
	return (colours[term - terms]);
}

int
tty_acs_needed(struct tty *tty)
{
	return (caps[tty->term - terms] & 8);
}

/* The state. */

static uint64_t
bits(double d)
{
	uint64_t	 n;

	memcpy(&n, &d, sizeof n);
	return (n);
}

static void
dump_grid(const char *name, struct grid *gd)
{
	struct image_placement	*p;
	struct image_span	*s;
	u_int			 y, n;

	if (gd == NULL)
		return;
	printf("| %s %u %u %u ", name, gd->sx, gd->sy, gd->hsize);
	if (gd->images != NULL) {
		TAILQ_FOREACH(p, &gd->images->placements, entry) {
			n = 0;
			TAILQ_FOREACH(s, &p->spans, placement_entry)
				n = n * 31 + s->x + s->source_y * 7;
			printf("p%llu:%u:%u:%u:%u ", (unsigned long long)p->index, p->image->id, p->x, p->recover_from, n);
		}
	}
	for (y = 0; y < gd->hsize + gd->sy; y++) {
		if (gd->linedata[y].images == NULL)
			continue;
		printf("/%u ", y);
		TAILQ_FOREACH(s, &gd->linedata[y].images->spans, line_entry)
			printf("%u+%u=%llu@%u,%u ", s->x, s->sx, (unsigned long long)s->placement->index, s->source_x, s->source_y);
	}
}

static void
dump(void)
{
	struct image			*im;
	struct image_geom		*g;
	struct kitty_image_map		*map;
	struct kitty_placement_map	*pl;
	struct kitty_state		*ks;
	struct sixel_item		*item;
	uint64_t			 h;
	u_char				*p;
	u_int				 i, y;

	printf("| %u %zu %u,%u ", image_count, image_size, screen.cx, screen.cy);
	TAILQ_FOREACH(im, &all_images, all_entry) {
		g = &im->geom;
		h = 14695981039346656037ULL;
		p = image_get_pixels(im, NULL, NULL);
		for (y = 0; y < g->src_h; y++)
			h = hash(h, p + y * im->stride, g->src_w * 4);
		printf("i%u:%d:%u:%u:%u:%zu %u,%u,%u,%u,%u,%u,%u,%u,%llx,%llx,%u,%u %llx ",
		    im->id, im->type, im->references, im->order_id, im->parent == NULL ? 0 : im->parent->id, im->size,
		    g->src_x, g->src_y, g->src_w, g->src_h, g->canvas_width, g->canvas_height, g->canvas_xoff, g->canvas_yoff,
		    (unsigned long long)bits(g->scaled_width), (unsigned long long)bits(g->scaled_height), g->sx, g->sy,
		    (unsigned long long)h);
	}
	dump_grid("grid", screen.grid);
	dump_grid("saved", screen.saved_grid);
	for (i = 0; i < 2; i++) {
		if ((ks = parsers[i]) == NULL)
			continue;
		printf("| parser %zu %d ", ks->size, ks->more);
		TAILQ_FOREACH(map, &ks->images, entry) {
			printf("%u=%u ", map->kitty_id, map->image_id);
			TAILQ_FOREACH(pl, &map->placements, entry)
				printf(".%u=%u ", pl->kitty_id, pl->image_id);
		}
	}
	printf("| cache %zu ", sixel_cache_size);
	TAILQ_FOREACH(item, &sixel_cache, entry)
		printf("%u:%u:%u:%zu ", item->id, item->cw, item->ch, item->size);
}

static void
free_screen(void)
{
	if (screen.grid != NULL)
		grid_destroy(screen.grid);
	if (screen.saved_grid != NULL)
		grid_destroy(screen.saved_grid);
	screen.grid = screen.saved_grid = NULL;
}

static void
reset(void)
{
	int	i;

	for (i = 0; i < 2; i++) {
		kitty_free_state(parsers[i]);
		parsers[i] = NULL;
		image_tty_free(&ttys[i].tty, 0);
		ttys[i].tty.term = NULL;
	}
	free_screen();
	while (!TAILQ_EMPTY(&sixel_cache))
		sixel_remove_cache(TAILQ_FIRST(&sixel_cache));
	if (image_count != 0)
		printf("%u images are left ", image_count);
	image_next_id = 0;
	next_image_placement_index = 0;
	options[0] = 64 << 20;
	options[1] = 1000;
	options[2] = 1 << 30;
	window.xpixel = window.ypixel = 0;
}

static void
alternate(int on)
{
	struct screen	*s = &screen;
	u_int		 sx = screen_size_x(s), sy = screen_size_y(s);

	if (on && s->saved_grid == NULL) {
		s->saved_grid = grid_create(sx, sy, 0);
		grid_duplicate_lines(s->saved_grid, 0, s->grid, screen_hsize(s), sy);
		grid_view_clear(s->grid, 0, 0, sx, sy, 8);
	} else if (!on && s->saved_grid != NULL) {
		grid_duplicate_lines(s->grid, screen_hsize(s), s->saved_grid, 0, sy);
		grid_destroy(s->saved_grid);
		s->saved_grid = NULL;
	}
}

static void
grid_op(const char *op, u_int a, u_int b, u_int c, u_int d)
{
	struct grid	*gd = screen.grid;

	if (strcmp(op, "clear") == 0)
		grid_view_clear(gd, a, b, c, d, 8);
	else if (strcmp(op, "clearhistory") == 0)
		grid_clear_history(gd);
	else if (strcmp(op, "viewhistory") == 0)
		grid_view_clear_history(gd, 8);
	else if (strcmp(op, "collect") == 0)
		grid_collect_history(gd, a);
	else if (strcmp(op, "up") == 0)
		grid_view_scroll_region_up(gd, a, b, 8);
	else if (strcmp(op, "down") == 0)
		grid_view_scroll_region_down(gd, a, b, 8);
	else if (strcmp(op, "insl") == 0)
		grid_view_insert_lines(gd, a, b, 8);
	else if (strcmp(op, "dell") == 0)
		grid_view_delete_lines(gd, a, b, 8);
	else if (strcmp(op, "inslr") == 0)
		grid_view_insert_lines_region(gd, a, b, c, 8);
	else if (strcmp(op, "dellr") == 0)
		grid_view_delete_lines_region(gd, a, b, c, 8);
	else if (strcmp(op, "insc") == 0)
		grid_view_insert_cells(gd, a, b, c, 8);
	else if (strcmp(op, "delc") == 0)
		grid_view_delete_cells(gd, a, b, c, 8);
	else if (strcmp(op, "width") == 0) {
		gd->sx = a;
		image_grid_resize_width(gd, a);
	} else if (strcmp(op, "reflow") == 0) {
		gd->sx = a;
		grid_reflow(gd, a);
	} else
		printf("no operation %s ", op);
}

static void
put_cell(const struct grid_cell *gc)
{
	hex(gc->data.data, gc->data.size);
	printf(":%d:%d:%x:%x ", gc->attr, gc->flags, gc->fg, gc->bg);
}

static int
map(struct tty *tty, u_int x, u_int y)
{
	struct grid_cell	 gc = grid_default_cell, out;
	const struct grid_cell	*r;
	int			 empty = 2;

	gc.attr = GRID_ATTR_BRIGHT;
	gc.flags = GRID_FLAG_SELECTED;
	r = image_map_cell(tty, screen.grid, x, y, &gc, &out, &empty);
	printf("%d ", empty);
	put_cell(r);
	return (empty);
}

static void
draw(struct tty *tty, u_int x, u_int y, u_int sx, u_int sy)
{
	u_int	i;

	printf("start ");
	image_redraw_start(tty, x + 3, y + 1, sx, sy);
	for (i = 0; i < sy; i++)
		image_draw_line(tty, &screen, x, y + i, sx, x + 3, y + 1 + i);
	printf("flush ");
	image_draw_flush(tty);
	printf("finish ");
	image_redraw_finish(tty);
	printf("%d ", image_backend_get_flags(tty) & IMAGE_BACKEND_SCROLLS);
}

static void
pixels(u_char *p, u_int w, u_int h)
{
	if (p == NULL)
		printf("none ");
	else {
		printf("%u %u ", w, h);
		if ((uint64_t)w * h <= 64)
			hex(p, (size_t)w * h * 4);
		printf(" %llx ", (unsigned long long)hash(14695981039346656037ULL, p, (size_t)w * h * 4));
	}
	free(p);
}

static void
parse(const u_char *b, size_t n)
{
	struct sixel_image	*si = sixel_parse((const char *)b, n, 0, 8, 16);
	u_int			 x, y;
	uint64_t		 h = 14695981039346656037ULL;
	u_char			 c[2];

	if (si == NULL) {
		printf("none ");
		return;
	}
	for (y = 0; y < si->y; y++) {
		for (x = 0; x < si->x; x++) {
			c[0] = sixel_get_pixel(si, x, y) & 0xff;
			c[1] = sixel_get_pixel(si, x, y) >> 8;
			h = hash(h, c, 2);
		}
	}
	printf("%u %u %zu %llx", si->x, si->y, si->allocated, (unsigned long long)h);
	for (x = 0; x < si->ncolours; x++)
		printf(" %x", si->colours[x]);
	putchar(' ');
	sixel_free(si);
}

int
main(void)
{
	static char	*fields[16];
	char		*line = NULL, *next, *op;
	size_t		 size = 0, n;
	u_char		*b, *p;
	u_int		 v[16], w, h;
	int		 i;
	struct tty	*tty;

	setlocale(LC_CTYPE, "C.UTF-8");
	TAILQ_INIT(&clients);
	for (i = 0; i < 2; i++)
		TAILQ_INSERT_TAIL(&clients, &ttys[i], entry);
	ctx.s = &screen;
	ctx.wp = &pane;
	pane.window = &window;

	while (getline(&line, &size, stdin) > 0) {
		line[strcspn(line, "\n")] = '\0';
		memset(fields, 0, sizeof fields);
		memset(v, 0, sizeof v);
		next = line;
		for (i = 0; i < 16 && (op = strsep(&next, " ")) != NULL; i++) {
			fields[i] = op;
			if (strlen(op) < 12)
				v[i] = strtoll(op, NULL, 10);
		}
		op = fields[0];
		tty = &ttys[v[1] & 1].tty;
		if (strcmp(op, "new") == 0) {
			reset();
			screen.grid = grid_create(v[1], v[2], v[3]);
			screen.cx = screen.cy = screen.rupper = 0;
			screen.rlower = v[2] - 1;
		} else if (strcmp(op, "opt") == 0) {
			for (i = 0; i < 3; i++)
				options[i] = strtoll(fields[i + 1], NULL, 10);
		} else if (strcmp(op, "win") == 0) {
			window.xpixel = v[1];
			window.ypixel = v[2];
		} else if (strcmp(op, "tty") == 0) {
			i = v[1] & 1;
			caps[i] = v[2];
			tty->term = (v[2] & 32) ? NULL : &terms[i];
			terms[i].flags = ((v[2] & 1) ? TERM_KITTYGRAPHICS : 0) | ((v[2] & 2) ? TERM_SIXEL : 0) |
			    (v[3] == 256 ? TERM_256COLOURS : 0);
			colours[i] = v[3];
			tty->xpixel = v[4];
			tty->ypixel = v[5];
			printf("%d ", image_tty_update(tty));
		} else if (strcmp(op, "apc") == 0) {
			b = unhex(fields[2], &n);
			kitty_parse_input(NULL, &pane, &ctx, 8, &parsers[v[1] & 1], b, n);
			if (pane.flags & PANE_REDRAW)
				printf("pane ");
			pane.flags = 0;
			free(b);
		} else if (strcmp(op, "end") == 0) {
			kitty_free_state(parsers[v[1] & 1]);
			parsers[v[1] & 1] = NULL;
		} else if (strcmp(op, "dcs") == 0) {
			struct sixel_image	*si;

			b = unhex(fields[2], &n);
			si = sixel_parse((const char *)b, n, v[1], window.xpixel, window.ypixel);
			if (si != NULL)
				sixel_write(&ctx, si, 8);
			free(b);
		} else if (strcmp(op, "cur") == 0) {
			screen.cx = v[1];
			screen.cy = v[2];
		} else if (strcmp(op, "region") == 0) {
			screen.rupper = v[1];
			screen.rlower = v[2];
		} else if (strcmp(op, "grid") == 0)
			grid_op(fields[1], v[2], v[3], v[4], v[5]);
		else if (strcmp(op, "alt") == 0)
			alternate(v[1]);
		else if (strcmp(op, "copy") == 0) {
			struct grid	*gd = grid_create(v[3], v[4], 0);

			image_grid_copy_area(gd, 0, 0, screen.grid, v[1], v[2], v[3], v[4]);
			dump_grid("copy", gd);
			grid_destroy(gd);
		} else if (strcmp(op, "draw") == 0)
			draw(tty, v[2], v[3], v[4], v[5]);
		else if (strcmp(op, "text") == 0)
			map(tty, v[2], v[3]);
		else if (strcmp(op, "scroll") == 0)
			image_scroll(tty, v[2], v[3], v[4], v[5], (int)v[6]);
		else if (strcmp(op, "size") == 0)
			image_tty_size_changed(tty);
		else if (strcmp(op, "release") == 0)
			image_tty_free(tty, v[2]);
		else if (strcmp(op, "parse") == 0) {
			b = unhex(fields[1], &n);
			parse(b, n);
			free(b);
		} else if (strcmp(op, "png") == 0) {
			b = unhex(fields[2], &n);
			w = h = 0;
			p = image_png_decode(b, n, v[1], 0, 0, &w, &h);
			pixels(p, w, h);
			free(b);
		} else if (strcmp(op, "raw") == 0) {
			b = unhex(fields[6], &n);
			pixels(image_raw_decode(b, n, v[1], v[2], v[3], v[4], v[5]), v[3], v[4]);
			free(b);
		} else if (strcmp(op, "base64") == 0) {
			u_char	*o;
			size_t	 on = 0;

			b = unhex(fields[2], &n);
			o = image_base64_decode((const char *)b, n, v[1], &on);
			if (o == NULL)
				printf("none ");
			else {
				hex(o, on);
				putchar(' ');
			}
			free(o);
			free(b);
		} else
			printf("no question %s ", op);
		if (screen.grid != NULL && strcmp(op, "parse") != 0 && strcmp(op, "png") != 0 &&
		    strcmp(op, "raw") != 0 && strcmp(op, "base64") != 0)
			dump();
		putchar('\n');
	}
	return (0);
}
