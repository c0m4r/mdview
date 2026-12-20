// Process sandbox for mdview: Landlock + PR_SET_NO_NEW_PRIVS.
//
// Landlock (like prctl) restricts the calling thread and the threads it
// creates afterwards. The domain is therefore created from an ELF
// constructor, which runs before the Go runtime and GTK start any thread, so
// every thread of the process inherits it. On kernels that support it
// LANDLOCK_RESTRICT_SELF_TSYNC is requested as well.
//
// Before the domain is created, a small helper process is forked. It stays
// outside the sandbox and performs the one operation the viewer needs but
// must not be able to do itself: handing an http(s)/mailto link to xdg-open
// (so the browser is not started inside the sandbox). Requests are validated
// by the helper against a fixed policy.
//
// It also opens documents the viewer may read but cannot reach itself, see
// below.
//
// Reading is limited too. Landlock rules allow a folder with everything
// beneath it and cannot make exceptions, so the home folder is never allowed
// as a whole: its visible entries (documents) are allowed one by one, and of
// the hidden ones (~/.ssh, ~/.gnupg, ~/.config, ...) only the settings GTK
// needs to draw the window. A rule for a file follows that file, not its
// name, so a document directly in the home folder that is created or
// replaced later (editors save by replacing) is opened by the helper, which
// applies the same policy by name.
//
// The constructor only acts in binaries that define mdview_sandbox_enabled
// (the mdview executable), so test binaries are never sandboxed.

#define _GNU_SOURCE
#include "sandbox.h"

#include <dirent.h>
#include <linux/audit.h>
#include <linux/filter.h>
#include <linux/seccomp.h>
#include <sched.h>
#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <pthread.h>
#include <signal.h>
#include <spawn.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <strings.h>
#include <sys/auxv.h>
#include <sys/prctl.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/syscall.h>
#include <sys/uio.h>
#include <unistd.h>

extern char **environ;
extern int mdview_sandbox_enabled __attribute__((weak));

/* Landlock UAPI, defined locally so older kernel headers still build. */
#ifndef __NR_landlock_create_ruleset
#define __NR_landlock_create_ruleset 444
#endif
#ifndef __NR_landlock_add_rule
#define __NR_landlock_add_rule 445
#endif
#ifndef __NR_landlock_restrict_self
#define __NR_landlock_restrict_self 446
#endif

#define LL_CREATE_RULESET_VERSION (1U << 0)
#define LL_RULE_PATH_BENEATH 1
#define LL_RULE_NET_PORT 2
#define LL_RESTRICT_SELF_TSYNC (1U << 3)

#define FS_EXECUTE (1ULL << 0)
#define FS_WRITE_FILE (1ULL << 1)
#define FS_READ_FILE (1ULL << 2)
#define FS_READ_DIR (1ULL << 3)
#define FS_REMOVE_DIR (1ULL << 4)
#define FS_REMOVE_FILE (1ULL << 5)
#define FS_MAKE_CHAR (1ULL << 6)
#define FS_MAKE_DIR (1ULL << 7)
#define FS_MAKE_REG (1ULL << 8)
#define FS_MAKE_SOCK (1ULL << 9)
#define FS_MAKE_FIFO (1ULL << 10)
#define FS_MAKE_BLOCK (1ULL << 11)
#define FS_MAKE_SYM (1ULL << 12)
#define FS_REFER (1ULL << 13)
#define FS_TRUNCATE (1ULL << 14)
#define FS_IOCTL_DEV (1ULL << 15)
#define FS_RESOLVE_UNIX (1ULL << 16)

#define FS_FILE_RIGHTS (FS_EXECUTE | FS_WRITE_FILE | FS_READ_FILE | FS_TRUNCATE | FS_IOCTL_DEV | FS_RESOLVE_UNIX)
#define FS_RO (FS_READ_FILE | FS_READ_DIR)

#define NET_BIND_TCP (1ULL << 0)
#define NET_CONNECT_TCP (1ULL << 1)
#define NET_BIND_UDP (1ULL << 2)
#define NET_CONNECT_SEND_UDP (1ULL << 3)

#define SCOPE_ABSTRACT_UNIX_SOCKET (1ULL << 0)
#define SCOPE_SIGNAL (1ULL << 1)

struct ll_ruleset_attr {
    uint64_t handled_access_fs;
    uint64_t handled_access_net;
    uint64_t scoped;
};

struct ll_path_beneath_attr {
    uint64_t allowed_access;
    int32_t parent_fd;
} __attribute__((packed));

struct ll_net_port_attr {
    uint64_t allowed_access;
    uint64_t port;
};

static mdview_sandbox_status g_status;
static int g_broker_fd = -1;
/* Private TMPDIR inside $XDG_RUNTIME_DIR: GTK's image loading (gdk-pixbuf
 * with glycin) writes temporary files. The helper removes it on exit. */
static char g_private_tmp[PATH_MAX];
static pthread_mutex_t g_broker_lock = PTHREAD_MUTEX_INITIALIZER;

/* Canonical path of the home folder, "" if there is none. Like g_docs it is
 * set before the helper is forked, so both processes apply the same policy. */
static char g_home[PATH_MAX];
/* XDG base directories that lie in the home folder without being hidden
 * (unusual): they hold the data of other programs, not documents. */
static char g_xdg_private[4][PATH_MAX];
/* Canonical paths named on the command line. */
#define MAX_DOCS 16
static char *g_docs[MAX_DOCS];
static int g_ndocs;
/* An X11 display reached over TCP is the only use of network sockets. */
static int g_x11_tcp;

const mdview_sandbox_status *mdview_sandbox_get_status(void) { return &g_status; }

static void set_error(const char *what, int err) {
    if (g_status.error[0] == '\0') {
        snprintf(g_status.error, sizeof(g_status.error), "%s: %s", what, strerror(err));
    }
}

/* ---------------------------------------------------------------------------
 * Policies (shared by the helper and by the Go side for early feedback)
 * ------------------------------------------------------------------------- */

int mdview_url_allowed(const char *url) {
    if (url == NULL) {
        return EINVAL;
    }
    size_t len = strlen(url);
    if (len == 0 || len >= 8192) {
        return EINVAL;
    }
    if (strncasecmp(url, "http://", 7) != 0 && strncasecmp(url, "https://", 8) != 0 &&
        strncasecmp(url, "mailto:", 7) != 0) {
        return EPERM;
    }
    for (const unsigned char *c = (const unsigned char *)url; *c; c++) {
        if (*c <= 0x20 || *c == 0x7f) {
            return EINVAL;
        }
    }
    return 0;
}

int mdview_x11_tcp_port(const char *display) {
    if (display == NULL || display[0] == '\0' || display[0] == ':' || strchr(display, '/') != NULL) {
        return -1;
    }
    const char *colon = strrchr(display, ':');
    if (colon == NULL || colon == display) {
        return -1;
    }
    if ((size_t)(colon - display) == 4 && strncmp(display, "unix", 4) == 0) {
        return -1;
    }
    char *end = NULL;
    long n = strtol(colon + 1, &end, 10);
    if (end == colon + 1 || n < 0 || n > 59535 || (*end != '\0' && *end != '.')) {
        return -1;
    }
    return 6000 + (int)n;
}

/* Returns the part of path below dir ("" if they are the same folder), or
 * NULL if path is not inside dir. Both must be canonical. */
static const char *path_below(const char *path, const char *dir) {
    size_t n = strlen(dir);
    if (n == 1) {
        return path + 1; /* dir is "/" */
    }
    if (strncmp(path, dir, n) != 0) {
        return NULL;
    }
    if (path[n] == '\0') {
        return path + n;
    }
    return path[n] == '/' ? path + n + 1 : NULL;
}

/* Reports whether a canonical path is the home folder or a folder around
 * it. Such a folder is never readable as a whole. */
static int contains_home(const char *path) { return g_home[0] != '\0' && path_below(g_home, path) != NULL; }

/* Reports whether a canonical path lies in a part of the home folder that
 * holds settings, keys and data of programs rather than documents: a hidden
 * top-level entry (~/.ssh, ~/.config, ~/.mozilla...), the data of snap
 * packages or an XDG base directory. */
static int in_private_home(const char *path) {
    const char *rel = g_home[0] != '\0' ? path_below(path, g_home) : NULL;
    if (rel == NULL) {
        return 0;
    }
    if (rel[0] == '.' || (strncmp(rel, "snap", 4) == 0 && (rel[4] == '\0' || rel[4] == '/'))) {
        return 1;
    }
    for (size_t i = 0; i < sizeof(g_xdg_private) / sizeof(g_xdg_private[0]); i++) {
        const char *x = g_xdg_private[i];
        if (x[0] != '\0' && (path_below(path, x) != NULL || path_below(x, path) != NULL)) {
            return 1;
        }
    }
    return 0;
}

/* Splits a canonical path into its folder and its name. */
static int split_path(const char *path, char *dir, size_t cap, const char **name) {
    const char *slash = strrchr(path, '/');
    if (path[0] != '/' || slash[1] == '\0' || (size_t)(slash - path) >= cap) {
        return 0;
    }
    size_t n = slash == path ? 1 : (size_t)(slash - path);
    memcpy(dir, path, n);
    dir[n] = '\0';
    *name = slash + 1;
    return 1;
}

/* ---------------------------------------------------------------------------
 * Helper process
 * ------------------------------------------------------------------------- */

#define BROKER_MAGIC 0x6d647662u /* "mdvb" */
#define OP_OPEN_URL 1u
#define OP_OPEN_DOCUMENT 2u

struct broker_req {
    uint32_t magic;
    uint32_t op;
    uint32_t arg_len;
};

static int read_full(int fd, void *buf, size_t len) {
    char *p = buf;
    while (len > 0) {
        ssize_t n = recv(fd, p, len, 0);
        if (n < 0 && errno == EINTR) {
            continue;
        }
        if (n <= 0) {
            return -1;
        }
        p += n;
        len -= (size_t)n;
    }
    return 0;
}

static int write_full(int fd, const void *buf, size_t len) {
    const char *p = buf;
    while (len > 0) {
        ssize_t n = send(fd, p, len, MSG_NOSIGNAL);
        if (n < 0 && errno == EINTR) {
            continue;
        }
        if (n <= 0) {
            return -1;
        }
        p += n;
        len -= (size_t)n;
    }
    return 0;
}

static int broker_open_url(const char *url) {
    int rc = mdview_url_allowed(url);
    if (rc != 0) {
        return rc;
    }
    posix_spawn_file_actions_t fa;
    posix_spawnattr_t attr;
    sigset_t def;
    posix_spawn_file_actions_init(&fa);
    posix_spawn_file_actions_addopen(&fa, 0, "/dev/null", O_RDONLY, 0);
    posix_spawnattr_init(&attr);
    sigemptyset(&def);
    sigaddset(&def, SIGCHLD);
    posix_spawnattr_setsigdefault(&attr, &def);
    posix_spawnattr_setflags(&attr, POSIX_SPAWN_SETSIGDEF);
    sigaddset(&def, SIGINT);
    sigaddset(&def, SIGTERM);
    sigaddset(&def, SIGHUP);
    sigaddset(&def, SIGQUIT);
    sigaddset(&def, SIGPIPE);
    posix_spawnattr_setsigdefault(&attr, &def);
    char *argv[] = {(char *)"xdg-open", (char *)url, NULL};
    pid_t pid;
    rc = posix_spawnp(&pid, "xdg-open", &fa, &attr, argv, environ);
    posix_spawn_file_actions_destroy(&fa);
    posix_spawnattr_destroy(&attr);
    return rc;
}

/* Removes the private temporary directory. Nothing in it can be a symlink
 * or a hard link to an outside file: the sandbox grants neither. */
static void remove_tree(const char *path, int depth) {
    DIR *d = depth < 8 ? opendir(path) : NULL;
    if (d != NULL) {
        for (struct dirent *e; (e = readdir(d)) != NULL;) {
            if (strcmp(e->d_name, ".") == 0 || strcmp(e->d_name, "..") == 0) {
                continue;
            }
            char child[PATH_MAX];
            struct stat st;
            if (snprintf(child, sizeof(child), "%s/%s", path, e->d_name) >= (int)sizeof(child)) {
                continue;
            }
            if (lstat(child, &st) == 0 && S_ISDIR(st.st_mode)) {
                remove_tree(child, depth + 1);
            } else {
                unlink(child);
            }
        }
        closedir(d);
    }
    rmdir(path);
}

static void broker_exit(void) __attribute__((noreturn));
static void broker_exit(void) {
    if (g_private_tmp[0] != '\0') {
        remove_tree(g_private_tmp, 0);
    }
    _exit(0);
}

/* Opens a document for the viewer. Only two kinds of files qualify, both
 * of which the viewer may read but loses access to when the file is
 * replaced: files named on the command line and visible files directly in
 * the home folder. The policy applies to where the file really is, whatever
 * links lead there. */
static int broker_open_document(const char *path, int *out) {
    char real[PATH_MAX], dir[PATH_MAX];
    const char *name;
    if (realpath(path, real) == NULL || !split_path(real, dir, sizeof(dir), &name)) {
        return EACCES;
    }
    int allowed = g_home[0] != '\0' && strcmp(dir, g_home) == 0 && !in_private_home(real);
    for (int i = 0; !allowed && i < g_ndocs; i++) {
        allowed = strcmp(real, g_docs[i]) == 0;
    }
    struct stat st;
    if (!allowed || lstat(real, &st) != 0 || !S_ISREG(st.st_mode)) {
        return EACCES;
    }
    int fd = open(real, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_NOCTTY | O_CLOEXEC);
    if (fd < 0) {
        return EACCES;
    }
    if (fstat(fd, &st) != 0 || !S_ISREG(st.st_mode)) {
        close(fd);
        return EACCES;
    }
    *out = fd;
    return 0;
}

/* Sends the status of a request and, with pass >= 0, a file descriptor. */
static void broker_reply(int fd, int32_t status, int pass) {
    struct iovec iov = {&status, sizeof(status)};
    union {
        char buf[CMSG_SPACE(sizeof(int))];
        struct cmsghdr align;
    } control;
    struct msghdr msg;
    memset(&msg, 0, sizeof(msg));
    memset(&control, 0, sizeof(control));
    msg.msg_iov = &iov;
    msg.msg_iovlen = 1;
    if (pass >= 0) {
        msg.msg_control = control.buf;
        msg.msg_controllen = sizeof(control.buf);
        struct cmsghdr *c = CMSG_FIRSTHDR(&msg);
        c->cmsg_level = SOL_SOCKET;
        c->cmsg_type = SCM_RIGHTS;
        c->cmsg_len = CMSG_LEN(sizeof(int));
        memcpy(CMSG_DATA(c), &pass, sizeof(int));
    }
    ssize_t n;
    do {
        n = sendmsg(fd, &msg, MSG_NOSIGNAL);
    } while (n < 0 && errno == EINTR);
    if (n != (ssize_t)sizeof(status)) {
        broker_exit();
    }
}

static void broker_main(int fd, pid_t parent) __attribute__((noreturn));
static void broker_main(int fd, pid_t parent) {
    /* The helper exits (and cleans up) when the viewer closes its end of
     * the socket, which the kernel also does if the viewer is killed. */
    if (getppid() != parent) {
        broker_exit();
    }
    prctl(PR_SET_NAME, "mdview-helper");
    signal(SIGCHLD, SIG_IGN); /* reap xdg-open automatically */
    signal(SIGPIPE, SIG_IGN);
    /* Ctrl+C in a terminal reaches the whole process group; outlive the
     * viewer just long enough to clean up when its socket closes. */
    signal(SIGINT, SIG_IGN);
    signal(SIGTERM, SIG_IGN);
    signal(SIGHUP, SIG_IGN);
    signal(SIGQUIT, SIG_IGN);
    if (fd != 3) {
        dup2(fd, 3);
        close(fd);
        fd = 3;
    }
    fcntl(fd, F_SETFD, FD_CLOEXEC);
#ifdef SYS_close_range
    syscall(SYS_close_range, 4U, ~0U, 0U);
#endif

    for (;;) {
        struct broker_req req;
        if (read_full(fd, &req, sizeof(req)) != 0 || req.magic != BROKER_MAGIC ||
            (req.op != OP_OPEN_URL && req.op != OP_OPEN_DOCUMENT)) {
            broker_exit();
        }
        if (req.arg_len == 0 || req.arg_len >= 8192) {
            broker_exit();
        }
        char *arg = malloc(req.arg_len + 1);
        if (arg == NULL || read_full(fd, arg, req.arg_len) != 0) {
            broker_exit();
        }
        arg[req.arg_len] = '\0';
        if (strlen(arg) != req.arg_len) {
            broker_exit(); /* embedded NUL */
        }
        if (req.op == OP_OPEN_URL) {
            broker_reply(fd, broker_open_url(arg), -1);
        } else {
            int doc = -1;
            int32_t status = broker_open_document(arg, &doc);
            broker_reply(fd, status, doc);
            if (doc >= 0) {
                close(doc);
            }
        }
        free(arg);
    }
}

static void start_broker(void) {
    int sv[2];
    if (socketpair(AF_UNIX, SOCK_STREAM | SOCK_CLOEXEC, 0, sv) != 0) {
        set_error("helper socket", errno);
        return;
    }
    pid_t parent = getpid();
    pid_t pid = fork();
    if (pid < 0) {
        set_error("helper fork", errno);
        close(sv[0]);
        close(sv[1]);
        return;
    }
    if (pid == 0) {
        close(sv[0]);
        broker_main(sv[1], parent);
    }
    close(sv[1]);
    g_broker_fd = sv[0];
    g_status.broker = 1;
}

static void stop_broker(void) {
    if (g_broker_fd >= 0) {
        close(g_broker_fd); /* the helper exits on EOF */
        g_broker_fd = -1;
    }
    g_status.broker = 0;
}

/* Reads the status of a request and the file descriptor sent with it, if
 * any (*passed is -1 otherwise). */
static int read_reply(int fd, int32_t *status, int *passed) {
    char *p = (char *)status;
    size_t left = sizeof(*status);
    *passed = -1;
    while (left > 0) {
        struct iovec iov = {p, left};
        union {
            char buf[CMSG_SPACE(sizeof(int))];
            struct cmsghdr align;
        } control;
        struct msghdr msg;
        memset(&msg, 0, sizeof(msg));
        msg.msg_iov = &iov;
        msg.msg_iovlen = 1;
        msg.msg_control = control.buf;
        msg.msg_controllen = sizeof(control.buf);
        ssize_t n = recvmsg(fd, &msg, MSG_CMSG_CLOEXEC);
        if (n < 0 && errno == EINTR) {
            continue;
        }
        for (struct cmsghdr *c = n >= 0 ? CMSG_FIRSTHDR(&msg) : NULL; c != NULL; c = CMSG_NXTHDR(&msg, c)) {
            if (c->cmsg_level == SOL_SOCKET && c->cmsg_type == SCM_RIGHTS && c->cmsg_len == CMSG_LEN(sizeof(int))) {
                if (*passed >= 0) {
                    close(*passed);
                }
                memcpy(passed, CMSG_DATA(c), sizeof(int));
            }
        }
        if (n <= 0) {
            if (*passed >= 0) {
                close(*passed);
                *passed = -1;
            }
            return -1;
        }
        p += n;
        left -= (size_t)n;
    }
    return 0;
}

/* Sends a request to the helper. A file descriptor in the reply is stored
 * in *passed, if the caller expects one. */
static int broker_request(uint32_t op, const char *arg, int *passed) {
    if (arg == NULL) {
        return EINVAL;
    }
    pthread_mutex_lock(&g_broker_lock);
    int rc = 0, got = -1;
    if (g_broker_fd < 0) {
        rc = ENOTCONN;
        goto out;
    }
    struct broker_req req = {BROKER_MAGIC, op, (uint32_t)strlen(arg)};
    int32_t status = 0;
    if (write_full(g_broker_fd, &req, sizeof(req)) != 0 || write_full(g_broker_fd, arg, req.arg_len) != 0 ||
        read_reply(g_broker_fd, &status, &got) != 0) {
        goto broken;
    }
    rc = status;
    if (passed != NULL && rc == 0 && got >= 0) {
        *passed = got;
        got = -1;
    } else if (passed != NULL && rc == 0) {
        rc = EIO;
    }
    if (got >= 0) {
        close(got);
    }
    goto out;
broken:
    stop_broker();
    rc = EPIPE;
out:
    pthread_mutex_unlock(&g_broker_lock);
    return rc;
}

int mdview_broker_open_url(const char *url) {
    int rc = mdview_url_allowed(url);
    return rc != 0 ? rc : broker_request(OP_OPEN_URL, url, NULL);
}

int mdview_broker_open_document(const char *path, int *fd) {
    size_t len = path != NULL ? strlen(path) : 0;
    if (fd == NULL || len == 0 || len >= PATH_MAX || path[0] != '/') {
        return EINVAL;
    }
    return broker_request(OP_OPEN_DOCUMENT, path, fd);
}

/* ---------------------------------------------------------------------------
 * Landlock ruleset
 * ------------------------------------------------------------------------- */

static uint64_t g_handled_fs;

static void add_path_rule(int ruleset, const char *path, uint64_t access) {
    if (path == NULL || path[0] != '/' || strcmp(path, "/") == 0) {
        return; /* never grant the whole filesystem by accident */
    }
    int fd = open(path, O_PATH | O_CLOEXEC);
    if (fd < 0) {
        return; /* missing paths are expected */
    }
    struct stat st;
    char real[PATH_MAX];
    if (fstat(fd, &st) == 0 && !S_ISDIR(st.st_mode)) {
        access &= FS_FILE_RIGHTS;
    } else if ((access & ~FS_READ_DIR) != 0 && (realpath(path, real) == NULL || contains_home(real))) {
        /* Whatever the caller and the links on the way: on the home folder
         * and the folders around it nothing but listing is ever allowed. */
        close(fd);
        return;
    }
    access &= g_handled_fs;
    if (access != 0) {
        struct ll_path_beneath_attr attr = {access, fd};
        if (syscall(__NR_landlock_add_rule, ruleset, LL_RULE_PATH_BENEATH, &attr, 0) != 0) {
            g_status.rule_errors++;
        }
    }
    close(fd);
}

static void add_joined_rule(int ruleset, const char *base, const char *rel, uint64_t access) {
    char path[PATH_MAX];
    if (base != NULL && base[0] == '/' && snprintf(path, sizeof(path), "%s/%s", base, rel) < (int)sizeof(path)) {
        add_path_rule(ruleset, path, access);
    }
}

/* Grants access beneath path, but not to the home folder if it lies inside:
 * that one has rules of its own (add_home_rules). A Landlock rule cannot
 * leave out a folder, so the folders around the home folder are then granted
 * one by one. */
static void add_tree_rule(int ruleset, const char *path, uint64_t access) {
    char real[PATH_MAX];
    if (path == NULL || path[0] != '/' || realpath(path, real) == NULL) {
        return; /* missing paths are expected */
    }
    if (!contains_home(real)) {
        add_path_rule(ruleset, real, access);
        return;
    }
    DIR *d = strcmp(real, g_home) != 0 ? opendir(real) : NULL;
    if (d == NULL) {
        return;
    }
    add_path_rule(ruleset, real, access & FS_READ_DIR);
    for (struct dirent *e; (e = readdir(d)) != NULL;) {
        char child[PATH_MAX], target[PATH_MAX];
        struct stat st;
        if (strcmp(e->d_name, ".") == 0 || strcmp(e->d_name, "..") == 0 ||
            snprintf(child, sizeof(child), "%s/%s", strcmp(real, "/") == 0 ? "" : real, e->d_name) >= (int)sizeof(child) ||
            lstat(child, &st) != 0) {
            continue;
        }
        if (S_ISLNK(st.st_mode)) {
            if (realpath(child, target) != NULL && !contains_home(target) && !in_private_home(target)) {
                add_path_rule(ruleset, target, access);
            }
        } else if (contains_home(child)) {
            add_tree_rule(ruleset, child, access); /* one step closer to the home folder */
        } else {
            add_path_rule(ruleset, child, access);
        }
    }
    closedir(d);
}

/* The home folder: its visible entries are documents and readable, its
 * hidden ones are not (see add_settings_rules for the exceptions). Folders
 * can be listed everywhere, which the file dialog needs; that shows names,
 * not contents. */
static void add_home_rules(int ruleset) {
    DIR *d = g_home[0] != '\0' ? opendir(g_home) : NULL;
    if (d == NULL) {
        return;
    }
    add_path_rule(ruleset, g_home, FS_READ_DIR);
    for (struct dirent *e; (e = readdir(d)) != NULL;) {
        char child[PATH_MAX], real[PATH_MAX];
        if (e->d_name[0] == '.' || snprintf(child, sizeof(child), "%s/%s", g_home, e->d_name) >= (int)sizeof(child) ||
            realpath(child, real) == NULL) {
            continue;
        }
        /* real differs from child for links, which must not lead around
         * the policy. */
        if (!contains_home(real) && !in_private_home(real)) {
            add_path_rule(ruleset, real, FS_RO);
        }
    }
    closedir(d);
}

static void add_items(int ruleset, const char *base, const char *const *items) {
    for (; *items != NULL; items++) {
        add_joined_rule(ruleset, base, *items, FS_RO);
    }
}

/* What GTK, GLib and fontconfig read from the per-user folders to draw the
 * window: themes, icons, fonts, their caches and the GTK settings. */
static const char *const config_items[] = {"gtk-3.0", "fontconfig", "dconf", "glib-2.0", "user-dirs.dirs", "XCompose", NULL};
static const char *const data_items[] = {"fonts",    "icons",   "themes",         "mime",                "pixmaps", "dconf",
                                         "glib-2.0", "gtk-3.0", "glycin-loaders", "recently-used.xbel", NULL};
static const char *const cache_items[] = {"fontconfig", "gtk-3.0", NULL};
static const char *const home_items[] = {".fonts",  ".fonts.conf", ".fonts.conf.d", ".fontconfig", ".icons",        ".cursors",
                                         ".themes", ".XCompose",   ".Xdefaults",    ".Xauthority", ".gtk-bookmarks", NULL};

/* Adds the folders of an XDG search path. Those in the private part of the
 * home folder are limited to the given items. */
static void add_xdg_list(int ruleset, const char *list, const char *const *items) {
    char *copy = list != NULL ? strdup(list) : NULL, *save = NULL;
    for (char *p = copy ? strtok_r(copy, ":", &save) : NULL; p; p = strtok_r(NULL, ":", &save)) {
        char real[PATH_MAX];
        if (p[0] != '/' || realpath(p, real) == NULL) {
            continue;
        }
        if (in_private_home(real)) {
            add_items(ruleset, real, items);
        } else {
            add_tree_rule(ruleset, real, FS_RO);
        }
    }
    free(copy);
}

static void add_xdg_home(int ruleset, const char *var, const char *fallback, const char *const *items) {
    const char *dir = getenv(var);
    if (dir != NULL && dir[0] == '/') {
        add_items(ruleset, dir, items);
    } else if (g_home[0] != '\0') {
        char path[PATH_MAX];
        if (snprintf(path, sizeof(path), "%s/%s", g_home, fallback) < (int)sizeof(path)) {
            add_items(ruleset, path, items);
        }
    }
}

static void add_settings_rules(int ruleset) {
    add_xdg_home(ruleset, "XDG_CONFIG_HOME", ".config", config_items);
    add_xdg_home(ruleset, "XDG_DATA_HOME", ".local/share", data_items);
    add_xdg_home(ruleset, "XDG_CACHE_HOME", ".cache", cache_items);
    if (g_home[0] != '\0') {
        add_items(ruleset, g_home, home_items);
    }
    add_xdg_list(ruleset, getenv("XDG_DATA_DIRS"), data_items);
    add_xdg_list(ruleset, getenv("XDG_CONFIG_DIRS"), config_items);
    add_path_rule(ruleset, getenv("XAUTHORITY"), FS_READ_FILE);
}

/* A file named on the command line is readable together with its folder, so
 * that links to the documents next to it work. Where that would open too
 * much - the home folder, a folder around it or its private part - only the
 * file itself is. */
static void add_document_rule(int ruleset, const char *path) {
    char dir[PATH_MAX];
    const char *name;
    struct stat st;
    if (stat(path, &st) != 0) {
        return;
    }
    if (S_ISDIR(st.st_mode)) {
        if (!in_private_home(path)) {
            add_path_rule(ruleset, path, FS_RO);
        }
    } else if (!split_path(path, dir, sizeof(dir), &name) || strcmp(dir, "/") == 0 || contains_home(dir) ||
               in_private_home(dir)) {
        add_path_rule(ruleset, path, FS_READ_FILE);
    } else {
        add_path_rule(ruleset, dir, FS_RO);
    }
}

/* Finds the ELF interpreter (ld.so) of this process: executing any dynamic
 * binary needs execute access to it. */
static int find_interpreter(char *out, size_t cap) {
    unsigned long base = getauxval(AT_BASE);
    FILE *maps = base != 0 ? fopen("/proc/self/maps", "re") : NULL;
    int found = 0;
    if (maps == NULL) {
        return 0;
    }
    char line[PATH_MAX + 128];
    while (!found && fgets(line, sizeof(line), maps) != NULL) {
        unsigned long start = 0;
        char *path = strchr(line, '/');
        if (sscanf(line, "%lx-", &start) == 1 && start == base && path != NULL) {
            path[strcspn(path, "\n")] = '\0';
            found = snprintf(out, cap, "%s", path) < (int)cap;
        }
    }
    fclose(maps);
    return found;
}

static int count_threads(void) {
    DIR *d = opendir("/proc/self/task");
    if (d == NULL) {
        return -1;
    }
    int n = 0;
    for (struct dirent *e; (e = readdir(d)) != NULL;) {
        if (e->d_name[0] != '.') {
            n++;
        }
    }
    closedir(d);
    return n;
}

static int gtk_uses_wayland(void) {
    const char *backend = getenv("GDK_BACKEND");
    if (getenv("WAYLAND_DISPLAY") == NULL && getenv("WAYLAND_SOCKET") == NULL) {
        return 0;
    }
    return backend == NULL || backend[0] == '\0' || backend[0] == '*' || strncmp(backend, "wayland", 7) == 0;
}

static void apply_landlock(int abi) {
    struct ll_ruleset_attr attr = {0, 0, 0};
    size_t attr_size = sizeof(uint64_t);

    attr.handled_access_fs = FS_EXECUTE | FS_WRITE_FILE | FS_READ_FILE | FS_READ_DIR | FS_REMOVE_DIR |
                             FS_REMOVE_FILE | FS_MAKE_CHAR | FS_MAKE_DIR | FS_MAKE_REG | FS_MAKE_SOCK |
                             FS_MAKE_FIFO | FS_MAKE_BLOCK | FS_MAKE_SYM;
    if (abi >= 2) {
        attr.handled_access_fs |= FS_REFER;
    }
    if (abi >= 3) {
        attr.handled_access_fs |= FS_TRUNCATE;
    }
    if (abi >= 4) {
        attr.handled_access_net = NET_BIND_TCP | NET_CONNECT_TCP;
        attr_size = 2 * sizeof(uint64_t);
    }
    if (abi >= 5) {
        attr.handled_access_fs |= FS_IOCTL_DEV;
    }
    int wayland = gtk_uses_wayland();
    if (abi >= 6) {
        attr.scoped = SCOPE_SIGNAL;
        /* libxcb does not fall back to the filesystem socket when the
         * abstract one is denied, so only scope abstract sockets when GTK
         * talks Wayland. */
        if (wayland) {
            attr.scoped |= SCOPE_ABSTRACT_UNIX_SOCKET;
        }
        attr_size = 3 * sizeof(uint64_t);
    }
    if (abi >= 9) {
        attr.handled_access_fs |= FS_RESOLVE_UNIX;
    }
    if (abi >= 10) {
        attr.handled_access_net |= NET_BIND_UDP | NET_CONNECT_SEND_UDP;
    }
    g_handled_fs = attr.handled_access_fs;

    int rs = (int)syscall(__NR_landlock_create_ruleset, &attr, attr_size, 0);
    if (rs < 0) {
        set_error("landlock_create_ruleset", errno);
        return;
    }

    const uint64_t w = FS_WRITE_FILE | FS_TRUNCATE;
    static const char *const ro[] = {
        "/usr", "/lib", "/lib32", "/lib64", "/bin", "/sbin", "/etc", "/opt", "/sys", "/tmp",
        "/mnt", "/media", "/run/media", "/srv", "/var/cache/fontconfig", "/var/lib/flatpak/exports",
        "/var/lib/snapd/desktop", "/proc/self", "/proc/stat", "/proc/meminfo", "/proc/cpuinfo",
        "/proc/filesystems", "/dev/urandom", "/dev/random", "/dev/zero",
        /* read by bubblewrap before it tries (and fails) to create namespaces */
        "/proc/sys/kernel/overflowuid", "/proc/sys/kernel/overflowgid", "/proc/sys/user/max_user_namespaces",
    };
    for (size_t i = 0; i < sizeof(ro) / sizeof(ro[0]); i++) {
        add_tree_rule(rs, ro[i], FS_RO);
    }
    add_path_rule(rs, "/dev/null", FS_READ_FILE | w);
    add_path_rule(rs, "/dev/shm", FS_RO | w | FS_MAKE_REG | FS_REMOVE_FILE);

    add_home_rules(rs);
    add_settings_rules(rs);
    for (int i = 0; i < g_ndocs; i++) {
        add_document_rule(rs, g_docs[i]);
    }

    const char *runtime = getenv("XDG_RUNTIME_DIR");
    add_joined_rule(rs, runtime, "dconf", FS_RO | w | FS_MAKE_REG); /* GSettings change notifications */
    if (g_private_tmp[0] != '\0') {
        add_path_rule(rs, g_private_tmp, FS_RO | w | FS_MAKE_REG | FS_REMOVE_FILE | FS_MAKE_DIR | FS_REMOVE_DIR);
    }

    /* GTK decodes icons with glycin, which runs image decoders as child
     * processes (inside this sandbox). They are the only programs that may
     * be started; the ELF interpreter must be executable for that. */
    static const char *const decoders[] = {
        "/usr/lib/glycin-loaders", "/usr/libexec/glycin-loaders", "/usr/lib64/glycin-loaders",
        "/usr/lib/x86_64-linux-gnu/glycin-loaders", "/usr/lib/aarch64-linux-gnu/glycin-loaders",
    };
    for (size_t i = 0; i < sizeof(decoders) / sizeof(decoders[0]); i++) {
        add_path_rule(rs, decoders[i], FS_RO | FS_EXECUTE);
    }
    char interp[PATH_MAX];
    if (find_interpreter(interp, sizeof(interp))) {
        add_path_rule(rs, interp, FS_READ_FILE | FS_EXECUTE);
    }
    /* glycin probes bubblewrap first; it cannot create namespaces here
     * (see install_seccomp) and glycin then falls back as intended. */
    add_path_rule(rs, "/usr/bin/bwrap", FS_READ_FILE | FS_EXECUTE);

    /* Display server sockets are the only UNIX sockets the viewer may reach;
     * the D-Bus session bus in particular stays out of reach. */
    const char *wl = getenv("WAYLAND_DISPLAY");
    if (wl != NULL && wl[0] == '/') {
        add_path_rule(rs, wl, FS_RESOLVE_UNIX);
    } else {
        add_joined_rule(rs, runtime, wl != NULL && wl[0] != '\0' ? wl : "wayland-0", FS_RESOLVE_UNIX);
    }
    add_path_rule(rs, "/tmp/.X11-unix", FS_RESOLVE_UNIX);

    int x11_port = mdview_x11_tcp_port(getenv("DISPLAY"));
    g_x11_tcp = x11_port > 0;
    if (abi >= 4 && x11_port > 0) {
        struct ll_net_port_attr net = {NET_CONNECT_TCP, (uint64_t)x11_port};
        if (syscall(__NR_landlock_add_rule, rs, LL_RULE_NET_PORT, &net, 0) != 0) {
            g_status.rule_errors++;
        }
    }

    unsigned flags = abi >= 8 ? LL_RESTRICT_SELF_TSYNC : 0;
    long rc = syscall(__NR_landlock_restrict_self, rs, flags);
    if (rc != 0 && flags != 0 && errno == EINVAL) {
        flags = 0;
        rc = syscall(__NR_landlock_restrict_self, rs, flags);
    }
    int err = errno;
    close(rs);
    if (rc != 0) {
        set_error("landlock_restrict_self", err);
        return;
    }
    g_status.landlock = 1;
    g_status.home_private = 1;
    g_status.fs_write_blocked = 1;
    g_status.exec_blocked = 1;
    g_status.net_tcp = abi >= 4;
    g_status.net_udp = abi >= 10;
    g_status.unix_sockets = abi >= 9;
    g_status.abstract_unix = abi >= 6 && wayland;
    g_status.signals = abi >= 6;
    if (flags & LL_RESTRICT_SELF_TSYNC) {
        g_status.all_threads = 1;
    }
}

/* ---------------------------------------------------------------------------
 * seccomp: no user namespaces, no network sockets, less kernel attack surface
 *
 * Unprivileged user namespaces expose a large part of the kernel. Denying
 * them also makes bubblewrap fail in the way glycin recognizes, so glycin
 * runs its image decoders directly (inside this sandbox) instead of failing.
 *
 * Landlock restricts TCP only since ABI 4 and UDP since ABI 10. The viewer
 * needs no network at all, so sockets other than UNIX sockets (the display
 * server and the helper) cannot be created on any kernel.
 * ------------------------------------------------------------------------- */

#if defined(__x86_64__)
#define SB_AUDIT_ARCH AUDIT_ARCH_X86_64
#elif defined(__aarch64__)
#define SB_AUDIT_ARCH AUDIT_ARCH_AARCH64
#endif

#define SB_LOAD(field) BPF_STMT(BPF_LD | BPF_W | BPF_ABS, offsetof(struct seccomp_data, field))
#define SB_RET(v) BPF_STMT(BPF_RET | BPF_K, (v))
#define SB_DENY(nr) BPF_JUMP(BPF_JMP | BPF_JEQ | BPF_K, (nr), 0, 1), SB_RET(SECCOMP_RET_ERRNO | EPERM)

static int install_seccomp(void) {
#ifdef SB_AUDIT_ARCH
    /* An X11 display reached over TCP (ssh -X) needs network sockets; they
     * are then limited by Landlock as far as the kernel can. */
    const uint32_t inet4 = g_x11_tcp ? AF_INET : AF_UNIX, inet6 = g_x11_tcp ? AF_INET6 : AF_UNIX;
    struct sock_filter f[] = {
        SB_LOAD(arch),
        BPF_JUMP(BPF_JMP | BPF_JEQ | BPF_K, SB_AUDIT_ARCH, 1, 0),
        SB_RET(SECCOMP_RET_ERRNO | ENOSYS), /* no 32-bit compat syscalls */
        SB_LOAD(nr),
#ifdef __x86_64__
        BPF_JUMP(BPF_JMP | BPF_JGE | BPF_K, 0x40000000u, 0, 1),
        SB_RET(SECCOMP_RET_ERRNO | ENOSYS), /* no x32 syscalls */
#endif
#ifdef __NR_clone3
        /* clone3 flags cannot be inspected; libc falls back to clone. */
        BPF_JUMP(BPF_JMP | BPF_JEQ | BPF_K, __NR_clone3, 0, 1),
        SB_RET(SECCOMP_RET_ERRNO | ENOSYS),
#endif
#ifdef __NR_io_uring_setup
        SB_DENY(__NR_io_uring_setup),
#endif
        SB_DENY(__NR_bpf),
        SB_DENY(__NR_userfaultfd),
        SB_DENY(__NR_perf_event_open),
        SB_DENY(__NR_keyctl),
        SB_DENY(__NR_add_key),
        SB_DENY(__NR_request_key),
        SB_DENY(__NR_ptrace),
        SB_DENY(__NR_process_vm_readv),
        SB_DENY(__NR_process_vm_writev),
        SB_DENY(__NR_setns),
        BPF_JUMP(BPF_JMP | BPF_JEQ | BPF_K, __NR_socket, 0, 6),
        SB_LOAD(args[0]), /* the address family */
        BPF_JUMP(BPF_JMP | BPF_JEQ | BPF_K, AF_UNIX, 3, 0),
        BPF_JUMP(BPF_JMP | BPF_JEQ | BPF_K, inet4, 2, 0),
        BPF_JUMP(BPF_JMP | BPF_JEQ | BPF_K, inet6, 1, 0),
        SB_RET(SECCOMP_RET_ERRNO | EAFNOSUPPORT),
        SB_RET(SECCOMP_RET_ALLOW),
        BPF_JUMP(BPF_JMP | BPF_JEQ | BPF_K, __NR_unshare, 1, 0),
        BPF_JUMP(BPF_JMP | BPF_JEQ | BPF_K, __NR_clone, 0, 3),
        SB_LOAD(args[0]), /* low 32 bits of the flags (little endian) */
        BPF_JUMP(BPF_JMP | BPF_JSET | BPF_K, CLONE_NEWUSER, 0, 1),
        SB_RET(SECCOMP_RET_ERRNO | EPERM),
        SB_RET(SECCOMP_RET_ALLOW),
    };
    struct sock_fprog prog = {(unsigned short)(sizeof(f) / sizeof(f[0])), f};
    if (syscall(__NR_seccomp, SECCOMP_SET_MODE_FILTER, SECCOMP_FILTER_FLAG_TSYNC, &prog) == 0) {
        return 1;
    }
    if (prctl(PR_SET_SECCOMP, SECCOMP_MODE_FILTER, &prog, 0, 0) == 0) {
        return 1;
    }
    set_error("seccomp", errno);
#endif
    return 0;
}

/* ---------------------------------------------------------------------------
 * Command line (read from /proc because constructors get no arguments on
 * every libc) and initialization
 * ------------------------------------------------------------------------- */

static int parse_bool(const char *v, int *out) {
    static const char *const yes[] = {"1", "t", "T", "true", "TRUE", "True"};
    static const char *const no[] = {"0", "f", "F", "false", "FALSE", "False"};
    for (size_t i = 0; i < 6; i++) {
        if (strcmp(v, yes[i]) == 0) {
            *out = 1;
            return 1;
        }
        if (strcmp(v, no[i]) == 0) {
            *out = 0;
            return 1;
        }
    }
    return 0;
}

/* Mirrors Go's flag package closely enough to find -no-sandbox and the
 * positional arguments, which are stored in g_docs. */
static void parse_cmdline(int *no_sandbox) {
    static char buf[65536];
    int fd = open("/proc/self/cmdline", O_RDONLY | O_CLOEXEC);
    if (fd < 0) {
        return;
    }
    ssize_t len = read(fd, buf, sizeof(buf) - 1);
    close(fd);
    if (len <= 0) {
        return;
    }
    buf[len] = '\0';
    char *arg = buf + strlen(buf) + 1; /* skip argv[0] */
    int positional = 0;
    for (; arg < buf + len; arg += strlen(arg) + 1) {
        if (!positional && strcmp(arg, "--") == 0) {
            positional = 1;
            continue;
        }
        if (!positional && arg[0] == '-' && arg[1] != '\0') {
            const char *name = arg + (arg[1] == '-' ? 2 : 1);
            const char *eq = strchr(name, '=');
            size_t nlen = eq ? (size_t)(eq - name) : strlen(name);
            if (nlen == 10 && strncmp(name, "no-sandbox", 10) == 0) {
                int v = 1;
                if (eq == NULL || parse_bool(eq + 1, &v)) {
                    *no_sandbox = v;
                }
            }
            continue;
        }
        positional = 1;
        if (g_ndocs < MAX_DOCS) {
            char *real = realpath(arg, NULL);
            if (real != NULL) {
                g_docs[g_ndocs++] = real;
            }
        }
    }
}

/* Finds the home folder and the XDG base directories inside it. */
static void find_home(void) {
    static const char *const vars[] = {"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME"};
    const char *home = getenv("HOME");
    if (home == NULL || home[0] != '/' || realpath(home, g_home) == NULL || strcmp(g_home, "/") == 0) {
        g_home[0] = '\0';
        return;
    }
    for (size_t i = 0; i < sizeof(vars) / sizeof(vars[0]); i++) {
        const char *dir = getenv(vars[i]), *rel;
        if (dir == NULL || dir[0] != '/' || realpath(dir, g_xdg_private[i]) == NULL ||
            (rel = path_below(g_xdg_private[i], g_home)) == NULL || rel[0] == '\0') {
            g_xdg_private[i][0] = '\0';
        }
    }
}

__attribute__((constructor)) static void mdview_sandbox_init(void) {
    if (&mdview_sandbox_enabled == NULL || !mdview_sandbox_enabled) {
        return;
    }
    int no_sandbox = 0;
    parse_cmdline(&no_sandbox);
    if (no_sandbox) {
        return;
    }
    g_status.requested = 1;
    find_home();
    g_status.all_threads = count_threads() == 1;

    long abi = syscall(__NR_landlock_create_ruleset, NULL, 0, LL_CREATE_RULESET_VERSION);
    g_status.landlock_abi = abi > 0 ? (int)abi : 0;

    const char *runtime = getenv("XDG_RUNTIME_DIR");
    if (g_status.landlock_abi > 0 && runtime != NULL && runtime[0] == '/') {
        char dconf[PATH_MAX];
        if (snprintf(dconf, sizeof(dconf), "%s/dconf", runtime) < (int)sizeof(dconf)) {
            mkdir(dconf, 0700); /* dconf cannot create it once sandboxed */
        }
        if (snprintf(g_private_tmp, sizeof(g_private_tmp), "%s/mdview-XXXXXX", runtime) >= (int)sizeof(g_private_tmp) ||
            mkdtemp(g_private_tmp) == NULL) {
            g_private_tmp[0] = '\0';
        }
    }
    if (g_status.landlock_abi > 0) {
        start_broker(); /* must happen before the process restricts itself */
    }
    if (prctl(PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0) == 0) {
        g_status.no_new_privs = 1;
    } else {
        set_error("prctl(PR_SET_NO_NEW_PRIVS)", errno);
    }
    if (g_status.landlock_abi > 0 && g_status.no_new_privs) {
        apply_landlock(g_status.landlock_abi);
    }
    if (!g_status.landlock) {
        stop_broker();
        if (g_private_tmp[0] != '\0') {
            rmdir(g_private_tmp);
            g_private_tmp[0] = '\0';
        }
        g_status.all_threads = 0;
        return;
    }
    if (g_private_tmp[0] != '\0') {
        setenv("TMPDIR", g_private_tmp, 1);
    }
    /* glycin logs expected errors about the sandbox (it cannot list "/").
     * Its warning that bubblewrap does not work is printed with eprintln!
     * and cannot be turned off; the README explains it. */
    setenv("RUST_LOG", "glycin=off,glycin_utils=off", 0);
    g_status.seccomp = install_seccomp();
    if (g_status.seccomp && !g_x11_tcp) {
        g_status.net_tcp = g_status.net_udp = 1;
    }
    if (g_status.unix_sockets) {
        /* The session bus is unreachable: keep GLib and GTK from trying. */
        setenv("NO_AT_BRIDGE", "1", 1);
        setenv("GIO_USE_VFS", "local", 1);
        setenv("GIO_USE_VOLUME_MONITOR", "unix", 1);
        setenv("GTK_USE_PORTAL", "0", 1);
    }
}
