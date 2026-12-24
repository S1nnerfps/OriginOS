# OriginOS 当前实现状态

提交前请按[手动归档步骤](CONTEST.md#提交后如何核对归档)下载并核对比赛包。推送 GitLab 与希冀归档是两个步骤。正式参赛视频使用[新版文字旁白](VIDEO.md)与配乐，时长 2 分 20 秒。本地成片为 `build/prediction/OriginOS.mp4`，同目录有独立字幕 `OriginOS.srt`。此前的 3 分 50 秒版、字幕版与 60 秒短片均保留。百度网盘分享链接与提取码已写入 README、实验文档及视频文字稿。

更新于 2026-12-24。QEMU virt/RV64 单 hart 的 B0–B4 内核基线已完成。Huginn MVP 复用同一内核和用户 ABI，作为当前模板的默认交互入口。

P026–P030 已在本地完成。当前模板支持会话内学习、双工作进程、计划修复和单级回滚、RAMFB 双窗口。[竞赛复现](CONTEST.md)提供一次性演示盘和验收入口。PowerShell `.\origin.ps1 contest` 通过 12/12 组检查，含 14 帧桌面检查。另用 `bash scripts/contest.sh demo 0` 复查错误路径、恢复、计算器、管道及关机，持久盘哈希未变。未调用在线服务或核验浏览器自动打开。

| 阶段 | 结果 | 证据/范围 |
| --- | --- | --- |
| B0 启动 | 完成 | 裸机ELF、M→S、一键构建与QEMU正常启动/关机 |
| B1 内存 | 单核基线完成 | 真实DTB发现RAM/保留区，最大16MiB页池、引用计数与回收 |
| B2 特权/虚存 | 单核基线完成 | Sv39、W^X、用户隔离/保护页、时钟抢占、UART/PLIC中断 |
| B3 进程 | 完成 | 独立页表/内核栈、fork/exec/wait、sleep、阻塞管道、FD及故障隔离 |
| B4 持久用户系统 | 完成 | S-mode VirtIO/OriginFS、文件/目录FD、磁盘ELF、U-mode init/sh、管道命令与断电重启持久性 |

## 真实运行链路

`kernel/main.go` 初始化内存/页表、定时器、UART 和磁盘，完成基础及文件自测后调用 `bootUserspace`。当磁盘存在 `/sbin/init` 时，以 PID 1 启动磁盘 init 并注册孤儿收养。当前模板的 init 直接 fork/exec `/bin/huginn`，等待并在会话退出后延迟重启。Huginn 只在用户输入 `$s debug shell` 时启动 `/bin/sh`，等待其退出再恢复 TTY 读取。没有 init 的测试盘或无磁盘时进入诊断监视器。

Huginn 中的 `exit` 和 `$s exit` 走同一个关机确认。`$s restart session` 由 init 重启。手动在线启动可在浏览器中交付交互式数值窗口，并在本次启动内保留窗口引用。操作见 [手动体验](MANUAL_TEST.md)。

HUGINN031 已修复 Huginn 将左方向键判为非法转义的问题。命令与确认行支持左右移动、插入和退格。QEMU 显示探针验证了引号内编辑、按新名称打开窗口，用户系统验收另测行中粘贴及超长行后的恢复。详见 [行内编辑复现步骤](MANUAL_TEST.md#验证-huginn-行内编辑)。

`kernel/runprocess.go`运行常驻调度器。U-mode时钟抢占；S-mode串行且不抢占。进程从独立地址空间及带保护页的私有内核栈陷入，回收和exec提交在调度器栈完成。exec沿用同一个ELF校验器，失败保留旧映像、PID和FD。原内置`/elf/*`只为基础回归保留。

文件系统使用现代 VirtIO 同步 DMA、事务日志、块缓存与有界 Volume。fork/dup 共享打开对象 offset，独立 open 各自维护 offset。exec 保留 FD，exit 关闭 FD。unlink 移除名字后保留已打开 inode，最后关闭回收。可写挂载在日志恢复后清理崩溃孤儿。TTY 原始输入条件睡眠，IRQ 接收，坏 copyout 不消费字节，Huginn 和调试 shell 各自处理行输入。

## 当前验收证据

2026-12-23 从 `v0.1.0` 独立导出源码，执行完整回归及两组性能实验。内核和模板摘要前缀分别为 `9f9dbb516229` 和 `1815162ba95e`。本轮关闭外部模型调用，启用 Edge 观察浏览器走时。见[功能与性能实验](experiments/README.md)及[可复算数据](experiments/results.json)。下面列出的 `build/` 路径相对于各自的实验目录，历史报告可能被后续运行覆盖。

- HUGINN035 已通过 `ORIGIN_CLOCK_NODE=node.exe bash scripts/verify.sh`。QEMU 验证首次无窗口时的拒绝、11 条未支持请求保留原窗、中文创建及追问。Edge 分别中断回执和窗口读取，后者暂停走时，恢复后客户机重新确认。异常窗口描述、同版本改公式及旧版本回退均未覆盖表单中的 `42`。见 `build/huginn035-verify.log`、`build/huginn-clock.json`、`build/huginn-clock.serial.log` 和[窗口实验](WINDOWS.md)。本轮未调用外部模型。
- HUGINN034 将窗口发布和浏览器走时分开验证。客户机只提示 `published`。追问时，宿主核对当前版本最近 4 秒的连续走时回执，缺少证据时提示未确认。见 `build/huginn034-verify.log`。此前的真实 API 样本单列于[联机实验](DEEPSEEK_TEST.md)。
- HUGINN032 在在线与离线代理中复用本地时钟。浏览器提供本地时间并每秒驱动表盘。未接入的实时请求在发布前提示并保留原窗口，纯数值表单仍由用户点击触发。`build/huginn-clock.json` 记录离线 QEMU 验收，启用 `ORIGIN_CLOCK_NODE` 时另测浏览器的实际走时、跨分钟、替换后停止及未知来源提示。见[实验及设计](WINDOWS.md)。

- HUGINN030 用真正的 DeepSeek 执行四次请求，覆盖科学计算窗口、两条保留窗口及改名的追问、另一类数值转换窗口。QEMU 内关机可取消，显式会话重启有效，确认后退出码为 0，资源回到基线，`originfs.img` 哈希一致。报告为 `build/huginn-interactive-report.json`。

- `.\origin.ps1 verify` 顺序执行构建、12 个宿主 Go 包、三组 C 用户程序 ASan/UBSan 测试、9 个协调测试、基础 smoke、DTB 保留区探针、文件/TTY 两次启动及完整用户系统两次启动。
- `build/test-report.json`：19项检查通过，含连续三轮基础自测，QEMU退出0。
- `build/kernel-files-report.json`：两次启动，真实用户FD/fork共享offset、短读/EOF、目录/截断、unlink-open、TTY及重启持久通过。
- `build/kernel-accept.json` 记录两次实际 `run.sh` 启动。检查 Huginn 的真实文件更新、歧义、边界、截断、输入恢复、真实程序及退出状态和 init 重启。原有行编辑、argv、文件、8 轮 640 字节管道、坏 ELF、故障隔离和孤儿收养用例经显式调试入口执行。分别核对 Huginn 和调试 shell 的资源基线。第一轮强制断电，第二轮读回数据并正常关机。
- 最终审计核对上述用户系统报告中的kernel/template SHA256与`build-info.json`及实际文件一致。串口证据见`kernel-accept-{0,1}.log`、`kernel-files-{0,1}.log`、`smoke.log`。

宿主 C 测试覆盖 Huginn 解析、路径约束、文件短读和控制字节转义，以及调试 shell 和工具的原有用例。验收报告还记录镜像大小、采样页池用量、宿主负载和命令时延。

## 有意保留的边界

固定128MiB QEMU平台、单hart；页池最多4096页，不管理全部RAM或任意设备布局。每进程64物理页预算、16进程槽、8FD；4管道、32打开文件对象/128引用，单次用户IO最多64字节。ELF文件最多128KiB、用户映像最多32页，用户栈4KiB。

无SMP、COW、mmap、网络、账户权限、signals或完整POSIX。shell最多四参数/每项63字节，一条双进程管道，只有绝对文件路径，无cwd/引号/重定向/变量/后台作业。关机和诊断调用没有账户授权。文件仅支持直接/单间接块及清零截断，append不是并发原子操作，文件系统不是全盘fsck。大盘极端碎片下事务预算可能返回NoSpace并回滚。

Huginn 本地识别以英语词表为主，同步分派单个任务。无代理时云端生成返回 `ERGI`，`-OfflineProxy` 支持本地时钟和固定示例。在线代理可调用 DeepSeek。宿主代理也能识别部分中文时钟和实时能力请求。走时发生在宿主浏览器，尚未接入客户机时间源或通用事件订阅。MIT 后续实验已移出本期交付。
