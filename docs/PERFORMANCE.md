# OriginOS 用户态工具性能基线

在 WSL 仓库目录领取 V001 并完成当前源码构建后，运行以下命令。

```bash
source scripts/env.sh
python3 scripts/kernel_accept.py --baseline
```

基线在 QEMU virt/RV64、128 MiB、单 hart 上运行，关闭 RAMFB 和代理。每轮从系统模板复制一张独立临时盘。报告记录 QEMU 版本、宿主信息、每轮负载以及内核和模板 SHA256，原始采样和统计位于 `build/kernel-baseline.json`，串口证据位于 `build/kernel-baseline-{0..4}.log`。

| 工作量 | 计时边界和校验 |
| --- | --- |
| 启动至 Huginn | 从宿主调用运行入口前到首次收到 `huginn> `，确认磁盘 init 直接启动 Huginn。每轮新建虚拟机，保留宿主缓存。 |
| 用户态工具分派 | 分别走 `$h list demo files` 和调试 shell 的 `ls /demo`，均启动同一磁盘 `/bin/ls`、读取同一目录、核验完整列表。各轮交替先测哪条路径。 |
| 进程创建与装载 | 调试 shell 执行 `args baseline`，核验子进程收到的参数。计时包括 fork、ELF 装载、输出、等待和提示符返回。 |
| 短控制请求 | 执行 `$s status`，确认状态内容和提示符返回。 |
| 顺序读取 | 通过 guest 写入固定的 16 KiB 文件，随后用 `cat /sequence` 读回并逐字比对。文件准备在计时外。吞吐包含用户态读取、串口传输和进程分派。 |

交互计时采用宿主单调时钟，从发送命令前到下一个提示符。每个交互工作量每轮先预热 1 次，再取 8 次，汇总 5 轮的中位数和最近秩 P95。启动只汇总 5 个样本，P95 等于其中的最大值。每轮检查调试 shell 和 Huginn 的页、进程、文件引用与管道回到各自基线。

这组结果用于后续同配置下的内核集成对照。每条路径包含原有的提示符与诊断输出成本。Linux 性能对照仍需固定同等启动目标、工作量、QEMU 和缓存口径，并另行采样。

## Fork 只读页共享对照

在相同 QEMU 10.2.1、相同用户态模板和相同工作量下，分别采集原复制逻辑和只读页共享逻辑。每版启动 5 次，每种暖态操作采样 40 次。原版记录位于 `build/kernel-fork-before/`，新版位于 `build/kernel-baseline.json`。汇总见 `build/kernel-fork-comparison.json`。

| 指标 | 原复制逻辑 | 只读页共享 |
| --- | ---: | ---: |
| 自测首次 fork 新分配的物理页 | 26 | 24 |
| 自测首次 fork 共享的只读页 | 0 | 2 |
| Huginn `$h list demo files` 中位数 | 6.45 ms | 6.32 ms |
| 调试 shell `args baseline` 中位数 | 4.72 ms | 4.68 ms |

该自测的 fork 少分配两个物理页，少复制 8 KiB。端到端时延的中位数变化较小，Huginn 列目录的 P95 由 7.05 ms 变为 7.83 ms，因此本轮结论限于页分配和复制量。可写栈和数据页继续使用独立物理页。内核仅在最后一个只读持有者释放后恢复物理页的可写映射，回归覆盖失败回滚、子进程 exec、父进程退出和孤儿回收。
