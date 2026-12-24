#include "common.h"
#include "huginn_memory.h"
#include "huginn_relay.h"
#include "huginn_result.h"

enum action {
    EMPTY, WORKERS, LOCAL_CHAIN, PLAN_TRACE, PLAN_RETRY, PLAN_ROLLBACK, PIPE_TEST, TASK_STATS, TASK_BUDGET, HELP, EXIT, READ_NOTE, LIST_DEMO, STATUS, DEBUG_SHELL,
    MODEL, MODEL_TEACH, MODEL_LESSONS, MODEL_CLEAR, MODEL_QUERY, CLOUD, PROXY_HUGR, AMBIGUOUS, NEED_PATH, BAD_PREFIX, UNSUPPORTED,
    MEMORY_LIST, MEMORY_PAUSE, MEMORY_RESUME, MEMORY_SAVE, MEMORY_FORGET, CAPABILITY_LIST, SHUTDOWN,
    SHOW_RESULT, SAVE_RESULT, LOAD_RESULT, DISPLAY_SESSION, DESKTOP, OPEN_DRAFT, AMBIGUOUS_POWER,
    RENAME_DRAFT, DRAFT_TARGET_NEEDED, DRAFT_NAME_NEEDED, DRAFT_WRONG_MODE
};
struct request {
    enum action action;
    const char *path;
};

enum capability_argument { NO_ARGUMENT, DEMO_PATH_ARGUMENT, SCOPE_FIELD_ARGUMENT, SCOPE_VALUE_ARGUMENT, TITLE_ARGUMENT, BUDGET_ARGUMENT };
struct capability {
    enum action action;
    const char *name;
    const char *mode;
    enum capability_argument argument;
    const char *effect;
    int relay_plan;
    const char *confirmation_preview;
};

static const char *const argument_syntax[] = {
    [NO_ARGUMENT] = "-", [DEMO_PATH_ARGUMENT] = "/demo/PATH",
    [SCOPE_FIELD_ARGUMENT] = "SCOPE FIELD", [SCOPE_VALUE_ARGUMENT] = "SCOPE FIELD VALUE",
    [TITLE_ARGUMENT] = "TITLE", [BUDGET_ARGUMENT] = "1..64|auto"
};
static const struct capability capabilities[] = {
    {READ_NOTE, "file.read", "hugr", DEMO_PATH_ARGUMENT, "read-only", 1, 0},
    {LIST_DEMO, "demo.list", "hugr", NO_ARGUMENT, "read-only", 1, 0},
    {PIPE_TEST, "pipe.test", "seid", NO_ARGUMENT, "diagnostic", 0, 0},
    {TASK_STATS, "task.stats", "seid", NO_ARGUMENT, "read-only", 0, 0},
    {TASK_BUDGET, "task.budget", "seid", BUDGET_ARGUMENT, "session-state", 0, 0},
    {STATUS, "system.status", "seid", NO_ARGUMENT, "read-only", 0, 0},
    {DEBUG_SHELL, "debug.shell", "seid", NO_ARGUMENT, "interactive", 0, 0},
    {CAPABILITY_LIST, "capabilities.list", "seid", NO_ARGUMENT, "read-only", 0, 0},
    {MEMORY_LIST, "memory.list", "seid", NO_ARGUMENT, "read-only", 0, 0},
    {MEMORY_SAVE, "memory.remember", "seid", SCOPE_VALUE_ARGUMENT, "persist", 0, 0},
    {MEMORY_FORGET, "memory.forget", "seid", SCOPE_FIELD_ARGUMENT, "persist", 0, 0},
    {MEMORY_PAUSE, "memory.pause", "seid", NO_ARGUMENT, "session-state", 0, 0},
    {MEMORY_RESUME, "memory.resume", "seid", NO_ARGUMENT, "session-state", 0, 0},
    {SHUTDOWN, "system.shutdown", "seid", NO_ARGUMENT, "power-off", 0, "Shut down the current OriginOS instance."},
    {SHOW_RESULT, "result.last", "seid", NO_ARGUMENT, "read-only", 0, 0},
    {SAVE_RESULT, "result.save", "seid", NO_ARGUMENT, "persist", 0, 0},
    {LOAD_RESULT, "result.saved", "seid", NO_ARGUMENT, "read-only", 0, 0},
    {DESKTOP, "display.desktop", "seid", NO_ARGUMENT, "interactive", 0, 0},
    {DISPLAY_SESSION, "display.session", "seid", NO_ARGUMENT, "interactive", 0, 0},
    {OPEN_DRAFT, "window.open-draft", "seid", NO_ARGUMENT, "interactive", 0, 0},
    {RENAME_DRAFT, "window.rename-draft", "seid", TITLE_ARGUMENT, "session-state", 0, 0},
};

#define RELEASE_NOTE "/demo/release-note"
#define DESIGN_NOTE "/demo/design-note"
enum { FILE_LIMIT = 512 };
static char line[256];
static int skip_lf;
static char editable[sizeof(line)];
static char proxy_prompt[sizeof(line) + 64];
static int memory_paused;
enum draft_kind { NO_DRAFT, DRAFT_DARK, DRAFT_LIGHT, DRAFT_BROWSER };
static enum draft_kind pending_draft;
static char draft_title[BROWSER_TITLE_MAX + 1];

/* Finish one Unicode scalar before passing bytes to the terminal or relay. */
static int utf8_input(unsigned char bytes[4], unsigned *length, unsigned char c, unsigned *scalar) {
    if (*length && (c & 0xc0) != 0x80) return -1;
    bytes[(*length)++] = c;
    unsigned char first = bytes[0];
    unsigned need = 1, value = first, minimum = 0;
    if (first >= 0xc2 && first <= 0xdf) {
        need = 2; value = first & 31; minimum = 0x80;
    } else if (first >= 0xe0 && first <= 0xef) {
        need = 3; value = first & 15; minimum = 0x800;
    } else if (first >= 0xf0 && first <= 0xf4) {
        need = 4; value = first & 7; minimum = 0x10000;
    } else if (first >= 0x80) return -1;
    if (*length < need) return 0;
    for (unsigned i = 1; i < need; i++) value = (value << 6) | (bytes[i] & 63);
    if (value < minimum || value > 0x10ffff || (value >= 0xd800 && value <= 0xdfff)) return -1;
    *scalar = value;
    return 1;
}

static unsigned input_punctuation(unsigned c) {
    switch (c) {
    case 0x201c: case 0x201d: case 0xff02: return '"';
    case 0x2018: case 0x2019: case 0xff07: return '\'';
    case 0x00a0: case 0x202f: case 0x3000: return ' ';
    default: return c;
    }
}

/* Accept normal (CSI) and application (SS3) arrows. Inside a bracketed
   paste only the closing delimiter is meaningful, never an editing key. */
enum escape_state { PLAIN, ESCAPE, CSI, SS3, CSI_2, CSI_20, PASTE_ENDING,
                    MOVE_LEFT, MOVE_RIGHT, TOGGLE_PASTE, BAD_ESCAPE };

static enum escape_state escape_byte(enum escape_state state, unsigned char c, int pasting) {
    switch (state) {
    case ESCAPE:
        if (c == '[') return CSI;
        if (c == 'O' && !pasting) return SS3;
        break;
    case CSI:
    case SS3:
        if (!pasting && c == 'D') return MOVE_LEFT;
        if (!pasting && c == 'C') return MOVE_RIGHT;
        if (state == CSI && c == '2') return CSI_2;
        break;
    case CSI_2: if (c == '0') return CSI_20; break;
    case CSI_20: if (c == (pasting ? '1' : '0')) return PASTE_ENDING; break;
    case PASTE_ENDING: if (c == '~') return TOGGLE_PASTE; break;
    default: break;
    }
    return BAD_ESCAPE;
}

/* Only complete UTF-8 scalars enter line. Keep cursor and used at byte
   boundaries so neither editing nor repainting splits a scalar. */
static unsigned previous_char(unsigned cursor) {
    do { cursor--; } while (cursor && ((unsigned char)line[cursor] & 0xc0) == 0x80);
    return cursor;
}

static unsigned next_char(unsigned cursor, unsigned used) {
    do { cursor++; } while (cursor < used && ((unsigned char)line[cursor] & 0xc0) == 0x80);
    return cursor;
}

/* All prompts are single-line ASCII. Replay the prefix for tabs and Unicode
   so the terminal, not the guest, determines their display width. */
static void move_left(const char *prompt, unsigned start) {
    if ((unsigned char)line[start] < 128 && line[start] != '\t') {
        print_fd(1, "\033[D");
    } else {
        print_fd(1, "\033[");
        print_number(1, text_length(prompt) + 1);
        print_fd(1, "G");
        write_all(1, line, start);
    }
}

static void repaint_tail(unsigned cursor, unsigned used, int erase) {
    if (cursor < used) {
        print_fd(1, "\0337");
        write_all(1, line + cursor, used - cursor);
    }
    if (erase) print_fd(1, "\033[K");
    if (cursor < used) print_fd(1, "\0338");
}

static int read_line(const char *prompt) {
    print_fd(1, prompt);
    unsigned used = 0, cursor = 0, length = 0;
    enum escape_state escape = PLAIN;
    unsigned char bytes[4];
    int too_long = 0, pasting = 0;
    const char *invalid = 0;
    for (;;) {
        unsigned char c;
        long n = os_read(0, &c, 1);
        if (n == 0) return -1;
        if (n != 1) {
            failure("huginn", "terminal read failed");
            return 0;
        }
        if (skip_lf) {
            skip_lf = 0;
            if (c == '\n') continue;
        }
        if (escape != PLAIN) {
            escape = escape_byte(escape, c, pasting);
            if (escape == TOGGLE_PASTE) {
                pasting = !pasting;
            } else if (escape == MOVE_LEFT || escape == MOVE_RIGHT) {
                if (!invalid && !too_long) {
                    if (escape == MOVE_LEFT && cursor) {
                        cursor = previous_char(cursor);
                        move_left(prompt, cursor);
                    } else if (escape == MOVE_RIGHT && cursor < used) {
                        unsigned end = next_char(cursor, used);
                        write_all(1, line + cursor, end - cursor);
                        cursor = end;
                    }
                }
            } else if (escape == BAD_ESCAPE) {
                invalid = "unsupported terminal escape sequence";
            } else continue;
            escape = PLAIN;
            if (c != '\r' && c != '\n') continue;
        }
        if (c == '\r' || c == '\n') {
            skip_lf = c == '\r';
            if (pasting) c = ' ';
            else {
                print_fd(1, "\r\n");
                line[used] = 0;
                if (too_long) failure("huginn", "command too long");
                else if (invalid || length) failure("huginn", invalid ? invalid : "incomplete UTF-8 text");
                return !too_long && !invalid && !length;
            }
        }
        if (c == 27) {
            if (length) invalid = "incomplete UTF-8 text";
            escape = ESCAPE;
            continue;
        }
        if (too_long || invalid) continue;
        if (c == 8 || c == 127) {
            if (length) length = 0;
            else if (cursor) {
                unsigned start = previous_char(cursor);
                move_left(prompt, start);
                __builtin_memmove(line + start, line + cursor, used - cursor);
                used -= cursor - start;
                cursor = start;
                repaint_tail(cursor, used, 1);
            }
            continue;
        }
        if (c == 4 && !used && !length && !pasting) return -1;
        if (c < 32 && c != '\t') {
            invalid = "unsupported terminal control character";
            continue;
        }
        unsigned scalar;
        int decoded = utf8_input(bytes, &length, c, &scalar);
        if (!decoded) continue;
        if (decoded < 0) {
            invalid = "invalid UTF-8 text; try typing or pasting it again";
            continue;
        }
        if ((scalar >= 0x80 && scalar <= 0x9f) || (scalar >= 0x202a && scalar <= 0x202e) ||
            (scalar >= 0x2066 && scalar <= 0x2069)) {
            invalid = "unsupported Unicode control character";
            continue;
        }
        unsigned plain = input_punctuation(scalar);
        if (plain != scalar) { bytes[0] = (unsigned char)plain; length = 1; }
        if (length > sizeof(line) - 1 - used) {
            too_long = 1;
            continue;
        }
        if (cursor < used) __builtin_memmove(line + cursor + length, line + cursor, used - cursor);
        for (unsigned i = 0; i < length; i++) line[cursor + i] = (char)bytes[i];
        write_all(1, line + cursor, length);
        used += length;
        cursor += length;
        repaint_tail(cursor, used, 0);
        length = 0;
    }
}

/* Collapse spaces and tabs in place so routes can match whole phrases. */
static void normalize(char *text) {
    char *out = text;
    int space = 0;
    for (const char *in = text; *in; in++) {
        if (*in == ' ' || *in == '\t') {
            space = out != text;
            continue;
        }
        if (space) *out++ = ' ';
        *out++ = *in;
        space = 0;
    }
    *out = 0;
}

static int read_confirmation(const char *prompt) {
    if (read_line(prompt) != 1) return 0;
    normalize(line);
    return 1;
}

static char *split_word(char *text) {
    while (*text && *text != ' ') text++;
    if (*text) *text++ = 0;
    return text;
}

static int starts_with(const char *text, const char *prefix) {
    while (*prefix) if (*text++ != *prefix++) return 0;
    return 1;
}

static char *append_text(char *out, const char *text) {
    while (*text) *out++ = *text++;
    *out = 0;
    return out;
}

static int text_equal_caseless(const char *a, const char *b) {
    while (*a && ascii_lower(*a) == ascii_lower(*b)) { a++; b++; }
    return ascii_lower(*a) == ascii_lower(*b);
}

static int starts_caseless(const char *text, const char *prefix) {
    while (*prefix) if (ascii_lower(*text++) != *prefix++) return 0;
    return 1;
}

static int draft_target(char *name) {
    if (name[0] && draft_title[0] && text_equal_caseless(name, draft_title)) return 1;
    if (starts_caseless(name, "the ")) name += 4;
    if (starts_caseless(name, "this ")) name += 5;
    unsigned length = text_length(name);
    if (length > 7 && text_equal_caseless(name + length - 7, " window")) name[length - 7] = 0;
    if (pending_draft != DRAFT_BROWSER &&
        (text_equal_caseless(name, "cal") || text_equal_caseless(name, "calc") ||
         text_equal_caseless(name, "calculator") || text_equal_caseless(name, "calculator draft"))) return 1;
    static const char *const aliases[] = {"it", "draft", "window", "current window", "last window"};
    for (unsigned i = 0; i < sizeof(aliases) / sizeof(aliases[0]); i++)
        if (text_equal_caseless(name, aliases[i])) return 1;
    if (text_length(name) < 3) return 0;
    for (const char *word = draft_title; *word; word++)
        if ((word == draft_title || word[-1] == ' ' || word[-1] == '-') && starts_caseless(word, name))
            return 1;
    return 0;
}

/* One omission or adjacent swap is tolerated for opening a known draft. */
static int open_verb(const char *word) {
    if (text_equal_caseless(word, "open") || text_equal_caseless(word, "launch")) return 1;
    const char expected[] = "open";
    unsigned n = text_length(word), i = 0;
    if (n != 3 && n != 4) return 0;
    while (i < n && ascii_lower(word[i]) == expected[i]) i++;
    if (n == 3) return text_equal_caseless(word + i, expected + i + 1);
    return i + 1 < n && ascii_lower(word[i]) == expected[i + 1] &&
           ascii_lower(word[i + 1]) == expected[i] && text_equal_caseless(word + i + 2, expected + i + 2);
}

static struct request window_action(const char *prompt) {
    append_text(editable, prompt);
    char *verb = editable;
    if (starts_caseless(verb, "please ")) verb += 7;
    char *target = split_word(verb);
    if (open_verb(verb))
        return (struct request){draft_target(target) ? OPEN_DRAFT : DRAFT_TARGET_NEEDED, 0};
    if (!text_equal_caseless(verb, "rename")) return (struct request){UNSUPPORTED, 0};
    char *name = 0;
    int quoted = 0;
    for (char *p = target; *p; p++) {
        if (starts_caseless(p, " to ")) {
            *p = 0;
            name = p + 4;
            if (*name == '"') { quoted = 1; name++; }
            break;
        }
        if (*p == '"') {
            quoted = 1;
            name = p + 1;
            *p = 0;
            break;
        }
    }
    normalize(target);
    if (!draft_target(target)) return (struct request){DRAFT_TARGET_NEEDED, 0};
    if (!name) return (struct request){DRAFT_NAME_NEEDED, 0};
    if (quoted) {
        char *end = name;
        while (*end && *end != '"') end++;
        if (!*end || end[1]) return (struct request){DRAFT_NAME_NEEDED, 0};
        *end = 0;
    }
    return (struct request){RENAME_DRAFT, name};
}

static enum action seid_action(const char *prompt) {
    // Soften the wording without discarding words that could negate or
    // change an action. Memory arguments are handled before reaching here.
    char *out = editable;
    for (; *prompt; prompt++) {
        char c = ascii_lower(*prompt);
        *out++ = c == '-' ? ' ' : c;
    }
    *out = 0;
    normalize(editable);
    const char *body = starts_with(editable, "please ") ? editable + 7 : editable;
    static const struct { const char *phrase; enum action action; } phrases[] = {
        {"shutdown", SHUTDOWN}, {"shutdown exit", SHUTDOWN}, {"shut down", SHUTDOWN},
        {"shut down the system", SHUTDOWN}, {"shut down this system", SHUTDOWN},
        {"shut down originos", SHUTDOWN}, {"poweroff", SHUTDOWN}, {"power off", SHUTDOWN},
        {"power off the system", SHUTDOWN}, {"turn off the computer", SHUTDOWN},
        {"turn off originos", SHUTDOWN}, {"exit", SHUTDOWN}, {"quit", SHUTDOWN},
        {"restart session", EXIT}, {"restart huginn", EXIT},
        {"exit this session", EXIT}, {"end this session", EXIT}, {"quit huginn", EXIT},
        {"shutdown or exit", AMBIGUOUS_POWER}, {"shut down or exit", AMBIGUOUS_POWER},
        {"power off or exit", AMBIGUOUS_POWER}, {"exit or shutdown", AMBIGUOUS_POWER},
        {"shutdown or restart session", AMBIGUOUS_POWER},
        {"status", STATUS}, {"system status", STATUS}, {"show system status", STATUS},
        {"debug shell", DEBUG_SHELL}, {"open the debug shell", DEBUG_SHELL},
        {"open debug shell", DEBUG_SHELL}, {"capabilities", CAPABILITY_LIST},
        {"show capabilities", CAPABILITY_LIST}, {"display", DISPLAY_SESSION},
        {"open the display", DISPLAY_SESSION},
    };
    for (unsigned i = 0; i < sizeof(phrases) / sizeof(phrases[0]); i++)
        if (text_equal(body, phrases[i].phrase)) return phrases[i].action;
    return UNSUPPORTED;
}

#include "huginn_semantic.h"
static int is_chain(const char *text);

/* Split the input in place. Request arguments borrow this line until
   dispatch finishes. Unknown $s commands stay local; only $h planning
   and $o generation may reach the provider. */
static struct request parse(char *text) {
    normalize(text);
    if (!*text) return (struct request){EMPTY, 0};
    if (text_equal(text, "help")) return (struct request){HELP, 0};
    if (text_equal(text, "exit")) return (struct request){SHUTDOWN, 0};
    char *body = split_word(text);
    if (text_equal(text, "$o") || text_equal(text, "$othr")) {
        if (window_action(body).action == RENAME_DRAFT) return (struct request){DRAFT_WRONG_MODE, 0};
        return (struct request){CLOUD, body};
    }
    if (text_equal(text, "$s") || text_equal(text, "$seid")) {
        if (text_equal(body, "workers 1") || text_equal(body, "workers auto"))
            return (struct request){WORKERS, body + 8};
        if (text_equal(body, "desktop")) return (struct request){DESKTOP, 0};
        if (text_equal(body, "plan")) return (struct request){PLAN_TRACE, 0};
        if (text_equal(body, "plan retry")) return (struct request){PLAN_RETRY, 0};
        if (starts_with(body, "plan fix ")) return (struct request){PLAN_RETRY, body + 9};
        if (text_equal(body, "plan rollback")) return (struct request){PLAN_ROLLBACK, 0};
        if (starts_with(body, "plan ")) return (struct request){UNSUPPORTED, 0};
        if (text_equal(body, "model clear")) return (struct request){MODEL_CLEAR, 0};
        if (text_equal(body, "model lessons")) return (struct request){MODEL_LESSONS, 0};
        if (starts_with(body, "model teach ")) return (struct request){MODEL_TEACH, body + 12};
        if (text_equal(body, "model")) return (struct request){MODEL, 0};
        if (text_equal(body, "model on") || text_equal(body, "model off"))
            return (struct request){MODEL, body + 6};
        if (starts_with(body, "model ")) return (struct request){UNSUPPORTED, 0};
        if (text_equal(body, "pipe test")) return (struct request){PIPE_TEST, 0};
        if (text_equal(body, "tasks")) return (struct request){TASK_STATS, 0};
        if (starts_with(body, "budget ")) return (struct request){TASK_BUDGET, body + 7};
        if (text_equal(body, "result")) return (struct request){SHOW_RESULT, 0};
        if (text_equal(body, "result save")) return (struct request){SAVE_RESULT, 0};
        if (text_equal(body, "result saved")) return (struct request){LOAD_RESULT, 0};
        if (text_equal(body, "memory")) return (struct request){MEMORY_LIST, 0};
        if (text_equal(body, "memory pause")) return (struct request){MEMORY_PAUSE, 0};
        if (text_equal(body, "memory resume")) return (struct request){MEMORY_RESUME, 0};
        if (starts_with(body, "remember ")) return (struct request){MEMORY_SAVE, body + 9};
        if (starts_with(body, "forget ")) return (struct request){MEMORY_FORGET, body + 7};
        enum action action = seid_action(body);
        if (action != UNSUPPORTED) return (struct request){action, 0};
        struct request window = window_action(body);
        if (model_enabled && window.action == UNSUPPORTED) return (struct request){MODEL_QUERY, body};
        return window;
    }
    if (!text_equal(text, "$h") && !text_equal(text, "$hugr")) return (struct request){BAD_PREFIX, 0};
    if (starts_with(body, "plan ")) return (struct request){LOCAL_CHAIN, body + 5};
    if (model_enabled && is_chain(body)) return (struct request){LOCAL_CHAIN, body};
    if (text_equal(body, "list demo files")) return (struct request){LIST_DEMO, 0};
    if (!*body) return (struct request){UNSUPPORTED, 0};
    if (text_equal(body, "show") || text_equal(body, "read")) return (struct request){NEED_PATH, 0};
    if (!starts_with(body, "show ") && !starts_with(body, "read ")) return (struct request){PROXY_HUGR, body};
    const char *target = body + 5;
    if (text_equal(target, "the note")) return (struct request){AMBIGUOUS, 0};
    if (text_equal(target, "the release note")) return (struct request){READ_NOTE, RELEASE_NOTE};
    /* A natural-language description can be planned remotely. Explicit path
       syntax stays local, including rejection of invalid path components. */
    const char *word = target;
    while (*word && *word != ' ' && *word != '/' && *word != '\\') word++;
    if (*word == ' ') return (struct request){PROXY_HUGR, body};
    return (struct request){READ_NOTE, target};
}

static int demo_path(const char *path) {
    const char prefix[] = "/demo/";
    for (unsigned i = 0; prefix[i]; i++) if (*path++ != prefix[i]) return 0;
    for (;;) {
        const char *component = path;
        while (*path && *path != '/') {
            char c = *path++;
            if (!((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
                  (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.')) return 0;
        }
        unsigned length = (unsigned)(path - component);
        if (!length || length > 27 || (component[0] == '.' &&
            (length == 1 || (length == 2 && component[1] == '.')))) return 0;
        if (!*path++) return 1;
    }
}

/* Carry one partial scalar across short file reads. Invalid input is shown
   byte-for-byte as hex; a malformed prefix must not consume the next scalar. */
struct text_stream {
    unsigned char bytes[4];
    unsigned length;
};

static int safe_scalar(unsigned c) {
    return c >= 32 && !(c >= 0x7f && c <= 0x9f) && c != 0x061c &&
           !(c >= 0x200b && c <= 0x200f) && !(c >= 0x2028 && c <= 0x202e) &&
           !(c >= 0x2060 && c <= 0x206f) && c != 0xfeff;
}

/* count == 0 finishes the stream. Source previews retain literal backslashes
   and line breaks. Downloads preserve the original bytes independently. */
static int print_utf8(struct text_stream *stream, const unsigned char *bytes,
                      unsigned count, int code) {
    static const char hex[] = "0123456789ABCDEF";
    char out[64];
    unsigned used = 0, i = 0;
    while (i < count || (!count && stream->length)) {
        if (used > sizeof(out) - 16) {
            if (write_all(1, out, used)) return -1;
            used = 0;
        }
        unsigned c = 0;
        int decoded = -1;
        if (i < count) {
            unsigned before = stream->length;
            decoded = utf8_input(stream->bytes, &stream->length, bytes[i], &c);
            if (stream->length != before) i++;
            if (!decoded) continue;
        }
        if (decoded == 1 && (safe_scalar(c) || (code && (c == '\n' || c == '\t')))) {
            if (c == '\\' && !code) out[used++] = '\\';
            for (unsigned j = 0; j < stream->length; j++) out[used++] = (char)stream->bytes[j];
        } else {
            for (unsigned j = 0; j < stream->length; j++) {
                unsigned char byte = stream->bytes[j];
                out[used++] = '\\';
                out[used++] = 'x';
                out[used++] = hex[byte >> 4];
                out[used++] = hex[byte & 15];
            }
        }
        stream->length = 0;
    }
    return used ? write_all(1, out, used) : 0;
}

/* Both explicit commands and relay plans reach this path check. Unlike
   list_demo, this operation reads directly through the guest file ABI. */
static void read_note(const char *path) {
    last_result = (struct operation_result){.operation = RESULT_READ};
    if (!demo_path(path)) {
        last_result.outcome = RESULT_FAILED;
        last_result.stage = STAGE_VALIDATE;
        print_fd(2, "DUMBR Invalid path. Use an absolute file path under /demo/.\n");
        return;
    }
    long fd = os_open(path, O_RDONLY);
    if (fd < 0) {
        last_result.outcome = RESULT_FAILED;
        last_result.stage = STAGE_OPEN;
        failure(path, "cannot open file");
        return;
    }
    unsigned char bytes[64];
    struct text_stream stream = {0};
    unsigned remaining = FILE_LIMIT;
    while (remaining) {
        unsigned chunk = remaining > sizeof(bytes) ? sizeof(bytes) : remaining;
        long n = os_read(fd, bytes, chunk);
        if (!n) break;
        if (n < 0 || (unsigned long)n > chunk) {
            last_result.stage = STAGE_READ;
            break;
        }
        if (print_utf8(&stream, bytes, (unsigned)n, 0)) {
            last_result.stage = STAGE_OUTPUT;
            break;
        }
        last_result.bytes += (unsigned)n;
        remaining -= (unsigned)n;
    }
    if (!remaining) {
        long n = os_read(fd, bytes, 1);
        if (n == 1) last_result.stage = STAGE_LIMIT;
        else if (n != 0) last_result.stage = STAGE_READ;
    }
    if (last_result.stage != STAGE_OUTPUT && print_utf8(&stream, 0, 0, 0))
        last_result.stage = STAGE_OUTPUT;
    if (os_close(fd) && (last_result.stage == STAGE_DONE || last_result.stage == STAGE_LIMIT))
        last_result.stage = STAGE_CLOSE;
    if (print_fd(1, "\n") && last_result.stage == STAGE_DONE) last_result.stage = STAGE_OUTPUT;
    if (last_result.stage != STAGE_DONE) {
        last_result.outcome = last_result.bytes || last_result.stage == STAGE_OUTPUT ? RESULT_PARTIAL : RESULT_FAILED;
        if (last_result.stage == STAGE_LIMIT) print_fd(1, "[output truncated]\n");
        else failure(path, "file IO failed");
    }
}

/* A one-shot local constraint; the host planner cannot set this value. */
static unsigned next_pages;

static void set_budget(const char *arg) {
    unsigned n = 0;
    if (!text_equal(arg, "auto")) {
        if (!*arg || text_length(arg) > 2) goto invalid;
        for (; *arg; arg++) {
            if (*arg < '0' || *arg > '9') goto invalid;
            n = n * 10 + (unsigned)(*arg - '0');
        }
        if (!n || n > 64) goto invalid;
    }
    next_pages = n;
    print_fd(1, "Next task page limit: ");
    if (n) print_number(1, n);
    else print_fd(1, "auto");
    print_fd(1, "\n");
    return;
invalid:
    print_fd(2, "Use $s budget 1..64 or $s budget auto.\n");
}

static void run_program(enum result_operation operation, const char *path, const char *const arguments[]) {
    last_result = (struct operation_result){.operation = operation};
    unsigned kind = operation == RESULT_LIST ? TASK_LIST :
                    operation == RESULT_SHELL ? TASK_SHELL : TASK_DISPLAY;
    unsigned limit = next_pages;
    next_pages = 0;
    long child = os_task_fork(kind, limit);
    if (!child) {
        os_exec(path, arguments);
        failure(path, "cannot execute program");
        os_exit(127);
    }
    if (child < 0) {
        last_result.outcome = RESULT_FAILED;
        last_result.stage = STAGE_FORK;
        failure(path, child == -2 ? "task resource budget denied" : "task fork unavailable");
        return;
    }
    int status;
    long waited = os_wait(&status);
    if (waited != child) {
        last_result.outcome = RESULT_FAILED;
        last_result.stage = STAGE_WAIT;
        failure(path, "wait failed");
        return;
    }
    last_result.stage = STAGE_EXIT;
    last_result.outcome = status ? RESULT_FAILED : RESULT_COMPLETE;
    last_result.exit_status = status;
    print_fd(1, path);
    print_fd(1, " exited with status ");
    if (status < 0) print_fd(1, "-");
    print_number(1, (unsigned long)(status < 0 ? -(long)status : status));
    print_fd(1, "\n");
}

static void help(void) {
    print_fd(1, "$h/$hugr show the release note | read /demo/PATH | list demo files\n"
                "$s/$seid status | debug shell | capabilities | display | open draft\n"
                "$s desktop (RAMFB plan and calculator windows)\n"
                "$s also understands phrases such as power off or show system status.\n"
                "$s open it | rename it to \"TITLE\" (refers to the current window draft)\n"
                "$s exit | $s shutdown (confirm power-off); $s restart session (restart Huginn)\n"
                "$s memory [pause|resume] | remember SCOPE FIELD VALUE | forget SCOPE FIELD\n"
                "$s pipe test (local dependency checks)\n"
                "$h plan list demo files then read /demo/design-note | $s plan (last trace)\n"
                "$h plan read /demo/A & read /demo/B then list demo files | $s workers 1|auto\n"
                "$s plan retry | plan fix N /demo/PATH | plan rollback (last recovery only)\n"
                "$s model teach LABEL PHRASE | model lessons | model clear\n"
                "Labels: $h release/design/list; $s status/tasks/result/caps\n"
                "$s model [on|off] (session local intent suggestions)\n"
                "$s tasks | budget 1..64 | budget auto (next guest launch only)\n"
                "$s result [save|saved]\n"
                "$o/$othr generation via a configured host relay (window PROMPT for style defaults)\n"
                "help | exit\n");
}

static void list_demo(void) {
    run_program(RESULT_LIST, "/bin/ls", (const char *[]){"ls", "/demo", 0});
}

static void show_memory(void) {
    struct window_memory memory;
    if (load_window_memory(&memory)) {
        print_fd(2, "DUMBR No valid preference snapshot.\n");
        return;
    }
    print_fd(1, memory_paused ? "Window memory paused.\n" : "Window memory active.\n");
    for (unsigned scope = 0; scope < WINDOW_SCOPES; scope++) {
        for (unsigned field = 0; field < WINDOW_FIELDS; field++) {
            const char *value = memory.values[scope][field];
            if (!*value) continue;
            print_fd(1, window_scope[scope]); print_fd(1, " ");
            print_fd(1, window_field[field]); print_fd(1, "=");
            print_fd(1, value); print_fd(1, "\n");
        }
    }
}

static void manage_memory(int remember, const char *arguments) {
    append_text(editable, arguments);
    char *field_name = split_word(editable);
    char *value = split_word(field_name);
    int scope = preference_name(editable, window_scope, WINDOW_SCOPES);
    int field = preference_name(field_name, window_field, WINDOW_FIELDS);
    if (scope < 0 || field < 0 || (remember ? !valid_preference_value(value, text_length(value)) : *value)) {
        print_fd(2, "DEYFTH Use global or tools, a window field, and a value of 1–48 ASCII bytes for remember.\n");
        return;
    }
    if (update_window_memory(scope, field, value)) print_fd(2, "DUMBR Could not save window preferences.\n");
    else print_fd(1, remember ? "Window preference saved.\n" : "Window preference forgotten.\n");
}

static void show_capabilities(void) {
    for (unsigned i = 0; i < sizeof(capabilities) / sizeof(capabilities[0]); i++) {
        const struct capability *cap = &capabilities[i];
        print_fd(1, cap->name); print_fd(1, " mode="); print_fd(1, cap->mode);
        print_fd(1, cap->relay_plan ? " via=command,plan" : " via=command");
        print_fd(1, " effect="); print_fd(1, cap->effect);
        print_fd(1, " args="); print_fd(1, argument_syntax[cap->argument]);
        if (cap->confirmation_preview) print_fd(1, " confirm=required");
        print_fd(1, "\n");
    }
}

static int confirm_local_operation(const char *preview) {
    print_fd(1, "Preview: "); print_fd(1, preview); print_fd(1, "\n");
    print_fd(1, "Type yes to confirm, or no to cancel.\n");
    if (read_confirmation("confirm> ") && text_equal(line, "yes")) return 1;
    print_fd(1, "Operation cancelled.\n");
    return 0;
}

static void show_browser_draft(void) {
    print_fd(1, "Window \""); print_fd(1, draft_title);
    print_fd(1, "\" published. Open the OriginOS display browser page.\n");
}

/* Isolated, local-only demonstration. The failed call never closes a
   descriptor. Either peer may be the last to attempt the circular wait. */
static int wait_cycle(int parent_last) {
    int fds[2], status;
    char data[1];
    if (os_pipe(fds)) return 0;
    long child = os_fork();
    if (!child) {
        os_close(fds[1]);
        if (!parent_last) os_sleep(20);
        long n = os_read(fds[0], data, 1);
        os_close(fds[0]);
        os_exit(n == OS_DEADLOCK ? 42 : n == 0 ? 0 : 1);
    }
    os_close(fds[0]);
    if (child < 0) { os_close(fds[1]); return 0; }
    if (parent_last) os_sleep(20);
    long result = os_wait(&status);
    os_close(fds[1]);
    if (result == OS_DEADLOCK)
        return os_wait(&status) == child && status == 0;
    return result == child && status == 42;
}

static int pipe_test(void) {
    int fds[2], status;
    char data[64] = {0};
    if (os_pipe(fds)) return 0;
    int ok = os_read(fds[0], data, 1) == OS_DEADLOCK;
    for (int i = 0; ok && i < 4; i++)
        ok = os_write(fds[1], data, sizeof(data)) == (long)sizeof(data);
    if (ok) ok = os_write(fds[1], data, 1) == OS_DEADLOCK;
    os_close(fds[0]);
    os_close(fds[1]);
    if (!ok || os_pipe(fds)) return 0;
    /* The reader owns a write end but another process can still write. */
    long child = os_fork();
    if (!child) {
        os_close(fds[0]);
        os_sleep(20);
        os_exit(os_write(fds[1], "x", 1) == 1 ? 0 : 1);
    }
    ok = child > 0 && os_read(fds[0], data, 1) == 1 && data[0] == 'x';
    os_close(fds[0]);
    os_close(fds[1]);
    if (child < 0 || os_wait(&status) != child || status || !ok) return 0;
    return wait_cycle(0) && wait_cycle(1);
}

static void open_desktop(void);

static void run_capability(const struct capability *cap, const char *argument) {
    if (cap->confirmation_preview && !confirm_local_operation(cap->confirmation_preview)) return;
    switch (cap->action) {
    case READ_NOTE: read_note(argument); break;
    case LIST_DEMO: list_demo(); break;
    case PIPE_TEST:
        print_fd(1, pipe_test() ? "PASS pipe dependencies: empty, full, alternate writer, wait cycles\n" :
                                  "FAIL pipe dependencies\n");
        break;
    case TASK_STATS:
        if (os_info(3) < 0) failure("huginn", "task stats unavailable");
        print_fd(1, "1=list 2=shell 3=display 4=read; next page limit: ");
        if (next_pages) print_number(1, next_pages);
        else print_fd(1, "auto");
        print_fd(1, "\n");
        break;
    case TASK_BUDGET: set_budget(argument); break;
    case STATUS:
        if (os_info(0) < 0 || os_info(2) < 0) failure("huginn", "info failed");
        break;
    case DEBUG_SHELL: run_program(RESULT_SHELL, "/bin/sh", (const char *[]){"sh", 0}); break;
    case DESKTOP: open_desktop(); break;
    case DISPLAY_SESSION:
    case OPEN_DRAFT:
        if (cap->action == OPEN_DRAFT && pending_draft == NO_DRAFT)
            print_fd(2, "DEYFTH No window draft in this session.\n");
        else if (cap->action == OPEN_DRAFT && pending_draft == DRAFT_BROWSER)
            show_browser_draft();
        else if (os_display(DISPLAY_QUERY, 0, 0, 0, 0, 0) < 0)
            print_fd(2, "ERGI Guest display is unavailable.\n");
        else if (cap->action == OPEN_DRAFT)
            run_program(RESULT_DISPLAY, "/bin/display", (const char *[]){"display", "calculator",
                pending_draft == DRAFT_LIGHT ? "light" : "dark", draft_title, 0});
        else run_program(RESULT_DISPLAY, "/bin/display", (const char *[]){"display", 0});
        break;
    case RENAME_DRAFT:
        if (pending_draft == NO_DRAFT) print_fd(2, "DEYFTH No window draft in this session.\n");
        else if (pending_draft == DRAFT_BROWSER && !valid_browser_title(argument))
            print_fd(2, "DEYFTH Use a browser window title of 1 to 64 printable ASCII characters.\n");
        else if (pending_draft != DRAFT_BROWSER && !valid_window_title(argument))
            print_fd(2, "DEYFTH Use a title of 1 to 18 letters, digits, spaces or hyphens.\n");
        else if (pending_draft == DRAFT_BROWSER && !relay_rename_window(argument))
            print_fd(2, "DUMBR Could not rename the browser window.\n");
        else {
            append_text(draft_title, argument);
            print_fd(1, pending_draft == DRAFT_BROWSER ? "Window draft renamed to \"" : "Calculator draft renamed to \"");
            print_fd(1, draft_title); print_fd(1, "\".\n");
        }
        break;
    case CAPABILITY_LIST: show_capabilities(); break;
    case MEMORY_LIST: show_memory(); break;
    case MEMORY_PAUSE: memory_paused = 1; print_fd(1, "Window memory paused.\n"); break;
    case MEMORY_RESUME: memory_paused = 0; print_fd(1, "Window memory active.\n"); break;
    case MEMORY_SAVE: manage_memory(1, argument); break;
    case MEMORY_FORGET: manage_memory(0, argument); break;
    case SHOW_RESULT:
        if (last_result.operation) show_result(&last_result);
        else print_fd(1, "No operation result in this session.\n");
        break;
    case SAVE_RESULT:
        if (!last_result.operation) print_fd(2, "DEYFTH Run a tracked operation before saving a result.\n");
        else if (save_result(&last_result)) print_fd(2, "DUMBR Could not save the operation result.\n");
        else print_fd(1, "Operation result saved.\n");
        break;
    case LOAD_RESULT: {
        struct operation_result saved;
        if (load_result(&saved)) print_fd(2, "DUMBR No valid saved operation result.\n");
        else show_result(&saved);
        break;
    }
    case SHUTDOWN: os_shutdown();
    default: break;
    }
}

/* Consent to send a prompt does not authorize arbitrary local execution.
   Recheck the operation, mode and argument shape against guest capabilities.
   Local-only controls must remain unreachable from provider output. */
static void run_relay_plan(const struct relay_plan *plan) {
    for (unsigned i = 0; i < sizeof(capabilities) / sizeof(capabilities[0]); i++) {
        const struct capability *cap = &capabilities[i];
        if (!text_equal(cap->name, plan->operation)) continue;
        int valid_argument = cap->argument == DEMO_PATH_ARGUMENT ? plan->text != 0 :
                             cap->argument == NO_ARGUMENT && !plan->text;
        if (cap->relay_plan && !cap->confirmation_preview && text_equal(cap->mode, "hugr") && valid_argument) {
            run_capability(cap, plan->text);
            return;
        }
        break;
    }
    print_fd(2, "DUMBR Plan does not match a supported operation, its command type or its parameters.\n");
}

static void display_text(const char *text, int code) {
    struct text_stream stream = {0};
    if (!print_utf8(&stream, (const unsigned char *)text, text_length(text), code))
        print_utf8(&stream, 0, 0, code);
    print_fd(1, "\n");
}

static void display_relay_text(const char *text) {
    display_text(text, 0);
}

static void display_code_draft(const char *language, const char *source) {
    print_fd(1, "Code draft ("); print_fd(1, language); print_fd(1, "):\n");
    display_text(source, 1);
}

/* Before an optional "--", accept explicit one-word FIELD=VALUE choices. */
static int window_request(const char *text, const char **explicit) {
    append_text(editable, text);
    char *body = editable;
    const char *first = body;
    while (*first && *first != ' ' && *first != '=') first++;
    if (*first == '=') {
        for (;;) {
            char *token = body;
            body = split_word(token);
            if (text_equal(token, "--")) break;
            char *value = token;
            while (*value && *value != '=') value++;
            if (!*value) return 0;
            *value++ = 0;
            int field = preference_name(token, window_field, WINDOW_FIELDS);
            if (field < 0 || explicit[field] || !valid_preference_value(value, text_length(value))) return 0;
            explicit[field] = value;
        }
    }
    if (!*body) return 0;
    /* The option tokens and body came from one bounded line. The added label
       and separators fit in the extra 64 bytes reserved in proxy_prompt. */
    char *out = proxy_prompt;
    for (unsigned field = 0; field < WINDOW_FIELDS; field++) {
        if (!explicit[field]) continue;
        if (out == proxy_prompt) out = append_text(out, "Explicit window style: ");
        out = append_text(out, window_field[field]);
        out = append_text(out, "=");
        out = append_text(out, explicit[field]);
        out = append_text(out, "; ");
    }
    append_text(out, body);
    return 1;
}

static int confirm_proxy_request(int hugr, const char *const offered[], const char **approved) {
    print_fd(1, hugr ? "Host relay request ($h): " : "Host relay request ($o): ");
    print_fd(1, proxy_prompt); print_fd(1, "\n");
    if (!hugr) print_fd(1, "Recent approved $o requests and result summaries may be included for context.\n");
    int has_offers = 0;
    for (unsigned field = 0; field < WINDOW_FIELDS; field++) has_offers |= offered[field] != 0;
    print_fd(1, has_offers ? "Type yes to send the request, or yes FIELD ... to include listed preferences.\n" :
                            "Type yes to send the request.\n");
    if (!read_confirmation("relay consent> ")) return 0;
    char *fields = split_word(line);
    if (!text_equal(line, "yes")) return 0;
    while (*fields) {
        char *name = fields;
        fields = split_word(fields);
        int field = preference_name(name, window_field, WINDOW_FIELDS);
        if (field < 0 || !offered[field] || approved[field]) return 0;
        approved[field] = offered[field];
    }
    return 1;
}

static int window_default_scope(const struct window_memory *memory, unsigned field) {
    return memory->values[WINDOW_TOOLS][field][0] ? WINDOW_TOOLS : WINDOW_GLOBAL;
}

/* Both online modes use the same transport. Keep the original mode through
   reply decoding so generated content cannot become a local tool call. */
static void proxy_request(int hugr, const char *prompt) {
    if (os_relay(RELAY_AVAILABLE, 0, 0) != 0) {
        print_fd(2, hugr ? "ERGI Unsupported command. Type help for commands.\n" :
                           "ERGI Cloud generation is unavailable.\n"
                           "No display relay for live windows. Start manual.ps1 -OfflineProxy for a local clock.\n");
        return;
    }
    const char *offered[WINDOW_FIELDS] = {0}, *approved[WINDOW_FIELDS] = {0};
    struct window_memory memory;
    int window = !hugr && (starts_with(prompt, "window ") || text_equal(prompt, "window"));
    const char *theme = 0;
    if (window) {
        const char *explicit[WINDOW_FIELDS] = {0};
        const char *body = prompt + 6;
        if (*body == ' ') body++;
        if (!window_request(body, explicit)) {
            print_fd(2, "DEYFTH Use window PROMPT or window FIELD=VALUE ... -- PROMPT.\n");
            return;
        }
        if (!memory_paused) {
            if (load_window_memory(&memory)) {
                print_fd(2, "DUMBR No valid preference snapshot. Pause memory to continue without it.\n");
                return;
            }
            for (unsigned field = 0; field < WINDOW_FIELDS; field++) {
                int scope = window_default_scope(&memory, field);
                const char *value = memory.values[scope][field];
                if (explicit[field] || !*value) continue;
                offered[field] = value;
                print_fd(1, "Saved default "); print_fd(1, window_field[field]); print_fd(1, "=");
                print_fd(1, value); print_fd(1, " ("); print_fd(1, window_scope[scope]); print_fd(1, ")\n");
            }
        }
        theme = explicit[WINDOW_THEME] ? explicit[WINDOW_THEME] : offered[WINDOW_THEME];
    } else append_text(proxy_prompt, prompt);
    /* Saved defaults can affect local rendering without leaving the guest.
       Only the selected fields in approved enter the outgoing preference list. */
    if (!confirm_proxy_request(hugr, offered, approved)) {
        print_fd(1, "Host request cancelled.\n");
        return;
    }
    int result = relay_exchange(hugr, proxy_prompt, approved);
    switch (result) {
    case RELAY_OFFLINE: print_fd(2, "BLINDR Host proxy is unavailable.\n"); return;
    case RELAY_QUOTA: print_fd(2, "BLINDR Cloud quota exhausted.\n"); return;
    case RELAY_TIMEOUT: print_fd(2, "BLINDR Host proxy request timed out.\n"); return;
    case RELAY_REJECTED: print_fd(2, "DUMBR Host proxy rejected the request.\n"); return;
    case RELAY_RESULT: break;
    default: print_fd(2, "DUMBR Invalid host proxy reply.\n"); return;
    }
    struct relay_plan plan = relay_plan(hugr, relay_reply);
    switch (plan.action) {
    case LOCAL_PLAN: run_relay_plan(&plan); break;
    case QUESTION: print_fd(1, "DEYFTH "); display_relay_text(plan.text); break;
    case SUGGESTION: display_relay_text(plan.text); break;
    case CODE_DRAFT: display_code_draft(plan.operation, plan.text); break;
    case WEB_DRAFT:
        pending_draft = DRAFT_BROWSER;
        append_text(draft_title, plan.text);
        show_browser_draft();
        break;
    case CALCULATOR_DRAFT:
        // For a plain generation request, use the local theme only after
        // identifying the draft. No remembered fields were sent upstream.
        if (!window && !memory_paused && !load_window_memory(&memory))
            theme = memory.values[window_default_scope(&memory, WINDOW_THEME)][WINDOW_THEME];
        pending_draft = theme && text_equal(theme, "light") ? DRAFT_LIGHT : DRAFT_DARK;
        append_text(draft_title, "Calculator");
        print_fd(1, pending_draft == DRAFT_LIGHT ? "Calculator draft (light).\n" : "Calculator draft (dark).\n");
        print_fd(1, "Built-in calculator: +, -, *, and /.\n");
        print_fd(1, "Use $s open draft to open it.\n");
        break;
    case NO_CAPABILITY: print_fd(2, "ERGI No supported operation for this command type.\n"); break;
    default: print_fd(2, "DUMBR Invalid host proxy reply.\n"); break;
    }
}

#include "huginn_plan.h"

static void dispatch(struct request request) {
    if (request.action == WORKERS) {
        serial_only = text_equal(request.path, "1");
        print_fd(1, serial_only ? "Plan workers: 1\n" : "Plan workers: auto\n");
        return;
    }
    if (request.action == LOCAL_CHAIN) { execute_chain(request.path); return; }
    if (request.action == PLAN_RETRY) { recover_chain(request.path); return; }
    if (request.action == PLAN_ROLLBACK) { rollback_chain(); return; }
    if (request.action == PLAN_TRACE) { show_chain(); return; }
    if (request.action == MODEL_CLEAR) {
        for (unsigned i = 0; i < lesson_count; i++) lessons[i] = (struct lesson){0};
        lesson_count = 0;
        print_fd(1, "Session lessons cleared.\n");
        return;
    }
    if (request.action == MODEL_LESSONS) {
        if (!lesson_count) print_fd(1, "No session lessons.\n");
        for (unsigned i = 0; i < lesson_count; i++) {
            const struct lesson *item = &lessons[i];
            print_fd(1, hugr_intent(item->target) ? "$h " : "$s ");
            print_fd(1, item->phrase);
            print_fd(1, " -> "); print_fd(1, item->target->preview);
            print_fd(1, " threshold="); print_number(1, item->threshold);
            print_fd(1, "\n");
        }
        return;
    }
    if (request.action == MODEL_TEACH) {
        char *label = editable;
        append_text(label, request.path);
        char *phrase = split_word(label);
        if (!model_enabled) print_fd(2, "Enable with $s model on first.\n");
        else if (teach_intent(label, phrase)) print_fd(1, "Session lesson saved. Check $s model lessons.\n");
        else print_fd(2, "Lesson rejected. Check label, phrase or 8-lesson limit.\n");
        return;
    }
    if (request.action == MODEL) {
        if (request.path) model_enabled = text_equal(request.path, "on");
        print_fd(1, model_enabled ? "Local model on" : "Local model off");
        print_fd(1, " approved="); print_number(1, model_accepted);
        print_fd(1, " skipped="); print_number(1, model_skipped);
        print_fd(1, " cancelled="); print_number(1, model_cancelled);
        print_fd(1, "\n");
        return;
    }
    if (model_enabled && (request.action == MODEL_QUERY || request.action == PROXY_HUGR)) {
        int hugr = request.action == PROXY_HUGR;
        struct lesson *source;
        const struct intent *match = classify(request.path, hugr, &source);
        if (match) {
            if (source) print_fd(1, "Matched session lesson.\n");
            print_fd(1, "Local suggestion. No network request.\n");
            /* Confirmation reuses line. Only the constant request survives. */
            if (!confirm_local_operation(match->preview)) {
                lesson_feedback(source, 0);
                model_cancelled++;
                return;
            }
            lesson_feedback(source, 1);
            model_accepted++;
            request = match->request;
        } else {
            model_skipped++;
            if (!hugr) request.action = UNSUPPORTED;
        }
    }
    for (unsigned i = 0; i < sizeof(capabilities) / sizeof(capabilities[0]); i++) {
        if (capabilities[i].action != request.action) continue;
        run_capability(&capabilities[i], request.path);
        return;
    }
    switch (request.action) {
    case HELP: help(); break;
    case CLOUD:
        if (*request.path) proxy_request(0, request.path);
        else print_fd(2, "DEYFTH Enter a generation request.\n");
        break;
    case PROXY_HUGR: proxy_request(1, request.path); break;
    case AMBIGUOUS:
        print_fd(2, "DEYFTH Which note? Use $h read with one of these paths:\n"
                    RELEASE_NOTE "\n" DESIGN_NOTE "\n");
        break;
    case NEED_PATH: print_fd(2, "DEYFTH Enter a file path under /demo/.\n"); break;
    case BAD_PREFIX: print_fd(2, "Use a $h/$hugr, $s/$seid or $o/$othr prefix. Type help for commands.\n"); break;
    case AMBIGUOUS_POWER:
        print_fd(2, "DEYFTH Shut down OriginOS or restart Huginn? Use $s shutdown or $s restart session.\n");
        break;
    case DRAFT_TARGET_NEEDED: print_fd(2, "DEYFTH Which window? Try $s open it for the current draft.\n"); break;
    case DRAFT_NAME_NEEDED: print_fd(2, "DEYFTH What title should the window have? Try rename it to \"TITLE\".\n"); break;
    case DRAFT_WRONG_MODE: print_fd(2, "ERGI To rename the current draft, use $s rename it to \"TITLE\".\n"); break;
    case UNSUPPORTED: print_fd(2, "ERGI Unsupported command. Type help for commands.\n"); break;
    case EMPTY:
    case EXIT: break;
    default: print_fd(2, "ERGI Unsupported command. Type help for commands.\n"); break;
    }
}

int program_main(long argc, char **argv) {
    (void)argc;
    (void)argv;
    for (;;) {
        int input = read_line("huginn> ");
        if (input < 0) return 0;
        if (!input) continue;
        struct request request = parse(line);
        if (request.action == EXIT) return 0;
        dispatch(request);
    }
}
