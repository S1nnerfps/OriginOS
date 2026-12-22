#ifndef ORIGINOS_PROGRAM_COMMON_H
#define ORIGINOS_PROGRAM_COMMON_H
#include "../user/abi.h"

static inline unsigned text_length(const char *s) {
    unsigned n = 0;
    while (s[n]) n++;
    return n;
}
static inline int text_equal(const char *a, const char *b) {
    while (*a && *a == *b) { a++; b++; }
    return *a == *b;
}

static inline char ascii_lower(char c) {
    return c >= 'A' && c <= 'Z' ? (char)(c + 'a' - 'A') : c;
}

enum { WINDOW_TITLE_MAX = 18 };

static inline int valid_window_title(const char *title) {
    unsigned length = text_length(title);
    if (!length || length > WINDOW_TITLE_MAX || title[0] == ' ' || title[length - 1] == ' ') return 0;
    for (unsigned i = 0; title[i]; i++) {
        char c = ascii_lower(title[i]);
        if (!((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == ' ' || c == '-')) return 0;
    }
    return 1;
}

static inline unsigned load_u32_le(const unsigned char *bytes) {
    return (unsigned)bytes[0] | (unsigned)bytes[1] << 8 |
           (unsigned)bytes[2] << 16 | (unsigned)bytes[3] << 24;
}

static inline void store_u32_le(unsigned char *bytes, unsigned value) {
    for (unsigned i = 0; i < 4; i++) bytes[i] = (unsigned char)(value >> (8 * i));
}
/* All user IO is bounded by the current 64-byte syscall contract. */
static inline int write_all(long fd, const char *s, unsigned n) {
    while (n) {
        unsigned chunk = n > 64 ? 64 : n;
        long written = os_write(fd, s, chunk);
        if (written <= 0 || (unsigned long)written > chunk) return -1;
        s += written;
        n -= (unsigned)written;
    }
    return 0;
}
static inline int print_fd(long fd, const char *s) {
    return write_all(fd, s, text_length(s));
}
static inline void print_number(long fd, unsigned long value) {
    char digits[21];
    unsigned count = 0;
    do { digits[count++] = (char)('0' + value % 10); value /= 10; } while (value);
    while (count) write_all(fd, &digits[--count], 1);
}
static inline int failure(const char *program, const char *reason) {
    print_fd(2, program); print_fd(2, ": "); print_fd(2, reason); print_fd(2, "\n");
    return 1;
}
#endif
