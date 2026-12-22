# N007F：匿名管道与文件描述符

本阶段已通过真实 QEMU 的 fork → exec reader → pipe read/write → wait 组合。范围为单 hart、静态容量、内置 ELF 用户程序；没有磁盘文件描述符、UART 阻塞读、dup2、fcntl、信号或完整 POSIX errno。

## 独立管道模块

`internal/pipe.Table` 零值可用，最多 4 条管道、每条 256 字节环缓冲区、全表 128 个引用槽。应静态放置且始终串行访问，不复制或重置活跃 Table。Create 原子创建 Reader/Writer 两端；容量不足或 ID 耗尽不改表。ID 单调递增、永不回绕，关闭后复用槽位不会复活旧句柄。

每个 End 对应一个唯一引用。Retain 返回新的 End，复制 End 的值不会自动增加引用。Close 只使该引用失效，即使同一端还有其他引用，重复 Close 也会返回 Stale。Inspect 返回稳定的管道 Token、端点类型、读者/写者数量和缓存字节数。最后一端关闭后释放整个槽位并清空缓存。

Write 可返回已接受前缀；满缓冲区返回 WouldBlock，已无读者时返回 Broken。Peek 不消费数据，空且仍有写者返回 WouldBlock，空且没有写者返回 EOF `(0,OK)`。用户复制成功后才调用 Consume，防止坏输出指针丢失字节。Peek/copyout/Consume 必须在同一串行化范围；零长度在有效且方向正确的端点上返回 0。模块不分配堆，不阻塞、不操作进程表，调用方负责唤醒与等待。

## 内核 FD 和测试 ABI

每进程 8 个 FD 槽，初始 0 为预留控制台输入、1/2 为控制台输出；当前非零长度的控制台 read 返回 -1，UART 等待队列留给设备集成。匿名 pipe 通常获得 3/4。旧 syscall 1 仍是直接 UART write，以保持先前微测试；新增 FD 接口如下，参数均在 a0/a1/a2，调用号在 a7，结果在 a0。

| 调用号 | 操作 | 参数 | 结果 |
| --- | --- | --- | --- |
| 9 | pipe | a0=可写用户地址，容纳两个 little-endian int32 FD | 成功 0，否则 -1 |
| 10 | read | a0=FD，a1=用户缓冲区，a2=长度 | 字节数、EOF 0 或 -1 |
| 11 | write | a0=FD，a1=用户缓冲区，a2=长度 | 字节数或 -1 |
| 12 | close | a0=FD | 成功 0，否则 -1 |
| 13 | dup | a0=FD | 最低空闲新 FD 或 -1 |

每次 read/write 最多 64 字节，超出返回 -1；允许部分传输，不提供任意长度写的原子保证。方向错误、无效 FD、坏指针、断管均返回 -1，没有 SIGPIPE。零长度不访问用户缓冲区。pipe 先确认有两个空 FD，再分配唯一端点，只有用户 FD 数组复制成功才发布描述符；失败关闭候选端点。状态数组跨页复制失败可能有部分用户字节副作用，但没有 FD/管道引用泄漏。

`user/abi.h` 固定调用号和 LP64 C 兼容声明，`user/syscall.S` 提供 os_getpid/exit/yield/sleep/exec/fork/wait/pipe/read/write/close/dup 的可复用入口，使用 a7/ecall 并遵循 RV64 调用约定。流水线 writer/reader 实际链接并调用该库，验证 fork 从 wrapper 返回两次、阻塞后返回和 exec 不返回旧 wrapper。该最小用户库没有 libc、CRT、envp 或 auxv，详见 `user/README.md`。

fork 为每个继承的管道端点 Retain 新引用，FD 槽位和方向相同，任一步失败撤销已复制引用。exec 保留 FD 表，候选或旧地址空间释放不会关闭它；尚无 close-on-exec 标志。close 清除当前 FD，并释放其独立引用。exit 在变为 Zombie 前关闭全部 FD，让等待端立即观察 EOF/断管；不会等到父亲 wait 后才关闭。进程槽位复用前检查 FD 已空，所有构建失败路径同样清理描述符。

## 阻塞与唤醒

用户请求先保存完整帧，返回调度器栈。调度器屏蔽 SIE，在同一临界区检查方向/状态、执行有界复制、更新环缓冲区或进入 Sleep。写请求完整 CopyIn 后才修改管道；读请求 Peek 后 CopyOut，成功才 Consume。失败读保留所有管道字节，用户缓冲区仍遵循 CopyOut 的部分写语义。

每个待完成请求保存 FD/地址/长度/读写方向和稳定 pipe Token。读写改变缓冲区或关闭端点时，按 Token 唤醒相关 IO 等待者；实际使用进程 PID 私有 channel 并检查 IO 原因，绝不误唤醒 wait 子进程或定时 sleep。唤醒后重查条件，可能再次入睡；不保存挂起的 Go 调用链。多个端点关闭和 spurious wake 均通过条件重查处理。当前单进程无共享线程，睡眠期间不执行该进程用户代码，重试写可安全重新 CopyIn；SMP/共享用户地址空间扩展时需重新制定同步合同。

## 已完成验证

宿主 `go test -count=1 -cover ./internal/pipe ./internal/proc` 通过，两个包覆盖率均 100%，包括独立引用/重复 close、容量/ID 上限、FIFO/部分写/环绕、Peek 不消费、EOF/断管、错误不变和零分配。

真实 `user/exec_pipe.S` 先验证坏 pipe 输出指针回滚、FD 容量不足和槽位复用，再 fork。子进程关闭写端，exec(`reader`) 后继续使用继承的读 FD；父关闭读端并发送 640 字节。子逐字节核对内容，EOF 时检查总长度，坏读缓冲区重试不丢字节。定时延迟配合 256 字节容量强制满管道写阻塞和空管道读阻塞；内核要求两种阻塞实际发生。父 close 写端产生 EOF，再 wait 子进程退出。随后父测试 dup、关闭原端、无读者写失败和重复 close；子刻意保留读端到 exit，验证自动关闭最后引用。

完整构建、10 个宿主包及 19 项 QEMU smoke 通过，pipes 在启动及连续三轮 selftests 中执行，QEMU exit 0。外部检查 `PIPE reader` 必须先于 `PIPE parent` 输出；内核检查所有物理页、进程槽、FD 和管道引用回到基线。

命令：`python3 scripts/build.py && bash scripts/test.sh && source scripts/env.sh && python3 scripts/smoke.py`。

产物：`build/user-pipe.elf`、`build/user-reader.elf`、`build/kernel.elf`、`build/build-info.json`、`build/smoke.log`、`build/test-report.json`。这些 ELF 和之前三个 ELF 一样受 payload 哈希及完整字节检查保护。
