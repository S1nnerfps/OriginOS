#ifndef ORIGINOS_HUGINN_MEMORY_H
#define ORIGINOS_HUGINN_MEMORY_H

enum { WINDOW_GLOBAL, WINDOW_TOOLS, WINDOW_SCOPES };
enum { WINDOW_THEME, WINDOW_PALETTE, WINDOW_FONT, WINDOW_DENSITY, WINDOW_BORDER, WINDOW_FIELDS };
enum { PREFERENCE_VALUE = 49, MEMORY_HEADER = 8 };
static const char *const window_field[WINDOW_FIELDS] = {"theme", "palette", "font", "density", "border"};
static const char *const window_scope[WINDOW_SCOPES] = {"global", "tools"};
static const char *const memory_file[] = {"/.huginn-prefs0", "/.huginn-prefs1"};

struct window_memory {
    unsigned generation;
    int slot;
    char values[WINDOW_SCOPES][WINDOW_FIELDS][PREFERENCE_VALUE];
};

enum { MEMORY_PAYLOAD = WINDOW_SCOPES * WINDOW_FIELDS * PREFERENCE_VALUE,
       MEMORY_BYTES = MEMORY_HEADER + MEMORY_PAYLOAD + 4 };
static unsigned char memory_bytes[MEMORY_BYTES];

_Static_assert(sizeof(unsigned) == 4, "preference generation and checksum are 32 bits");

static int preference_name(const char *name, const char *const *words, unsigned count) {
    for (unsigned i = 0; i < count; i++) if (text_equal(name, words[i])) return (int)i;
    return -1;
}

static unsigned memory_checksum(const unsigned char *bytes) {
    unsigned hash = 2166136261u;
    for (unsigned i = 0; i < MEMORY_BYTES - 4; i++) hash = (hash ^ bytes[i]) * 16777619u;
    return hash;
}

static int valid_preference_value(const char *value, unsigned length) {
    if (!length || length >= PREFERENCE_VALUE || value[0] == ' ' || value[length - 1] == ' ') return 0;
    for (unsigned i = 0; i < length; i++) if ((unsigned char)value[i] < 32 || (unsigned char)value[i] > 126) return 0;
    return 1;
}

/* Return 1 for a full valid snapshot, 0 for a missing file, and -1 for damage. */
static int read_memory_slot(int slot, struct window_memory *snapshot) {
    long fd = os_open(memory_file[slot], O_RDONLY);
    if (fd < 0) return 0;
    unsigned used = 0;
    while (used < MEMORY_BYTES) {
        unsigned count = MEMORY_BYTES - used;
        if (count > 64) count = 64;
        long n = os_read(fd, memory_bytes + used, count);
        if (n <= 0 || (unsigned long)n > count) break;
        used += (unsigned)n;
    }
    char extra;
    int complete = used == MEMORY_BYTES && os_read(fd, &extra, 1) == 0;
    if (os_close(fd) || !complete || memory_bytes[0] != 'H' || memory_bytes[1] != 'G' ||
        memory_bytes[2] != 'P' || memory_bytes[3] != '1' ||
        load_u32_le(memory_bytes + MEMORY_BYTES - 4) != memory_checksum(memory_bytes)) return -1;

    unsigned offset = MEMORY_HEADER;
    for (unsigned scope = 0; scope < WINDOW_SCOPES; scope++) {
        for (unsigned field = 0; field < WINDOW_FIELDS; field++, offset += PREFERENCE_VALUE) {
            const char *value = (const char *)memory_bytes + offset;
            unsigned length = 0;
            while (length < PREFERENCE_VALUE && value[length]) length++;
            if (length && !valid_preference_value(value, length)) return -1;
            for (unsigned i = length; i < PREFERENCE_VALUE; i++) if (value[i]) return -1;
            for (unsigned i = 0; i < PREFERENCE_VALUE; i++) snapshot->values[scope][field][i] = value[i];
        }
    }
    snapshot->slot = slot;
    snapshot->generation = load_u32_le(memory_bytes + 4);
    return 1;
}

static int load_window_memory(struct window_memory *memory) {
    *memory = (struct window_memory){.slot = -1};
    struct window_memory first, second;
    int a = read_memory_slot(0, &first), b = read_memory_slot(1, &second);
    if (a == 1 && b == 1) {
        /* Unsigned subtraction handles wraparound between successive saves.
           Equal generations and the ambiguous half-range both prefer slot 0. */
        unsigned distance = second.generation - first.generation;
        *memory = distance && distance < 0x80000000u ? second : first;
    } else if (a == 1) *memory = first;
    else if (b == 1) *memory = second;
    else if (a < 0 || b < 0) return -1;
    return 0;
}

/* Write the next generation to the inactive file. A damaged or interrupted
   write leaves the previous complete generation available for recovery. */
static int save_window_memory(const struct window_memory *memory) {
    memory_bytes[0] = 'H'; memory_bytes[1] = 'G'; memory_bytes[2] = 'P'; memory_bytes[3] = '1';
    store_u32_le(memory_bytes + 4, memory->generation + 1);
    unsigned offset = MEMORY_HEADER;
    for (unsigned scope = 0; scope < WINDOW_SCOPES; scope++)
        for (unsigned field = 0; field < WINDOW_FIELDS; field++)
            for (unsigned i = 0; i < PREFERENCE_VALUE; i++)
                memory_bytes[offset++] = (unsigned char)memory->values[scope][field][i];
    store_u32_le(memory_bytes + offset, memory_checksum(memory_bytes));
    long fd = os_open(memory_file[memory->slot == 0 ? 1 : 0], O_CREAT | O_TRUNC | O_WRONLY);
    if (fd < 0) return -1;
    int status = write_all(fd, (const char *)memory_bytes, MEMORY_BYTES);
    if (os_close(fd)) return -1;
    return status;
}

static int update_window_memory(int scope, int field, const char *value) {
    unsigned length = text_length(value);
    if (length && !valid_preference_value(value, length)) return -1;
    struct window_memory memory;
    if (load_window_memory(&memory)) return -1;
    char *current = memory.values[scope][field];
    if (text_equal(current, value)) return 0;
    for (unsigned i = 0; i < PREFERENCE_VALUE; i++) current[i] = i < length ? value[i] : 0;
    return save_window_memory(&memory);
}

#endif
