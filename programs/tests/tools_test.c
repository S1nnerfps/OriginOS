#include <assert.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#define program_main tools_main
#include "../tools.c"
#undef program_main

static char source[1024], output[4096];
static unsigned source_size, source_at, output_at, close_count, dir_index;
static long opened_flags, sought, write_failure;
static long relay_calls, relay_allowed;
long os_fork(void) { return 100; }
long os_sleep(unsigned long ms) { assert(ms == 50); return 0; }
long os_relay(long operation, void *data, unsigned long length) {
    assert(operation == relay_calls++);
    if (operation == RELAY_READ || operation == RELAY_WRITE) assert(data && length == 1);
    else assert(!data && !length);
    return relay_allowed ? 0 : -1;
}
__attribute__((noreturn)) void os_exit(long status) { (void)status; abort(); }
long os_read(long fd, void *out, unsigned long n) {
    assert((fd == 0 || fd == 3) && n <= 64);
    if (n > 7) n = 7;
    if (n > source_size - source_at) n = source_size - source_at;
    memcpy(out, source + source_at, n); source_at += (unsigned)n; return (long)n;
}
long os_write(long fd, const void *in, unsigned long n) {
    assert(fd >= 1 && fd <= 3 && n <= 64);
    if (write_failure && fd != 2) return -1;
    if (n > 3) n = 3;
    assert(output_at + n + 1 < sizeof(output));
    memcpy(output + output_at, in, n); output_at += (unsigned)n; output[output_at] = 0; return (long)n;
}
long os_open(const char *path, unsigned long flags) { assert(path[0] == '/'); opened_flags = (long)flags; return 3; }
long os_close(long fd) { assert(fd == 3); close_count++; return 0; }
long os_fstat(long fd, struct os_stat *s) { assert(fd == 3); memset(s, 0, sizeof(*s)); s->size = 12; return 0; }
long os_seek(long fd, unsigned long n) { assert(fd == 3); sought = (long)n; return (long)n; }
long os_mkdir(const char *path) { assert(!strcmp(path, "/dir")); return 0; }
long os_unlink(const char *path) { assert(!strcmp(path, "/dir")); return 0; }
long os_readdir(long fd, struct os_dirent *e) {
    assert(fd == 3);
    const char *names[] = {".", "..", "note"};
    if (dir_index == 3) return 0;
    memset(e, 0, sizeof(*e)); e->inode = dir_index + 1; strcpy(e->name, names[dir_index++]); return 1;
}
static void reset(void) {
    source_size = source_at = output_at = close_count = dir_index = 0;
    output[0] = 0; opened_flags = sought = -1; write_failure = 0;
}
int main(void) {
    char *gen[] = {"/bin/gen", 0}, *check[] = {"check", 0};
    reset(); assert(tools_main(1, gen) == 0 && output_at == 640);
    for (unsigned i = 0; i < 640; i++) assert(output[i] == (char)('0' + i % 10));
    memcpy(source, output, 640); reset(); source_size = 640;
    assert(tools_main(1, check) == 0 && !strcmp(output, "STREAM640 OK\n"));
    reset(); source_size = 640; source[63] ^= 1; assert(tools_main(1, check) != 0); source[63] ^= 1;
    reset(); source_size = 639; assert(tools_main(1, check) != 0);
    reset(); source_size = 641; source[640] = 'x'; assert(tools_main(1, check) != 0);
    reset(); write_failure = 1; assert(tools_main(1, gen) != 0);

    char *echo[] = {"echo", "hello", "world", 0};
    reset(); assert(tools_main(3, echo) == 0 && !strcmp(output, "hello world\n"));
    char *cat_args[] = {"cat", "/note", 0};
    reset(); source_size = 200;
    for (unsigned i = 0; i < source_size; i++) source[i] = (char)('a' + i % 26);
    assert(tools_main(2, cat_args) == 0 && output_at == 200 && !memcmp(source, output, 200));
    assert(close_count == 1 && opened_flags == O_RDONLY);
    char *write_args[] = {"write", "/note", "hello", "world", 0};
    reset(); assert(tools_main(4, write_args) == 0 && !strcmp(output, "hello world\n"));
    assert(opened_flags == (O_WRONLY | O_CREAT | O_TRUNC) && close_count == 1);
    write_args[0] = "append";
    reset(); assert(tools_main(4, write_args) == 0 && sought == 12 && opened_flags == (O_WRONLY | O_CREAT));
    char *list[] = {"ls", "/", 0};
    reset(); assert(tools_main(2, list) == 0 && !strcmp(output, ".\n..\nnote\n") && close_count == 1);
    char *make[] = {"mkdir", "/dir", 0};
    reset(); assert(tools_main(2, make) == 0); make[0] = "rm"; assert(tools_main(2, make) == 0);
    char *args[] = {"args", "one", "two", 0};
    reset(); assert(tools_main(3, args) == 0 && !strcmp(output, "ARGC=3\n0=args\n1=one\n2=two\n"));
    char *relay[] = {"relay-check", 0};
    reset(); assert(tools_main(1, relay) == 0 && relay_calls == 4);
    reset(); relay_calls = 0; relay_allowed = 1;
    assert(tools_main(1, relay) != 0 && relay_calls == 1);
    puts("PASS tools: short IO, 640-byte exact stream/corruption/EOF, cat, create/truncate/append, directory ABI and argv");
    return 0;
}
