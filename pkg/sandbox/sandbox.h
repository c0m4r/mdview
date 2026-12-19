#ifndef MDVIEW_SANDBOX_H
#define MDVIEW_SANDBOX_H

/* What the process-wide sandbox actually enforces. Filled in once by the
 * constructor in sandbox.c, before the Go runtime or GTK start any thread. */
typedef struct {
    int requested;        /* the sandbox was not disabled with --no-sandbox */
    int no_new_privs;     /* PR_SET_NO_NEW_PRIVS is set */
    int landlock_abi;     /* Landlock ABI of the kernel, 0 if unavailable */
    int landlock;         /* a Landlock domain is enforced */
    int home_private;     /* hidden entries of the home folder are unreadable */
    int fs_write_blocked; /* writes outside a few runtime paths are denied */
    int exec_blocked;     /* execve() is denied */
    int net_tcp;          /* TCP is denied (other than to an X11 display) */
    int net_udp;          /* UDP is denied */
    int unix_sockets;     /* connecting to pathname UNIX sockets (D-Bus) is denied */
    int abstract_unix;    /* abstract UNIX sockets outside the sandbox are denied */
    int signals;          /* signalling processes outside the sandbox is denied */
    int seccomp;          /* user namespaces and risky syscalls are denied */
    int all_threads;      /* the domain covers every thread of the process */
    int broker;           /* the link helper process is running */
    int rule_errors;      /* rules the kernel rejected (missing paths excluded) */
    char error[256];      /* first error, empty if none */
} mdview_sandbox_status;

const mdview_sandbox_status *mdview_sandbox_get_status(void);

/* Request served by the unsandboxed helper process. Returns 0 or an errno
 * value. */
int mdview_broker_open_url(const char *url);

/* Asks the helper to open a document that the viewer may read but cannot
 * open itself: a file named on the command line or a visible file directly
 * in the home folder, after it was replaced. path must be absolute. Stores a
 * read-only descriptor in *fd. Returns 0 or an errno value. */
int mdview_broker_open_document(const char *path, int *fd);

/* Policy enforced by the helper, exposed for early user feedback and tests.
 * Returns 0 if allowed, or an errno value. */
int mdview_url_allowed(const char *url);

/* Returns the TCP port of an X11 display such as "host:1.0", or -1 if the
 * display is local. */
int mdview_x11_tcp_port(const char *display);

#endif
