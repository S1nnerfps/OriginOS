/* Two read-only workers. The gate keeps both alive until the parent has
   allocated both result pipes. EOF before a permit means no work was done. */
static int serial_only;
struct worker {
    long pid;
    int reader, status, io_error;
};

/* A read worker returns its small result through the 32-bit wait status.
   A tag distinguishes this from a fault or a setup failure. */
static int read_status(struct operation_result result) {
    return 0x27000000 | (result.stage << 12) | (result.outcome << 10) | result.bytes;
}

static struct operation_result worker_result(const struct plan_step *step, struct worker w) {
    struct operation_result r = {.operation = step->path ? RESULT_READ : RESULT_LIST,
                                 .outcome = RESULT_FAILED, .stage = STAGE_WAIT};
    if (w.io_error) r.stage = STAGE_OUTPUT;
    else if (!step->path) {
        r.stage = STAGE_EXIT;
        r.exit_status = w.status;
        if (!w.status) r.outcome = RESULT_COMPLETE;
    } else if (((unsigned)w.status >> 16) == 0x2700) {
        if (((w.status >> 12) & 15) > STAGE_LIMIT ||
            ((w.status >> 10) & 3) >= RESULT_OUTCOME_COUNT || (w.status & 1023) > FILE_LIMIT)
            return r;
        r.stage = (w.status >> 12) & 15;
        r.outcome = (w.status >> 10) & 3;
        r.bytes = w.status & 1023;
    }
    return r;
}

static void run_worker(struct plan_step *step, int gate[2], int output[2], int previous) {
    os_close(gate[1]);
    os_close(output[0]);
    if (previous >= 0) os_close(previous);
    char permit;
    if (os_read(gate[0], &permit, 1) != 1 || permit != 'G') os_exit(125);
    os_close(gate[0]);
    if (os_dup2(output[1], 1) != 1 || os_dup2(output[1], 2) != 2) os_exit(126);
    os_close(output[1]);
    if (step->path) {
        read_note(step->path);
        os_exit(read_status(last_result));
    }
    os_exec("/bin/ls", (const char *[]){"ls", "/demo", 0});
    os_exit(127);
}

/* Drain before waiting. A worker can block on a full pipe, and wait can
   return either PID first. Never forward one worker's bytes to another. */
static void collect_workers(struct worker workers[2], unsigned n) {
    char bytes[64];
    for (unsigned j = 0; j < n; j++) {
        struct worker *w = &workers[j];
        for (;;) {
            long got = os_read(w->reader, bytes, sizeof(bytes));
            if (got <= 0) {
                if (got < 0) w->io_error = 1;
                break;
            }
            if (write_all(1, bytes, (unsigned)got)) w->io_error = 1;
        }
        os_close(w->reader);
    }
    for (unsigned j = 0; j < n; j++) {
        int status;
        long pid = os_wait(&status);
        if (pid < 0) break;
        for (unsigned k = 0; k < n; k++)
            if (pid == workers[k].pid) workers[k].status = status;
    }
}

static int run_pair(struct plan_step *pair) {
    /* An explicit one-shot budget belongs to the next normal launch.
       Do not consume it on a speculative read worker. */
    if (serial_only || next_pages || os_info(INFO_PLAN_WIDTH) != 2) return 0;
    int gate[2];
    if (os_pipe(gate)) return 0;
    struct worker workers[2];
    unsigned n = 0;
    for (; n < 2; n++) {
        int out[2];
        if (os_pipe(out)) break;
        long pid = os_task_fork(pair[n].path ? TASK_READ : TASK_LIST, 0);
        if (!pid) run_worker(&pair[n], gate, out, n ? workers[0].reader : -1);
        os_close(out[1]);
        if (pid < 0) {
            os_close(out[0]);
            break;
        }
        workers[n] = (struct worker){.pid = pid, .reader = out[0], .status = -1};
    }
    os_close(gate[0]);
    if (n == 2) {
        print_fd(1, "Plan workers admitted: ");
        print_number(1, workers[0].pid); print_fd(1, " "); print_number(1, workers[1].pid);
        print_fd(1, "\n");
        for (unsigned j = 0; j < 2; j++) {
            pair[j].state = RUNNING;
            print_step((unsigned)(&pair[j] - steps));
        }
        /* No retry after releasing either worker, even on a short write. */
        write_all(gate[1], "GG", 2);
    }
    os_close(gate[1]);
    collect_workers(workers, n);
    if (n != 2) return 0;
    for (unsigned j = 0; j < 2; j++) {
        pair[j].result = worker_result(&pair[j], workers[j]);
        pair[j].state = pair[j].result.outcome == RESULT_COMPLETE ? FINISHED : STOPPED;
    }
    return 1;
}
