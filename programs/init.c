#include "common.h"

int program_main(long argc, char **argv) {
    (void)argc; (void)argv;
    print_fd(1, "OriginOS user init: starting /bin/huginn\n");
    for (;;) {
        long session = os_fork();
        if (session == 0) {
            const char *arguments[] = {"huginn", 0};
            os_exec("/bin/huginn", arguments);
            failure("init", "cannot exec /bin/huginn");
            os_exit(127);
        }
        if (session < 0) {
            failure("init", "cannot fork Huginn");
            os_sleep(1000);
            continue;
        }
        int status = 0;
        long child;
        /* PID 1 also reaps adopted children. Their exit must not start a
           second foreground session while this Huginn instance is running. */
        do { child = os_wait(&status); } while (child >= 0 && child != session);
        print_fd(2, "init: Huginn stopped; restarting\n");
        /* A missing or damaged session must not create a busy respawn loop. */
        os_sleep(status == 0 && child == session ? 100 : 1000);
    }
}
