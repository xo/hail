// The recorder of the golden files loads this library into ss of iproute2
// with LD_PRELOAD. It answers a request of sock_diag from the file
// FAMILY.PROTOCOL in the folder $SS_TEST_DUMPS, so that the reference sees the
// sockets of the test and not those of the host. It applies the mask of the
// states as the kernel does. It is not part of hail.
#define _GNU_SOURCE
#include <dlfcn.h>
#include <errno.h>
#include <linux/netlink.h>
#include <netinet/in.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>

static int diag = -1;
static char dump[1 << 20];
static size_t size, pos;

#define NEXT(name) \
	static __typeof__(name) *next; \
	if (!next) next = (__typeof__(name) *)dlsym(RTLD_NEXT, #name)

int socket(int domain, int type, int protocol) {
	NEXT(socket);
	int fd = next(domain, type, protocol);
	if (domain == AF_NETLINK && protocol == NETLINK_SOCK_DIAG) diag = fd;
	return fd;
}

// wanted reports whether the mask of states of a request asks for the message
// at p. The kernel gives a socket of TCP that is only bound as closed, and
// chooses the associations of SCTP by the states that are not those of an end
// point. The function wanted of ss_test.go does the same.
static int wanted(const char *p, int protocol, unsigned mask) {
	const unsigned char *body = NLMSG_DATA((const struct nlmsghdr *)p);
	int state;
	switch (body[0]) {
	case AF_INET:
	case AF_INET6:
		state = body[1];
		break;
	case AF_UNIX:
	case AF_VSOCK:
		state = body[2];
		break;
	default:
		return 1;
	}
	if (protocol == IPPROTO_SCTP && state != 10) return (mask & ~(1u << 10 | 1u << 7)) != 0;
	if (protocol == IPPROTO_TCP && state == 7 && mask >> 13 & 1) return 1;
	return state < 32 && mask >> state & 1;
}

static ssize_t load(const struct iovec *v, size_t count) {
	char request[4096] = {0};
	size_t sent = 0;
	for (size_t i = 0; i < count; i++) {
		if (v[i].iov_len > sizeof request - sent) return -1;
		memcpy(request + sent, v[i].iov_base, v[i].iov_len);
		sent += v[i].iov_len;
	}
	const struct nlmsghdr *req = (const void *)request;
	const unsigned char *body = NLMSG_DATA(req);
	int protocol = body[1];
	if (body[0] == AF_INET || body[0] == AF_INET6) {
		// MPTCP has a number of more than 8 bits, in the attribute 3 after the
		// 56 bytes of the request.
		for (size_t p = NLMSG_HDRLEN + 56; p + 8 <= sent;) {
			const struct nlattr *a = (const void *)(request + p);
			if (a->nla_type == 3) protocol = *(const int *)(a + 1);
			if (a->nla_len < 4) break;
			p += NLA_ALIGN(a->nla_len);
		}
	}
	char name[4096];
	snprintf(name, sizeof name, "%s/%d.%d", getenv("SS_TEST_DUMPS"), body[0], protocol);
	size = pos = 0;
	FILE *f = fopen(name, "r");
	if (f) {
		size = fread(dump, 1, sizeof dump - 64, f);
		fclose(f);
	}
	unsigned mask = *(const unsigned *)(body + 4);
	size_t kept = 0;
	for (size_t p = 0; p < size;) {
		size_t n = NLMSG_ALIGN(((struct nlmsghdr *)(dump + p))->nlmsg_len);
		if (wanted(dump + p, protocol, mask)) {
			memmove(dump + kept, dump + p, n);
			kept += n;
		}
		p += n;
	}
	size = kept;
	struct nlmsghdr *end = (void *)(dump + size);
	memset(end, 0, 20);
	end->nlmsg_len = 20;
	end->nlmsg_type = NLMSG_DONE;
	end->nlmsg_flags = NLM_F_MULTI;
	size += 20;
	struct sockaddr_nl self = {0};
	socklen_t len = sizeof self;
	getsockname(diag, (void *)&self, &len);
	for (size_t p = 0; p < size;) {
		struct nlmsghdr *m = (void *)(dump + p);
		m->nlmsg_seq = req->nlmsg_seq;
		m->nlmsg_pid = self.nl_pid;
		p += NLMSG_ALIGN(m->nlmsg_len);
	}
	return sent;
}

ssize_t sendmsg(int fd, const struct msghdr *m, int flags) {
	NEXT(sendmsg);
	return fd == diag ? load(m->msg_iov, m->msg_iovlen) : next(fd, m, flags);
}

ssize_t send(int fd, const void *buf, size_t n, int flags) {
	NEXT(send);
	struct iovec v = {(void *)buf, n};
	return fd == diag ? load(&v, 1) : next(fd, buf, n, flags);
}

ssize_t recvmsg(int fd, struct msghdr *m, int flags) {
	NEXT(recvmsg);
	if (fd != diag) return next(fd, m, flags);
	if (pos >= size) {
		errno = EAGAIN;
		return -1;
	}
	size_t n = NLMSG_ALIGN(((struct nlmsghdr *)(dump + pos))->nlmsg_len);
	if (n > size - pos) n = size - pos;
	if (m->msg_name) {
		memset(m->msg_name, 0, sizeof(struct sockaddr_nl));
		((struct sockaddr_nl *)m->msg_name)->nl_family = AF_NETLINK;
	}
	m->msg_flags = 0;
	size_t c = m->msg_iov[0].iov_len < n ? m->msg_iov[0].iov_len : n;
	if (c < n && (flags & MSG_TRUNC)) m->msg_flags |= MSG_TRUNC;
	memcpy(m->msg_iov[0].iov_base, dump + pos, c);
	if (!(flags & MSG_PEEK)) pos += n;
	return (flags & MSG_TRUNC) ? n : c;
}

ssize_t recv(int fd, void *buf, size_t n, int flags) {
	NEXT(recv);
	if (fd != diag) return next(fd, buf, n, flags);
	struct iovec v = {buf, n};
	struct msghdr m = {0};
	m.msg_iov = &v;
	m.msg_iovlen = 1;
	return recvmsg(fd, &m, flags);
}
