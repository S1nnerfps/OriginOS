# 最小 RV64 用户调用库

`abi.h` 固定 N007 基线的调用号和 LP64 C 兼容声明，`syscall.S` 提供相同的汇编入口 `os_*`。参数使用 a0/a1/a2，a7 为调用号，a0 为结果；失败为 -1，不设置 errno。`os_exit` 不返回。入口 `_start` 由各用户程序提供，a0=argc、a1=argv、SP 16 字节对齐；此库不含 libc、CRT、envp、auxv 或动态链接器。

`scripts/build.py` 用固定 TinyGo 内置 clang/ld.lld 编译调用库，并链接各个静态 ELF。`exec_pipe.S` 和 `exec_reader.S` 使用此库实际验证阻塞调用、fork 双返回、exec 不返回及 FD 继承。早期测试程序保留直接 ecall，兼容 syscall 1 的 UART 微测试；公开 FD write 使用 SYS_WRITE=11。

当前界限：8 个 FD/进程、4 条匿名管道、每次 read/write ≤64 字节；wait 仅 wait-any，status 为原始 int32；sleep 单次 0..1000 ms。exec 仅内置路径，磁盘文件接口、常驻 init/sh 和设备阻塞输入留给 B4。详细语义和硬件证据见 `docs/PIPE.md`、`docs/PROCESS.md`、`docs/ELF.md`。
