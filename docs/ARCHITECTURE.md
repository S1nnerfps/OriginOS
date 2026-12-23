# OriginOS 内核架构约定

本文以 [v0.1.0 实验记录](experiments/README.md)为准。运行入口与资源上限见 [STATUS.md](STATUS.md)，设计动机及对照实验见 [OriginOS 实验文档](../OriginOS实验文档.md)。

## 系统总体架构

![OriginOS 系统总体架构](architecture.svg)

图中上方从左到右表示程序的启动关系。PID 1 启动 Huginn，用户可按需进入调试 Shell。绿色双向箭头表示代理通信，虚线表示按需调用外部模型。宿主代理与浏览器均为可选组件，客户机可独立启动。

启动和设备初始化见 [kernel/main.go](../kernel/main.go)，会话启动见 [programs/init.c](../programs/init.c)，代理通道两端见 [kernel/relay.go](../kernel/relay.go) 和 [cmd/huginn-online](../cmd/huginn-online/)。

## 平台与启动

当前交付目标为RISC-V RV64、QEMU `virt`、128 MiB RAM、单hart；多hart按后续需求扩展。选择它是为了与 MIT xv6 的教学硬件模型衔接。[MIT 官方启动示例](https://pdos.csail.mit.edu/6.S081/2026/labs/util.html)使用 `qemu-system-riscv64 -machine virt`。此阶段不同时维护 x86、ARM、真机启动和图形桌面。

[运行脚本](../scripts/run.sh)指定 `-bios none`。复位后直接进入项目的[启动汇编](../arch/riscv64/boot.S)，由 [kernel/main.go](../kernel/main.go) 调用 `supervisor()` 进入 S-mode。默认磁盘启动顺序如下。

```text
M-mode → S-mode → DTB 内存发现 → Sv39 → 定时器、UART
       → 挂载 OriginFS → 初始化可选代理及显示 → 内核自测
       → /sbin/init（U-mode，PID 1）→ fork → exec /bin/huginn
```

若没有可启动的 init，系统退到 `origin>` 内核监视器。正常启动后显示 `huginn>`。此时输入 `$s debug shell`，由 Huginn 创建调试 Shell，退出 Shell 后回到原来的 Huginn。

## Go 与裸机运行时

采用 Go 语法和类型系统，以 TinyGo 作为初期裸机编译路线。标准 Go 的 Linux/RISC-V 二进制依赖 Linux ABI，不能直接作为裸机内核执行。普通 Go 工具链保留给依赖分析和宿主机测试。[TinyGo 官方安装文档](https://tinygo.org/getting-started/install/windows/)说明其依赖已有 Go 工具链；具体版本由项目安装脚本固定。

核心逻辑用 Go 实现。启动、CSR 访问、陷入现场保存、上下文切换、特权返回和必要的内存屏障允许少量汇编。硬件寄存器通过受限的架构层访问；MMIO 使用编译器提供的 volatile 语义，不能把普通指针读写当作设备访问屏障。

早期采用固定容量数据结构和显式页分配，不依赖动态扩栈、goroutine、channel 或自动垃圾回收。编译目标必须明确禁用或约束 TinyGo 自带调度器；进程调度由 OriginOS 管理。内核不能悄悄用 `go` 语句代替进程，`fork` 也不能通过复制 TinyGo 的运行时状态实现。

每次引入动态分配前，先确认编译器逃逸、隐式分配和运行时调用：接口装箱、闭包、map、切片扩容、格式化输出、defer/panic 都需要核实其裸机成本与支持。物理页管理器和运行时堆必须占用互不重叠的区域，栈和链接器保留区不得进入空闲页表。分配失败应作为可返回的错误处理；不可恢复异常打印原因后停止。

## 模块边界

| 入口 | 负责的工作 | 复查要点 |
| --- | --- | --- |
| [内存发现](../kernel/memory.go)、[页表](../internal/vm/) | 从 DTB 中取得物理内存，扣除保留区，建立 Sv39 映射 | [DTB 实验](../scripts/memory_probe.py)额外保留一段内存，检查页池位置 |
| [进程表](../internal/proc/table.go)、[调度循环](../kernel/runprocess.go) | 从可运行进程中轮转选择，处理抢占及阻塞后的重试 | 睡眠进程被唤醒后还要复查等待条件 |
| [系统调用](SYSCALLS.md)、[文件描述符](../kernel/pipes.go) | 根据描述符分派终端、管道与普通文件读写 | 用户地址跨页时也必须检查权限 |
| [存储](../kernel/storage.go)、[文件](../kernel/files.go) | VirtIO 块设备、缓存、日志及 OriginFS | 共享文件偏移只按成功传输的长度推进 |
| [进程派生](../kernel/family.go)、[装载](../kernel/exec.go)、[代理](../kernel/relay.go) | 核对启动关系和实际装载的 ELF，授予专用通道访问权 | 从 Shell 再运行同一个 Huginn 也拿不到这项权限 |
| [图形设备](../kernel/display.go) | RAMFB 查询、占用、释放及矩形填充 | [图形实验](../scripts/huginn_display_probe.py)检查像素和占用归还 |

## 从一次 read 到下一次调度

以 `read(fd, buf, len)` 为例。用户程序在 `a7` 中放入调用号 10，执行 `ecall`。[陷入处理](../kernel/process.go)把描述符、用户地址、长度和方向记入该进程的待处理请求，交给调度循环处理。内核内部用事件 9 表示这次 I/O。用户调用号 9 则表示创建管道。

[`servicePipeIO`](../kernel/pipes.go)先检查描述符、方向和长度，再按设备类型处理。普通文件可以按当前偏移读取。若读的是一条空管道，还有写端存在，读者就需要睡眠。写者写入或关闭以后，调度器再次选中读者，先重试未完成的读请求。若此时条件仍不满足，读者可以再次睡眠。只有请求完成，用户程序才会从 `ecall` 返回。参见[调度和管道图解](figures/scheduling.svg)。

## 虚存与进程隔离

内核运行在 S-mode，用户进程运行在 U-mode，使用 Sv39 页表和 4096 字节基础页。页表必须区分代码 RX、可变数据 RW、用户页 U 与内核页；栈保留保护页，设备映射不可执行。大页只用于满足对齐与权限条件的区域。

每个进程拥有独立用户地址空间、陷入现场、内核栈、文件描述符表及调度状态。用户代码陷入后切到可信内核栈，再进入 Go 处理函数；返回前恢复全部需要保留的寄存器。内核入口需符合实际 TinyGo 调用约定，不能把 xv6 的 C 汇编入口直接接到 Go 函数上。

内核通过 [用户内存复制接口](USER_MEMORY.md)检查地址、长度、跨页情况及访问权限。`fork` 时父子进程共享只读页，内核维护引用计数。可写数据和栈在派生时复制。当前未实现写时复制。

## 并发、中断与持久化

当前单 hart 上执行用户程序时允许时钟抢占。进入内核后串行处理，在调度器栈上屏蔽中断完成条件检查和睡眠登记。没有就绪进程时，调度器执行 `wfi` 等待中断。

OriginFS 将修改后的块写入重做日志，提交后写回目标块，最后清除提交记录。具体的持久化顺序、设备假设和故障实验见[事务日志](JOURNAL.md)。文件内容持久化与应用是否收到了成功回复是两个问题，重试追加操作仍可能写出重复内容。

## 验证边界

宿主测试覆盖模块逻辑和二进制格式，QEMU 实验覆盖特权切换、页表、抢占、磁盘与设备交互。网络访问及模型调用发生在宿主。当前客户机没有原生网络、SMP 或通用实时数据订阅。预测态的入口在 U-mode，任务依赖推断及自动规避死锁仍是后续实验。已测范围见[功能与性能记录](experiments/README.md)。
