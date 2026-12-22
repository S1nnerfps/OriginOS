#include "common.h"

static char buffer[64];
static struct os_dirent entry;
static struct os_stat metadata;

static int copy_stream(long input, long output) {
    for (;;) {
        long n = os_read(input, buffer, sizeof(buffer));
        if (n < 0 || n > (long)sizeof(buffer)) return -1;
        if (!n) return 0;
        if (write_all(output, buffer, (unsigned)n)) return -1;
    }
}
static int cat(long argc, char **argv) {
    if (argc == 1) return copy_stream(0, 1) ? failure("cat", "IO failed") : 0;
    int result = 0;
    for (long i = 1; i < argc; i++) {
        long fd = os_open(argv[i], O_RDONLY);
        if (fd < 0) { result = failure("cat", "cannot open file"); continue; }
        if (copy_stream(fd, 1)) result = failure("cat", "IO failed");
        if (os_close(fd)) result = failure("cat", "close failed");
    }
    return result;
}
static int ls(long argc, char **argv) {
    if (argc > 2) return failure("ls", "usage: ls [absolute-path]");
    long fd = os_open(argc == 2 ? argv[1] : "/", O_RDONLY);
    if (fd < 0) return failure("ls", "cannot open directory");
    int result = 0;
    for (;;) {
        long n = os_readdir(fd, &entry);
        if (n == 0) break;
        if (n != 1) { result = failure("ls", "not a readable directory"); break; }
        entry.name[27] = 0;
        if (print_fd(1, entry.name) || print_fd(1, "\n")) { result = 1; break; }
    }
    if (os_close(fd)) result = failure("ls", "close failed");
    return result;
}
static int write_file(long argc, char **argv, int append) {
    const char *name = append ? "append" : "write";
    if (argc < 3) return failure(name, "usage: command /path text [text]");
    long fd = os_open(argv[1], O_CREAT | O_WRONLY | (append ? 0 : O_TRUNC));
    if (fd < 0) return failure(name, "cannot open file");
    int result = 0;
    if (append && (os_fstat(fd, &metadata) || os_seek(fd, metadata.size) < 0)) result = failure(name, "seek failed");
    for (long i = 2; i < argc && !result; i++) {
        if ((i != 2 && print_fd(fd, " ")) || print_fd(fd, argv[i])) result = failure(name, "write failed");
    }
    if (!result && print_fd(fd, "\n")) result = failure(name, "write failed");
    if (os_close(fd)) result = failure(name, "close failed");
    return result;
}
static int stream_test(int reader) {
    unsigned offset = 0;
    while (offset < 640) {
        if (!reader) {
            for (unsigned i = 0; i < 64; i++) buffer[i] = (char)('0' + (offset + i) % 10);
            if (write_all(1, buffer, 64)) return failure("gen", "write failed");
            offset += 64;
        } else {
            long n = os_read(0, buffer, sizeof(buffer));
            if (n <= 0 || n > (long)sizeof(buffer) || (unsigned)n > 640 - offset) return failure("check", "short or invalid stream");
            for (long i = 0; i < n; i++) if (buffer[i] != (char)('0' + (offset + (unsigned)i) % 10)) return failure("check", "stream data mismatch");
            offset += (unsigned)n;
        }
    }
    if (reader) {
        if (os_read(0, buffer, 1) != 0) return failure("check", "expected EOF");
        return print_fd(1, "STREAM640 OK\n") ? 1 : 0;
    }
    return 0;
}
int program_main(long argc, char **argv) {
    if (argc < 1 || !argv || !argv[0]) return failure("tool", "missing argv[0]");
    const char *name = argv[0];
    for (const char *p = name; *p; p++) if (*p == '/') name = p + 1;
    if (text_equal(name, "cat")) return cat(argc, argv);
    if (text_equal(name, "ls")) return ls(argc, argv);
    if (text_equal(name, "write")) return write_file(argc, argv, 0);
    if (text_equal(name, "append")) return write_file(argc, argv, 1);
    if (text_equal(name, "echo")) {
        for (long i = 1; i < argc; i++) if ((i != 1 && print_fd(1, " ")) || print_fd(1, argv[i])) return 1;
        return print_fd(1, "\n") ? 1 : 0;
    }
    if (text_equal(name, "mkdir") || text_equal(name, "rm")) {
        if (argc != 2) return failure(name, "expected one absolute path");
        long result = text_equal(name, "rm") ? os_unlink(argv[1]) : os_mkdir(argv[1]);
        return result ? failure(name, "operation failed") : 0;
    }
    if (text_equal(name, "args")) {
        print_fd(1, "ARGC="); print_number(1, (unsigned long)argc); print_fd(1, "\n");
        for (long i = 0; i < argc; i++) { print_number(1, (unsigned long)i); print_fd(1, "="); print_fd(1, argv[i]); print_fd(1, "\n"); }
        return 0;
    }
    if (text_equal(name, "gen") || text_equal(name, "check")) {
        if (argc != 1) return failure(name, "no arguments expected");
        return stream_test(text_equal(name, "check"));
    }
    if (text_equal(name, "fault")) {
        /* Test that a user device store kills this child, leaving sh usable. */
        *(volatile unsigned char *)0x10000000UL = 0x58;
        return failure("fault", "unexpectedly accessed UART");
    }
    if (text_equal(name, "relay-check")) {
        if (argc != 1 || os_relay(RELAY_AVAILABLE, 0, 0) != -1 ||
            os_relay(RELAY_READ, buffer, 1) != -1 ||
            os_relay(RELAY_WRITE, buffer, 1) != -1 || os_relay(RELAY_ABORT, 0, 0) != -1)
            return failure(name, "relay calls were not denied");
        return print_fd(1, "Relay access denied for this program.\n") ? 1 : 0;
    }
    if (text_equal(name, "orphan")) {
        if (argc != 1) return failure(name, "no arguments expected");
        long child = os_fork();
        if (child < 0) return failure(name, "fork failed");
        if (child == 0) { os_sleep(50); os_exit(0); }
        /* Exit before the child so the registered user init must reap it. */
        return 0;
    }
    return failure("tool", "unknown invocation name");
}
