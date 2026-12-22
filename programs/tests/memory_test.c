#include <assert.h>
#include <stdio.h>
#include <string.h>
#include "../common.h"
#include "../huginn_memory.h"

static unsigned char disk[2][MEMORY_BYTES];
static int valid[2];
static unsigned size[2], offset[2];
static long write_budget = -1;

long os_open(const char *path, unsigned long flags) {
    unsigned slot = strcmp(path, memory_file[0]) != 0;
    assert(!strcmp(path, memory_file[slot]));
    offset[slot] = 0;
    if (flags == O_RDONLY) return valid[slot] ? (long)slot : -1;
    assert(flags == (O_CREAT | O_TRUNC | O_WRONLY));
    size[slot] = 0;
    valid[slot] = 1;
    return (long)slot;
}

long os_read(long fd, void *out, unsigned long count) {
    assert(fd >= 0 && fd < 2 && count <= 64);
    if (count > 11) count = 11;
    if (count > size[fd] - offset[fd]) count = size[fd] - offset[fd];
    memcpy(out, disk[fd] + offset[fd], count);
    offset[fd] += (unsigned)count;
    return (long)count;
}

long os_write(long fd, const void *data, unsigned long count) {
    assert(fd >= 0 && fd < 2 && count <= 64);
    if (!write_budget) return -1;
    if (count > 7) count = 7;
    if (write_budget >= 0 && count > (unsigned long)write_budget) count = (unsigned long)write_budget;
    assert(size[fd] + count <= MEMORY_BYTES);
    memcpy(disk[fd] + size[fd], data, count);
    size[fd] += (unsigned)count;
    if (write_budget >= 0) write_budget -= (long)count;
    return (long)count;
}

long os_close(long fd) { assert(fd >= 0 && fd < 2); return 0; }

int main(void) {
    struct window_memory actual;
    assert(preference_name("theme", window_field, WINDOW_FIELDS) == WINDOW_THEME);
    assert(!load_window_memory(&actual) && actual.slot == -1);
    assert(update_window_memory(WINDOW_GLOBAL, WINDOW_THEME, " ") == -1);
    assert(!update_window_memory(WINDOW_GLOBAL, WINDOW_THEME, "muted dark"));
    assert(!load_window_memory(&actual) && actual.slot == 0);
    assert(!strcmp(actual.values[WINDOW_GLOBAL][WINDOW_THEME], "muted dark"));
    assert(!update_window_memory(WINDOW_TOOLS, WINDOW_BORDER, "thin"));
    assert(!load_window_memory(&actual) && actual.slot == 1);

    write_budget = MEMORY_BYTES - 2;
    assert(update_window_memory(WINDOW_GLOBAL, WINDOW_THEME, "light") == -1);
    assert(!load_window_memory(&actual) && actual.slot == 1);
    assert(!strcmp(actual.values[WINDOW_GLOBAL][WINDOW_THEME], "muted dark"));
    assert(!strcmp(actual.values[WINDOW_TOOLS][WINDOW_BORDER], "thin"));
    write_budget = -1;
    assert(!update_window_memory(WINDOW_GLOBAL, WINDOW_THEME, "light"));
    assert(!load_window_memory(&actual) && actual.slot == 0);
    assert(!strcmp(actual.values[WINDOW_GLOBAL][WINDOW_THEME], "light"));
    disk[0][MEMORY_HEADER] ^= 1;
    assert(!load_window_memory(&actual) && actual.slot == 1);
    assert(!strcmp(actual.values[WINDOW_GLOBAL][WINDOW_THEME], "muted dark"));

    /* Advance the two valid generations through the 32-bit counter wrap. */
    store_u32_le(disk[1] + 4, 0xffffffffu);
    store_u32_le(disk[1] + MEMORY_BYTES - 4, memory_checksum(disk[1]));
    assert(!update_window_memory(WINDOW_TOOLS, WINDOW_BORDER, ""));
    assert(!load_window_memory(&actual) && actual.slot == 0 && actual.generation == 0);
    assert(!*actual.values[WINDOW_TOOLS][WINDOW_BORDER]);

    disk[0][0] = disk[1][0] = 0;
    assert(load_window_memory(&actual) == -1);
    assert(update_window_memory(WINDOW_GLOBAL, WINDOW_THEME, "light") == -1);
    assert(disk[0][0] == 0 && disk[1][0] == 0);
    puts("PASS Huginn memory: short IO, committed generations, torn writes, checksums, deletion and damaged-store preservation");
    return 0;
}
