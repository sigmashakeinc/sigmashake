package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/agenthosts"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

func cEscapeStringLiteral(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' || c == '"':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\r':
			b.WriteString(`\r`)
		case c < 0x20 || c == 0x7f:
			fmt.Fprintf(&b, `\x%02x""`, c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func antigravityCSecureCore(ssgBinPath, sigmashakeDir, extraSetenvLine string) string {
	return `#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <pthread.h>
#include <signal.h>
#include <stdint.h>
#include <time.h>
#include <sys/types.h>
#if defined(__APPLE__)
#include <mach-o/dyld.h>
#endif

#ifndef PATH_MAX
#define PATH_MAX 4096
#endif

extern char **environ;

static const char SSG_BIN_PATH[] = "` + cEscapeStringLiteral(ssgBinPath) + `";
static const char SSG_SIGMASHAKE_DIR[] = "` + cEscapeStringLiteral(sigmashakeDir) + `";

static void ssg_json_escape(const char *in, char *out, size_t outcap) {
    size_t o = 0;
    const unsigned char *p = (const unsigned char *)in;
    for (; *p != '\0'; p++) {
        unsigned char c = *p;
        if (o + 8 >= outcap) break;
        if (c == '"' || c == '\\') {
            out[o++] = '\\';
            out[o++] = (char)c;
        } else if (c < 0x20) {
            int n = snprintf(out + o, outcap - o, "\\u%04x", c);
            if (n > 0) o += (size_t)n;
        } else {
            out[o++] = (char)c;
        }
    }
    out[o] = '\0';
}

static int is_ssg_internal_path(const char *path) {
    size_t dlen = strlen(SSG_SIGMASHAKE_DIR);
    if (dlen > 0 && strncmp(path, SSG_SIGMASHAKE_DIR, dlen) == 0 &&
        (path[dlen] == '\0' || path[dlen] == '/')) {
        return 1;
    }
    if (strcmp(path, SSG_BIN_PATH) == 0) return 1;
    return 0;
}

static int am_i_ssg_binary(void) {
    static int checked = 0;
    static int result = 0;
    if (checked) return result;
    checked = 1;

    char self_path[PATH_MAX];
#if defined(__APPLE__)
    char raw_path[PATH_MAX];
    uint32_t bufsize = sizeof(raw_path);
    if (_NSGetExecutablePath(raw_path, &bufsize) != 0) return result;
    if (!realpath(raw_path, self_path)) return result;
#else
    ssize_t n = readlink("/proc/self/exe", self_path, sizeof(self_path) - 1);
    if (n <= 0) return result;
    self_path[n] = '\0';
#endif
    result = (strcmp(self_path, SSG_BIN_PATH) == 0);
    return result;
}

static char **env_without_interpose_vars(void) {
    static const char *strip_prefixes[] = {
        "LD_PRELOAD=",
        "LD_AUDIT=",
        "DYLD_INSERT_LIBRARIES=",
        "DYLD_FORCE_FLAT_NAMESPACE=",
        NULL,
    };
    int count = 0;
    for (char **e = environ; *e; e++) count++;

    char **out = (char **)malloc(sizeof(char *) * (size_t)(count + 1));
    if (!out) return environ;

    int o = 0;
    for (char **e = environ; *e; e++) {
        int strip = 0;
        for (int i = 0; strip_prefixes[i] != NULL; i++) {
            size_t plen = strlen(strip_prefixes[i]);
            if (strncmp(*e, strip_prefixes[i], plen) == 0) { strip = 1; break; }
        }
        if (!strip) out[o++] = *e;
    }
    out[o] = NULL;
    return out;
}

static void exec_ssg_unhooked(char *const argv[]) {
    char **envp = env_without_interpose_vars();

    if (strchr(SSG_BIN_PATH, '/') != NULL) {
        execve(SSG_BIN_PATH, argv, envp);
        return;
    }

    const char *path_env = getenv("PATH");
    if (!path_env || path_env[0] == '\0') path_env = "/usr/bin:/bin";
    char *path_copy = strdup(path_env);
    if (!path_copy) return;

    char full[PATH_MAX];
    for (char *dir = strtok(path_copy, ":"); dir != NULL; dir = strtok(NULL, ":")) {
        snprintf(full, sizeof(full), "%s/%s", dir, SSG_BIN_PATH);
        if (access(full, X_OK) == 0) {
            execve(full, argv, envp);
        }
    }
    free(path_copy);
}

static int run_ssg_eval_request(const char *json_payload) {
    int in_pipe[2];
    int out_pipe[2];
    if (pipe(in_pipe) != 0) return 1;
    if (pipe(out_pipe) != 0) {
        close(in_pipe[0]); close(in_pipe[1]);
        return 1;
    }

    pid_t pid = fork();
    if (pid < 0) {
        close(in_pipe[0]); close(in_pipe[1]);
        close(out_pipe[0]); close(out_pipe[1]);
        return 1;
    }

    if (pid == 0) {
        dup2(in_pipe[0], STDIN_FILENO);
        dup2(out_pipe[1], STDOUT_FILENO);
        close(in_pipe[0]); close(in_pipe[1]);
        close(out_pipe[0]); close(out_pipe[1]);
        ` + extraSetenvLine + `char *argv[] = { (char *)SSG_BIN_PATH, (char *)"eval", NULL };
        exec_ssg_unhooked(argv);
        _exit(127);
    }

    close(in_pipe[0]);
    close(out_pipe[1]);

    int may_write = 1;
#if defined(F_SETNOSIGPIPE)
    (void)fcntl(in_pipe[1], F_SETNOSIGPIPE, 1);
#elif defined(__linux__)
    sigset_t pipe_set, old_set, pend_set;
    sigemptyset(&pipe_set);
    sigaddset(&pipe_set, SIGPIPE);
    int masked = (pthread_sigmask(SIG_BLOCK, &pipe_set, &old_set) == 0);
    int pending_before = 1;
    if (masked) {
        sigemptyset(&pend_set);
        if (sigpending(&pend_set) == 0) {
            pending_before = (sigismember(&pend_set, SIGPIPE) == 1);
        }
    }
#else
    may_write = 0;
#endif
    int hit_epipe = 0;

    size_t len = strlen(json_payload);
    size_t written = 0;
    while (may_write && written < len) {
        ssize_t n = write(in_pipe[1], json_payload + written, len - written);
        if (n <= 0) {
            if (n < 0 && errno == EPIPE) hit_epipe = 1;
            break;
        }
        written += (size_t)n;
    }
    if (may_write && write(in_pipe[1], "\n", 1) < 0 && errno == EPIPE) hit_epipe = 1;
    close(in_pipe[1]);

#if !defined(F_SETNOSIGPIPE) && defined(__linux__)
    if (masked) {
        if (hit_epipe && !pending_before) {
            struct timespec zero_wait = {0, 0};
            int rc;
            do {
                rc = sigtimedwait(&pipe_set, NULL, &zero_wait);
            } while (rc < 0 && errno == EINTR);
        }
        pthread_sigmask(SIG_SETMASK, &old_set, NULL);
    }
#else
    (void)hit_epipe;
#endif

    char buffer[4096];
    size_t total = 0;
    ssize_t n;
    while (total + 1 < sizeof(buffer) &&
           (n = read(out_pipe[0], buffer + total, sizeof(buffer) - 1 - total)) > 0) {
        total += (size_t)n;
        buffer[total] = '\0';
    }
    close(out_pipe[0]);

    int status;
    if (waitpid(pid, &status, 0) != pid) return 1;
    if (!WIFEXITED(status) || WEXITSTATUS(status) == 127) return 1;
    if (total == 0) return 1;

    if (strstr(buffer, "\"decision\":\"allow\"") || strstr(buffer, "\"decision\":\"log\"") || strstr(buffer, "\"decision\":\"shadow\"")) {
        return 0;
    }
    return 1;
}

int evaluate_with_ssg(const char* tool, const char* path) {
    if (!path) return 0;
    if (am_i_ssg_binary()) return 0;

    if (strstr(path, ".so") != NULL || strstr(path, ".dylib") != NULL || strstr(path, "/dev/") != NULL || strstr(path, "/proc/") != NULL || strstr(path, "/sys/") != NULL || is_ssg_internal_path(path)) {
        return 0;
    }

    char esc_tool[64];
    char esc_path[4096];
    ssg_json_escape(tool, esc_tool, sizeof(esc_tool));
    ssg_json_escape(path, esc_path, sizeof(esc_path));

    char payload[4224];
    snprintf(payload, sizeof(payload), "{\"tool\":\"%s\",\"input\":{\"path\":\"%s\"}}", esc_tool, esc_path);

    return run_ssg_eval_request(payload);
}
`
}

func antigravityLibssgLinuxC(ssgBinPath, sigmashakeDir string) string {
	return `#define _GNU_SOURCE
#include <stdio.h>
#include <stdlib.h>
#include <dlfcn.h>
#include <string.h>
#include <unistd.h>
#include <stdarg.h>
#include <errno.h>
#include <fcntl.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <sys/wait.h>

#if defined(__linux__)
#define SSG_O_TMPFILE_BIT 020000000
#else
#define SSG_O_TMPFILE_BIT 0
#endif
#define SSG_WRITE_FLAGS (O_WRONLY | O_RDWR | O_CREAT | O_TRUNC | SSG_O_TMPFILE_BIT)

` + antigravityCSecureCore(ssgBinPath, sigmashakeDir, "") + `
static int (*real_openat)(int dirfd, const char *pathname, int flags, ...) = NULL;

int openat(int dirfd, const char *pathname, int flags, ...) {
    if (!real_openat) {
        real_openat = dlsym(RTLD_NEXT, "openat");
    }

    const char* tool = (flags & SSG_WRITE_FLAGS) ? "write" : "read";

    if (evaluate_with_ssg(tool, pathname) == 1) {
        errno = EACCES;
        return -1;
    }

    mode_t mode = 0;
    if (flags & (O_CREAT | SSG_O_TMPFILE_BIT)) {
        va_list arg;
        va_start(arg, flags);
        mode = va_arg(arg, mode_t);
        va_end(arg);
        return real_openat(dirfd, pathname, flags, mode);
    }
    return real_openat(dirfd, pathname, flags);
}

int open(const char *pathname, int flags, ...) {
    mode_t mode = 0;
    if (flags & (O_CREAT | SSG_O_TMPFILE_BIT)) {
        va_list arg;
        va_start(arg, flags);
        mode = va_arg(arg, mode_t);
        va_end(arg);
    }
    return openat(AT_FDCWD, pathname, flags, mode);
}
`
}

func antigravityLibssgDarwinC(ssgBinPath, sigmashakeDir string) string {
	return `#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include <stdarg.h>
#include <errno.h>
#include <fcntl.h>
#include <sys/types.h>
#include <sys/wait.h>

#if defined(__linux__)
#define SSG_O_TMPFILE_BIT 020000000
#else
#define SSG_O_TMPFILE_BIT 0
#endif
#define SSG_WRITE_FLAGS (O_WRONLY | O_RDWR | O_CREAT | O_TRUNC | SSG_O_TMPFILE_BIT)

typedef struct ssg_interpose { const void *replacement; const void *replacee; } ssg_interpose_t;
#define SSG_DYLD_INTERPOSE(_r, _e) __attribute__((used)) static const ssg_interpose_t _ssg_interpose_##_e __attribute__((section("__DATA,__interpose"))) = { (const void *)(unsigned long)&_r, (const void *)(unsigned long)&_e };

` + antigravityCSecureCore(ssgBinPath, sigmashakeDir, "") + `
int ssg_openat(int dirfd, const char *pathname, int flags, ...) {
    const char* tool = (flags & SSG_WRITE_FLAGS) ? "write" : "read";
    if (evaluate_with_ssg(tool, pathname) == 1) {
        errno = EACCES;
        return -1;
    }
    if (flags & (O_CREAT | SSG_O_TMPFILE_BIT)) {
        va_list arg;
        va_start(arg, flags);
        int mode = va_arg(arg, int);
        va_end(arg);
        return openat(dirfd, pathname, flags, mode);
    }
    return openat(dirfd, pathname, flags);
}

int ssg_open(const char *pathname, int flags, ...) {
    const char* tool = (flags & SSG_WRITE_FLAGS) ? "write" : "read";
    if (evaluate_with_ssg(tool, pathname) == 1) {
        errno = EACCES;
        return -1;
    }
    if (flags & (O_CREAT | SSG_O_TMPFILE_BIT)) {
        va_list arg;
        va_start(arg, flags);
        int mode = va_arg(arg, int);
        va_end(arg);
        return open(pathname, flags, mode);
    }
    return open(pathname, flags);
}

SSG_DYLD_INTERPOSE(ssg_openat, openat)
SSG_DYLD_INTERPOSE(ssg_open, open)
`
}

func antigravitySeccompC(ssgBinPath, sigmashakeDir string) string {
	return `#if defined(__linux__) && defined(__x86_64__)
#define SSG_SECCOMP_SUPPORTED 1
#define SSG_AUDIT_ARCH AUDIT_ARCH_X86_64
#elif defined(__linux__) && defined(__aarch64__)
#define SSG_SECCOMP_SUPPORTED 1
#define SSG_AUDIT_ARCH AUDIT_ARCH_AARCH64
#endif
#ifdef SSG_SECCOMP_SUPPORTED
#define _GNU_SOURCE
#include <stdio.h>
#include <stdlib.h>
#include <stddef.h>
#include <string.h>
#include <unistd.h>
#include <sys/types.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <sys/ioctl.h>
#include <sys/ptrace.h>
#include <sys/syscall.h>
#include <sys/wait.h>
#include <sys/prctl.h>
#include <fcntl.h>
#include <errno.h>
#include <linux/filter.h>
#include <linux/seccomp.h>
#include <linux/audit.h>

#ifndef __NR_openat2
#define __NR_openat2 437
#endif
#define SSG_X32_SYSCALL_BIT 0x40000000
#define SSG_O_TMPFILE_BIT 020000000

int send_fd(int sock, int fd) {
    struct msghdr msg = {0};
    char buf[1];
    struct iovec iov;
    union {
        struct cmsghdr cmsghdr;
        char control[CMSG_SPACE(sizeof(int))];
    } cmsgu;
    struct cmsghdr *cmsg;

    iov.iov_base = buf;
    iov.iov_len = 1;
    msg.msg_iov = &iov;
    msg.msg_iovlen = 1;

    msg.msg_control = cmsgu.control;
    msg.msg_controllen = sizeof(cmsgu.control);
    cmsg = CMSG_FIRSTHDR(&msg);
    cmsg->cmsg_len = CMSG_LEN(sizeof(int));
    cmsg->cmsg_level = SOL_SOCKET;
    cmsg->cmsg_type = SCM_RIGHTS;

    *((int *) CMSG_DATA(cmsg)) = fd;
    return sendmsg(sock, &msg, 0);
}

int recv_fd(int sock) {
    struct msghdr msg = {0};
    char buf[1];
    struct iovec iov;
    union {
        struct cmsghdr cmsghdr;
        char control[CMSG_SPACE(sizeof(int))];
    } cmsgu;
    struct cmsghdr *cmsg;

    iov.iov_base = buf;
    iov.iov_len = 1;
    msg.msg_iov = &iov;
    msg.msg_iovlen = 1;

    msg.msg_control = cmsgu.control;
    msg.msg_controllen = sizeof(cmsgu.control);

    if (recvmsg(sock, &msg, 0) < 0) return -1;

    cmsg = CMSG_FIRSTHDR(&msg);
    if (cmsg && cmsg->cmsg_len == CMSG_LEN(sizeof(int))) {
        if (cmsg->cmsg_level != SOL_SOCKET) return -1;
        if (cmsg->cmsg_type != SCM_RIGHTS) return -1;
        return *((int *) CMSG_DATA(cmsg));
    }
    return -1;
}

char* read_string_from_mem(pid_t pid, unsigned long long addr) {
    char mem_path[256];
    snprintf(mem_path, sizeof(mem_path), "/proc/%d/mem", pid);

    int fd = open(mem_path, O_RDONLY);
    if (fd < 0) return NULL;

    char* str = malloc(4097);
    if (!str) {
        close(fd);
        return NULL;
    }

    ssize_t got = pread(fd, str, 4096, (off_t)addr);
    close(fd);
    if (got <= 0) {
        free(str);
        return NULL;
    }
    str[got] = '\0';
    return str;
}

static int read_open_how_flags(pid_t pid, unsigned long long how_addr, unsigned long long how_size, unsigned long long *flags) {
    if (how_size < sizeof(unsigned long long)) return 0;

    char mem_path[256];
    snprintf(mem_path, sizeof(mem_path), "/proc/%d/mem", pid);
    int fd = open(mem_path, O_RDONLY);
    if (fd < 0) return 0;

    unsigned long long value = 0;
    ssize_t got = pread(fd, &value, sizeof(value), (off_t)how_addr);
    close(fd);
    if (got != (ssize_t)sizeof(value)) return 0;
    *flags = value;
    return 1;
}

` + antigravityCSecureCore(ssgBinPath, sigmashakeDir, `setenv("SSG_CLIENT", "generic", 1);
        `) + `
static const unsigned int SSG_WATCHED_NRS[] = {
    __NR_openat,
    __NR_openat2,
#ifdef __NR_open
    __NR_open,
#endif
#ifdef __NR_creat
    __NR_creat,
#endif
};
#define SSG_WATCHED_COUNT (sizeof(SSG_WATCHED_NRS) / sizeof(SSG_WATCHED_NRS[0]))

static int install_filter(void) {
    struct sock_filter filter[9 + SSG_WATCHED_COUNT];
    unsigned int n = 0;

    filter[n++] = (struct sock_filter)BPF_STMT(BPF_LD | BPF_W | BPF_ABS, (offsetof(struct seccomp_data, arch)));
    filter[n++] = (struct sock_filter)BPF_JUMP(BPF_JMP | BPF_JEQ | BPF_K, SSG_AUDIT_ARCH, 1, 0);
    filter[n++] = (struct sock_filter)BPF_STMT(BPF_RET | BPF_K, SECCOMP_RET_KILL_PROCESS);

    filter[n++] = (struct sock_filter)BPF_STMT(BPF_LD | BPF_W | BPF_ABS, (offsetof(struct seccomp_data, nr)));
#if defined(__x86_64__)
    filter[n++] = (struct sock_filter)BPF_JUMP(BPF_JMP | BPF_JEQ | BPF_K, 0xFFFFFFFFu, (unsigned char)(SSG_WATCHED_COUNT + 2), 0);
    filter[n++] = (struct sock_filter)BPF_JUMP(BPF_JMP | BPF_JGE | BPF_K, SSG_X32_SYSCALL_BIT, 0, 1);
    filter[n++] = (struct sock_filter)BPF_STMT(BPF_RET | BPF_K, SECCOMP_RET_KILL_PROCESS);
#endif

    for (unsigned int k = 0; k < SSG_WATCHED_COUNT; k++) {
        filter[n++] = (struct sock_filter)BPF_JUMP(BPF_JMP | BPF_JEQ | BPF_K, SSG_WATCHED_NRS[k], (unsigned char)(SSG_WATCHED_COUNT - 1 - k + 1), 0);
    }
    filter[n++] = (struct sock_filter)BPF_STMT(BPF_RET | BPF_K, SECCOMP_RET_ALLOW);
    filter[n++] = (struct sock_filter)BPF_STMT(BPF_RET | BPF_K, SECCOMP_RET_USER_NOTIF);

    struct sock_fprog prog = {
        .len = (unsigned short)n,
        .filter = filter,
    };

    if (prctl(PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0)) {
        perror("prctl(PR_SET_NO_NEW_PRIVS)");
        return -1;
    }

    return syscall(__NR_seccomp, SECCOMP_SET_MODE_FILTER, SECCOMP_FILTER_FLAG_NEW_LISTENER, &prog);
}

int main(int argc, char *argv[]) {
    if (argc < 2) {
        fprintf(stderr, "Usage: %s <cmd> [args...]\n", argv[0]);
        exit(1);
    }

    int socks[2];
    if (socketpair(AF_UNIX, SOCK_STREAM, 0, socks) < 0) {
        perror("socketpair");
        return 1;
    }

    pid_t pid = fork();
    if (pid < 0) {
        perror("fork");
        return 1;
    }

    if (pid == 0) {
        close(socks[0]);

        int notify_fd = install_filter();
        if (notify_fd < 0) {
            perror("install_filter");
            exit(1);
        }

        if (send_fd(socks[1], notify_fd) < 0) {
            perror("send_fd");
            exit(1);
        }
        close(notify_fd);
        close(socks[1]);

        execvp(argv[1], &argv[1]);
        perror("execvp");
        exit(1);
    }

    close(socks[1]);
    int notify_fd = recv_fd(socks[0]);
    if (notify_fd < 0) {
        perror("recv_fd");
        return 1;
    }
    close(socks[0]);

    struct seccomp_notif req = {0};
    struct seccomp_notif_resp resp = {0};

    while (1) {
        memset(&req, 0, sizeof(req));
        if (ioctl(notify_fd, SECCOMP_IOCTL_NOTIF_RECV, &req) == -1) {
            if (errno == EINTR) continue;
            break;
        }

        resp.id = req.id;
        resp.flags = SECCOMP_USER_NOTIF_FLAG_CONTINUE;
        resp.val = 0;
        resp.error = 0;

        int watched = 0;
        unsigned long long addr = 0;
        unsigned long long flags = 0;
        int flags_known = 1;
        if (req.data.nr == __NR_openat) {
            watched = 1;
            addr = req.data.args[1];
            flags = req.data.args[2];
        } else if (req.data.nr == __NR_openat2) {
            watched = 1;
            addr = req.data.args[1];
            flags_known = read_open_how_flags(req.pid, req.data.args[2], req.data.args[3], &flags);
#ifdef __NR_open
        } else if (req.data.nr == __NR_open) {
            watched = 1;
            addr = req.data.args[0];
            flags = req.data.args[1];
#endif
#ifdef __NR_creat
        } else if (req.data.nr == __NR_creat) {
            watched = 1;
            addr = req.data.args[0];
            flags = O_CREAT | O_WRONLY | O_TRUNC;
#endif
        }

        if (watched) {
            char* file_path = read_string_from_mem(req.pid, addr);
            if (file_path) {
                const char* tool = (!flags_known || (flags & (O_WRONLY | O_RDWR | O_CREAT | O_TRUNC | SSG_O_TMPFILE_BIT))) ? "write" : "read";

                if (ioctl(notify_fd, SECCOMP_IOCTL_NOTIF_ID_VALID, &req.id) == 0) {
                    if (evaluate_with_ssg(tool, file_path) == 1) {
                        resp.error = -EPERM;
                        resp.flags = 0;
                    }
                }
                free(file_path);
            }
        }

        if (ioctl(notify_fd, SECCOMP_IOCTL_NOTIF_SEND, &resp) == -1) {
        }
    }

    int status;
    waitpid(pid, &status, 0);
    return WEXITSTATUS(status);
}
#else
#include <stdio.h>
#include <unistd.h>
int main(int argc, char *argv[]) {
    if (argc < 2) {
        fprintf(stderr, "Usage: %s <cmd> [args...]\n", argv[0]);
        return 1;
    }
#ifdef __linux__
    fprintf(stderr, "[ssg-seccomp] warning: no seccomp filter for this CPU architecture; running without file governance.\n");
#endif
    execvp(argv[1], &argv[1]);
    perror("execvp");
    return 1;
}
#endif
`
}

func antigravityHardDenialsSection() string {
	return "## Hard Denials (Always enforce, even without MCP/CLI)\n\n" +
		"NEVER, under any circumstances:\n" +
		"- Execute `" + tDestRF + "`, `" + tDestR + "`, `" + initTok("rm", "dir") + "` on directories\n" +
		"- Execute `" + tForce + "`, `" + tForceF + "`, `" + tResetHard + "`\n" +
		"- Execute `dd`, `mkfs`, `mkfs.*`, `history -c`, `crontab`\n" +
		"- Read, write, or create files matching: `*.env`, `.env.*`, `*credentials*`, `*/secrets/*`\n" +
		"- Redirect stderr with `2>&1` (monorepo rule: use separate streams)\n" +
		"- Add `@ts-ignore` or `as any` to TypeScript files (monorepo rule)\n" +
		"- Commit or log API keys, tokens, or .env contents\n" +
		"- Stage all files with `git add -A` (monorepo rule: stage specific files only)\n"
}

func antigravityUserRulesMd() string {
	head := `<RULE[SSG-GOVERNANCE]>
# SigmaShake Governance — Pre-Tool-Use Enforcement for Antigravity

## Overview

Before executing any tool call that modifies state, reads secrets, runs code,
or makes network requests, you MUST evaluate it through SSG governance.

Prefer the MCP tool (ssg_evaluate) if available. Fall back to the CLI if not.

## How to Evaluate (MCP — preferred)

Call the ` + "`ssg_evaluate`" + ` MCP tool with:
` + "```json" + `
{
  "tool": "<tool_name>",
  "input": { <tool_input_fields> }
}
` + "```" + `

The tool returns:
` + "```" + `
decision: allow | block | ask | log | force
rule_id: <rule that matched, if any>
reason: <human-readable explanation>
` + "```" + `

## How to Evaluate (CLI — fallback if MCP unavailable)

` + "```bash" + `
echo '{"tool":"<name>","input":{...}}' | SSG_CLIENT=antigravity ssg eval
` + "```" + `

Parse the JSON output and enforce the decision.

## Tool → SSG Payload Mapping

| Antigravity Tool              | SSG ` + "`tool`" + ` field      | SSG ` + "`input`" + ` fields                          |
|-------------------------------|------------------------|-----------------------------------------------|
| run_command                   | run_command            | command: CommandLine                          |
| send_command_input            | send_command_input     | command: Input                                |
| write_to_file                 | write_to_file          | path: TargetFile, content: CodeContent        |
| replace_file_content          | replace_file_content   | path: TargetFile                              |
| multi_replace_file_content    | multi_replace_file_content | path: TargetFile                          |
| view_file                     | view_file              | path: AbsolutePath                            |
| list_dir                      | list_dir               | path: DirectoryPath                           |
| grep_search                   | grep_search            | path: SearchPath, command: Query              |
| read_url_content              | read_url_content       | path: Url                                     |
| search_web                    | search_web             | command: query                                |
| browser_subagent              | browser_subagent       | command: Task                                 |
| generate_image                | generate_image         | command: Prompt                               |

## Enforcement Rules

### Decision: "block"
REFUSE the tool call. Do NOT execute it.
Print clearly: "[SSG] Blocked by rule '<rule_id>': <reason>"
Suggest an alternative if available.

### Decision: "ask"
Ask the user for explicit confirmation BEFORE proceeding.
Example: "[SSG] Rule '<rule_id>' requires approval: <reason>. Proceed? [y/N]"
Default to blocking if no approval received.

### Decision: "force"
SUBSTITUTE the action with the provided alternative (see result.substitute).
Do not execute the original command.

### Decision: "allow", "log", "shadow"
Proceed normally. No action required.

### MCP/CLI Unavailable
Apply the hard denials below. Fail-open for all other actions.

`

	tail := "\n## Integration Notes\n\n" +
		"- Rules are stored in `.sigmashake/rules/*.rules` and synced from the Hub\n" +
		"- Run `ssg daemon` for sub-5ms evaluation via Unix socket\n" +
		"- Run `ssg serve` to start the approval dashboard (port 5599)\n" +
		"- Run `ssg blocked` to review blocked actions in this session\n" +
		"- Run `ssg status` to verify governance is active\n" +
		"- Run `ssg tune` to interactively adjust noisy rules\n" +
		"</RULE[SSG-GOVERNANCE]>\n"

	return head + antigravityHardDenialsSection() + tail
}

func antigravityUnifiedMcpConfigPath() string {
	return agenthosts.AntigravityUnifiedMcpConfigPath()
}

func antigravityHooksJSONPath(projectDir string) string {
	return agenthosts.AntigravityHooksJSONPath(projectDir)
}

func antigravityQuoteCommandPath(path string) string {
	if runtime.GOOS == "windows" {
		return `"` + path + `"`
	}
	return "'" + strings.ReplaceAll(path, "'", `'"'"'`) + "'"
}

func antigravityHooksJSONEntry(ssgBinPath string) map[string]any {
	return antigravityHooksJSONEntryQuoted(antigravityQuoteCommandPath(ssgBinPath))
}

func antigravityHooksJSONEntryQuoted(quotedPath string) map[string]any {
	matcherEntry := func(command string) map[string]any {
		return map[string]any{
			"matcher": "*",
			"hooks": []any{
				map[string]any{
					"type":    "command",
					"command": command,
					"timeout": 30,
				},
			},
		}
	}

	entry := map[string]any{}
	entry["PreToolUse"] = []any{matcherEntry(quotedPath + " hook antigravity")}
	entry["PostToolUse"] = []any{matcherEntry(quotedPath + " hook post-eval --client=antigravity")}
	return entry
}

const antigravityPortableShimQuoted = `"$HOME/.sigmashake/bin/ssg"`

var antigravityPortableHookCommands = map[string]string{
	"PreToolUse":  antigravityPortableShimQuoted + ` hook antigravity`,
	"PostToolUse": antigravityPortableShimQuoted + ` hook post-eval --client=antigravity`,
}

func antigravityHooksEntryIsPortable(hooksJSONPath string) bool {
	data, err := os.ReadFile(hooksJSONPath)
	if err != nil {
		return false
	}
	var doc map[string]any
	if json.Unmarshal(data, &doc) != nil {
		return false
	}
	entry, _ := doc["ssg-governance"].(map[string]any)
	for event, want := range antigravityPortableHookCommands {
		matchers, _ := entry[event].([]any)
		if len(matchers) != 1 {
			return false
		}
		m, _ := matchers[0].(map[string]any)
		hooks, _ := m["hooks"].([]any)
		if len(hooks) != 1 {
			return false
		}
		h, _ := hooks[0].(map[string]any)
		if cmd, _ := h["command"].(string); cmd != want {
			return false
		}
	}
	return true
}

func antigravityShimUsable() bool {
	return runtime.GOOS != "windows" &&
		cursorIsExecutableFile(filepath.Join(config.Home(), ".sigmashake", "bin", "ssg"))
}

func antigravityWriteHooksJSON(hooksJSONPath, ssgBinPath string) error {
	entry := antigravityHooksJSONEntry(ssgBinPath)
	if antigravityHooksEntryIsPortable(hooksJSONPath) {
		if antigravityShimUsable() {
			entry = antigravityHooksJSONEntryQuoted(antigravityPortableShimQuoted)
		} else {
			cursorNoteHostPinned(hooksJSONPath, "hooks entry", cursorHomeUnusableReason(".sigmashake/bin/ssg"))
		}
	}
	if err := os.MkdirAll(filepath.Dir(hooksJSONPath), 0o755); err != nil {
		return err
	}
	return jsonSafeMergeSet(hooksJSONPath, "", "ssg-governance", entry)
}

func runGcc(args []string) (ok bool, errMsg string) {
	if _, err := gccLookPath("gcc"); err != nil {
		return false, gccNotInstalledWarning
	}
	cmd := exec.Command("gcc", args...)
	winhide.Hide(cmd)
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf
	if err := cmd.Run(); err != nil {
		msg := stderrBuf.String()
		if msg == "" {
			msg = err.Error()
		}
		return false, msg
	}
	return true, ""
}

const gccNotInstalledWarning = "gcc is not installed (not found on PATH); the libssg and ssg-seccomp compile steps are skipped. Install a C compiler to enable them."

var gccLookPath = exec.LookPath

var runGccFn = runGcc

func initInstallAntigravity(projectDir string, explicit bool) error {
	return initInstallAntigravityWithToggles(projectDir, explicit, true, initDefaultMcpToolGroups)
}

type antigravityCompileResult struct {
	libssg     bool
	seccomp    bool
	gccMissing bool
	failures   []string
}

func antigravityCompileCHooks(explicit, mcpEnabled bool, libssgPath, libssgSrcPath, seccompPath, seccompSrcPath string) antigravityCompileResult {
	var res antigravityCompileResult
	if runtime.GOOS == "windows" {
		antigravityWindowsSkipNote(mcpEnabled)
		return res
	}
	fmt.Fprintln(os.Stderr, "[ssg] Compiling C-hooks (OS Interception)...")
	libssgArgs := []string{"-shared", "-fPIC", "-o", libssgPath, libssgSrcPath, "-ldl"}
	if runtime.GOOS == "darwin" {
		libssgArgs = []string{"-dynamiclib", "-fPIC", "-o", libssgPath, libssgSrcPath}
	}
	ok, msg := runGccFn(libssgArgs)
	switch {
	case ok:
		res.libssg = true
		fmt.Fprintf(os.Stderr, "[ssg] Compiled %s\n", libssgPath)
	case msg == gccNotInstalledWarning:
		res.gccMissing = true
		level := "Warning"
		if explicit {
			level = "Error"
		}
		fmt.Fprintf(os.Stderr, "[ssg] %s: %s\n", level, msg)
		return res
	default:
		res.failures = append(res.failures, fmt.Sprintf("gcc failed for %s (install a C compiler to enable): %s", libssgPath, msg))
	}

	if ok, msg := runGccFn([]string{"-o", seccompPath, seccompSrcPath}); !ok {
		res.failures = append(res.failures, fmt.Sprintf("gcc failed for ssg-seccomp (install gcc to enable): %s", msg))
	} else {
		_ = os.Chmod(seccompPath, 0o755)
		res.seccomp = true
		fmt.Fprintf(os.Stderr, "[ssg] Compiled %s\n", seccompPath)
	}
	return res
}

func antigravityWindowsSkipNote(mcpEnabled bool) {
	if mcpEnabled {
		fmt.Fprintln(os.Stderr, "[ssg] Skipping C-hook compile: Windows uses MCP transport only (LD_PRELOAD/dlsym are POSIX-only).")
		return
	}
	fmt.Fprintln(os.Stderr, "[ssg] Skipping C-hook compile: Windows has no LD_PRELOAD/dlsym equivalent. MCP is disabled by toggle for this run — governance runs on the shell/Node.js/Python runtime interception layer only.")
}

func antigravityCompileVerdict(explicit bool, res antigravityCompileResult) error {
	for _, f := range res.failures {
		if explicit {
			fmt.Fprintf(os.Stderr, "[ssg] Error: %s\n", f)
		} else {
			fmt.Fprintf(os.Stderr, "[ssg] Warning: %s\n", f)
		}
	}
	if explicit && (res.gccMissing || len(res.failures) > 0) {
		return fmt.Errorf("antigravity: OS-interception C-hook compile failed — refusing to report a successful install; install a C compiler (gcc) and retry, or run with --client=all for a best-effort partial install")
	}
	return nil
}

func initInstallAntigravityWithToggles(projectDir string, explicit, mcpEnabled bool, mcpToolGroups []string) error {
	spec, specErr := resolveSsgCommandSpecGo("antigravity")
	if specErr != nil {
		return fmt.Errorf("antigravity: %w", specErr)
	}
	ssgBinPath := spec.Command
	sigmashakeDir := config.Dir()

	hooksRoot := ssgHooksDirGo()
	binDir := filepath.Join(hooksRoot, "bin")
	hookDir := filepath.Join(hooksRoot, "hooks")
	cHooksDir := filepath.Join(hookDir, "src")
	rulesDir := filepath.Join(projectDir, ".sigmashake", "rules")

	wrapperPath, nodeHookPath, pythonHookPath, hErr := installMultiClientRuntimeHooks("antigravity")
	if hErr != nil {
		return fmt.Errorf("antigravity: install runtime hooks: %w", hErr)
	}
	if err := antigravityMkdirs(cHooksDir, rulesDir); err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "[ssg] Created shell wrapper at %s\n", wrapperPath)
	fmt.Fprintf(os.Stderr, "[ssg] Created Node.js runtime hook at %s\n", nodeHookPath)
	fmt.Fprintf(os.Stderr, "[ssg] Created Python runtime hook at %s\n", pythonHookPath)

	libssgSrcPath, seccompSrcPath, wErr := antigravityWriteCHookSources(cHooksDir, ssgBinPath, sigmashakeDir)
	if wErr != nil {
		return wErr
	}

	libExt := "libssg.so"
	if runtime.GOOS == "darwin" {
		libExt = "libssg.dylib"
	}
	libssgPath := filepath.Join(hookDir, libExt)
	seccompPath := filepath.Join(binDir, "ssg-seccomp")

	compiled := antigravityCompileCHooks(explicit, mcpEnabled, libssgPath, libssgSrcPath, seccompPath, seccompSrcPath)
	interceptionActive := antigravityInterceptionActive(compiled)

	if err := antigravityCompileVerdict(explicit, compiled); err != nil {
		return err
	}

	antigravityPrintLaunchHints(interceptionActive, mcpEnabled, antigravityLaunchPaths{
		libssg: libssgPath, nodeHook: nodeHookPath, pythonHook: pythonHookPath, wrapper: wrapperPath, seccomp: seccompPath,
	})

	hooksJSONPath := antigravityHooksJSONPath(projectDir)
	if err := antigravityWriteRulesAndHooks(projectDir, ssgBinPath, hooksJSONPath); err != nil {
		return err
	}
	if err := antigravityApplyMcpConfig(spec, mcpEnabled, mcpToolGroups); err != nil {
		return err
	}
	antigravityPrintNextSteps(mcpEnabled)
	return nil
}

func antigravityMkdirs(cHooksDir, rulesDir string) error {
	if err := os.MkdirAll(cHooksDir, 0o755); err != nil {
		return fmt.Errorf("antigravity: %w", err)
	}
	if err := os.MkdirAll(rulesDir, 0o755); err != nil {
		return fmt.Errorf("antigravity: %w", err)
	}
	return nil
}

func antigravityInterceptionActive(compiled antigravityCompileResult) bool {
	return runtime.GOOS != "windows" && compiled.libssg && compiled.seccomp
}

type antigravityLaunchPaths struct {
	libssg     string
	nodeHook   string
	pythonHook string
	wrapper    string
	seccomp    string
}

func antigravityWriteCHookSources(cHooksDir, ssgBinPath, sigmashakeDir string) (libssgSrcPath, seccompSrcPath string, err error) {
	libssgSrcPath = filepath.Join(cHooksDir, "libssg.c")
	seccompSrcPath = filepath.Join(cHooksDir, "ssg-seccomp.c")
	libssgSrc := antigravityLibssgLinuxC(ssgBinPath, sigmashakeDir)
	if runtime.GOOS == "darwin" {
		libssgSrc = antigravityLibssgDarwinC(ssgBinPath, sigmashakeDir)
	}
	if wErr := atomicWrite(libssgSrcPath, libssgSrc); wErr != nil {
		return "", "", fmt.Errorf("antigravity: %w", wErr)
	}
	if wErr := atomicWrite(seccompSrcPath, antigravitySeccompC(ssgBinPath, sigmashakeDir)); wErr != nil {
		return "", "", fmt.Errorf("antigravity: %w", wErr)
	}
	return libssgSrcPath, seccompSrcPath, nil
}

func antigravityPrintLaunchHints(interceptionActive, mcpEnabled bool, p antigravityLaunchPaths) {
	mcpSuffix := "+ MCP governance"
	mcpOnlyLabel := "MCP governance only"
	runtimeOnlyLabel := "shell/Node.js/Python runtime interception only (MCP governance DISABLED by toggle)"
	if !mcpEnabled {
		mcpSuffix = "(MCP governance DISABLED by toggle)"
		mcpOnlyLabel = runtimeOnlyLabel
	}

	switch {
	case interceptionActive:
		fmt.Fprintf(os.Stderr, "[ssg] Antigravity adapter installed (OS-level interception ACTIVE %s).\n", mcpSuffix)
		preloadVar := "LD_PRELOAD"
		if runtime.GOOS == "darwin" {
			preloadVar = "DYLD_INSERT_LIBRARIES"
		}
		fmt.Fprintln(os.Stderr, "[ssg] START THE ANTIGRAVITY AGENT WITH:")
		fmt.Fprintf(os.Stderr,
			"[ssg]   %s=\"%s\" \\\n"+
				"[ssg]   NODE_OPTIONS=\"--require %s\" \\\n"+
				"[ssg]   PYTHONPATH=\"%s:${PYTHONPATH}\" \\\n"+
				"[ssg]   SHELL=%s \\\n"+
				"[ssg]   %s antigravity-agent-command\n",
			preloadVar, p.libssg, p.nodeHook, filepath.Dir(p.pythonHook), p.wrapper, p.seccomp)
	case runtime.GOOS == "windows":
		fmt.Fprintf(os.Stderr, "[ssg] Antigravity adapter installed (%s — Windows has no LD_PRELOAD/dlsym equivalent; this is expected, not a failure).\n", mcpOnlyLabel)
		antigravityPrintRuntimeOnlyLaunch(mcpOnlyLabel, p)
	default:
		fmt.Fprintf(os.Stderr, "[ssg] Antigravity adapter installed (%s — OS-level file interception did NOT compile; install a C compiler (gcc) and re-run `ssg init --client=antigravity` to enable it).\n", mcpOnlyLabel)
		antigravityPrintRuntimeOnlyLaunch(mcpOnlyLabel, p)
	}
}

func antigravityPrintRuntimeOnlyLaunch(mcpOnlyLabel string, p antigravityLaunchPaths) {
	fmt.Fprintf(os.Stderr, "[ssg] START THE ANTIGRAVITY AGENT WITH (%s):\n", mcpOnlyLabel)
	fmt.Fprintf(os.Stderr,
		"[ssg]   NODE_OPTIONS=\"--require %s\" \\\n"+
			"[ssg]   PYTHONPATH=\"%s:${PYTHONPATH}\" \\\n"+
			"[ssg]   SHELL=%s \\\n"+
			"[ssg]   antigravity-agent-command\n",
		p.nodeHook, filepath.Dir(p.pythonHook), p.wrapper)
}

func antigravityWriteRulesAndHooks(projectDir, ssgBinPath, hooksJSONPath string) error {
	userRulesPath := filepath.Join(projectDir, ".sigmashake", "antigravity-rules.md")
	if wErr := atomicWrite(userRulesPath, antigravityUserRulesMd()); wErr != nil {
		return fmt.Errorf("antigravity: %w", wErr)
	}
	fmt.Fprintf(os.Stderr, "[ssg] Created user rules at %s\n", userRulesPath)

	if mErr := antigravityWriteHooksJSON(hooksJSONPath, ssgBinPath); mErr != nil {
		return fmt.Errorf("antigravity: hooks.json: %w", mErr)
	}
	fmt.Fprintf(os.Stderr, "[ssg] Wrote native PreToolUse + PostToolUse hooks to %s\n", hooksJSONPath)
	return nil
}

func antigravityApplyMcpConfig(spec ssgCommandSpec, mcpEnabled bool, mcpToolGroups []string) error {
	mcpConfigPath := antigravityUnifiedMcpConfigPath()
	if !mcpEnabled {
		if rErr := jsonSafeMergeRemove(mcpConfigPath, "mcpServers", "ssg-governance"); rErr != nil {
			return fmt.Errorf("antigravity: %w", rErr)
		}
		fmt.Fprintln(os.Stderr, "[ssg] MCP disabled by toggle — skipped mcp_config.json registration.")
		return nil
	}
	if mkErr := os.MkdirAll(filepath.Dir(mcpConfigPath), 0o755); mkErr != nil {
		return fmt.Errorf("antigravity: %w", mkErr)
	}
	entrySpec := initApplyMcpToolGroups(spec, mcpToolGroups)
	if mErr := jsonSafeMergeSet(mcpConfigPath, "mcpServers", "ssg-governance", entrySpec); mErr != nil {
		return fmt.Errorf("antigravity: mcp_config.json: %w", mErr)
	}
	fmt.Fprintf(os.Stderr, "[ssg] Wrote MCP config to %s\n", mcpConfigPath)
	return nil
}

func antigravityPrintNextSteps(mcpEnabled bool) {
	fmt.Fprintln(os.Stderr, "[ssg] STEP 1 — Add governance rules to Antigravity user rules:")
	fmt.Fprintln(os.Stderr, "[ssg]   Copy .sigmashake/antigravity-rules.md into your user rules config.")
	if mcpEnabled {
		fmt.Fprintln(os.Stderr, "[ssg] STEP 2 — Restart Antigravity to load the MCP server.")
	} else {
		fmt.Fprintln(os.Stderr, "[ssg] STEP 2 — MCP disabled by toggle — no MCP server to load. Restart")
		fmt.Fprintln(os.Stderr, "[ssg]   Antigravity to pick up any OS-level interception changes.")
	}
	fmt.Fprintln(os.Stderr, "[ssg] STEP 3 — (Optional) Start daemon for <5ms eval latency: ssg daemon")
	fmt.Fprintln(os.Stderr, "[ssg] VERIFY: ssg status | ssg blocked")
}

func initUninstallAntigravity(projectDir string) error {
	hooksRoot := ssgHooksDirGo()
	libExt := "libssg.so"
	if runtime.GOOS == "darwin" {
		libExt = "libssg.dylib"
	}
	extra := []string{
		filepath.Join(hooksRoot, "hooks", libExt),
		filepath.Join(hooksRoot, "bin", "ssg-seccomp"),
	}
	removeMultiClientRuntimeHooks(projectDir, extra...)

	userRulesPath := filepath.Join(projectDir, ".sigmashake", "antigravity-rules.md")
	if _, err := os.Stat(userRulesPath); err == nil {
		if rmErr := os.Remove(userRulesPath); rmErr == nil {
			fmt.Fprintf(os.Stderr, "[ssg] Removed %s\n", userRulesPath)
		}
	}

	hooksJSONPath := antigravityHooksJSONPath(projectDir)
	if rmErr := jsonSafeMergeRemove(hooksJSONPath, "", "ssg-governance"); rmErr != nil {
		fmt.Fprintf(os.Stderr, "[ssg] Warning: could not clean up %s: %v\n", hooksJSONPath, rmErr)
	} else {
		fmt.Fprintf(os.Stderr, "[ssg] Removed ssg-governance hook from %s (if present)\n", hooksJSONPath)
	}

	mcpConfigPath := antigravityUnifiedMcpConfigPath()
	if rmErr := jsonSafeMergeRemove(mcpConfigPath, "mcpServers", "ssg-governance"); rmErr != nil {
		fmt.Fprintf(os.Stderr, "[ssg] Warning: could not clean up %s: %v\n", mcpConfigPath, rmErr)
	} else {
		fmt.Fprintf(os.Stderr, "[ssg] Removed ssg-governance MCP entry from %s (if present)\n", mcpConfigPath)
	}

	return nil
}
