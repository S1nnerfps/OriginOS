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
     {"看看任务统计", "任务运行情况", "任务状态", "show task stats", "task statistics", "task status"}}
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

static const struct intent *predict_intent(const char *s, int hugr) {
    static const char *const excluded[] = {
        "不要", "不", "别", "取消", "删除", "关闭", "重启", "或者", "还是", "以及", "和", "然后",
        "never", "dont", "cancel", "delete", "restart", "shutdown", " and ", " or ", "not ", "no "
    };
    for (unsigned i = 0; i < sizeof(excluded)/sizeof(excluded[0]); i++)
        if (mentions(s, excluded[i])) return 0;
    if ((mentions(s, "设计") || mentions(s, "design")) &&
        (mentions(s, "发布") || mentions(s, "release"))) return 0;
    long q = encode_intent(s, query_vector);
    if (!q) return 0;
    const struct intent *winner = 0;
    long best = 0, second = 0;
    for (unsigned i = 0; i < sizeof(intents)/sizeof(intents[0]); i++) {
        long score = 0;
        for (unsigned j = 0; j < 6; j++) {
            long e = encode_intent(intents[i].examples[j], example_vector);
            long dot = 0;
            for (unsigned k = 0; k < 1024; k++) dot += query_vector[k] * example_vector[k];
            /* Squared cosine in thousandths, using RV64 integer arithmetic. */
            if (!e || dot <= 0) continue;
            long sim = 1000 * dot * dot / (q * e);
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
    return (a == READ_NOTE || a == LIST_DEMO) == hugr ? winner : 0;
}
