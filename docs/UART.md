# N003：PLIC 与 UART 接收中断

当前只支持 QEMU `virt` 的 hart 0：PLIC 基址 `0x0c000000`、S-mode context 1、UART IRQ 10、NS16550 基址 `0x10000000`。这些参数仍固定，后续由启动 DTB 接入任务替换。

## 路径与接口

M-mode 把 SEIP 委派到 S-mode；`initPLIC` 设置 UART 源优先级为 1、context 1 的 UART enable 位和阈值 0，然后启用 `sie.SEIE`。`initUART` 清除 DLAB、配置 8N1 和 FIFO，仅启用接收中断。

外部中断进入 `handleTrap` 的 interrupt + 9 分支。`externalInterrupt` 读取 claim，ID 10 调用 `uartReceiveInterrupt`，最后把同一个非零 ID 写回 complete。ID 0 表示暂时没有 pending，不进行 complete；意外非零 ID 先 complete 再失败退出。硬件交互使用 volatile 和显式 I/O fence。

接收 ISR 持续排空 UART RX，写入固定 256 字节环形缓冲区。IRQ 独占 head，前台独占 tail，索引为 uint32，按差值判断占用长度。满时丢弃新到字节并计数，保留尚未读取的数据；仍继续读取硬件，避免接收中断保持悬挂。

`uartGet() (byte, bool)` 由内核前台消费缓冲区，不直接读取 RX MMIO。命令行已切换为此接口；TX 仍轮询。当前主循环仍检查缓冲区，尚没有进程等待队列、输入阻塞系统调用或 SMP 生产者。TinyGo runtime 的 getchar 尚未接入此缓冲区，内核命令行不调用它；未来若使用标准输入，应先统一消费者，不能与 RX ISR 同时读取硬件。

`irq` 命令显示接收数、软件环形缓冲区丢弃数和 PLIC claim/complete 次数。启动自测会故意造成一次软件缓冲区溢出，因此初始 dropped=1 是测试痕迹；它不是硬件 overrun 统计。此阶段尚未启用接收线状态中断或统计所有 UART 错误。

## 实测

`testUART` 仅在启动期执行，使用 NS16550 MCR loopback，经真实 UART→PLIC→S trap 收到测试字节，避免把测试内容发送到用户终端。先使缓冲区装满，再验证额外字节被丢弃；依次读回所有字节后重新接收一个字节，检查索引环绕和后续恢复。测试还验证空 claim 不产生无效 complete，且 claim/complete 数量平衡。每字节等待有硬件计数超时。

`scripts/smoke.py` 额外执行：

- 验证启动期 UART 硬件测试标识。
- 一次发送 16 条 help，逐条检查响应。
- 发送超长输入，再检查后续命令恢复。
- 读取 irq 统计，连续三轮运行系统与定时器测试，最后关机。

证据保存在 `build/smoke.log` 和 `build/test-report.json`。软件缓冲区满的确定性检查来自硬件回环测试，不声称任意速率或无限串口输入都不会丢失。

寄存器协议参考 [RISC-V PLIC 规范](https://github.com/riscv/riscv-plic-spec/blob/master/riscv-plic.adoc)，设备模型参考 [QEMU virt 文档](https://www.qemu.org/docs/master/system/riscv/virt.html)。
