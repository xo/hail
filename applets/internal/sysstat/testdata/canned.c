/*
 * canned.c makes iostat and mpstat of sysstat read recorded files in place
 * of /proc, /sys and /dev/mapper. record.sh builds it and loads it with
 * LD_PRELOAD. $CANNED holds a folder for each sample: 0, 1 and so on, and
 * the folder all for the files that do not change. Each pause() of the
 * program, which waits for its next report, goes on to the next sample and
 * moves the clock on by the seconds of the last alarm(). After the last
 * sample, pause() sends SIGINT, as Ctrl-C does.
 */
#define _GNU_SOURCE
#include <dirent.h>
#include <dlfcn.h>
#include <errno.h>
#include <limits.h>
#include <signal.h>
#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <sys/sysmacros.h>
#include <sys/syscall.h>
#include <sys/utsname.h>
#include <time.h>
#include <unistd.h>
#include <fcntl.h>

static int sample;
static unsigned int seconds;
static time_t now = 1798290000; /* 2026-12-26 13:00:00 UTC */

/* map returns the recorded file for the path p, or p itself. */
static const char *map(const char *p, char *buf)
{
	const char *dir = getenv("CANNED");
	struct stat st;

	if (!p || !dir || (strncmp(p, "/proc/", 6) && strncmp(p, "/sys/", 5) && strncmp(p, "/dev/", 5)))
		return p;
	snprintf(buf, PATH_MAX, "%s/%d%s", dir, sample, p);
	if (syscall(SYS_newfstatat, AT_FDCWD, buf, &st, 0) == 0)
		return buf;
	snprintf(buf, PATH_MAX, "%s/all%s", dir, p);
	return buf;
}

#define REAL(name) ((__typeof__(&name))dlsym(RTLD_NEXT, #name))

FILE *fopen(const char *p, const char *mode)
{
	char buf[PATH_MAX];
	return REAL(fopen)(map(p, buf), mode);
}

FILE *fopen64(const char *p, const char *mode)
{
	return fopen(p, mode);
}

int open(const char *p, int flags, ...)
{
	char buf[PATH_MAX];
	va_list ap;
	va_start(ap, flags);
	int mode = va_arg(ap, int);
	va_end(ap);
	return REAL(open)(map(p, buf), flags, mode);
}

int access(const char *p, int mode)
{
	char buf[PATH_MAX];
	return REAL(access)(map(p, buf), mode);
}

int stat(const char *p, struct stat *st)
{
	char buf[PATH_MAX];
	int ret = REAL(stat)(map(p, buf), st);
	unsigned int major, minor;
	FILE *f;

	/* A file in /dev holds the numbers of its node. */
	if (ret == 0 && p && !strncmp(p, "/dev/", 5) && (f = REAL(fopen)(buf, "r"))) {
		if (fscanf(f, "%u:%u", &major, &minor) == 2) {
			st->st_mode = S_IFBLK | 0660;
			st->st_rdev = makedev(major, minor);
		}
		fclose(f);
	}
	return ret;
}

int lstat(const char *p, struct stat *st)
{
	char buf[PATH_MAX];
	return REAL(lstat)(map(p, buf), st);
}

DIR *opendir(const char *p)
{
	char buf[PATH_MAX];
	return REAL(opendir)(map(p, buf));
}

int scandir(const char *p, struct dirent ***list, int (*filter)(const struct dirent *), int (*compare)(const struct dirent **, const struct dirent **))
{
	char buf[PATH_MAX];
	return REAL(scandir)(map(p, buf), list, filter, compare);
}

ssize_t readlink(const char *p, char *out, size_t n)
{
	char buf[PATH_MAX];
	return REAL(readlink)(map(p, buf), out, n);
}

/* realpath leaves out the folder of the sample. */
char *realpath(const char *p, char *out)
{
	char buf[PATH_MAX], root[PATH_MAX], *r;
	const char *q = map(p, buf);

	r = REAL(realpath)(q, out);
	if (r && q == buf && REAL(realpath)(getenv("CANNED"), root) && !strncmp(r, root, strlen(root))) {
		char *s = strchr(r + strlen(root) + 1, '/');
		memmove(r, s, strlen(s) + 1);
	}
	return r;
}

time_t time(time_t *t)
{
	if (t)
		*t = now;
	return now;
}

int uname(struct utsname *u)
{
	memset(u, 0, sizeof(*u));
	strcpy(u->sysname, "Linux");
	strcpy(u->nodename, "canned");
	strcpy(u->release, "7.0.0");
	strcpy(u->machine, "x86_64");
	return 0;
}

unsigned int alarm(unsigned int n)
{
	seconds = n;
	return 0;
}

int pause(void)
{
	char buf[PATH_MAX];
	struct stat st;

	now += seconds;
	sample++;
	snprintf(buf, sizeof(buf), "%s/%d", getenv("CANNED"), sample);
	if (REAL(stat)(buf, &st) != 0) {
		sample--;
		raise(SIGINT);
	} else {
		raise(SIGALRM);
	}
	errno = EINTR;
	return -1;
}
