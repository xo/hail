/*
 * Reads JSON with json.c of tmux, one text for each line of the input. The test
 * of internal/json compares its answers with these (D108). A text is in
 * hexadecimal, or "-" when it is empty.
 *
 *   parse TEXT           prints "ok" and the JSON again, or "error" and why
 *   find KIND KEY TEXT   prints "ok" and the value of a key, or "error" and why
 *
 * The program includes json.c, because the text that json_to_string returns has
 * no end.
 */
#include "json.c"

static char *
unhex(const char *s)
{
	static char	 bufs[2][1 << 20];
	static int	 next;
	char		*b = bufs[next = !next];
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
hex(const char *what, const void *data, size_t size)
{
	const u_char	*p = data;

	printf("%s ", what);
	if (size == 0)
		printf("-");
	while (size-- != 0)
		printf("%02x", *p++);
	printf("\n");
}

static void
print(struct json_node *jn)
{
	struct evbuffer	*b = evbuffer_new();

	json_string_append(b, jn);
	hex("ok", EVBUFFER_DATA(b), EVBUFFER_LENGTH(b));
	evbuffer_free(b);
}

int
main(void)
{
	static char		 line[1 << 21], a[1 << 21], key[4096];
	char			*cause;
	const char		*s;
	struct json_node	*jn, *out;
	int64_t			 num;
	int			 kind, b, r;

	while (fgets(line, sizeof line, stdin) != NULL) {
		kind = -1;
		if (sscanf(line, "parse %2000000s", a) != 1 &&
		    sscanf(line, "find %d %4095s %2000000s", &kind, key, a) != 3)
			return (1);
		cause = NULL;
		jn = json_parse(unhex(a), &cause);
		if (jn == NULL) {
			hex("error", cause, strlen(cause));
			free(cause);
			continue;
		}
		if (kind == -1) {
			print(jn);
			json_destroy_node(jn);
			continue;
		}
		out = NULL;
		switch (kind) {
		case NODE_STRING:
			r = json_find_string(jn, unhex(key), &s, &cause);
			break;
		case NODE_NUMBER:
			r = json_find_number(jn, unhex(key), &num, &cause);
			break;
		case NODE_BOOLEAN:
			r = json_find_boolean(jn, unhex(key), &b, &cause);
			break;
		case NODE_OBJECT:
			r = json_find_object(jn, unhex(key), &out, &cause);
			break;
		default:
			r = json_find_array(jn, unhex(key), &out, &cause);
			break;
		}
		if (r != 0) {
			hex("error", cause, strlen(cause));
			free(cause);
		} else if (out != NULL)
			print(out);
		else if (kind == NODE_STRING)
			hex("ok", s, strlen(s));
		else
			printf("ok %lld\n",
			    kind == NODE_NUMBER ? (long long)num : (long long)b);
		json_destroy_node(jn);
	}
	return (0);
}
