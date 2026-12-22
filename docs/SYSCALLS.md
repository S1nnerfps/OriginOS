# OriginOS RV64 用户调用

LP64：a7为调用号，a0–a2为参数，a0返回结果；错误为-1，无errno。声明与包装在`user/abi.h`、`user/syscall.S`。内核使用Go，当前自测用户ELF为汇编或无libc的C。

| 号 | 调用 | 结果/参数 |
| --- | --- | --- |
| 2–5 | getpid / exit(status) / yield / sleep(ms) | sleep最多1000ms |
| 6 | exec(path,argv) | 磁盘绝对路径；`/elf/*`保留为内置回归；最多4个参数，每个含NUL不超过64字节 |
| 7–8 | fork / wait(int *status) | wait任意子进程；原始int32退出码，NULL忽略状态 |
| 9 | pipe(int fds[2]) | 读端、写端；4条管道上限 |
| 10–11 | read(fd,buf,len) / write(fd,buf,len) | 单调用最多64字节，返回传输长度，EOF为0 |
| 12–13 | close(fd) / dup(fd) | dup选择最小空FD |
| 14 | open(path,flags) | 0只读/1只写/2读写；512创建；1024清空（须写权限） |
| 15–16 | mkdir(path) / unlink(path) | unlink普通文件或空目录；打开inode延迟回收 |
| 17 | fstat(fd,stat*) | 16字节：size u64、inode u32、type u16、links u16 |
| 18 | readdir(fd,dirent*) | 1条记录/0结束/-1错误；32字节：inode u32、NUL结尾name[28] |
| 19 | seek(fd,offset) | 绝对字节偏移；目录为槽号；不允许越过末尾，不支持稀疏洞 |
| 20 | dup2(source,target) | 原子替换目标FD，返回目标号 |
| 21 | shutdown() | 刷盘事务已同步完成，关闭QEMU |
| 22 | info(kind) | 0物理页计数、1IRQ、2进程/文件/管道资源计数 |

0/1/2为原始TTY输入/输出/错误，输入睡眠等待串口IRQ，行编辑交给用户态。每进程8个FD；普通文件与目录共用32个打开对象/128个唯一引用，fork/dup共享offset，独立open不共享。exec保留FD，exit全部关闭。路径目前只接受绝对路径，无cwd/账户/权限/signals。

旧调用1（双参数串口write）仅为已有隔离/ELF回归保留，不作为新程序公共接口。核心S-mode不抢占，文件操作串行，底层块IO同步轮询；U-mode仍按时钟抢占。

磁盘ELF上限128KiB，最多32个用户映像页；仅静态RV64 ET_EXEC，拒绝W+X与越界段，用户栈为4KiB。失败保留原映像，成功切换后回收旧页。正常磁盘启动以PID1执行`/sbin/init`，注册为孤儿收养者；init负责运行、等待及重启`/bin/sh`。无init的测试盘或无磁盘时进入诊断监视器。

单用户环境尚无关机或诊断调用的身份授权。文件/TTY硬件验收为`scripts/file_probe.py`；完整用户系统验收为`scripts/kernel_accept.py`。
