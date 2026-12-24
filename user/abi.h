#ifndef ORIGINOS_USER_ABI_H
#define ORIGINOS_USER_ABI_H

/* Shared by C and preprocessed assembly. Keep call numbers in sync with
   kernel/process.go. They are separate from the internal scheduler events. */
#define SYS_GETPID 2
#define SYS_EXIT 3
#define SYS_YIELD 4
#define SYS_SLEEP 5
#define SYS_EXEC 6
#define SYS_FORK 7
#define SYS_WAIT 8
#define SYS_PIPE 9
#define SYS_READ 10
#define SYS_WRITE 11
#define SYS_CLOSE 12
#define SYS_DUP 13
#define SYS_OPEN 14
#define SYS_MKDIR 15
#define SYS_UNLINK 16
#define SYS_FSTAT 17
#define SYS_READDIR 18
#define SYS_SEEK 19
#define SYS_DUP2 20
#define SYS_SHUTDOWN 21
#define SYS_INFO 22
#define SYS_RELAY 23
#define SYS_DISPLAY 24
#define SYS_TASK_FORK 25
#define TASK_LIST 1
#define TASK_SHELL 2
#define TASK_DISPLAY 3
#define TASK_READ 4
#define INFO_PLAN_WIDTH 4

#define RELAY_AVAILABLE 0
#define RELAY_READ 1
#define RELAY_WRITE 2
#define RELAY_ABORT 3

#define DISPLAY_QUERY 0
#define DISPLAY_CLAIM 1
#define DISPLAY_RELEASE 2
#define DISPLAY_FILL 3

#define O_RDONLY 0
#define O_WRONLY 1
#define O_RDWR 2
#define O_CREAT 512
#define O_TRUNC 1024

#ifndef __ASSEMBLER__
/* RV64 LP64 ABI. Errors normally return -1. A pipe read/write or wait
   that would close a dependency cycle returns OS_DEADLOCK without sleeping.
   No errno, signals, or hosted libc. */
#define OS_DEADLOCK (-2L)
long os_getpid(void);
__attribute__((noreturn)) void os_exit(long status);
long os_yield(void);
long os_sleep(unsigned long milliseconds);
/* exec replaces the image on success and returns only on failure.
   fork returns zero in the child and its PID in the parent. */
long os_exec(const char *path, const char *const argv[]);
long os_fork(void);
/* Verified Huginn only. Page limit 0 selects the kernel default. */
long os_task_fork(unsigned long kind, unsigned long pages);
long os_wait(int *status);
long os_pipe(int fds[2]);
/* The kernel accepts at most 64 bytes per read or write. Loop on short
   positive counts and stop at EOF (zero on a nonempty read) or error. */
long os_read(long fd, void *buffer, unsigned long length);
long os_write(long fd, const void *buffer, unsigned long length);
long os_close(long fd);
long os_dup(long fd);
long os_open(const char *path, unsigned long flags);
long os_mkdir(const char *path);
long os_unlink(const char *path);
struct os_stat { unsigned long size; unsigned int inode; unsigned short type, links; };
struct os_dirent { unsigned int inode; char name[28]; };
long os_fstat(long fd, struct os_stat *result);
/* readdir: 1 entry, 0 EOF, -1 error; seek: absolute bytes or directory slots. */
long os_readdir(long fd, struct os_dirent *result);
long os_seek(long fd, unsigned long offset);
long os_dup2(long source, long target);
__attribute__((noreturn)) void os_shutdown(void);
long os_info(long kind);
long os_relay(long operation, void *buffer, unsigned long length);
long os_display(long operation, unsigned long x, unsigned long y,
                unsigned long width, unsigned long height, unsigned long rgb);
#endif
#endif
