/*
 * filter.c asks libsmartcols what its filters do, for filter_test.go. hail
 * wrote it for the public functions of the library.
 *
 * It reads questions from the standard input. A question is a list of strings
 * that each end with a NUL: the filter, and a value for each of the columns
 * S, T, N, M, B and F. An empty value is a missing one. The answer ends with a
 * NUL too: "true", "false", "parse MESSAGE", "unknown NAMES", "match ERRNO",
 * or "crash". Each question runs in a process of its own, because the library
 * crashes on some filters. After the answer comes a line with the result of
 * the counters count, max, min and sum of the column T.
 */
#include <errno.h>
#include <locale.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/prctl.h>
#include <sys/wait.h>
#include <unistd.h>

void *scols_new_filter(const char *);
int scols_filter_parse_string(void *, const char *);
const char *scols_filter_get_errmsg(void *);
int scols_filter_next_holder(void *, void *, const char **, int);
int scols_filter_assign_column(void *, void *, const char *, void *);
void *scols_filter_new_counter(void *);
int scols_counter_set_param(void *, const char *);
int scols_counter_set_func(void *, int);
unsigned long long scols_counter_get_result(void *);
void *scols_new_table(void);
void *scols_table_new_column(void *, const char *, double, int);
int scols_column_set_data_type(void *, int);
void *scols_table_new_line(void *, void *);
int scols_line_set_data(void *, size_t, const char *);
int scols_line_apply_filter(void *, void *, int *);
void *scols_new_iter(int);

enum { COLUMNS = 6 };

static const char *const names[COLUMNS] = {"S", "T", "N", "M", "B", "F"};
/* The types: 0 is a string, 1 a number, 2 a boolean value and 3 a float. */
static const int types[COLUMNS] = {0, 0, 1, 1, 2, 3};

static void answer(FILE *out, char **q)
{
	void *filter = scols_new_filter(NULL), *table = scols_new_table(), *columns[COLUMNS], *line, *iter, *counters[4];
	const char *name;
	int i, status = 0, unknown = 0;

	if (scols_filter_parse_string(filter, q[0]) != 0) {
		const char *msg = scols_filter_get_errmsg(filter);
		fprintf(out, "parse %s", msg ? msg : "");
		return;
	}
	for (i = 0; i < 4; i++) {
		counters[i] = scols_filter_new_counter(filter);
		scols_counter_set_param(counters[i], "T");
		scols_counter_set_func(counters[i], i);
	}
	for (i = 0; i < COLUMNS; i++) {
		columns[i] = scols_table_new_column(table, names[i], 0, 0);
		scols_column_set_data_type(columns[i], types[i]);
	}
	line = scols_table_new_line(table, NULL);
	for (i = 0; i < COLUMNS; i++)
		if (*q[i + 1])
			scols_line_set_data(line, i, q[i + 1]);
	iter = scols_new_iter(0);
	while (scols_filter_next_holder(filter, iter, &name, 0) == 0) {
		for (i = 0; i < COLUMNS && strcmp(names[i], name) != 0; i++)
			;
		if (i < COLUMNS) {
			scols_filter_assign_column(filter, iter, name, columns[i]);
			continue;
		}
		fprintf(out, "%s%s", unknown++ ? " " : "unknown ", name);
	}
	if (unknown)
		return;
	i = scols_line_apply_filter(line, filter, &status);
	if (i != 0) {
		fprintf(out, "match %d", -i);
		return;
	}
	fputs(status ? "true" : "false", out);
	for (i = 0; i < 4; i++)
		fprintf(out, " %llu", scols_counter_get_result(counters[i]));
}

int main(void)
{
	/* The library writes a character that it does not know to stdout. */
	FILE *out = fdopen(dup(1), "w");
	char *q[COLUMNS + 1] = {NULL};
	size_t sizes[COLUMNS + 1] = {0};

	if (!out || !freopen("/dev/null", "w", stdout))
		return 1;
	setlocale(LC_ALL, "");
	for (;;) {
		int i, status;
		pid_t pid;

		for (i = 0; i <= COLUMNS; i++)
			if (getdelim(&q[i], &sizes[i], '\0', stdin) < 0)
				return 0;
		fflush(out);
		pid = fork();
		if (pid == 0) {
			/* A crash must leave no core file. */
			prctl(PR_SET_DUMPABLE, 0);
			answer(out, q);
			fflush(out);
			_exit(0);
		}
		if (pid < 0 || waitpid(pid, &status, 0) != pid)
			return 1;
		if (WIFSIGNALED(status))
			fputs("crash", out);
		fputc('\0', out);
	}
}
