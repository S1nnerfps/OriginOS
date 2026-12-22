#ifndef ORIGINOS_HUGINN_RELAY_H
#define ORIGINOS_HUGINN_RELAY_H

/* Version 1 framing is shared with internal/huginn/relay. The guest previews
   at most 4096 bytes and drains a larger valid result to retain framing. */
enum {
    RELAY_RESULT = 2, RELAY_OFFLINE, RELAY_QUOTA, RELAY_REJECTED, RELAY_TIMEOUT, RELAY_INVALID
};
static char relay_reply[4097];
static char relay_request[1536];
static unsigned relay_request_length;

static int relay_write(char *data, unsigned count) {
    while (count) {
        unsigned chunk = count > 64 ? 64 : count;
        long n = os_relay(RELAY_WRITE, data, chunk);
        if (n <= 0 || (unsigned long)n > chunk) return -1;
        data += n;
        count -= (unsigned)n;
    }
    return 0;
}

static int relay_read(char *data, unsigned count, unsigned *waits) {
    while (count) {
        unsigned chunk = count > 64 ? 64 : count;
        long n = os_relay(RELAY_READ, data, chunk);
        if (n < 0 || (unsigned long)n > chunk) return -1;
        if (!n) {
            if (!*waits) return -1;
            (*waits)--;
            if (os_sleep(10) < 0) return -1;
            continue;
        }
        data += n;
        count -= (unsigned)n;
    }
    return 0;
}

static int relay_abort(int error) {
    os_relay(RELAY_ABORT, 0, 0);
    return error;
}

static int relay_char(char c) {
    if (relay_request_length == sizeof(relay_request)) return 0;
    relay_request[relay_request_length++] = c;
    return 1;
}

static int relay_append(const char *text, int quoted) {
    if (quoted && !relay_char('"')) return 0;
    /* The TTY reader validates UTF-8 and excludes terminal controls. */
    for (; *text; text++) {
        if (quoted && (*text == '"' || *text == '\\') && !relay_char('\\')) return 0;
        if (!relay_char(*text)) return 0;
    }
    return !quoted || relay_char('"');
}

static int prepare_relay_request(int hugr, const char *prompt, const char *const approved[]) {
    relay_request_length = 0;
    if (!relay_append(hugr ? "{\"mode\":\"hugr\",\"prompt\":" : "{\"mode\":\"othr\",\"prompt\":", 0) ||
        !relay_append(prompt, 1)) return 0;
    int has_preferences = 0;
    for (unsigned field = 0; field < WINDOW_FIELDS; field++) {
        if (!approved[field]) continue;
        if (!relay_append(has_preferences ? "," : ",\"window_preferences\":{", 0) ||
            !relay_append(window_field[field], 1) || !relay_char(':') || !relay_append(approved[field], 1)) return 0;
        has_preferences = 1;
    }
    return (!has_preferences || relay_char('}')) && relay_char('}');
}

static int relay_exchange_request(void) {
    unsigned used = relay_request_length;
    char header[] = {1, 1, 0, 0, (char)(used >> 8), (char)used};
    if (relay_write(header, sizeof(header)) || relay_write(relay_request, used)) return relay_abort(RELAY_OFFLINE);
    unsigned waits = 3000;
    if (relay_read(header, sizeof(header), &waits)) return relay_abort(RELAY_TIMEOUT);
    unsigned length = 0;
    for (unsigned i = 2; i < sizeof(header); i++) length = length * 256 + (unsigned char)header[i];
    unsigned kind = (unsigned char)header[1];
    if (header[0] != 1 || kind < RELAY_RESULT || kind > RELAY_INVALID ||
        (kind == RELAY_RESULT ? !length || length > 65536 : length != 0)) return relay_abort(RELAY_INVALID);
    if (kind != RELAY_RESULT) return (int)kind;
    /* A valid frame can exceed the guest buffer. Drain exactly its payload
       to preserve the next frame boundary. If draining fails, abort the stream. */
    if (length >= sizeof(relay_reply)) {
        char discard[64];
        while (length) {
            unsigned chunk = length > sizeof(discard) ? sizeof(discard) : length;
            if (relay_read(discard, chunk, &waits)) return relay_abort(RELAY_TIMEOUT);
            length -= chunk;
        }
        return RELAY_INVALID;
    }
    if (relay_read(relay_reply, length, &waits)) return relay_abort(RELAY_TIMEOUT);
    for (unsigned i = 0; i < length; i++) if (!relay_reply[i]) return RELAY_INVALID;
    relay_reply[length] = 0;
    return RELAY_RESULT;
}

static int relay_exchange(int hugr, const char *prompt, const char *const approved[]) {
    if (!prepare_relay_request(hugr, prompt, approved)) return RELAY_INVALID;
    return relay_exchange_request();
}

static int relay_rename_window(const char *title) {
    relay_request_length = 0;
    if (!relay_append("{\"rename_window\":", 0) || !relay_append(title, 1) || !relay_char('}')) return 0;
    return relay_exchange_request() == RELAY_RESULT && text_equal(relay_reply, "{\"renamed\":true}");
}

static int json_take(char **cursor, char c) {
    while (**cursor == ' ' || **cursor == '\n' || **cursor == '\r' || **cursor == '\t') (*cursor)++;
    if (**cursor != c) return 0;
    if (c) (*cursor)++;
    return 1;
}

static int json_hex4(char **cursor) {
    int value = 0;
    for (unsigned i = 0; i < 4; i++) {
        char c = **cursor;
        if (c >= '0' && c <= '9') value = (value << 4) + c - '0';
        else if (c >= 'A' && c <= 'F') value = (value << 4) + c - 'A' + 10;
        else if (c >= 'a' && c <= 'f') value = (value << 4) + c - 'a' + 10;
        else return -1;
        (*cursor)++;
    }
    return value;
}

static char *json_utf8(char *out, unsigned value) {
    if (value >= 0x10000) {
        *out++ = (char)(0xf0 | (value >> 18));
        *out++ = (char)(0x80 | ((value >> 12) & 63));
    } else if (value >= 0x800) {
        *out++ = (char)(0xe0 | (value >> 12));
    } else if (value >= 0x80) {
        *out++ = (char)(0xc0 | (value >> 6));
        *out++ = (char)(0x80 | (value & 63));
        return out;
    } else {
        *out++ = (char)value;
        return out;
    }
    *out++ = (char)(0x80 | ((value >> 6) & 63));
    *out++ = (char)(0x80 | (value & 63));
    return out;
}

/* Decode a bounded JSON string in place. A decoded string never expands. */
static char *json_string(char **cursor) {
    if (!json_take(cursor, '"')) return 0;
    char *start = *cursor, *out = start;
    while (**cursor != '"') {
        unsigned char c = (unsigned char)**cursor;
        if (c < 32) return 0;
        (*cursor)++;
        if (c == '\\') {
            c = (unsigned char)**cursor;
            if (!c) return 0;
            (*cursor)++;
            switch (c) {
            case '"': case '\\': case '/': break;
            case 'b': c = '\b'; break;
            case 'f': c = '\f'; break;
            case 'n': c = '\n'; break;
            case 'r': c = '\r'; break;
            case 't': c = '\t'; break;
            case 'u': {
                int value = json_hex4(cursor);
                if (value <= 0) return 0;
                if (value >= 0xd800 && value <= 0xdbff) {
                    if (**cursor != '\\') return 0;
                    (*cursor)++;
                    if (**cursor != 'u') return 0;
                    (*cursor)++;
                    int low = json_hex4(cursor);
                    if (low < 0xdc00 || low > 0xdfff) return 0;
                    value = 0x10000 + ((value - 0xd800) << 10) + (low - 0xdc00);
                } else if (value >= 0xdc00 && value <= 0xdfff) return 0;
                out = json_utf8(out, (unsigned)value);
                continue;
            }
            default: return 0;
            }
        }
        *out++ = (char)c;
    }
    (*cursor)++;
    *out = 0;
    return start;
}

enum reply_action { INVALID_REPLY, SUGGESTION, QUESTION, NO_CAPABILITY, LOCAL_PLAN, CALCULATOR_DRAFT, CODE_DRAFT, WEB_DRAFT };
enum { BROWSER_TITLE_MAX = 64 };

static int valid_browser_title(const char *title) {
    unsigned length = text_length(title);
    if (!length || length > BROWSER_TITLE_MAX || title[0] == ' ' || title[length - 1] == ' ') return 0;
    for (unsigned i = 0; i < length; i++) if (title[i] < ' ' || title[i] > '~') return 0;
    return 1;
}
struct relay_plan {
    enum reply_action action;
    const char *text;
    const char *operation;
};

static int json_plan(char **cursor, struct relay_plan *plan) {
    if (!json_take(cursor, '{')) return 0;
    const char *action = 0, *path = 0;
    int args = 0;
    do {
        const char *key = json_string(cursor);
        if (!key || !json_take(cursor, ':')) return 0;
        if (!action && text_equal(key, "action")) {
            action = json_string(cursor);
            if (!action) return 0;
        } else if (!args && text_equal(key, "args")) {
            args = 1;
            if (!json_take(cursor, '{')) return 0;
            if (!json_take(cursor, '}')) {
                key = json_string(cursor);
                if (!key || !text_equal(key, "path") || !json_take(cursor, ':')) return 0;
                path = json_string(cursor);
                if (!path || !json_take(cursor, '}')) return 0;
            }
        } else return 0;
    } while (json_take(cursor, ','));
    if (!json_take(cursor, '}') || !action || !*action || !args) return 0;
    *plan = (struct relay_plan){LOCAL_PLAN, path, action};
    return 1;
}

static int json_calculator(char **cursor) {
    if (!json_take(cursor, '{')) return 0;
    const char *field = json_string(cursor);
    if (!field || !text_equal(field, "kind") || !json_take(cursor, ':')) return 0;
    const char *kind = json_string(cursor);
    return kind && text_equal(kind, "calculator") && json_take(cursor, '}');
}

static int json_code(char **cursor, struct relay_plan *plan) {
    if (!json_take(cursor, '{')) return 0;
    const char *language = 0, *source = 0;
    for (unsigned field = 0; field < 2; field++) {
        if (field && !json_take(cursor, ',')) return 0;
        const char *key = json_string(cursor);
        if (!key || !json_take(cursor, ':')) return 0;
        const char *value = json_string(cursor);
        if (!value || !*value) return 0;
        if (!language && text_equal(key, "language")) language = value;
        else if (!source && text_equal(key, "source")) source = value;
        else return 0;
    }
    if (!json_take(cursor, '}') || !language || !source) return 0;
    for (unsigned i = 0; language[i]; i++) {
        char c = language[i];
        if (i == 16 || !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
                         c == '+' || c == '#' || c == '-')) return 0;
    }
    *plan = (struct relay_plan){CODE_DRAFT, source, language};
    return 1;
}

/* Strings are decoded in place. Consume the plan before the next exchange
   overwrites relay_reply; persistent drafts must own their contents. */
static struct relay_plan relay_plan(int hugr, char *cursor) {
    struct relay_plan invalid = {INVALID_REPLY, 0, 0}, plan = invalid;
    if (!json_take(&cursor, '{')) return invalid;
    const char *key = json_string(&cursor);
    if (!key || !json_take(&cursor, ':')) return invalid;
    if (text_equal(key, "unsupported")) {
        if (!json_take(&cursor, 't') || *cursor++ != 'r' || *cursor++ != 'u' || *cursor++ != 'e') return invalid;
        plan.action = NO_CAPABILITY;
    } else if (text_equal(key, "question") || (!hugr && text_equal(key, "preview"))) {
        plan.text = json_string(&cursor);
        if (!plan.text || !*plan.text) return invalid;
        plan.action = text_equal(key, "question") ? QUESTION : SUGGESTION;
    } else if (!hugr && text_equal(key, "window") && json_calculator(&cursor)) {
        plan.action = CALCULATOR_DRAFT;
    } else if (!hugr && text_equal(key, "web_window")) {
        plan.text = json_string(&cursor);
        if (!plan.text || !valid_browser_title(plan.text)) return invalid;
        plan.action = WEB_DRAFT;
    } else if (!hugr && text_equal(key, "code")) {
        if (!json_code(&cursor, &plan)) return invalid;
    } else if (!hugr || !text_equal(key, "plan") || !json_plan(&cursor, &plan)) return invalid;
    if (!json_take(&cursor, '}') || !json_take(&cursor, 0)) return invalid;
    return plan;
}

#endif
