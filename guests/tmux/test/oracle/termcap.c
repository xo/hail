/*
 * Prints what tty_term_read_list of tmux reads for a terminal, with ncurses.
 * The first line of the input is a list of capabilities, each as KIND:NAME
 * with the kinds s, n and f. Each line after that is the name of a terminal.
 * An answer is "error N", or the capabilities as NAME=VALUE in hexadecimal.
 *
 * A line that starts with "param NAME CAP A B" prints the capability CAP of
 * the terminal NAME with two parameters, in hexadecimal.
 */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <curses.h>
#include <term.h>

static void
hex(const char *s)
{
	for (; *s != '\0'; s++)
		printf("%02x", (unsigned char)*s);
}

int
main(void)
{
	static char	 line[65536], caps[1000][32], name[1024], cap[64];
	char		*p, *s, tmp[32];
	int		 n = 0, i, v, a, b, error;

	if (fgets(line, sizeof line, stdin) == NULL)
		return (1);
	for (p = strtok(line, " \n"); p != NULL; p = strtok(NULL, " \n"))
		snprintf(caps[n++], sizeof caps[0], "%s", p);
	printf("ready\n");
	while (fgets(line, sizeof line, stdin) != NULL) {
		line[strcspn(line, "\n")] = '\0';
		if (sscanf(line, "param %1023s %63s %d %d", name, cap, &a, &b) == 4) {
			if (setupterm(name, 1, &error) == OK) {
				s = tigetstr(cap);
				if (s != NULL && s != (char *)-1)
					hex(tiparm_s(2, 0, s, a, b) == NULL ?
					    "" : tiparm_s(2, 0, s, a, b));
				del_curterm(cur_term);
			}
			printf("\n");
			continue;
		}
		if (setupterm(line, 1, &error) != OK) {
			printf("error %d\n", error);
			continue;
		}
		for (i = 0; i < n; i++) {
			p = caps[i] + 2;
			if (*caps[i] == 's') {
				s = tigetstr(p);
				if (s == NULL || s == (char *)-1)
					continue;
			} else {
				v = *caps[i] == 'n' ? tigetnum(p) : tigetflag(p);
				if (v < 0)
					continue;
				snprintf(tmp, sizeof tmp, "%d", v);
				s = tmp;
			}
			hex(p);
			printf("3d");
			hex(s);
			printf(" ");
		}
		printf("\n");
		del_curterm(cur_term);
	}
	return (0);
}
