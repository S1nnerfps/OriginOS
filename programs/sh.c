#include "common.h"

/* Static buffers keep the 4 KiB user stack available to C and syscall frames. */
static char line[256];
static char *arguments[2][5];
static unsigned counts[2];
static char paths[2][32];
static int skip_lf;

static int read_line(void) {
    unsigned used = 0;
    int overflow = 0;
    for (;;) {
        char c;
        long n = os_read(0, &c, 1);
        if (n == 0) return -1;
        if (n != 1) { failure("sh", "terminal read failed"); return -1; }
        if (skip_lf) { skip_lf = 0; if (c == '\n') continue; }
        if (c == '\r' || c == '\n') {
            skip_lf = c == '\r';
            print_fd(1, "\r\n");
            line[used] = 0;
            if (overflow) { failure("sh", "command too long"); return 0; }
            return 1;
        }
        if (c == 8 || c == 127) {
            if (used && !overflow) { used--; print_fd(1, "\b \b"); }
            continue;
        }
        if (c == 4 && used == 0) return -1;
        if (c < 32 && c != '\t') continue;
        if (overflow || used == sizeof(line) - 1) { overflow = 1; continue; }
        line[used++] = c;
        write_all(1, &c, 1);
    }
}

/* Deliberately bounded shell syntax: whitespace arguments and one pipe. */
static int parse(void) {
    unsigned side = 0, i = 0;
    counts[0] = counts[1] = 0;
    for (unsigned s = 0; s < 2; s++) for (unsigned a = 0; a < 5; a++) arguments[s][a] = 0;
    while (line[i]) {
        if (line[i] == ' ' || line[i] == '\t') { line[i++] = 0; continue; }
        if (line[i] == '|') {
            if (side || !counts[0]) return -1;
            line[i++] = 0; side = 1; continue;
        }
        if (counts[side] == 4) return -1;
        arguments[side][counts[side]++] = &line[i];
        unsigned length = 0;
        while (line[i] && line[i] != ' ' && line[i] != '\t' && line[i] != '|') {
            /* Unsupported quoting/redirection is rejected instead of silently
               writing surprising filenames or changing command meaning. */
            if (line[i] == '"' || line[i] == '\'' || line[i] == '<' || line[i] == '>' || line[i] == '&') return -1;
            i++; if (++length > 63) return -1;
        }
        if (line[i] == '|') {
            if (side) return -1;
            line[i++] = 0; side = 1;
        } else if (line[i]) line[i++] = 0;
    }
    if (!counts[0]) return 0;
    if (side && !counts[1]) return -1;
    return (int)side + 1;
}
static int resolve(unsigned side) {
    const char *name = arguments[side][0];
    unsigned used = 0;
    if (name[0] != '/') {
        const char prefix[] = "/bin/";
        for (unsigned i = 0; prefix[i]; i++) paths[side][used++] = prefix[i];
        for (unsigned i = 0; name[i]; i++) if (name[i] == '/') return -1;
    }
    for (unsigned i = 0; name[i]; i++) {
        if (used == sizeof(paths[side]) - 1) return -1;
        paths[side][used++] = name[i];
    }
    paths[side][used] = 0;
    return 0;
}
static __attribute__((noreturn)) void execute(unsigned side, int input, int output, int pipe_read, int pipe_write) {
    if ((input >= 0 && os_dup2(input, 0) != 0) || (output >= 0 && os_dup2(output, 1) != 1)) {
        failure("sh", "pipe redirection failed"); os_exit(126);
    }
    if (pipe_read >= 0 && pipe_read != 0 && pipe_read != 1) os_close(pipe_read);
    if (pipe_write >= 0 && pipe_write != 0 && pipe_write != 1) os_close(pipe_write);
    os_exec(paths[side], (const char *const *)arguments[side]);
    failure("sh", "cannot execute program"); os_exit(127);
}
static void wait_children(unsigned count) {
    while (count) {
        int status;
        long child = os_wait(&status);
        if (child < 0) { failure("sh", "wait failed"); return; }
        count--;
        if (status) {
            print_fd(2, "sh: child "); print_number(2, (unsigned long)child);
            print_fd(2, " exited with status ");
            if (status < 0) { print_fd(2, "-"); print_number(2, (unsigned long)(-(long)status)); }
            else print_number(2, (unsigned long)status);
            print_fd(2, "\n");
        }
    }
}
int program_main(long argc, char **argv) {
    (void)argc; (void)argv;
    print_fd(1, "OriginOS user shell (help for commands)\r\n");
    for (;;) {
        print_fd(1, "origin$ ");
        int input = read_line();
        if (input < 0) return 0;
        if (!input) continue;
        int commands = parse();
        if (commands < 0) { failure("sh", "syntax: max 4 args, 63 bytes each, one pipe; no quotes/redirection"); continue; }
        if (!commands) continue;
        if (commands == 1 && text_equal(arguments[0][0], "exit")) {
            if (counts[0] != 1) { failure("sh", "usage: exit"); continue; }
            return 0;
        }
        if (commands == 1 && text_equal(arguments[0][0], "help")) {
            print_fd(1, "help exit mem irq ps; ls cat echo write append mkdir rm args gen check fault orphan\r\n"
                        "absolute paths, /bin commands; max 4 args (no quotes); producer | consumer\r\n");
#ifdef SYS_SHUTDOWN
            print_fd(1, "shutdown\r\n");
#endif
            continue;
        }
#ifdef SYS_SHUTDOWN
        if (commands == 1 && text_equal(arguments[0][0], "shutdown")) {
            os_shutdown(); failure("sh", "shutdown failed"); continue;
        }
#endif
#ifdef SYS_INFO
        if (commands == 1 && (text_equal(arguments[0][0], "mem") || text_equal(arguments[0][0], "irq") || text_equal(arguments[0][0], "ps"))) {
            if (counts[0] != 1) { failure("sh", "info command takes no arguments"); continue; }
            long kind = text_equal(arguments[0][0], "mem") ? 0 : text_equal(arguments[0][0], "irq") ? 1 : 2;
            if (os_info(kind) < 0) failure("sh", "info failed");
            continue;
        }
#endif
        if (resolve(0) || (commands == 2 && resolve(1))) { failure("sh", "program path too long or not absolute"); continue; }
        if (commands == 1) {
            long child = os_fork();
            if (!child) execute(0, -1, -1, -1, -1);
            if (child < 0) { failure("sh", "fork failed"); continue; }
            wait_children(1);
            continue;
        }
        int ends[2];
        if (os_pipe(ends)) { failure("sh", "pipe failed"); continue; }

        /* Both stages must exist before waiting. The 640-byte test stream
           cannot fit in a 256-byte pipe without a concurrent reader. */
        long first = os_fork();
        if (!first) execute(0, -1, ends[1], ends[0], ends[1]);
        if (first < 0) {
            os_close(ends[0]); os_close(ends[1]); failure("sh", "fork failed"); continue;
        }
        long second = os_fork();
        if (!second) execute(1, ends[0], -1, ends[0], ends[1]);
        /* Close both ends before waiting, including a failed second fork.
           Then the first child sees EOF/broken pipe rather than deadlocking. */
        os_close(ends[0]); os_close(ends[1]);
        if (second < 0) failure("sh", "second fork failed");
        wait_children(second < 0 ? 1 : 2);
    }
}
