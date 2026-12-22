#include <assert.h>
#include <setjmp.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#define program_main shell_main
#include "../sh.c"
#undef program_main

static const char *input;
static unsigned input_at, output_at, event_at;
static char output[8192], events[64];
static long forks[2];
static unsigned fork_at, wait_at, close_count;
static int wait_requires_closed, exit_code, dup_source, dup_target;
static char executed[32], executed_arg[64];
static jmp_buf exited;
#ifdef SYS_INFO
long os_info(long kind) { assert(kind >= 0 && kind <= 2); return 0; }
#endif
static void event(char c) { assert(event_at + 1 < sizeof(events)); events[event_at++] = c; events[event_at] = 0; }
long os_read(long fd, void *out, unsigned long n) {
    assert(fd == 0 && n == 1);
    if (!input[input_at]) return 0;
    *(char *)out = input[input_at++]; return 1;
}
long os_write(long fd, const void *in, unsigned long n) {
    assert((fd == 1 || fd == 2) && n <= 64);
    if (n > 7) n = 7;
    assert(output_at + n + 1 < sizeof(output));
    memcpy(output + output_at, in, n); output_at += (unsigned)n; output[output_at] = 0;
    return (long)n;
}
long os_pipe(int fds[2]) { event('P'); fds[0] = 3; fds[1] = 4; return 0; }
long os_fork(void) { event('F'); assert(fork_at < 2); return forks[fork_at++]; }
long os_close(long fd) { assert(fd == 3 || fd == 4); close_count++; event('C'); return 0; }
long os_wait(int *status) {
    if (wait_requires_closed) assert(close_count == 2);
    event('W'); *status = 0; return (long)(100 + wait_at++);
}
long os_dup2(long source, long target) { dup_source = (int)source; dup_target = (int)target; event('D'); return target; }
long os_exec(const char *path, const char *const argv[]) {
    event('E'); strcpy(executed, path); strcpy(executed_arg, argv[1] ? argv[1] : ""); return -1;
}
__attribute__((noreturn)) void os_exit(long status) { exit_code = (int)status; longjmp(exited, 1); }
#ifdef SYS_SHUTDOWN
__attribute__((noreturn)) void os_shutdown(void) { abort(); }
#endif
static void reset(const char *text) {
    input = text; input_at = output_at = event_at = fork_at = wait_at = close_count = 0;
    output[0] = events[0] = executed[0] = executed_arg[0] = 0;
    skip_lf = wait_requires_closed = 0;
    forks[0] = 100; forks[1] = 101; dup_source = dup_target = -1;
}
static void parsing(const char *text, int result) {
    assert(strlen(text) < sizeof(line)); strcpy(line, text); assert(parse() == result);
}
int main(void) {
    _Static_assert(sizeof(struct os_stat) == 16, "stat ABI");
    _Static_assert(sizeof(struct os_dirent) == 32, "dirent ABI");
    parsing(" \t ", 0);
    parsing("echo hello world", 1); assert(counts[0] == 3 && !strcmp(arguments[0][2], "world"));
    parsing("gen|check", 2); assert(counts[0] == 1 && counts[1] == 1);
    parsing("cat /file | cat", 2); assert(!resolve(0) && !strcmp(paths[0], "/bin/cat"));
    parsing("/bin/args a b c", 1); assert(!resolve(0) && !strcmp(paths[0], "/bin/args"));
    const char *bad[] = {"| cat", "echo |", "echo || cat", "a | b | c", "a b c d e", "echo 'a'", "cat < /file", "echo a &"};
    for (unsigned i = 0; i < sizeof(bad) / sizeof(bad[0]); i++) parsing(bad[i], -1);
    char long_arg[80]; memset(long_arg, 'a', 63); long_arg[63] = 0;
    parsing(long_arg, 1); assert(resolve(0) == -1);
    long_arg[63] = 'a'; long_arg[64] = 0; parsing(long_arg, -1);
    parsing("../cat", 1); assert(resolve(0) == -1);

    reset("ecx\bho hi\r\nexit\n");
    assert(read_line() == 1 && !strcmp(line, "echo hi"));
    assert(read_line() == 1 && !strcmp(line, "exit"));
    char overflow[300]; memset(overflow, 'a', 270); strcpy(overflow + 270, "\nhelp\n");
    reset(overflow); assert(read_line() == 0); assert(read_line() == 1 && !strcmp(line, "help"));

    reset("echo hi\nexit\n"); assert(shell_main(0, 0) == 0); assert(!strcmp(events, "FW"));
    reset("gen | check\nexit\n"); wait_requires_closed = 1;
    assert(shell_main(0, 0) == 0); assert(!strcmp(events, "PFFCCWW"));
    reset("gen | check\nexit\n"); forks[0] = -1;
    assert(shell_main(0, 0) == 0); assert(!strcmp(events, "PFCC"));
    reset("gen | check\nexit\n"); forks[1] = -1; wait_requires_closed = 1;
    assert(shell_main(0, 0) == 0); assert(!strcmp(events, "PFFCCW"));

    reset("cat /note | cat\n"); forks[1] = 0;
    if (!setjmp(exited)) { shell_main(0, 0); assert(!"child returned"); }
    assert(exit_code == 127 && dup_source == 3 && dup_target == 0);
    assert(!strcmp(events, "PFFDCCE") && !strcmp(executed, "/bin/cat"));
    assert(!strcmp(executed_arg, ""));
    puts("PASS shell: syntax/limits, CRLF/edit/overflow, short output, pipeline close-before-wait, failed forks, child dup/exec");
    return 0;
}
