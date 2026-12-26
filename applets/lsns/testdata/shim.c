/* A library in place of the kernel, for the recorder of lsns.
 *
 * TestRecord loads it into lsns of util-linux with LD_PRELOAD. A file of the
 * test stands for a namespace or for a socket, and its text says what the
 * kernel would answer:
 *
 *	namespace FLAG INODE OWNER PARENT UID NETNSID
 *	socket INODE
 *
 * An owner or a parent below zero is the error of the call. /proc/.ns/INODE
 * holds each namespace once more, and /proc/PID/.uid the user of the folder.
 * HAIL_COLS makes the standard output a terminal of that width.
 */
#define _GNU_SOURCE
#include <dirent.h>
#include <dlfcn.h>
#include <errno.h>
#include <fcntl.h>
#include <linux/net_namespace.h>
#include <linux/netlink.h>
#include <linux/nsfs.h>
#include <linux/rtnetlink.h>
#include <linux/sockios.h>
#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ioctl.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <unistd.h>

#define NEXT(name) \
	static __typeof__(name) *next; \
	if (!next) next = (__typeof__(name) *)dlsym(RTLD_NEXT, #name)

struct ns { long type, ino, owner, parent, uid, id; };

static int describe(int fd, struct ns *n) {
	char b[256] = {0};
	return pread(fd, b, sizeof b - 1, 0) > 0 &&
		sscanf(b, "namespace %ld %ld %ld %ld %ld %ld", &n->type, &n->ino, &n->owner, &n->parent, &n->uid, &n->id) == 6;
}
static int fail(int e) { errno = e; return -1; }
static int by_number(long ino) {
	char p[64];
	if (ino < 0) return fail(-ino);
	snprintf(p, sizeof p, "/proc/.ns/%ld", ino);
	return open(p, O_RDONLY | O_CLOEXEC);
}
static void fake(int fd, struct stat64 *st) {
	struct ns n;
	char b[32] = {0};
	if (S_ISDIR(st->st_mode)) {
		int f = openat(fd, ".uid", O_RDONLY | O_CLOEXEC);
		if (f >= 0) { if (read(f, b, sizeof b - 1) > 0) st->st_uid = atol(b); close(f); }
	} else if (S_ISREG(st->st_mode)) {
		if (describe(fd, &n)) { st->st_ino = n.ino; st->st_dev = 4; }
		else if (pread(fd, b, 7, 0) == 7 && !memcmp(b, "socket ", 7)) st->st_mode = S_IFSOCK | 0777;
	}
}
int fstat64(int fd, struct stat64 *st) {
	NEXT(fstat64);
	int r = next(fd, st);
	if (!r) { int e = errno; fake(fd, st); errno = e; }
	return r;
}
int fstatat64(int dir, const char *name, struct stat64 *st, int flags) {
	NEXT(fstatat64);
	int r = next(dir, name, st, flags);
	if (r) return r;
	int e = errno, fd = openat(dir, name, O_RDONLY | O_CLOEXEC);
	if (fd >= 0) { fake(fd, st); close(fd); }
	errno = e;
	return r;
}
int stat64(const char *name, struct stat64 *st) { return fstatat64(AT_FDCWD, name, st, 0); }
int pidfd_open(pid_t pid, unsigned flags) {
	char p[64];
	(void)flags;
	snprintf(p, sizeof p, "/proc/%d/fd", pid);
	return open(p, O_RDONLY | O_CLOEXEC);
}
int pidfd_getfd(int fd, int target, unsigned flags) {
	char p[32];
	(void)flags;
	snprintf(p, sizeof p, "%d", target);
	return openat(fd, p, O_RDONLY | O_CLOEXEC);
}
int ioctl(int fd, unsigned long req, ...) {
	NEXT(ioctl);
	va_list ap; va_start(ap, req); void *arg = va_arg(ap, void *); va_end(ap);
	struct ns n; char b[64] = {0}; long ino;
	const char *cols = getenv("HAIL_COLS");
	if (req == TIOCGWINSZ && fd == 1 && cols) {
		*(struct winsize *)arg = (struct winsize){24, atoi(cols), 0, 0};
		return 0;
	}
	if (req == SIOCGSKNS && pread(fd, b, sizeof b - 1, 0) > 0 && sscanf(b, "socket %ld", &ino) == 1) return by_number(ino);
	if (!describe(fd, &n)) return next(fd, req, arg);
	switch (req) {
	case NS_GET_NSTYPE: return n.type;
	case NS_GET_USERNS: return by_number(n.owner);
	case NS_GET_PARENT: return n.type == 0x10000000 || n.type == 0x20000000 ? by_number(n.parent) : fail(EINVAL);
	case NS_GET_OWNER_UID:
		if (n.type != 0x10000000) return fail(EINVAL);
		*(uid_t *)arg = n.uid;
		return 0;
	}
	return fail(ENOTTY);
}
int isatty(int fd) {
	NEXT(isatty);
	return fd == 1 && getenv("HAIL_COLS") ? 1 : next(fd);
}
/* The kernel gives the folders of /proc in the order of their numbers. */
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
int closedir(DIR *dir) {
	NEXT(closedir);
	struct sorted *s = find_dir(dir);
	if (s) s->dir = NULL;
	return next(dir);
}
static int nsid;
ssize_t send(int s, const void *buf, size_t len, int flags) {
	const struct nlmsghdr *h = buf; const struct rtattr *a = (void *)((char *)buf + NLMSG_HDRLEN + 4);
	struct ns n; (void)s; (void)flags;
	nsid = a->rta_type == NETNSA_FD && describe(*(int *)RTA_DATA(a), &n) ? n.id : -1;
	return h->nlmsg_len ? (ssize_t)len : -1;
}
ssize_t recv(int s, void *buf, size_t len, int flags) {
	struct { struct nlmsghdr h; int g; struct rtattr a; int id; } m = {{28, RTM_NEWNSID, 0, 0, 0}, 0, {8, NETNSA_NSID}, nsid};
	(void)s; (void)flags;
	if (len > sizeof m) len = sizeof m;
	memcpy(buf, &m, len);
	return len;
}
