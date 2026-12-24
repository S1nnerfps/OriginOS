#include <assert.h>
#include <stdio.h>
#include <string.h>
#define program_main huginn_main
#include "../huginn.c"
#undef program_main

static const char *input;
static unsigned char content[FILE_LIMIT + 1];
static unsigned offset, size, opens, closes;
static int read_error;
static unsigned read_error_after;
static char output[8192];
static unsigned output_length;
static unsigned char result_disk[RESULT_BYTES];
static unsigned result_size, result_offset;
static int result_exists, result_write_error;

long os_read(long fd, void *buffer, unsigned long count) {
    assert(count <= 64);
    if (fd == 0) {
        assert(count == 1);
        if (!*input) return 0;
        *(char *)buffer = *input++;
        return 1;
    }
    if (fd == 4) {
        if (count > 7) count = 7;
        if (count > result_size - result_offset) count = result_size - result_offset;
        memcpy(buffer, result_disk + result_offset, count);
        result_offset += (unsigned)count;
        return (long)count;
    }
    assert(fd == 3);
    if (read_error && offset >= read_error_after) return -1;
    if (count > 11) count = 11;
    if (count > size - offset) count = size - offset;
    memcpy(buffer, content + offset, count);
    offset += (unsigned)count;
    return (long)count;
}

long os_write(long fd, const void *buffer, unsigned long count) {
    if (fd == 4) {
        assert(count == RESULT_BYTES && result_offset == 0);
        if (result_write_error) return -1;
        memcpy(result_disk, buffer, count);
        result_size = result_offset = (unsigned)count;
        return (long)count;
    }
    assert((fd == 1 || fd == 2) && count <= 64);
    if (count > 7) count = 7;
    assert(output_length + count < sizeof(output));
    memcpy(output + output_length, buffer, count);
    output_length += (unsigned)count;
    output[output_length] = 0;
    return (long)count;
}

long os_open(const char *path, unsigned long flags) {
    if (!strcmp(path, result_path)) {
        if (flags == O_RDONLY && !result_exists) return -1;
        assert(flags == O_RDONLY || flags == (O_CREAT | O_RDWR));
        result_exists = 1;
        result_offset = 0;
        return 4;
    }
    assert(!strcmp(path, RELEASE_NOTE) && flags == O_RDONLY);
    opens++;
    offset = 0;
    return 3;
}
long os_close(long fd) {
    assert(fd == 3 || fd == 4);
    if (fd == 3) closes++;
    return 0;
}
long os_fstat(long fd, struct os_stat *status) {
    assert(fd == 4);
    *status = (struct os_stat){.size = result_size};
    return 0;
}
long os_seek(long fd, unsigned long position) {
    assert(fd == 4 && position == 0);
    result_offset = 0;
    return 0;
}

/* Actual process and info syscalls are exercised in QEMU. */
long os_task_fork(unsigned long kind, unsigned long pages) { (void)kind; (void)pages; assert(0); return -1; }
long os_dup2(long source, long target) { (void)source; (void)target; assert(0); return -1; }
long os_pipe(int fds[2]) { (void)fds; assert(0); return -1; }
long os_fork(void) { assert(0); return -1; }
long os_wait(int *status) { (void)status; assert(0); return -1; }
long os_exec(const char *path, const char *const argv[]) { (void)path; (void)argv; assert(0); return -1; }
void os_exit(long status) { (void)status; __builtin_trap(); }
void os_shutdown(void) { assert(0); __builtin_trap(); }
long os_info(long kind) { (void)kind; assert(0); return -1; }
long os_display(long operation, unsigned long x, unsigned long y, unsigned long width,
                unsigned long height, unsigned long rgb) {
    assert(operation == DISPLAY_QUERY && !x && !y && !width && !height && !rgb);
    return -1;
}
static int mock_online;
static unsigned wire_size;
static char wire[128];
long os_relay(long operation, void *buffer, unsigned long count) {
    if (mock_online) {
        if (operation == RELAY_AVAILABLE) return 0;
        if (operation == RELAY_WRITE) {
            assert(count <= sizeof(wire) - wire_size);
            memcpy(wire + wire_size, buffer, count);
            wire_size += count;
            return (long)count;
        }
        const char quota[] = {1, RELAY_QUOTA, 0, 0, 0, 0};
        assert(operation == RELAY_READ && count == sizeof(quota));
        memcpy(buffer, quota, count);
        return (long)count;
    }
    assert(operation == RELAY_AVAILABLE && !buffer && !count);
    return -1;
}
long os_sleep(unsigned long milliseconds) { (void)milliseconds; assert(0); return -1; }

static void check(const char *text, enum action action, const char *path) {
    assert(strlen(text) < sizeof(line));
    strcpy(line, text);
    struct request request = parse(line);
    assert(request.action == action);
    assert(path ? request.path && !strcmp(path, request.path) : !request.path);
}

static void clear_output(void) { output_length = 0; output[0] = 0; }

static void check_edit(const char *keys, const char *expected) {
    clear_output();
    input = keys;
    assert(read_line("huginn> ") == 1);
    assert(!strcmp(line, expected));
    assert(!*input);
}

static void test_line_editor(void) {
    check_edit("$s rename it to \"\"\033[Dcal\n", "$s rename it to \"cal\"");
    assert(strstr(output, "\033[Dc\0337\"\0338a\0337\"\0338l\0337\"\0338"));
    struct request renamed = parse(line);
    assert(renamed.action == RENAME_DRAFT && !strcmp(renamed.path, "cal"));
    check_edit("\033[Dac\033[D\033[Db\033[C\033[C\033[C!\n", "bac!");
    check_edit("ac\033ODb\033OCd\n", "abcd");
    check_edit("axc\033[D\177b\n", "abc");
    assert(strstr(output, "\0337c\033[K\0338"));
    check_edit("a中🙂z\033[D\033[D\b文\033[C!\n", "a文🙂!z");
    check_edit("“”\033[D\033[200~one\r\ntwo\033[201~\033[C!\r", "\"one two\"!");
    check_edit("\nhelp\n", "help");
    check_edit("a\033[D\bb\n", "ba");
    check_edit("ab\033[D\tc\n", "a\tcb");
    input = "ys\033[De\n";
    assert(read_confirmation("confirm> ") && !strcmp(line, "yes"));

    /* An untrusted paste must not move the cursor or bypass line rejection. */
    input = "\033[200~yes\033[D\033[201~\n\033[2Jyes\nhelp\n";
    assert(read_line("huginn> ") == 0);
    assert(read_line("huginn> ") == 0);
    assert(read_line("huginn> ") == 1 && !strcmp(line, "help"));
    input = "bad\033[\r\nbad\xe4\033[D\nhelp\n";
    assert(read_line("huginn> ") == 0);
    assert(read_line("huginn> ") == 0);
    assert(read_line("huginn> ") == 1 && !strcmp(line, "help"));
    clear_output();
    char full[280];
    memset(full, 'a', sizeof(line) - 2);
    strcpy(full + sizeof(line) - 2, "\033[Db\n");
    input = full;
    assert(read_line("huginn> ") == 1 && strlen(line) == sizeof(line) - 1);
    assert(line[253] == 'b' && line[254] == 'a');
    strcpy(full + sizeof(line) - 2, "\033[D中\nhelp\n");
    input = full;
    assert(read_line("huginn> ") == 0 && strstr(output, "command too long"));
    assert(read_line("huginn> ") == 1 && !strcmp(line, "help"));
    clear_output();
}

static void test_model_consent(void) {
    mock_online = 1;
    model_enabled = 1;
    clear_output();
    strcpy(line, "$h find the desgin note");
    input = "no\n";
    dispatch(parse(line));
    assert(strstr(output, "Preview: read /demo/design-note") && !wire_size);
    strcpy(line, "$h recover plan");
    input = "no\n";
    dispatch(parse(line));
    assert(strstr(output, "Host request cancelled") && !wire_size);
    strcpy(line, "$h recover plan");
    input = "yes\n";
    dispatch(parse(line));
    const char payload[] = "{\"mode\":\"hugr\",\"prompt\":\"recover plan\"}";
    assert(wire_size == 6 + sizeof(payload) - 1);
    assert(!memcmp(wire + 6, payload, sizeof(payload) - 1));
    assert(strstr(output, "Cloud quota exhausted"));
    mock_online = model_enabled = 0;
    model_skipped = model_cancelled = 0;
    clear_output();
}

static void test_local_chain(void) {
    check("$s plan", PLAN_TRACE, 0);
    check("$h plan list demo files then read /demo/x", LOCAL_CHAIN, "list demo files then read /demo/x");
    assert(!prepare_chain("list demo files then read /demo/../x"));
    check("$s plan retry", PLAN_RETRY, 0);
    check("$s plan fix 2 /demo/x", PLAN_RETRY, "2 /demo/x");
    check("$s plan rollback", PLAN_ROLLBACK, 0);
    check("$s plan retry extra", UNSUPPORTED, 0);
    assert(!prepare_chain("list demo files then shutdown"));
    assert(!prepare_chain("list demo files & list demo files & list demo files"));
    assert(prepare_chain("list demo files & read /demo/a then read /demo/b & read /demo/c"));
    assert(steps[0].after == 0 && steps[1].after == 0 && steps[2].after == 2 && steps[3].after == 2);
    assert(prepare_chain("read /demo/a，同时read /demo/b然后list demo files"));
    assert(steps[0].after == 0 && steps[1].after == 0 && steps[2].after == 2);
    struct operation_result partial = {.outcome = RESULT_PARTIAL, .stage = STAGE_LIMIT, .bytes = FILE_LIMIT};
    struct worker w = {.status = read_status(partial)};
    struct operation_result decoded = worker_result(&steps[0], w);
    w.status = 0x2700ffff;
    assert(worker_result(&steps[0], w).stage == STAGE_WAIT);
    assert(decoded.bytes == FILE_LIMIT && decoded.stage == STAGE_LIMIT && decoded.outcome == RESULT_PARTIAL);
    assert(!prepare_chain("list demo files then read /demo/x then read /demo/y then read /demo/z then list demo files"));
    assert(!prepare_chain("list demo files then read /demo/x then"));
    assert(!prepare_chain("list demo files"));
    model_enabled = 1;
    assert(prepare_chain("帮我看看演示目录，然后把里面的设计说明读出来"));
    assert(step_count == 2 && steps[0].cap->action == LIST_DEMO && !strcmp(steps[1].path, DESIGN_NOTE));
    assert(!prepare_chain("帮我看看演示目录，然后不要看设计说明"));
    assert(!prepare_chain("list demo files then show notes"));
    assert(!prepare_chain("list demo files then show system status"));
    next_pages = 1;
    assert(prepare_chain("list demo files then list demo files"));
    assert(steps[0].pages == 1 && !steps[1].pages);
    strcpy(line, "$h list demo files then read /demo/abc");
    input = "no\n";
    dispatch(parse(line));
    assert(next_pages == 1 && steps[1].state == CANCELLED && !strcmp(steps[1].path, "/demo/abc"));
    assert(!opens && !wire_size);
    size = FILE_LIMIT + 1;
    memset(content, 'x', size);
    input = "yes\n";
    execute_chain("read /demo/release-note then list demo files");
    assert(steps[0].result.outcome == RESULT_PARTIAL && steps[0].result.stage == STAGE_LIMIT);
    assert(steps[1].state == SKIPPED && next_pages == 1 && opens == 1 && closes == 1);
    char snapshot[13];
    desktop_snapshot(snapshot);
    assert(!strcmp(snapshot, "RF0LS1"));
    recover_chain("1 /demo/../x");
    recover_chain("2 /demo/file");
    assert(!can_rollback && opens == 1);
    input = "no\n";
    recover_chain("1 /demo/x");
    assert(!can_rollback && next_pages == 1 && !strcmp(steps[0].path, RELEASE_NOTE));
    input = "yes\n";
    recover_chain(0);
    assert(can_rollback && opens == 2 && steps[1].state == SKIPPED);
    input = "no\n";
    rollback_chain();
    assert(can_rollback);
    input = "yes\n";
    rollback_chain();
    assert(!can_rollback && last_result.outcome == RESULT_PARTIAL && next_pages == 1);
    opens = closes = size = offset = 0;
    last_result = (struct operation_result){0};
    next_pages = model_enabled = step_count = 0;
    clear_output();
}

static void test_lessons(void) {
    assert(predict_intent("看看上次结果吧", 0) == &intents[5]);
    assert(predict_intent("支持哪些操作呢", 0) == &intents[6]);
    assert(!teach_intent("shell", "my personal tool"));
    assert(!teach_intent("design", "不要读文件"));
    assert(!teach_intent("tasks", "restart system"));
    assert(!teach_intent("list", "/demo/abc"));
    assert(!teach_intent("status", "ab"));
    assert(teach_intent("release", "my little handbook"));
    assert(teach_intent("design", "MY little handbook") && lesson_count == 1);
    struct lesson *source;
    assert(classify("my little handbok", 1, &source) == &intents[1] && source);
    assert(!predict_intent("my little handbook", 0));
    lesson_feedback(source, 0);
    assert(!predict_intent("my little handbok", 1));
    assert(classify("my little handbook", 1, &source) == &intents[1]);
    for (unsigned i = 0; i < 8; i++) lesson_feedback(source, 1);
    assert(source->threshold == 600);
    assert(teach_intent("list", "my little handbooks"));
    assert(!predict_intent("my little handbook?", 1));
    for (char c = 'a'; c <= 'f'; c++) {
        char word[] = "my shortcut a";
        word[12] = c;
        assert(teach_intent("caps", word));
    }
    assert(lesson_count == LESSONS && !teach_intent("caps", "additional sample"));
    assert(teach_intent("list", "my little handbook"));
    dispatch((struct request){MODEL_CLEAR, 0});
    assert(!lesson_count && !predict_intent("my little handbook", 1));
    clear_output();
}

int main(void) {
    test_lessons();
    test_local_chain();
    test_model_consent();
    assert(predict_intent("帮我看看发布说明", 1) == &intents[0]);
    assert(predict_intent("FIND the desgin note", 1) == &intents[1]);
    assert(predict_intent("list the demo files", 1) == &intents[2]);
    assert(predict_intent("看看系统状态吧", 0) == &intents[3]);
    assert(predict_intent("任务统计呢", 0) == &intents[4]);
    assert(!predict_intent("发布说明还是设计说明", 1));
    assert(!predict_intent("不要看看系统状态", 0));
    assert(!predict_intent("show system status", 1));
    assert(!predict_intent("show design notes", 0));
    assert(!predict_intent("find /demo/design-note", 1));
    assert(!predict_intent("show notes", 1));
    assert(!predict_intent("run a game", 1));
    assert(!predict_intent("delete the release note", 1));
    test_line_editor();
    check(" \t ", EMPTY, 0);
    check(" help ", HELP, 0);
    check("exit", SHUTDOWN, 0);
    check("$s exit", SHUTDOWN, 0);
    check("$s restart session", EXIT, 0);
    check(" \t$h show  the release\tnote ", READ_NOTE, RELEASE_NOTE);
    check("$hugr read /demo/release-note", READ_NOTE, RELEASE_NOTE);
    check("$h show /demo/design-note", READ_NOTE, DESIGN_NOTE);
    check("$h list demo files", LIST_DEMO, 0);
    check("$h list demo files extra", PROXY_HUGR, "list demo files extra");
    check("$h show the latest note", PROXY_HUGR, "show the latest note");
    check("$h read ../secret note", READ_NOTE, "../secret note");
    check("$s pipe test", PIPE_TEST, 0);
    check("$s tasks", TASK_STATS, 0);
    check("$s budget 16", TASK_BUDGET, "16");
    set_budget("16");
    set_budget("65");
    assert(next_pages == 16);
    set_budget("auto");
    assert(!next_pages);
    clear_output();
    check("$s status", STATUS, 0);
    check("$seid status", STATUS, 0);
    check("$seid capabilities", CAPABILITY_LIST, 0);
    check("$s shutdown", SHUTDOWN, 0);
    check("$s shutdown now", UNSUPPORTED, 0);
    check("$s display", DISPLAY_SESSION, 0);
    check("$s desktop", DESKTOP, 0);
    check("$s result", SHOW_RESULT, 0);
    check("$s result save", SAVE_RESULT, 0);
    check("$s result saved", LOAD_RESULT, 0);
    check("$s debug shell", DEBUG_SHELL, 0);
    check("$seid debug shell extra", UNSUPPORTED, 0);
    check("$s memory", MEMORY_LIST, 0);
    check("$s memory pause", MEMORY_PAUSE, 0);
    check("$s memory resume", MEMORY_RESUME, 0);
    check("$s remember global theme muted dark", MEMORY_SAVE, "global theme muted dark");
    check("$s forget tools border", MEMORY_FORGET, "tools border");
    check("$o a math calculator", CLOUD, "a math calculator");
    check("$othr generate a note", CLOUD, "generate a note");
    check("show the release note", BAD_PREFIX, 0);
    check("$hugrread /demo/release-note", BAD_PREFIX, 0);
    check("$h show the note", AMBIGUOUS, 0);
    check("$h read ", NEED_PATH, 0);
    check("$h", UNSUPPORTED, 0);
    check("$s list demo files", UNSUPPORTED, 0);
    assert(demo_path("/demo/sub.dir/a-b_1"));

    char plan_json[] = "{\"plan\":{\"args\":{\"path\":\"/demo/release-note\"},\"action\":\"file.read\"}}";
    struct relay_plan plan = relay_plan(1, plan_json);
    assert(plan.action == LOCAL_PLAN && !strcmp(plan.operation, "file.read") && !strcmp(plan.text, RELEASE_NOTE));
    char local_only[] = "{\"plan\":{\"action\":\"debug.shell\",\"args\":{}}}";
    plan = relay_plan(1, local_only);
    assert(plan.action == LOCAL_PLAN);
    run_relay_plan(&plan);
    assert(strstr(output, "DUMBR Plan does not match"));
    clear_output();
    char bad_list[] = "{\"plan\":{\"action\":\"demo.list\",\"args\":{\"path\":\"/demo\"}}}";
    plan = relay_plan(1, bad_list);
    assert(plan.action == LOCAL_PLAN);
    run_relay_plan(&plan);
    assert(strstr(output, "DUMBR Plan does not match"));
    clear_output();
    dispatch((struct request){CAPABILITY_LIST, 0});
    assert(strstr(output, "file.read mode=hugr via=command,plan effect=read-only args=/demo/PATH\n"));
    assert(strstr(output, "debug.shell mode=seid via=command effect=interactive args=-\n"));
    assert(strstr(output, "memory.remember mode=seid via=command effect=persist args=SCOPE FIELD VALUE\n"));
    assert(strstr(output, "system.shutdown mode=seid via=command effect=power-off args=- confirm=required\n"));
    clear_output();
    for (unsigned i = 0; i < 2; i++) {
        input = i ? "yes extra\n" : "no\n";
        dispatch((struct request){SHUTDOWN, 0});
        assert(strstr(output, "Preview: Shut down the current OriginOS instance.\n"));
        assert(strstr(output, "Operation cancelled.\n"));
        clear_output();
    }
    char shutdown_plan[] = "{\"plan\":{\"action\":\"system.shutdown\",\"args\":{}}}";
    plan = relay_plan(1, shutdown_plan);
    assert(plan.action == LOCAL_PLAN);
    run_relay_plan(&plan);
    assert(strstr(output, "DUMBR Plan does not match") && !strstr(output, "confirm> "));
    clear_output();
    char preview_json[] = "{\"preview\":\"A\\u001B\\u4E2D\\uD83D\\uDE42\"}";
    plan = relay_plan(0, preview_json);
    assert(plan.action == SUGGESTION && !strcmp(plan.text, "A\x1b\xe4\xb8\xad\xf0\x9f\x99\x82"));
    display_relay_text(plan.text);
    assert(!strcmp(output, "A\\x1B中🙂\n"));
    clear_output();
    display_relay_text("\xc2\x9b\xe2\x80\xae\xe4\xb8" "A\xf0\x9f");
    assert(!strcmp(output, "\\xC2\\x9B\\xE2\\x80\\xAE\\xE4\\xB8" "A\\xF0\\x9F\n"));
    clear_output();
    char code_json[] = "{\"code\":{\"language\":\"js\",\"source\":\"\\t中\\uD83D\\uDE80\\\\xE4\\n文\"}}";
    plan = relay_plan(0, code_json);
    assert(plan.action == CODE_DRAFT);
    display_code_draft(plan.operation, plan.text);
    assert(!strcmp(output, "Code draft (js):\n\t中🚀\\xE4\n文\n"));
    clear_output();
    char wrong_mode[] = "{\"preview\":\"unexpected\"}";
    assert(relay_plan(1, wrong_mode).action == INVALID_REPLY);
    char duplicate[] = "{\"plan\":{\"action\":\"demo.list\",\"action\":\"demo.list\",\"args\":{}}}";
    assert(relay_plan(1, duplicate).action == INVALID_REPLY);
    char extra[] = "{\"unsupported\":true,\"preview\":\"extra\"}";
    assert(relay_plan(0, extra).action == INVALID_REPLY);
    char draft[] = "{\"window\":{\"kind\":\"calculator\"}}";
    char read_draft[] = "{\"window\":{\"kind\":\"calculator\"}}";
    char draft_with_extra[] = "{\"window\":{\"kind\":\"calculator\",\"theme\":\"light\"}}";
    assert(relay_plan(0, draft).action == CALCULATOR_DRAFT);
    assert(relay_plan(1, read_draft).action == INVALID_REPLY);
    assert(relay_plan(0, draft_with_extra).action == INVALID_REPLY);
    const char *specific[WINDOW_FIELDS] = {0};
    assert(window_request("theme=light font=Inter -- draft a window", specific));
    assert(!strcmp(proxy_prompt, "Explicit window style: theme=light; font=Inter; draft a window"));
    assert(!strcmp(specific[WINDOW_THEME], "light") && !strcmp(specific[WINDOW_FONT], "Inter"));
    const char *offered[WINDOW_FIELDS] = {[WINDOW_THEME] = "muted dark", [WINDOW_BORDER] = "thin"};
    const char *approved[WINDOW_FIELDS] = {0};
    input = "yes border\n";
    assert(confirm_proxy_request(0, offered, approved));
    assert(!approved[WINDOW_THEME] && !strcmp(approved[WINDOW_BORDER], "thin"));
    assert(prepare_relay_request(0, "draft \"tool\"", approved));
    const char expected_request[] = "{\"mode\":\"othr\",\"prompt\":\"draft \\\"tool\\\"\",\"window_preferences\":{\"border\":\"thin\"}}";
    assert(relay_request_length == sizeof(expected_request) - 1);
    assert(!memcmp(relay_request, expected_request, sizeof(expected_request) - 1));
    clear_output();

    const char *invalid[] = {"/demo", "/demo/", "/demo//file", "/demo/file/", "/demo/../other",
                             "/demo/./note", "/demo/file/..", "/demo2/note", "demo/note",
                             "/demo/with space", "/demo/a\\b", "/demo/abcdefghijklmnopqrstuvwxyz01"};
    for (unsigned i = 0; i < sizeof(invalid) / sizeof(invalid[0]); i++) read_note(invalid[i]);
    assert(!opens);

    clear_output();
    const unsigned char escaped[] = {'A', '\n', '\033', '\r', '\0', 0x9b, '\\'};
    memcpy(content, escaped, sizeof(escaped));
    size = sizeof(escaped);
    read_note(RELEASE_NOTE);
    assert(!strcmp(output, "A\\x0A\\x1B\\x0D\\x00\\x9B\\\\\n"));
    assert(opens == 1 && closes == 1 && offset == size);

    clear_output();
    const char *split = "0123456789中abcdefgh🚀";
    size = (unsigned)strlen(split);
    memcpy(content, split, size);
    read_note(RELEASE_NOTE);
    assert(!strcmp(output, "0123456789中abcdefgh🚀\n"));
    memset(content, 'x', sizeof(content));
    content[FILE_LIMIT] = 'Z';
    for (size = FILE_LIMIT; size <= sizeof(content); size++) {
        clear_output();
        read_note(RELEASE_NOTE);
        assert(offset == size && strspn(output, "x") == FILE_LIMIT);
        assert(!strcmp(output + FILE_LIMIT, size == FILE_LIMIT ? "\n" : "\n[output truncated]\n"));
        assert(opens == closes);
    }
    read_error = 1;
    clear_output();
    read_note(RELEASE_NOTE);
    assert(strstr(output, "file IO failed") && opens == closes);
    assert(last_result.outcome == RESULT_FAILED && last_result.stage == STAGE_READ && !last_result.bytes);
    clear_output();
    read_error_after = 11;
    read_note(RELEASE_NOTE);
    assert(last_result.outcome == RESULT_PARTIAL && last_result.stage == STAGE_READ && last_result.bytes == 11);
    assert(!strncmp(output, "xxxxxxxxxxx", 11) && strstr(output, "file IO failed") && opens == closes);
    struct operation_result saved;
    assert(load_result(&saved) < 0 && !result_exists);
    assert(!save_result(&last_result) && !load_result(&saved));
    assert(saved.operation == RESULT_READ && saved.stage == STAGE_READ && saved.bytes == 11);
    const struct operation_result child_result = {RESULT_SHELL, RESULT_FAILED, STAGE_EXIT, 0, -15};
    result_write_error = 1;
    assert(save_result(&child_result) < 0 && !load_result(&saved) && saved.bytes == 11);
    result_write_error = 0;
    assert(!save_result(&child_result) && !load_result(&saved) && saved.exit_status == -15);
    result_disk[0] = 'X';
    assert(save_result(&child_result) < 0 && load_result(&saved) < 0 && result_disk[0] == 'X');

    clear_output();
    char overflow[280];
    memset(overflow, 'a', 256);
    strcpy(overflow + 256, "\r\nhelp\nexit\n");
    input = overflow;
    assert(huginn_main(0, 0) == 0);
    assert(strstr(output, "command too long") && strstr(output, "help | exit"));
    puts("PASS Huginn: aliases, fixed routes, path bounds, short IO, UTF-8 cursor edits, paste, EOF and overflow recovery");
    return 0;
}
