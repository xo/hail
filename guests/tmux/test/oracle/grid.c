/*
 * Runs operations on grids of C tmux, one for each line of the input. The
 * tests of internal/grid compare their answers with these (D108). It links with
 * the objects of the reference. A text is in hexadecimal, or "-" when it is
 * empty.
 *
 * The answer to an operation that changes a grid is what the operation
 * returned and a hash of everything in the grid. The operation "dump" prints
 * the numbers that go into the hash.
 */
#include <sys/types.h>

#include <locale.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "compat.h"
#include "tmux.h"

#define NGRIDS 3
#define FNV_PRIME 1099511628211ULL

static struct grid	*grids[NGRIDS];
static struct hyperlinks *sets[NGRIDS];
static struct grid_cell	 last;
static uint64_t		 hash;
static int		 print;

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
hex(const char *s)
{
	if (*s == '\0')
		printf("-");
	while (*s != '\0')
		printf("%02x", (u_char)*s++);
}

static void
emit(u_int v)
{
	hash = (hash ^ v) * FNV_PRIME;
	if (print)
		printf("%x ", v);
}

/* Go through everything in a grid. */
static void
walk(struct grid *gd)
{
	struct grid_line	*gl;
	struct grid_extd_entry	*gee;
	u_int			 y, i;

	hash = 14695981039346656037ULL;
	emit(gd->sx);
	emit(gd->sy);
	emit(gd->hscrolled);
	emit(gd->hsize);
	emit(gd->hlimit);
	emit(gd->flags);
	emit(gd->scroll_added);
	emit(gd->scroll_collected);
	emit(gd->scroll_generation);
	emit(gd->compact_lines);
	for (y = 0; y < gd->hsize + gd->sy; y++) {
		gl = &gd->linedata[y];
		if (print)
			printf("/%u: ", y);
		emit(gl->cellused);
		emit(gl->cellsize);
		emit(gl->extdsize);
		emit(gl->extdalloc);
		emit(gl->time);
		emit(gl->flags);
		emit(gl->osc133_data.prompt_col);
		emit(gl->osc133_data.cmd_col);
		emit(gl->osc133_data.out_start_col);
		emit(gl->osc133_data.out_end_col);
		emit(gl->osc133_data.exit_status);
		for (i = 0; i < gl->cellsize; i++) {
			emit(gl->celldata[i].flags);
			emit(gl->celldata[i].offset);
		}
		for (i = 0; i < gl->extdsize; i++) {
			gee = &gl->extddata[i];
			emit(gee->data);
			emit(gee->attr);
			emit(gee->flags);
			emit(gee->fg);
			emit(gee->bg);
			emit(gee->us);
			emit(gee->link);
		}
	}
}

/* Read a cell: DATA WIDTH ATTR FLAGS FG BG US LINK. A tab has no data. */
static char *
read_cell(struct grid_cell *gc)
{
	char	*s = unhex(strtok(NULL, " \n"));
	u_int	 width = atoi(strtok(NULL, " \n"));

	memset(gc, 0, sizeof *gc);
	gc->data.size = gc->data.have = strlen(s);
	gc->data.width = width;
	memcpy(gc->data.data, s, gc->data.size);
	gc->attr = atoi(strtok(NULL, " \n"));
	gc->flags = atoi(strtok(NULL, " \n"));
	gc->fg = atoi(strtok(NULL, " \n"));
	gc->bg = atoi(strtok(NULL, " \n"));
	gc->us = atoi(strtok(NULL, " \n"));
	gc->link = atoi(strtok(NULL, " \n"));
	if (gc->flags & GRID_FLAG_TAB)
		grid_set_tab(gc, width);
	return (s);
}

static void
do_reader(struct grid *gd, u_int *v, char *text)
{
	struct grid_reader	gr;
	struct utf8_data	ud, *list;
	char			*sep = unhex(text);
	u_int			sx = 0, sy = 0, ex = 0, ey = 0;
	int			ret = 0;

	grid_reader_start(&gr, gd, v[1], v[2]);
	list = utf8_fromcstr(sep);
	ud = list[0];
	free(list);
	switch (v[0]) {
	case 0:
		grid_reader_cursor_right(&gr, v[3], v[4], v[5]);
		break;
	case 1:
		grid_reader_cursor_left(&gr, v[3]);
		break;
	case 2:
		grid_reader_cursor_down(&gr);
		break;
	case 3:
		grid_reader_cursor_up(&gr);
		break;
	case 4:
		grid_reader_cursor_start_of_line(&gr, v[3]);
		break;
	case 5:
		grid_reader_cursor_end_of_line(&gr, v[3], v[4]);
		break;
	case 6:
		grid_reader_cursor_next_word(&gr, sep);
		break;
	case 7:
		grid_reader_cursor_next_word_end(&gr, sep);
		break;
	case 8:
		grid_reader_cursor_previous_word(&gr, sep, v[3], v[4]);
		break;
	case 9:
		ret = grid_reader_cursor_jump(&gr, &ud);
		break;
	case 10:
		ret = grid_reader_cursor_jump_back(&gr, &ud);
		break;
	case 11:
		grid_reader_cursor_back_to_indentation(&gr);
		break;
	case 12:
		ret = grid_reader_in_set(&gr, sep);
		break;
	case 13:
		ret = grid_reader_output_range(&gr, &sx, &sy, &ex, &ey);
		if (!ret)
			sx = sy = ex = ey = 0;
		break;
	}
	printf("%u %u %d %u %u %u %u", gr.cx, gr.cy, ret, sx, sy, ex, ey);
}

static void
do_string(struct grid *gd, u_int *v)
{
	static struct screen	 s;
	struct grid_cell	*lastp = &last;
	char			*buf;

	s.hyperlinks = sets[0];
	if (v[4] == 2)
		memcpy(&last, &grid_default_cell, sizeof last);
	buf = grid_string_cells(gd, v[0], v[1], v[2],
	    v[4] == 0 ? NULL : &lastp, v[3], v[5] ? &s : NULL);
	hex(buf);
	free(buf);
}

static void
do_cell(struct grid *gd, u_int x, u_int y)
{
	struct grid_cell	 gc;
	u_int			 i;

	grid_get_cell(gd, x, y, &gc);
	printf("%d %d %d %d %d %u %u %u ", gc.attr, gc.flags, gc.fg, gc.bg,
	    gc.us, gc.link, gc.data.size, gc.data.width);
	for (i = 0; i < gc.data.size; i++)
		printf("%02x", gc.data.data[i]);
}

static void
do_links(char *op)
{
	struct hyperlinks	*hl;
	const char		*uri, *id, *external;
	char			*a, *b;
	u_int			 i = atoi(strtok(NULL, " \n"));

	hl = sets[i];
	a = strtok(NULL, " \n");
	b = strtok(NULL, " \n");
	if (strcmp(op, "lput") == 0)
		printf("%u", hyperlinks_put(hl, unhex(a), unhex(b)));
	else if (strcmp(op, "lmany") == 0) {
		for (i = atoi(a); i > 0; i--)
			hyperlinks_put(hl, "many", NULL);
		printf("ok");
	} else if (strcmp(op, "lget") == 0) {
		if (!hyperlinks_get(hl, atoi(a), &uri, &id, &external))
			printf("none");
		else {
			hex(uri);
			printf(" ");
			hex(id);
			printf(" %s", external);
		}
	} else if (strcmp(op, "lreset") == 0) {
		hyperlinks_reset(hl);
		printf("ok");
	} else if (strcmp(op, "lfree") == 0) {
		hyperlinks_copy(hl);
		hyperlinks_free(hl);
		hyperlinks_free(hl);
		sets[i] = hyperlinks_init();
		printf("ok");
	}
}

int
main(void)
{
	static char				 line[300000];
	const struct options_table_entry	*oe;
	struct grid_cell			 gc;
	struct grid				*gd;
	struct grid_line			*gl;
	char					*op, *s, *text;
	u_int					 v[16], i, n, x;
	int					 g;

	if (setlocale(LC_CTYPE, "en_US.UTF-8") == NULL &&
	    setlocale(LC_CTYPE, "C.UTF-8") == NULL)
		return (1);
	global_options = options_create(NULL);
	for (oe = options_table; oe->name != NULL; oe++) {
		if (oe->scope & OPTIONS_TABLE_SERVER)
			options_default(global_options, oe);
	}
	utf8_update_width_cache();
	start_time.tv_sec = 1000000000;
	for (i = 0; i < NGRIDS; i++)
		sets[i] = hyperlinks_init();

#define OP(name) (strcmp(op, name) == 0)
	while (fgets(line, sizeof line, stdin) != NULL) {
		op = strtok(line, " ");
		if (*op == 'l' && op[1] != 'i') {
			do_links(op);
			printf("\n");
			continue;
		}
		g = atoi(strtok(NULL, " \n"));
		gd = grids[g];
		if (OP("set") || OP("cells")) {
			v[0] = atoi(strtok(NULL, " \n"));
			v[1] = atoi(strtok(NULL, " \n"));
			v[2] = atoi(strtok(NULL, " \n"));
			s = read_cell(&gc);
			if (OP("set"))
				grid_set_cell(gd, v[0], v[1], &gc);
			else {
				s = unhex(strtok(NULL, " \n"));
				n = strlen(s);
				x = v[0];
				g = grid_set_cells(gd, &x, v[1], &gc, s, &n,
				    v[2]);
				printf("%u %u %d ", x, n, g);
			}
			walk(gd);
			printf("%llx\n", (unsigned long long)hash);
			continue;
		}
		text = NULL;
		memset(v, 0, sizeof v);
		for (n = 0; (s = strtok(NULL, " \n")) != NULL; ) {
			if (*s == '=')
				text = s + 1;
			else
				v[n++] = atoi(s);
		}

		/* These only read the grid. */
		if (OP("reader"))
			do_reader(gd, v, text);
		else if (OP("string"))
			do_string(gd, v);
		else if (OP("vstring")) {
			s = grid_view_string_cells(gd, v[0], v[1], v[2]);
			hex(s);
			free(s);
		} else if (OP("cell"))
			do_cell(gd, v[0], v[1]);
		else if (OP("wrap")) {
			grid_wrap_position(gd, v[0], v[1], &x, &n);
			printf("%d %u", (int)x, n);
		} else if (OP("unwrap")) {
			grid_unwrap_position(gd, &x, &n, v[0], v[1]);
			printf("%u %u", x, n);
		} else if (OP("line")) {
			printf("%u %u %lld", grid_line_length(gd, v[0]),
			    grid_line_limit(gd, v[0]),
			    (long long)grid_line_time(grid_peek_line(gd,
			    v[0])));
		} else if (OP("compare"))
			printf("%d", grid_compare(gd, grids[v[0]]));
		else if (OP("flags")) {
			printf("%s ", grid_line_flags_string(v[0]));
			printf("%s ", grid_cell_flags_string(v[0]));
			printf("%s", grid_cell_attr_string(v[0]));
		} else if (OP("dump")) {
			print = 1;
			walk(gd);
			print = 0;
		} else if (OP("now")) {
			current_time = v[0];
			printf("ok");
		} else
			goto change;
		printf("\n");
		continue;

	change:
		if (OP("new")) {
			if (gd != NULL)
				grid_destroy(gd);
			gd = grids[g] = grid_create(v[0], v[1], v[2]);
		} else if (OP("pad"))
			grid_set_padding(gd, v[0], v[1], v[2]);
		else if (OP("clear"))
			grid_clear(gd, v[0], v[1], v[2], v[3], v[4]);
		else if (OP("clearlines"))
			grid_clear_lines(gd, v[0], v[1], v[2]);
		else if (OP("movelines"))
			grid_move_lines(gd, v[0], v[1], v[2], v[3]);
		else if (OP("movecells"))
			grid_move_cells(gd, v[0], v[1], v[2], v[3], v[4]);
		else if (OP("collect"))
			grid_collect_history(gd, v[0]);
		else if (OP("remove"))
			grid_remove_history(gd, v[0]);
		else if (OP("scroll"))
			grid_scroll_history(gd, v[0]);
		else if (OP("clearhistory"))
			grid_clear_history(gd);
		else if (OP("duplicate"))
			grid_duplicate_lines(gd, v[0], grids[v[1]], v[2], v[3]);
		else if (OP("reflow")) {
			grid_reflow(gd, v[0]);
			gd->sx = v[0];
		} else if (OP("compact")) {
			while (grid_needs_compact())
				grid_compact();
		} else if (OP("mark")) {
			gl = grid_get_line(gd, v[0]);
			gl->flags = (gl->flags & ~GRID_LINE_OSC133_FLAGS) | v[1];
			gl->osc133_data.prompt_col = v[2];
			gl->osc133_data.cmd_col = v[3];
			gl->osc133_data.out_start_col = v[4];
			gl->osc133_data.out_end_col = v[5];
			gl->osc133_data.exit_status = v[6];
		} else if (OP("wrapped"))
			grid_get_line(gd, v[0])->flags ^= GRID_LINE_WRAPPED;
		else if (OP("vclearhistory"))
			grid_view_clear_history(gd, v[0]);
		else if (OP("vclear"))
			grid_view_clear(gd, v[0], v[1], v[2], v[3], v[4]);
		else if (OP("vup"))
			grid_view_scroll_region_up(gd, v[0], v[1], v[2]);
		else if (OP("vdown"))
			grid_view_scroll_region_down(gd, v[0], v[1], v[2]);
		else if (OP("vinsert"))
			grid_view_insert_lines(gd, v[0], v[1], v[2]);
		else if (OP("vinsertregion")) {
			grid_view_insert_lines_region(gd, v[0], v[1], v[2],
			    v[3]);
		} else if (OP("vdelete"))
			grid_view_delete_lines(gd, v[0], v[1], v[2]);
		else if (OP("vdeleteregion")) {
			grid_view_delete_lines_region(gd, v[0], v[1], v[2],
			    v[3]);
		} else if (OP("vinsertcells"))
			grid_view_insert_cells(gd, v[0], v[1], v[2], v[3]);
		else if (OP("vdeletecells"))
			grid_view_delete_cells(gd, v[0], v[1], v[2], v[3]);
		else {
			fprintf(stderr, "unknown operation %s\n", op);
			return (1);
		}
		walk(gd);
		printf("%llx\n", (unsigned long long)hash);
	}
	return (0);
}
