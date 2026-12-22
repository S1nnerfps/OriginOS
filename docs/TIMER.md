# N001：陷入恢复与定时中断

当前硬件合同：单 hart RV64、QEMU `virt`、`-bios none`、CLINT 默认布局。`mtime` 为 10 MHz，`mtimecmp[0]` 位于 `0x02004000`，`mtime` 位于 `0x0200bff8`。每次 M-mode 处理硬件时钟中断后把比较值设置为当前计数加 100000，目标周期 10 ms。本阶段仍使用固定设备参数；DTB 发现和接入由 N002/N005 完成。

## 中断路径

1. `origin_supervisor` 在 M-mode 设置独立 `mtvec/mscratch`，启用 MTIE，把 SSIP 委派给 S-mode。
2. CLINT 触发 MTI。`origin_machine_timer` 在专用 scratch 区保存自己会修改的 a0–a3，不访问被中断代码的栈，不依赖其虚拟地址。重设 `mtimecmp` 后设置 `mip.SSIP`，恢复寄存器并 `mret`。非 MTI 的 M-mode 陷入直接以失败码停止。
3. `initTimer` 启用 `sie.SSIE` 与 `sstatus.SIE`。软件通知进入通用 S-mode 陷入入口，`scause` 为 interrupt bit + 1。
4. Go `timerInterrupt` 清除 SSIP，然后以 volatile 方式更新总次数及 S/U 来源次数，不进行分配、阻塞、调度或串口输出。

这是硬件定时器经 M-mode 转发的通知，**不是 Sstc 的 STIP 中断，也不是 SBI 调用**。多个 MTI 可能在 S 中断被屏蔽时合并成一个 SSIP，因此计数表示实际收到的通知次数，不保证等于流逝的 10 ms 周期数。下一阶段若使用 SSIP 做其他软件通知，需要把通知原因分开；此计数当前不能直接当作进程墙钟。

规则依据：[RISC-V Machine-Level ISA](https://docs.riscv.org/reference/isa/priv/machine.html) 中的 MTIE、SSIP 和中断委派规则；平台参考 [QEMU virt 文档](https://www.qemu.org/docs/master/system/riscv/virt.html)。

## S/U 恢复约定

- `sscratch=0` 表示正在使用内核栈；进入 U-mode 前，它指向此次测试保存的内核调用现场。
- 陷入后先保存临时寄存器，再根据 SPP 保存原始 sp。用户 sp 仅作为数值存入 trap frame，Go handler 不在用户栈上运行。
- Go handler 执行期间 `sscratch=0`，避免内核自身异常错误切换到用户栈。正常 handler 不开启 S 中断嵌套；异常路径仍是不可恢复失败。
- 从 S-mode 陷入返回时直接恢复原内核 sp；从 U-mode 陷入返回时重建 `sscratch`，交换到用户 sp，再执行 `sret`。不再把两类返回都当成用户返回。
- 用户微测试退出时恢复进入测试前的完整 sstatus，尤其是调用者 SIE。测试同时检查调用者原本开启、关闭中断的两种情况。
- U-mode 用 `rdtime` 做限时测试，因此开启 `mcounteren` 与 `scounteren.TIME`；不允许 U-mode 直接访问 CLINT MMIO。

trap frame 仍为 36 个 uint64（288 字节），x0–x31 对应槽位 0–31，之后依次为 sepc、sstatus、scause、stval。汇编与 Go handler 使用相同布局。当前只是单 hart 测试调用现场，尚不等同于进程切换框架。

## 验收

运行 `./origin.ps1 verify`，`build/test-report.json` 中包含 `timer_interrupts` 与 `kernel_selftests`。真实 QEMU 自测要求：

- S-mode 至少连续接收 3 次通知。
- 屏蔽 SIE 的 25 ms 内 Go handler 计数不增加；恢复后待处理通知得到服务。
- U-mode 保持寄存器哨兵执行 50 ms，至少收到 2 次用户来源中断，回到内核时哨兵正确。
- 从用户测试返回后保留原调用者 SIE；重复系统调用、页权限和页池测试依然成功。
- 自动串口验收连续执行 3 次 `test`，每轮都必须输出实际 timer 验收通过标识，最后关机退出码为 0。

S-mode 等待设有一秒硬件计数期限，完整进程另有冒烟超时。宿主极端停顿可能让短用户测试窗口收到不足次数，此时测试会失败，不跳过或伪报中断通过。

PLIC、UART 接收中断、进程抢占和多 hart 仍属后续任务。
