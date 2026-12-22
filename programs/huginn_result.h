#ifndef ORIGINOS_HUGINN_RESULT_H
#define ORIGINOS_HUGINN_RESULT_H

enum result_operation { RESULT_NONE, RESULT_READ, RESULT_LIST, RESULT_SHELL, RESULT_DISPLAY, RESULT_OP_COUNT };
enum result_outcome { RESULT_COMPLETE, RESULT_PARTIAL, RESULT_FAILED, RESULT_OUTCOME_COUNT };
enum result_stage {
    STAGE_DONE, STAGE_VALIDATE, STAGE_OPEN, STAGE_READ, STAGE_OUTPUT, STAGE_CLOSE, STAGE_LIMIT,
    STAGE_FORK, STAGE_WAIT, STAGE_EXIT, RESULT_STAGE_COUNT
};
struct operation_result {
    enum result_operation operation;
    enum result_outcome outcome;
    enum result_stage stage;
    unsigned bytes;
    int exit_status;
};

static const char result_path[] = "/.huginn-result";
enum { RESULT_BYTES = 16 };
static struct operation_result last_result;

static void show_result(const struct operation_result *result) {
    static const char *const operations[] = {0, "file.read", "demo.list", "debug.shell", "display.session"};
    static const char *const outcomes[] = {"complete", "partial", "failed"};
    static const char *const stages[] = {
        "done", "validate", "open", "read", "output", "close", "limit", "fork", "wait", "exit"
    };
    print_fd(1, "action="); print_fd(1, operations[result->operation]);
    print_fd(1, " outcome="); print_fd(1, outcomes[result->outcome]);
    print_fd(1, " stage="); print_fd(1, stages[result->stage]);
    if (result->operation == RESULT_READ) {
        print_fd(1, " bytes="); print_number(1, result->bytes);
    }
    if (result->stage == STAGE_EXIT) {
        print_fd(1, " status=");
        if (result->exit_status < 0) print_fd(1, "-");
        print_number(1, (unsigned long)(result->exit_status < 0 ? -(long)result->exit_status : result->exit_status));
    }
    print_fd(1, "\n");
}

static int decode_result(long fd, struct operation_result *result) {
    unsigned char bytes[RESULT_BYTES];
    unsigned used = 0;
    while (used < sizeof(bytes)) {
        long n = os_read(fd, bytes + used, sizeof(bytes) - used);
        if (n <= 0 || (unsigned long)n > sizeof(bytes) - used) return -1;
        used += (unsigned)n;
    }
    if (bytes[0] != 'H' || bytes[1] != 'G' || bytes[2] != 'R' || bytes[3] != '1' ||
        !bytes[4] || bytes[4] >= RESULT_OP_COUNT || bytes[5] >= RESULT_OUTCOME_COUNT ||
        bytes[6] >= RESULT_STAGE_COUNT || bytes[7]) return -1;
    unsigned code = load_u32_le(bytes + 12);
    *result = (struct operation_result){bytes[4], bytes[5], bytes[6], load_u32_le(bytes + 8),
                                        code <= 0x7fffffffu ? (int)code : -1 - (int)~code};
    return 0;
}

static int save_result(const struct operation_result *result) {
    long fd = os_open(result_path, O_CREAT | O_RDWR);
    if (fd < 0) return -1;
    struct os_stat info;
    struct operation_result previous;
    int error = os_fstat(fd, &info) != 0;
    if (!error && info.size)
        error = info.size != RESULT_BYTES || decode_result(fd, &previous) || os_seek(fd, 0) != 0;
    if (!error) {
        /* A single transaction replaces the fixed-size record. Avoid an
           independent truncate, which could discard the previous result. */
        unsigned char bytes[RESULT_BYTES] = {
            'H', 'G', 'R', '1', result->operation, result->outcome, result->stage, 0
        };
        store_u32_le(bytes + 8, result->bytes);
        store_u32_le(bytes + 12, (unsigned)result->exit_status);
        error = os_write(fd, bytes, sizeof(bytes)) != sizeof(bytes);
    }
    if (os_close(fd)) error = 1;
    return error ? -1 : 0;
}

static int load_result(struct operation_result *result) {
    long fd = os_open(result_path, O_RDONLY);
    if (fd < 0) return -1;
    struct os_stat info;
    int error = os_fstat(fd, &info) != 0 || info.size != RESULT_BYTES || decode_result(fd, result);
    if (os_close(fd)) error = 1;
    return error ? -1 : 0;
}

#endif
