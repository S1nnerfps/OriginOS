# N005：启动 DTB、物理页池和内核权限

`arch/riscv64/boot.S` 负责启动 hart 0、建立栈和 gp，并在 TinyGo runtime 使用参数寄存器之前把 QEMU a1 保存到 `origin_boot_dtb`。它位于初始化数据段，避免被 BSS 清零。目标配置显式列出 RV64 ABI、平台源文件和启动入口，不再继承带有上游启动代码的完整 target。

## 内存发现

本阶段启动硬件合同仍是单 hart、128 MiB `virt`，首次读取 DTB 头之前把地址限制在 `0x80000000..0x88000000`；DTB 最大 1 MiB，长度及指针必须落在窗口内。之后使用 `internal/dtb` 全量校验 FDT，发现最多 16 个 RAM 范围和 64 个保留范围。超出容量或未知布局时失败停止，不回退到硬编码页池。

启动代码排序并合并 RAM，确认整个内核和 DTB 都属于发现的 RAM，再从 RAM 中扣除所有 FDT reservation、静态 reserved-memory、完整内核 ELF/栈/runtime 数据及 DTB 本身。自由片段最多 128 个；候选范围向内按 4 KiB 对齐，选择最大的连续片段。

`mm.Allocator` 仍最多管理 4096 页，因此选中的 arena 最多 16 MiB，不声称全部发现的 RAM 都已交给分配器。分配器范围已经不再固定为 `0x81000000..0x82000000`。设备位于 RAM 窗口之外，不会进入候选页池。已分配的页表和用户测试页继续由页分配器记录占用。

为了保持 `gc=none`，启动自由片段数组放在静态存储；DTB 私有解析栈拆成两个局部 16 层片段，并使用值复制写回，避免 TinyGo 0.40.1 把大于 1024 字节或经动态指针聚合的局部数组移到堆。公开 API、32 层上限和可重入语义保留，宿主测试补充 16/17/32 层边界。

## 映射权限

所有叶子为 4 KiB。已发现 RAM 采用恒等映射，其中内核 text 为 RX、rodata 为 R、栈/data/BSS 与其余可写 RAM 为 RW/NX；DTB 页面只读。用户代码的内核物理别名也在复制完成后改成 R，避免留下可写代码别名。用户 RX 代码、RW 栈和未映射保护页继续保持。

设备只映射当前需要的页：关机设备、UART、PLIC priority/enable/claim 页为 RW/NX，S-mode 读取的 mtime 页为 R/NX。不再用 1 GiB 可写设备窗口或整个内核 RWX 大页。

未来进程释放用户代码页并改变用途时，必须同时更新该页内核别名权限并刷新 TLB，才能重新作为可写页清零。当前微测试代码页常驻且不释放。内核 RAM 仍整体可寻址，没有实现每个进程的独立内核页表或内核栈保护页。

## 硬件验收

`origin.ps1 verify` 的 `dtb_memory`、`kernel_permissions` 检查真实启动结果。内核自测在 S-mode 尝试写 text/rodata、从普通数据页取指，要求得到对应页故障；仅在明确的探针期间把控制流恢复到探针返回点，其他内核异常仍失败退出。原有 U-mode 隔离、定时器及 UART 验收继续运行。

额外执行：

```bash
source scripts/env.sh
python3 scripts/memory_probe.py
```

该脚本从当前 QEMU 导出 DTB，添加 `[0x80200000,0x80300000)` 的 1 MiB 保留条目，使用修改后的 DTB 重新启动内核，检查实际 arena 位于保留区之后，完成正常关机。记录为 `build/memory-probe.json` 和 `build/memory-probe.log`。这是实际启动和分配器范围测试，不能替代后续对所有可能内存布局的验证。

当前仍不支持超出启动窗口的 RAM、动态大小 reserved-memory、多 hart、热插拔和不连续页池管理；设备地址与时钟频率仍由固定平台配置提供。
