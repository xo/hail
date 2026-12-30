/* A library in place of the kernel, for the recorder of package scenetest.
 *
 * The recorder loads it into a program of util-linux with LD_PRELOAD. Each
 * line of /run/scene.stat says what the kernel would answer for a file:
 *
 *	PATH INODE DEVICE MODE UID GID SIZE MTIME
 *
 * The mode is in octal, and "-" keeps what the file has. HAIL_COLS makes the
 * standard output a terminal of that width. HAIL_NOW is the time. A semaphore
 * has numbers that come from its place in the set. The text MSGS:N in a file
 * of /dev/mqueue is the number of messages.
 */
#define _GNU_SOURCE
#include <dirent.h>
#include <dlfcn.h>
#include <errno.h>
#include <fcntl.h>
#include <mqueue.h>
#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ioctl.h>
#include <sys/sem.h>
#include <sys/stat.h>
#include <sys/time.h>
#include <time.h>
#include <unistd.h>

#define NEXT(name) \
	static __typeof__(name) *next; \
	if (!next) next = (__typeof__(name) *)dlsym(RTLD_NEXT, #name)

static struct { dev_t dev; ino_t ino; char f[7][32]; } files[64];
static int count = -1;

static int real_stat(int dir, const char *name, struct stat64 *st, int flags) {
	NEXT(fstatat64);
	return next(dir, name, st, flags);
}
static void load(void) {
	char line[512], path[256];
	int e = errno;
	count = 0;
	FILE *f = fopen("/run/scene.stat", "re");
	while (f && count < 64 && fgets(line, sizeof line, f)) {
		char (*v)[32] = files[count].f;
		struct stat64 st;
		if (sscanf(line, "%255s %31s %31s %31s %31s %31s %31s %31s", path, v[0], v[1], v[2], v[3], v[4], v[5], v[6]) == 8 &&
			!real_stat(AT_FDCWD, path, &st, AT_SYMLINK_NOFOLLOW)) {
			files[count].dev = st.st_dev;
			files[count++].ino = st.st_ino;
		}
	}
	if (f) fclose(f);
	errno = e;
}
static void fake(struct stat64 *st) {
	if (count < 0) load();
	for (int i = 0; i < count; i++) {
		char (*v)[32] = files[i].f;
		if (files[i].dev != st->st_dev || files[i].ino != st->st_ino) continue;
		if (*v[0] != '-') st->st_ino = strtoull(v[0], NULL, 0);
		if (*v[1] != '-') st->st_dev = strtoull(v[1], NULL, 0);
		if (*v[2] != '-') st->st_mode = (st->st_mode & S_IFMT) | strtoul(v[2], NULL, 8);
		if (*v[3] != '-') st->st_uid = strtoul(v[3], NULL, 0);
		if (*v[4] != '-') st->st_gid = strtoul(v[4], NULL, 0);
		if (*v[5] != '-') st->st_size = strtoull(v[5], NULL, 0);
		if (*v[6] != '-') st->st_mtime = strtoll(v[6], NULL, 0);
		return;
	}
}
int fstat64(int fd, struct stat64 *st) {
	NEXT(fstat64);
	int r = next(fd, st);
	if (!r) fake(st);
	return r;
}
int fstatat64(int dir, const char *name, struct stat64 *st, int flags) {
	int r = real_stat(dir, name, st, flags);
	if (!r) fake(st);
	return r;
}
int stat64(const char *name, struct stat64 *st) { return fstatat64(AT_FDCWD, name, st, 0); }
int lstat64(const char *name, struct stat64 *st) { return fstatat64(AT_FDCWD, name, st, AT_SYMLINK_NOFOLLOW); }
int fstat(int fd, struct stat *st) { return fstat64(fd, (struct stat64 *)st); }
int fstatat(int dir, const char *name, struct stat *st, int flags) { return fstatat64(dir, name, (struct stat64 *)st, flags); }
int stat(const char *name, struct stat *st) { return stat64(name, (struct stat64 *)st); }
int lstat(const char *name, struct stat *st) { return lstat64(name, (struct stat64 *)st); }

int ioctl(int fd, unsigned long req, ...) {
	NEXT(ioctl);
	va_list ap; va_start(ap, req); void *arg = va_arg(ap, void *); va_end(ap);
	const char *cols = getenv("HAIL_COLS");
	if (req == TIOCGWINSZ && fd == 1 && cols) {
		*(struct winsize *)arg = (struct winsize){24, atoi(cols), 0, 0};
		return 0;
	}
	return next(fd, req, arg);
}
int isatty(int fd) {
	NEXT(isatty);
	return fd == 1 && getenv("HAIL_COLS") ? 1 : next(fd);
}
static long now(void) {
	const char *s = getenv("HAIL_NOW");
	return s ? atol(s) : 0;
}
time_t time(time_t *t) {
	NEXT(time);
	time_t v = now() ? now() : next(NULL);
	if (t) *t = v;
	return v;
}
int gettimeofday(struct timeval *restrict tv, void *restrict tz) {
	NEXT(gettimeofday);
	int r = next(tv, tz);
	if (!r && now()) *tv = (struct timeval){now(), 0};
	return r;
}
int semctl(int id, int num, int cmd, ...) {
	(void)id;
	switch (cmd) {
	case GETVAL: return num;
	case GETNCNT: return 10 + num;
	case GETZCNT: return 20 + num;
	case GETPID: return 100 + num;
	}
	errno = EINVAL;
	return -1;
}
mqd_t mq_open(const char *name, int flags, ...) {
	char p[256];
	(void)flags;
	snprintf(p, sizeof p, "/dev/mqueue/%s", name + 1);
	return open(p, O_RDONLY | O_CLOEXEC);
}
int mq_getattr(mqd_t fd, struct mq_attr *a) {
	char b[256] = {0}, *s;
	memset(a, 0, sizeof *a);
	if (pread(fd, b, sizeof b - 1, 0) < 0 || !(s = strstr(b, "MSGS:"))) return -1;
	a->mq_curmsgs = atol(s + 5);
	return 0;
}
int mq_close(mqd_t fd) { return close(fd); }

/* The order of a folder is that of the names. */
static struct sorted { DIR *dir; struct dirent64 **list; int n, at; } open_dirs[8];
static struct sorted *find_dir(DIR *dir) {
	for (int i = 0; i < 8; i++)
		if (open_dirs[i].dir == dir) return &open_dirs[i];
	return NULL;
}
static int by_name(const struct dirent64 **a, const struct dirent64 **b) { return strverscmp((*a)->d_name, (*b)->d_name); }
struct dirent64 *readdir64(DIR *dir) {
	struct sorted *s = find_dir(dir);
	if (!s) {
		if (!(s = find_dir(NULL))) return NULL;
		s->dir = dir;
		s->at = 0;
		s->n = scandirat64(dirfd(dir), ".", &s->list, NULL, by_name);
	}
	return s->at < s->n ? s->list[s->at++] : NULL;
}
struct dirent *readdir(DIR *dir) { return (struct dirent *)readdir64(dir); }
int closedir(DIR *dir) {
	NEXT(closedir);
	struct sorted *s = find_dir(dir);
	if (s) s->dir = NULL;
	return next(dir);
}
