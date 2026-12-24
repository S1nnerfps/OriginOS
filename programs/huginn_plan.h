/* after counts the entire prefix that must succeed. Two adjacent steps
   with the same prefix are independent. Plan arguments outlive confirmation. */
enum { MAX_STEPS = 4 };
enum step_state { PENDING, FINISHED, STOPPED, SKIPPED, CANCELLED, RUNNING };
struct plan_step {
    const struct capability *cap;
    const char *path;
    unsigned pages, after;
    enum step_state state;
    struct operation_result result;
};
static struct plan_step steps[MAX_STEPS];
static unsigned step_count;
static char plan_text[sizeof(line)];

static const char *parallel_separator(const char *p) {
    if (starts_with(p, " & ")) return p + 3;
    if (starts_with(p, "，同时")) return p + text_length("，同时");
    if (starts_with(p, "同时")) return p + text_length("同时");
    return 0;
}

/* No prompts, paths or file contents cross exec. Each row contains only
   the operation kind, final state and number of prerequisite steps. */
static void desktop_snapshot(char *out) {
    for (unsigned i = 0; i < step_count; i++) {
        *out++ = steps[i].path ? 'R' : 'L';
        *out++ = "PDFSCW"[steps[i].state];
        *out++ = (char)('0' + steps[i].after);
    }
    *out = 0;
}

static void open_desktop(void) {
    if (os_display(DISPLAY_QUERY, 0, 0, 0, 0, 0) < 0) {
        print_fd(2, "ERGI Guest display is unavailable.\n");
        return;
    }
    char rows[MAX_STEPS * 3 + 1];
    desktop_snapshot(rows);
    run_program(RESULT_DISPLAY, "/bin/display", (const char *[]){"display", "desktop", rows, 0});
}

static const char *plan_separator(const char *p) {
    const char *parallel = parallel_separator(p);
    if (parallel) return parallel;
    if (text_equal_caseless(p, " then") || text_equal_caseless(p, " ->"))
        return p + text_length(p);
    static const char *const words[] = {
        "，然后", ",然后", "然后", "，再", ",再", "接着", " and then ", " then ", " -> "
    };
    for (unsigned i = 0; i < sizeof(words)/sizeof(words[0]); i++)
        if (starts_caseless(p, words[i])) return p + text_length(words[i]);
    return 0;
}

static int is_chain(const char *text) {
    for (; *text; text++) if (plan_separator(text)) return 1;
    return 0;
}

static struct request plan_clause(char *text) {
    normalize(text);
    if (text_equal_caseless(text, "list demo files")) return (struct request){LIST_DEMO, 0};
    if (starts_caseless(text, "read /") || starts_caseless(text, "show /"))
        return (struct request){READ_NOTE, text + 5};
    if (text_equal_caseless(text, "show the release note")) return (struct request){READ_NOTE, RELEASE_NOTE};
    if (!model_enabled) return (struct request){UNSUPPORTED, 0};
    if (starts_with(text, "先")) text += text_length("先");
    if (starts_with(text, "把里面的")) text += text_length("把里面的");
    unsigned n = text_length(text), suffix = text_length("读出来");
    if (n > suffix && text_equal(text + n - suffix, "读出来")) text[n - suffix] = 0;
    const struct intent *match = predict_intent(text, 1);
    return match ? match->request : (struct request){UNSUPPORTED, 0};
}

static int prepare_chain(const char *text) {
    step_count = 0;
    if (text_length(text) >= sizeof(plan_text)) return 0;
    append_text(plan_text, text);
    char *part = plan_text;
    unsigned count = 0, after = 0;
    int launch = 0;
    for (;;) {
        if (count == MAX_STEPS) return 0;
        char *end = part;
        const char *next = 0;
        while (*end && !(next = plan_separator(end))) end++;
        if (end - part >= 2 && end[-2] == ' ' && end[-1] == '&') return 0;
        int parallel = parallel_separator(end) != 0;
        if (parallel && count != after) return 0;
        *end = 0;
        struct request r = plan_clause(part);
        if (r.action != LIST_DEMO && r.action != READ_NOTE) return 0;
        if (r.action == READ_NOTE && (!demo_path(r.path) || text_length(r.path) > 63)) return 0;
        const struct capability *cap = 0;
        for (unsigned i = 0; i < sizeof(capabilities)/sizeof(capabilities[0]); i++)
            if (capabilities[i].action == r.action) cap = &capabilities[i];
        if (!cap || cap->confirmation_preview || !text_equal(cap->mode, "hugr") ||
            !text_equal(cap->effect, "read-only")) return 0;
        steps[count] = (struct plan_step){.cap = cap, .path = r.path, .after = after};
        if (r.action == LIST_DEMO && !launch) {
            steps[count].pages = next_pages;
            launch = 1;
        }
        count++;
        if (!next) break;
        if (!parallel) after = count;
        part = plan_text + (next - plan_text);
    }
    if (count < 2) return 0;
    step_count = count;
    return 1;
}

static void print_row(unsigned i, const struct plan_step *step) {
    static const char *const states[] = {"pending", "complete", "stopped", "skipped", "cancelled", "running"};
    print_fd(1, "step="); print_number(1, i + 1);
    print_fd(1, " after="); print_number(1, step->after);
    print_fd(1, " "); print_fd(1, step->cap->name);
    if (step->path) {
        print_fd(1, " "); print_fd(1, step->path);
    } else {
        print_fd(1, " pages=");
        if (step->pages) print_number(1, step->pages);
        else print_fd(1, "auto");
    }
    print_fd(1, " "); print_fd(1, states[step->state]); print_fd(1, "\n");
    if (step->state == FINISHED || step->state == STOPPED) show_result(&step->result);
}

static void print_step(unsigned i) {
    print_row(i, &steps[i]);
}

static void show_chain(void) {
    if (!step_count) print_fd(1, "No local plan.\n");
    for (unsigned i = 0; i < step_count; i++) print_step(i);
}

#include "huginn_workers.h"

/* A correction can outlive both the input buffer and the next confirmation.
   Own all paths separately; capability pointers refer to the static table. */
static struct plan_step previous[MAX_STEPS], candidate[MAX_STEPS];
static char previous_paths[MAX_STEPS][64], active_paths[MAX_STEPS][64];
static struct operation_result previous_result;
static int can_rollback;

static void copy_row(struct plan_step *dest, char path[64], const struct plan_step *source) {
    *dest = *source;
    if (source->path) {
        append_text(path, source->path);
        dest->path = path;
    }
}

static void run_groups(int approved) {
    int blocked = 0;
    for (unsigned i = 0; i < step_count;) {
        unsigned width = i + 1 < step_count && steps[i + 1].after == i ? 2 : 1;
        int both = width == 2 && steps[i].state == PENDING && steps[i + 1].state == PENDING;
        int pair = approved && !blocked && both && run_pair(&steps[i]);
        if (approved && !blocked && both && !pair)
            print_fd(1, "Plan workers: serial fallback\n");
        int failed = 0;
        for (unsigned j = i; j < i + width; j++) {
            struct plan_step *step = &steps[j];
            if (!pair && step->state == FINISHED) continue;
            if (!approved) step->state = CANCELLED;
            else if (blocked) step->state = SKIPPED;
            else {
                if (!pair) {
                    step->state = RUNNING;
                    print_step(j);
                    run_capability(step->cap, step->path);
                    step->result = last_result;
                    step->state = last_result.outcome == RESULT_COMPLETE ? FINISHED : STOPPED;
                }
                if (step->state == STOPPED) failed = 1;
                last_result = failed && step->state == FINISHED ? steps[i].result : step->result;
            }
            print_step(j);
            if (!pair && step->cap->action == LIST_DEMO &&
                (step->state == FINISHED || step->state == STOPPED)) os_info(3);
        }
        if (pair) os_info(3);
        if (failed) blocked = 1;
        i += width;
    }
    print_fd(1, "Local plan ended\n");
    if (blocked) print_fd(1, "Recovery: $s plan retry or $s plan fix N /demo/PATH\n");
}

static void execute_chain(const char *text) {
    can_rollback = 0;
    if (!prepare_chain(text)) {
        print_fd(2, "Plan rejected. Use list demo files or read /demo/PATH (2-4 steps, then or &). Nothing executed.\n");
        return;
    }
    print_fd(1, "Local plan steps="); print_number(1, step_count); print_fd(1, "\n");
    show_chain();
    int approved = confirm_local_operation("Run local groups. Steps with equal after may overlap. Stop later groups on failure.");
    run_groups(approved);
}

static void recover_chain(const char *fix) {
    unsigned change = MAX_STEPS;
    if (fix) {
        if (fix[0] < '1' || fix[0] > '4' || fix[1] != ' ') goto invalid;
        change = (unsigned)(fix[0] - '1');
        fix += 2;
        if (change >= step_count || steps[change].state != STOPPED ||
            steps[change].cap->action != READ_NOTE || text_length(fix) > 63 || !demo_path(fix))
            goto invalid;
    }
    unsigned failed = 0, launch = 0;
    for (unsigned i = 0; i < step_count; i++) {
        candidate[i] = steps[i];
        if (steps[i].state == FINISHED) continue;
        if (steps[i].state == STOPPED) failed++;
        candidate[i].state = PENDING;
        candidate[i].result = (struct operation_result){0};
        if (i == change) candidate[i].path = fix;
        if (candidate[i].cap->action == LIST_DEMO) {
            candidate[i].pages = launch ? 0 : next_pages;
            launch = 1;
        }
    }
    if (!failed) {
        print_fd(2, "No failed plan to recover.\n");
        return;
    }
    /* Copy the new argument before confirm_local_operation overwrites line. */
    static char new_path[64];
    if (fix) {
        append_text(new_path, fix);
        candidate[change].path = new_path;
    }
    print_fd(1, "Local recovery steps="); print_number(1, step_count); print_fd(1, "\n");
    for (unsigned i = 0; i < step_count; i++) print_row(i, &candidate[i]);
    if (!confirm_local_operation("Keep complete steps. Run pending steps with current limits.")) {
        print_fd(1, "Local recovery cancelled\n");
        return;
    }
    previous_result = last_result;
    for (unsigned i = 0; i < step_count; i++) {
        copy_row(&previous[i], previous_paths[i], &steps[i]);
        copy_row(&steps[i], active_paths[i], &candidate[i]);
    }
    can_rollback = 1;
    print_fd(1, "Local recovery approved\n");
    run_groups(1);
    return;
invalid:
    print_fd(2, "Fix requires a failed read step and a valid /demo/PATH.\n");
}

static void rollback_chain(void) {
    if (!can_rollback) {
        print_fd(2, "No recovery checkpoint.\n");
        return;
    }
    if (!confirm_local_operation("Restore previous plan and result only. Output and budgets stay unchanged.")) return;
    for (unsigned i = 0; i < step_count; i++)
        copy_row(&steps[i], active_paths[i], &previous[i]);
    last_result = previous_result;
    can_rollback = 0;
    print_fd(1, "Local recovery rolled back\n");
    show_chain();
}
