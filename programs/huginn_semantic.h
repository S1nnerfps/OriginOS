/* Session-local classifier. Only fixed read operations can be proposed.
   Scratch lives outside the guest's 4 KiB stack. */
static int model_enabled;
static unsigned model_accepted, model_skipped, model_cancelled;
static short query_vector[1024], example_vector[1024];

struct intent {
    struct request request;
    const char *preview;
    const char *examples[6];
};
static const struct intent intents[] = {
    {{READ_NOTE, RELEASE_NOTE}, "read " RELEASE_NOTE,
     {"看看发布说明", "查一下版本更新日志", "发布记录", "find the release note", "show release notes", "what changed in this release"}},
    {{READ_NOTE, DESIGN_NOTE}, "read " DESIGN_NOTE,
     {"看看设计说明", "查一下设计文档", "设计笔记", "find the design note", "show design notes", "read design document"}},
    {{LIST_DEMO, 0}, "list /demo",
     {"看看演示目录", "列出演示文件", "演示目录有哪些文件", "list demo files", "what files are in demo", "show demo folder"}},
    {{STATUS, 0}, "system status",
     {"看看系统状态", "系统运行情况", "系统怎么样了", "show system status", "how is the system doing", "system health"}},
    {{TASK_STATS, 0}, "task stats",
     {"看看任务统计", "任务运行情况", "任务状态", "show task stats", "task statistics", "task status"}},
    {{SHOW_RESULT, 0}, "last operation result",
     {"看看上次结果", "上次执行结果", "刚才执行成功了吗", "last operation result", "show last result", "previous result"}},
    {{CAPABILITY_LIST, 0}, "list capabilities",
     {"列出可用能力", "支持哪些操作", "有哪些可用命令", "list available capabilities", "what can you do", "available commands"}}
};

/* Random indexing. Each feature contributes eight signed coordinates. */
static void project(short *v, unsigned seed) {
    unsigned x = seed + 0x9e3779b9u;
    for (unsigned i = 0; i < 8; i++) {
        x ^= x << 13;
        x ^= x >> 17;
        x ^= x << 5;
        v[x & 1023] += (x & 1024) ? 1 : -1;
    }
}

static long encode_intent(const char *s, short *v) {
    for (unsigned i = 0; i < 1024; i++) v[i] = 0;
    unsigned char bytes[4];
    unsigned length = 0, c, previous = 0, count = 0;
    while (*s) {
        int result = utf8_input(bytes, &length, (unsigned char)*s++, &c);
        if (result < 0) return 0;
        if (!result) continue;
        length = 0;
        if (c == ' ' || c == '?' || c == '!' || c == '.' || c == 0xff1f || c == 0x3002) continue;
        if (c < 128) {
            c = ascii_lower((char)c);
            if (c < 'a' || c > 'z') return 0;
        }
        if (++count > 96) return 0;
        project(v, c);
        if (previous) project(v, (previous * 0x85ebca6bu) ^ c);
        previous = c;
    }
    if (length || count < 3) return 0;
    long norm = 0;
    for (unsigned i = 0; i < 1024; i++) norm += v[i] * v[i];
    return norm;
}

static int mentions(const char *s, const char *word) {
    for (; *s; s++) if (starts_caseless(s, word)) return 1;
    return 0;
}

/* Only explicit lessons are retained. Menu commands and user prompts never
   become new actions; a lesson can point only to a fixed intent above. */
enum { LESSONS = 8, PHRASE_BYTES = 96, INITIAL_THRESHOLD = 700 };
struct lesson {
    char phrase[PHRASE_BYTES + 1];
    const struct intent *target;
    unsigned threshold;
};
static struct lesson lessons[LESSONS];
static unsigned lesson_count;
static const char *const labels[] = {"release", "design", "list", "status", "tasks", "result", "caps"};
_Static_assert(sizeof(labels)/sizeof(labels[0]) == sizeof(intents)/sizeof(intents[0]), "missing intent label");

static int hugr_intent(const struct intent *intent) {
    return intent->request.action == READ_NOTE || intent->request.action == LIST_DEMO;
}

static int allowed_phrase(const char *s) {
    static const char *const excluded[] = {
        "不要", "不", "别", "取消", "删除", "关闭", "重启", "或者", "还是", "以及", "和", "然后",
        "never", "dont", "cancel", "delete", "restart", "shutdown", " and ", " or ", "not ", "no "
    };
    for (unsigned i = 0; i < sizeof(excluded)/sizeof(excluded[0]); i++)
        if (mentions(s, excluded[i])) return 0;
    if ((mentions(s, "设计") || mentions(s, "design")) &&
        (mentions(s, "发布") || mentions(s, "release"))) return 0;
    return 1;
}

static long similarity(long q, const char *phrase) {
    long e = encode_intent(phrase, example_vector);
    long dot = 0;
    for (unsigned k = 0; k < 1024; k++) dot += query_vector[k] * example_vector[k];
    /* Squared cosine in thousandths, using RV64 integer arithmetic. */
    if (!e || dot <= 0) return 0;
    return 1000 * dot * dot / (q * e);
}

static int teach_intent(const char *label, const char *phrase) {
    const struct intent *target = 0;
    for (unsigned i = 0; i < sizeof(labels)/sizeof(labels[0]); i++)
        if (text_equal(label, labels[i])) target = &intents[i];
    if (!target || text_length(phrase) > PHRASE_BYTES || !allowed_phrase(phrase) ||
        !encode_intent(phrase, query_vector)) return 0;
    unsigned i = 0;
    while (i < lesson_count && !text_equal_caseless(lessons[i].phrase, phrase)) i++;
    if (i == LESSONS) return 0;
    if (i == lesson_count) lesson_count++;
    append_text(lessons[i].phrase, phrase);
    lessons[i].target = target;
    lessons[i].threshold = INITIAL_THRESHOLD;
    return 1;
}

static void lesson_feedback(struct lesson *lesson, int approved) {
    if (!lesson) return;
    /* A cancellation may mean a change of mind. Require an exact phrase
       until the next approval instead of silently relabelling it. */
    if (!approved) lesson->threshold = 1000;
    else if (lesson->threshold == 1000) lesson->threshold = INITIAL_THRESHOLD;
    else if (lesson->threshold > 600) lesson->threshold -= 50;
}

static const struct intent *classify(const char *s, int hugr, struct lesson **source) {
    if (source) *source = 0;
    if (!allowed_phrase(s)) return 0;
    long q = encode_intent(s, query_vector);
    if (!q) return 0;
    struct lesson *nearest = 0;
    long high = 0, rival = 0;
    for (unsigned i = 0; i < lesson_count; i++) {
        struct lesson *item = &lessons[i];
        if (text_equal_caseless(item->phrase, s)) {
            if (hugr_intent(item->target) != hugr) return 0;
            if (source) *source = item;
            return item->target;
        }
        long score = similarity(q, item->phrase);
        if (score > high) {
            rival = high;
            high = score;
            nearest = item;
        } else if (score > rival) rival = score;
    }
    if (high >= 600) {
        if (nearest->threshold == 1000 || high < nearest->threshold ||
            high - rival < 90 || hugr_intent(nearest->target) != hugr) return 0;
        if (source) *source = nearest;
        return nearest->target;
    }
    const struct intent *winner = 0;
    long best = 0, second = 0;
    for (unsigned i = 0; i < sizeof(intents)/sizeof(intents[0]); i++) {
        long score = 0;
        for (unsigned j = 0; j < 6; j++) {
            long sim = similarity(q, intents[i].examples[j]);
            if (sim > score) score = sim;
        }
        if (score > best) {
            second = best;
            best = score;
            winner = &intents[i];
        } else if (score > second) second = score;
    }
    if (best < 300 || best - second < 90) return 0;
    enum action a = winner->request.action;
    /* Shared words like "show notes" cannot choose a document. */
    if (a == READ_NOTE) {
        if (text_equal(winner->request.path, RELEASE_NOTE)) {
            if (!mentions(s, "发布") && !mentions(s, "版本") && !mentions(s, "更新") &&
                !mentions(s, "rele") && !mentions(s, "relase")) return 0;
        } else if (!mentions(s, "设计") && !mentions(s, "desi") && !mentions(s, "desg")) return 0;
    }
    return hugr_intent(winner) == hugr ? winner : 0;
}

static const struct intent *predict_intent(const char *s, int hugr) {
    return classify(s, hugr, 0);
}
