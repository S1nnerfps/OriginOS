/* A serial plan has one dependency per step: the preceding step must
   finish completely. All arguments survive the confirmation line editor. */
enum { MAX_STEPS = 4 };
enum step_state { PENDING, FINISHED, STOPPED, SKIPPED, CANCELLED, RUNNING };
struct plan_step {
    const struct capability *cap;
    const char *path;
    unsigned pages;
    enum step_state state;
    struct operation_result result;
};
static struct plan_step steps[MAX_STEPS];
static unsigned step_count;
static char plan_text[sizeof(line)];

static const char *plan_separator(const char *p) {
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
    unsigned count = 0;
    int launch = 0;
    for (;;) {
        if (count == MAX_STEPS) return 0;
        char *end = part;
        const char *next = 0;
        while (*end && !(next = plan_separator(end))) end++;
        *end = 0;
        struct request r = plan_clause(part);
        if (r.action != LIST_DEMO && r.action != READ_NOTE) return 0;
        if (r.action == READ_NOTE && (!demo_path(r.path) || text_length(r.path) > 63)) return 0;
        const struct capability *cap = 0;
        for (unsigned i = 0; i < sizeof(capabilities)/sizeof(capabilities[0]); i++)
            if (capabilities[i].action == r.action) cap = &capabilities[i];
        if (!cap || cap->confirmation_preview || !text_equal(cap->mode, "hugr") ||
            !text_equal(cap->effect, "read-only")) return 0;
        steps[count] = (struct plan_step){.cap = cap, .path = r.path};
        if (r.action == LIST_DEMO && !launch) {
            steps[count].pages = next_pages;
            launch = 1;
        }
        count++;
        if (!next) break;
        part = plan_text + (next - plan_text);
    }
    if (count < 2) return 0;
    step_count = count;
    return 1;
}

static void print_step(unsigned i) {
    static const char *const states[] = {"pending", "complete", "stopped", "skipped", "cancelled", "running"};
    const struct plan_step *step = &steps[i];
    print_fd(1, "step="); print_number(1, i + 1);
    print_fd(1, " after="); print_number(1, i);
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

static void show_chain(void) {
    if (!step_count) print_fd(1, "No local plan.\n");
    for (unsigned i = 0; i < step_count; i++) print_step(i);
}

static void execute_chain(const char *text) {
    if (!prepare_chain(text)) {
        print_fd(2, "Plan rejected. Use list demo files or read /demo/PATH (2-4 steps separated by then). Nothing executed.\n");
        return;
    }
    print_fd(1, "Local plan steps="); print_number(1, step_count); print_fd(1, "\n");
    show_chain();
    int approved = confirm_local_operation("Run all listed steps locally in order. Stop on failure.");
    for (unsigned i = 0; i < step_count; i++) {
        struct plan_step *step = &steps[i];
        if (!approved) step->state = CANCELLED;
        else if (i && steps[i - 1].state != FINISHED) step->state = SKIPPED;
        else {
            step->state = RUNNING;
            print_step(i);
            run_capability(step->cap, step->path);
            step->result = last_result;
            step->state = last_result.outcome == RESULT_COMPLETE ? FINISHED : STOPPED;
        }
        print_step(i);
        if (step->cap->action == LIST_DEMO && (step->state == FINISHED || step->state == STOPPED))
            os_info(3);
    }
    print_fd(1, "Local plan ended\n");
}
