# OriginOS

**面向人工智能与大数据计算的预测态操作系统原型**

2026 年操作系统设计赛 · 华东区域赛 · 操作系统原理赛道 · 内核实现方向

**[观看正式参赛视频 · OriginOS.mp4](https://pan.baidu.com/s/10xsYgknxfT4ZCZav_wr72g?pwd=1111)**　百度网盘 · 提取码 `1111`

[设计与实验文档](OriginOS实验文档.md) · [内核源码导读](docs/ENGINEERING.md) · [三分钟离线复现](docs/CONTEST.md) · [验收报告](docs/contest/verification.json) · [构建与运行](#构建运行和验收)

## 01　我们想让操作系统接管什么

假如我只想算一次函数的导数，计算机上却没有相应的程序，我是不是得先装一个计算器？

再往前想一步。假如我先后要用一百种这样的小工具，其中有多少东西值得写一百遍，又有多少东西值得一直留在内存里？

OriginOS 想试着把选择程序、组织计算、安排资源这几件事交给系统。以数据处理为例，读入、筛选和汇总有先后之分，中间结果也要占内存。模型可以提出一套做法，能否在这台机器上同时运行，还得看此刻有多少页和管道可用。当前用小文件把这类问题缩到可以逐步检查的规模。

我们在 QEMU virt 上实现了一个能独立启动的 RV64 内核，并让它从磁盘启动默认交互程序 Huginn。用户提交一项需求后，Huginn 可以直接完成一部分工作，也可以组织几个进程一起做。内核根据当前资源决定能否派发，执行结果又会影响下一次判断。

**读同一份文件时，Huginn 比 Shell 少启动了一个程序。至于给预测态划出多大一块工作区才合算，仍是要测的问题。**

## 02　为什么叫预测态

通常在讨论调度算法时，待调度的进程已经存在了。我们把问题往前推了一步。用户刚提出需求，程序还没启动，甚至还没有写出来，系统能先判断些什么？

| 在什么时刻作判断 | 要回答的问题 | 目前的做法 |
| --- | --- | --- |
| 收到输入时 | 把 `design` 敲成 `desgin`，还能找到设计说明吗？ | [本地语义识别](docs/LOCAL_SEMANTICS.md)给出候选，允许拒识和确认 |
| 创建进程前 | 哪些工作可以一起做？哪些可以在当前进程里做？ | [Huginn 的计划执行](programs/huginn_plan.h)记录步骤、依赖和完成状态 |
| 派发时 | 这类任务上次用了多少页？现在有余量吗？ | [内核准入判断](internal/proc/task.go)结合历史峰值、页上限和空闲资源决定是否放行 |

我们把这段先于具体应用执行、又根据执行结果修正下一次判断的过程称为**预测态**。这里的“态”描述操作系统怎样组织一次计算。当前 Huginn 运行在 U-mode，会被时钟中断打断。内核运行在 S-mode，RISC-V 的硬件特权级没有改变。

## 03　为什么愿意给预测态让出资源

在一台内存有限的机器上，通常会设法减少内核开销，给用户程序多留一些空间。我们想试试反过来做。允许一个共享的预测态工作区占用原本可以分给应用和内核的内存、处理器时间，看看它接手的工作能否抵得上这笔开销。

**用户态让出什么？** 计算器、绘图工具和单位转换器都有输入、解释、绘制和交付结果的工作。设想把这些共用部分留在系统里，每次只补充本次计算特有的表达式、数据或程序。最简单的情形下，连一次新的 `exec` 都可以省去。已有的共享库也能复用代码，因而做对照时还得加上一组使用共享解释器的工具。

**系统态让出什么？** 内核知道哪个进程在等管道，却未必知道用户最终要哪一份结果。Huginn 知道后一步是否还值得执行，可以先作取舍，把计划和资源请求送入内核。这样一来，跟具体任务有关的策略可以在用户态调整。内核仍负责页表保护、实际分配、抢占和阻塞检查。新增的统计、授权和依赖检查本身也有成本。

若只考察内存，把同一时刻的内核、应用及预测态独占开销分别记为 `K`、`U`、`P`，共享页只计一次。引入预测态以后，只有满足下式，系统整体才省内存。

```text
预测态开销 P < (原内核 K − 新内核 K′) + (原应用 U − 新应用 U′)
```

当前 Huginn 的页本来就记在用户进程名下，做这笔账时需把归入 `P` 的部分从 `U′` 中扣掉。先后使用一百种工具，也未必有一百个进程同时驻留。**现阶段没有给预测态单独划定物理内存分区，也没有测得内核和应用合计能省多少页。**

## 04　一次请求怎样穿过系统

[![OriginOS 系统总体架构](docs/architecture.svg)](docs/architecture.svg)

从 `/sbin/init` 到 `/bin/huginn`，沿着[预测态执行流程](docs/figures/prediction.svg)可以追到三处边界。

1. **客户机用户态**负责理解输入、预览、确认、调用程序和保留步骤结果。
2. **客户机内核**掌握页、进程槽、文件对象和管道的实时状态。即使预览时资源足够，创建进程时仍要重新检查。
3. **宿主机**提供可选的在线推理、程序库和浏览器显示服务。下面的任务预算、管道和进程实验可以断网完成。

## 05　先让内核独立跑起来

在 QEMU virt 上，启动代码从 M-mode 切换到 S-mode。内核初始化设备，挂载 OriginFS，装入磁盘上的 `/sbin/init`。PID 1 在用户态启动 Huginn。输入 `$s debug shell` 可以直接检查进程和内存，也可以绕过自然语言入口运行程序。

| 课程问题 | 实现与复查入口 |
| --- | --- |
| 谁让运行中的进程交出 CPU？ | [时钟中断](docs/TIMER.md)与[调度循环](kernel/runprocess.go)实现单 hart 用户态抢占，S-mode 串行执行 |
| 子进程访问坏地址会怎样？ | [物理页管理](kernel/memory.go)、[Sv39 页表](internal/vm)与独立地址空间。执行 `fault` 后，Shell 仍可运行下一条命令 |
| 谁负责创建、替换和回收进程？ | [进程关系](kernel/family.go)、[ELF 装载](kernel/exec.go)及 [PID 1 启动](kernel/userboot.go)，覆盖 fork、exec、wait 和孤儿收养 |
| 文件被删掉，打开的描述符怎么办？ | [文件系统](docs/FILESYSTEM.md)保留仍被引用的 inode，最后关闭时回收。磁盘写入通过事务日志支持中断恢复 |
| 设备数据如何进入用户程序？ | [UART 与 PLIC](docs/UART.md)、[TTY](kernel/console.go)、[VirtIO 块设备](docs/VIRTIO.md)和 [RAMFB 显示](kernel/display.go) |

内核主体选用 Go，便于把进程表、依赖判断和文件系统逻辑拆成可在宿主单测的包。裸机编译使用 TinyGo，关闭 GC 和自带调度器。堆分配和栈空间因此需要格外留意。启动和陷入使用汇编，用户程序使用无 libc 的 C 和汇编。[内核架构说明](docs/ARCHITECTURE.md)列出了各模块之间的关系。

## 06　为什么只有 Shell 还不够

如果只想让用户少敲几条命令，用 Shell 脚本也能办到。下面三件事需要内核掌握的信息和执行权。可以从[系统调用表](user/abi.h)中的 `SYS_TASK_FORK`（25）开始读。

### 谁可以派发任务

[任务派发](kernel/task.go)检查启动链和映像授权。由 PID 1 启动的 Huginn 可以申请任务派发。在调试 Shell 中再启动同一个 `/bin/huginn`，[测试](scripts/task_probe.py)会检查它拿不到同样的派发权限。

[调度器](kernel/runprocess.go)可以给新建的交互进程一次优先运行机会。优先选择不推进普通轮转游标，两次优先选择之间至少有一次普通选择。模型不能指定任意进程一直优先运行。

### 一次列目录，第二次为什么估得更小

在新启动的 `huginn>` 里执行下面七行。页预算只对下一次派发生效。每次查看 `$s tasks` 时，注意 `limit`、`estimate` 和 `peak_pages`。

```text
$s budget 1
$h list demo files
$s tasks
$h list demo files
$s tasks
$h list demo files
$s tasks
```

下表摘自[任务探针](scripts/task_probe.py)的一次 QEMU 运行，探针将一页预算的拒绝用例重复了三次。

| 列目录请求 | 页上限 | 启动前估算 | 同类映像峰值 | 结果 |
| --- | ---: | ---: | ---: | --- |
| 只给一页 | 1 | 1 | 0 | 拒绝派发，未启动子进程 |
| 恢复默认预算，首次成功 | 64 | 64 | 40 | 正常退出 |
| 再次执行 | 64 | 44 | 40 | 正常退出 |

第二次的 44 来自上次的 40 页加 4 页余量。估算最多取本次上限。考虑到 `exec` 时新旧映像可能共存，内核要求至少有 `2 × 估算值 + 8` 个空闲页和两个空闲进程槽。真正执行 `fork` 和 `exec` 时仍分别检查上限。

**变化的是放行任务所依据的估算值。** 两次观察到的峰值相同，不能把 64 与 44 的差额写成节省了 20 页。[任务调度说明](docs/TASK_SCHEDULING.md)解释了共享页的计数口径。

### 管道满了，父进程还能先 wait 吗

子进程写满管道后，要等父进程读走一部分数据才能继续。如果父进程此时又在等子进程退出，两边都走不下去。

- [Huginn 工作进程](programs/huginn_workers.h)通过结果管道交付数据，父进程先读结果，再等待退出。并发前还要检查可用页、进程槽、管道和文件对象，资源紧张时逐项执行。
- [内核依赖检查](kernel/dependencies.go)在进程准备阻塞时查看读写端持有者及父子等待关系。[进程表算法](internal/proc/dependency.go)逐步排除还有外部进程可以唤醒的成员，只拒绝落在封闭等待集合中的本次等待。

用 `$s pipe test` 检查空管道、满管道、其他写端和循环等待。再进入调试 Shell 运行 `gen | check`，看容量 256 字节的管道如何传完 640 字节。正常阻塞必须保留，否则这个实验也跑不完。覆盖范围见[管道协调实验](docs/PIPE_COORDINATION.md)和[调度图解](docs/figures/scheduling.svg)。

![QEMU 管道实验与资源回收](docs/figures/pipe.png)

## 07　接管计算，究竟少做了什么

用两种入口读同一份 `/demo/release-note`。Shell 启动 `/bin/cat`，Huginn 在当前进程中执行 `open`、`read`、`close`。换成列目录，两边都要启动 `/bin/ls`。这两组操作恰好可以用来区分“少输一条命令”和“少启动一个程序”。

| 已经能做的事 | 计算和结果在哪里产生 |
| --- | --- |
| 直接读取演示文件，或调用已有程序 | 客户机 [Huginn](programs/huginn.c) 及磁盘上的用户程序 |
| 打开计划与计算器双窗口 | 客户机[桌面程序](programs/desktop.h)在一个进程中绘制两个固定窗口，写入 RAMFB。桌面上的计划是打开时的快照 |
| 按需生成数值窗口、时钟等 | [宿主显示服务与浏览器](docs/WINDOWS.md)解释窗口描述。时钟取浏览器本地时间 |
| 生成单文件程序、检查、保存和再次打开 | [宿主程序库](docs/PROGRAMS.md)管理版本，可在浏览器隔离窗口试跑受支持的 HTML。生成的源码不会自动作为 RV64 内核代码执行 |

## 08　为什么先预埋 Agent

原计划在系统内放一个小模型，直接在本机判断用户想做什么。自行训练和部署需要时间、算力及常驻内存。第一阶段先把负责收请求、选择工具和接收结果的 Agent 放进启动流程，开放式请求由宿主代理调用 DeepSeek API。这样可以分别测量本地执行与等待模型的代价。

- `$h` 优先走本机。启用 `$s model on` 后，可以试试 `$h FIND the desgin note`。会话内还可以主动教给 Huginn 一种说法。
- `$o` 用于在线生成等请求。`$h` 和 `$o` 需要模型时共用宿主出口，发出请求前留意确认提示和 API 费用。离线代理只支持预设样例和本地时钟。
- `$s` 留给本地系统控制。即使网络断开，仍能查看任务、进入调试 Shell 和关机。

## 09　一次失败，为什么只需要改一个文件名

若刚刚做过前面的预算实验，先关机，避免累计计数影响对照。按[构建步骤](#构建运行和验收)重新启动 `.\origin.ps1 demo`，在 `huginn>` 输入下面的计划。第一组同时列目录和读文件。只有这一组全部成功，才读发布说明。

```text
$h plan list demo files & read /demo/missing then read /demo/release-note
yes
$s plan
$s tasks
$s desktop
```

这时 `started=2 finished=2`，可桌面只显示完成了一项。第二个进程打开文件失败也算退出，第三步根本没开始。按 `q` 返回终端，只改第二项的路径。

```text
$s plan fix 2 /demo/design-note
yes
$s plan
$s tasks
$s desktop
```

| 修改前，第二项失败、第三项跳过 | 修改后，三项完成。按 Tab 输入 `6*7=` |
| --- | --- |
| ![打开文件失败](docs/contest/desktop-failure.png) | ![计划恢复及计算器结果](docs/contest/desktop-result.png) |

恢复时不必再列一次目录。剩下的两次读取可以顺序完成。两次查看 `$s tasks` 之间只多出一次派发，正是中途打开的桌面。`$s plan rollback` 只能恢复最近一次修复或重试前的计划及结果记录，已经发生的输出和磁盘变更不会撤回。详见[计划与恢复](docs/TASK_PLAN.md)。

桌面按 `q` 返回，输入 `exit` 并确认关机。另有 [v0.1.0 的 52 秒无口播演示](https://github.com/S1nnerfps/OriginOS/releases/download/v0.1.0/OriginOS-demo.mp4)，保留了早期版本的运行画面。

## 10　多做一次预测，代价是多少

**先看纯本地操作。** 在早期版本 `3eb84c8` 的同一份内核和模板上，列目录时 Huginn 的中位耗时为 6.390 ms，Shell 为 4.165 ms。读发布说明时分别为 4.939 ms 和 5.829 ms。读文件少启动了一个程序，但计时还包含串口回显和解析。这里不能单独推算一次 `fork` 的耗时。[原始记录与 385 条计时样本](docs/experiments/README.md)可以用 `python docs/experiments/check.py` 复算。

**再把列目录和读设计说明合成一次请求。** 以下两组取自 2026 年 12 月 23 日的计划实验。Shell 两条命令的中位耗时为 10.21 ms，本地多步计划为 20.73 ms。用户少输一条任务指令，多了一次确认。预览、拆句、记录和输出都需付出时间。

**最后看哪些请求可以不出本机。** 另选三条请求，每轮各执行一遍，共两轮。表中耗时为每轮三项任务总耗时的均值，调用次数和用量为两轮合计。

| 规划方式 | 每轮平均耗时 | API 调用 | Token 用量 | 正确结果 |
| --- | ---: | ---: | ---: | ---: |
| 全部在线 | 1401.66 ms | 6 | 5290 | 6/6 |
| 本地优先，未命中再联网 | 449.59 ms | 2 | 1774 | 6/6 |

这六次请求中有四次省去了网络往返。样本特意包含本地命中、拼写错误和在线回退，不能据此推算日常命中率或内核调度加速比。测试脚本立即确认请求，未计入人的思考时间。见[实验条件](docs/PLAN_BENCHMARK.md)及[逐次记录](docs/plan-benchmark.json)。

<a id="构建运行和验收"></a>

## 11　构建、运行和验收

Windows 使用 WSL Ubuntu。首次安装在仓库根目录运行 `.\origin.ps1 setup`，需要联网。既有工具链放在 `$HOME/originos-tools`，本轮使用 Go 1.25.4、TinyGo 0.40.1 和 QEMU 10.2.1。

| 用途 | PowerShell | WSL / Linux |
| --- | --- | --- |
| 一次性演示盘，退出后清理 | `.\origin.ps1 demo` | `bash scripts/contest.sh demo` |
| 重建并运行 12 组离线验收 | `.\origin.ps1 contest` | `bash scripts/contest.sh verify` |
| 构建内核和系统模板 | `.\origin.ps1 build` | `python3 scripts/build.py` |
| 启动持久盘，需先构建 | `.\origin.ps1 run` | `bash scripts/run.sh` |
| 单独运行基础回归 | `.\origin.ps1 verify` | `bash scripts/verify.sh` |

[已归档的离线验收](docs/contest/verification.json)包含 12 组结果和产物摘要。重新运行 `contest` 后检查 `build/contest-report.json` 中的 `passed` 与 `persistent_disk_unchanged`。离线验收不需要 DeepSeek 密钥。运行日志、代理权限及磁盘备份见[运行与恢复](docs/RESILIENCE.md)。

<details>
<summary>展开查看 Huginn、时钟、调试 Shell 和持久磁盘操作</summary>

### 从一只时钟开始

![Huginn 发布时钟和浏览器中的实时表盘](docs/figures/clock.png)

配置好[工具链](#构建运行和验收)后，在仓库根目录运行 `.\origin.ps1 build` 和 `.\scripts\manual.ps1 -OfflineProxy`。打开终端给出的 `OriginOS display` 地址，在 `huginn>` 依次输入以下命令，每次请求按提示输入 `yes`。

```text
$o draw a dynamic clock window
$o is it updating in real time?
$o plot CPU usage
```

第二条命令前先让画面页保持可见两三秒。时钟使用浏览器本地时间，终端通过连续走时回执判断是否在刷新。第三条命令请求目前尚未接入的 CPU 数据，原来的时钟会保留下来。以上操作均不需要 API 密钥。

### 使用 Huginn

等待 `huginn> ` 后输入以下指令。短前缀和长前缀等价。普通启动可试用本机命令。在线生成窗口需要在构建后另行运行 `.\scripts\manual.ps1`，使用宿主配置的密钥。

```text
help
$h show the release note
$hugr read /demo/release-note
$h show the note
$h list demo files
$s status
$o a math calculator
$s debug shell
```

`show the note` 返回 `DEYFTH` 和两个候选。文件读取限于 `/demo/` 内的绝对路径，预览最多 512 个原始字节，控制字符和非 ASCII 字节显示为 `\xNN`，反斜杠会加倍。普通启动使用本地命令。在线生成和浏览器窗口通过 `.\scripts\manual.ps1` 启动。[手动体验](docs/MANUAL_TEST.md)

Huginn 中的 `exit`、`$s exit` 和 `$s shutdown` 都要求确认关机。`$s restart session` 由 init 重启 Huginn。调试 shell 的 `exit` 返回 Huginn。

### 使用调试 shell

输入 `$s debug shell`，等待 `origin$ ` 后可执行：

```text
help
ls /bin
mkdir /home
write /home/note hello OriginOS
cat /home/note
append /home/note persisted
args one two
gen | check
mem
ps
shutdown
```

重新运行并再次进入调试 shell，用 `cat /home/note` 读回文件。`exit` 退出调试 shell 并返回 `huginn>`。`shutdown` 正常关闭 QEMU。`fault` 故意触发子进程隔离错误，shell 可继续使用。

当前命令还包括 echo、rm、irq、orphan。最多四参数、每参数63字节、单个双进程管道；文件参数须使用绝对路径。支持回显、退格、CR/LF及超长行恢复；没有引号、重定向、变量、cwd、后台作业或完整 POSIX 环境。具体 ABI 和容量见 [用户态说明](docs/USERLAND.md) 与 [系统调用](docs/SYSCALLS.md)。

### 磁盘与产物

- `build/kernel.elf`：Go 裸机内核。
- `build/rootfs-base.img`：每次构建生成的系统模板，含 init、Huginn、调试 shell、命令与 `/demo` 笔记。
- `build/originfs.img`：正常运行使用的持久磁盘。首次构建初始化；以后保留已有用户改动，仅与旧模板逐字节相同的未使用盘会刷新。
- `build/kernel-accept.json`、`build/kernel-accept-{0,1}.log`：Huginn、调试 shell、资源守恒及断电重启验收。
- `build/test-report.json`、`smoke.log`：无磁盘诊断模式下的基础回归，包含连续三轮自测。
- `build/kernel-files-report.json`：独立文件/TTY用户调用及重启验收。

验收只使用专用盘，跳过正常运行盘的初始化和刷新。已有旧版磁盘可以继续以旧版系统程序启动。要从当前模板启动并保留旧盘，可在 WSL 执行：

```sh
test ! -e build/originfs-huginn.img &&
    cp build/rootfs-base.img build/originfs-huginn.img
ORIGIN_DISK=build/originfs-huginn.img bash scripts/run.sh
```

后续用同一个 `ORIGIN_DISK` 路径保留新盘中的数据。

</details>

## 12　怎样验证压缩用户态是否合算

当前平台为 QEMU virt、128 MiB、单 hart。物理页池最多 16 MiB，16 个进程槽，每进程上限 64 页、8 个 FD，全系统 4 条管道。单个计划最多四步，同组最多两个工作进程。这里能研究并发顺序与资源冲突，尚不能代表多核、大规模数据处理的吞吐表现。

下一步准备用同一批计算任务对比三组实现，分别启动独立应用、复用共享解释器、由预测态组织计算。逐组测量常驻页、峰值页、磁盘占用、进程创建次数、系统调用次数及总耗时。用同样的输入检查输出，也要把解释器、模型及历史记录自身的开销算进去。

本地小模型、HDC / VSA 语义表示及跨设备数据互联仍处在设计阶段。现有云端能力限于宿主代理提供的服务。更多边界见[当前实现状态](docs/STATUS.md)。

## 13　开发中遇到的问题

| 实际现象 | 改动和验证 |
| --- | --- |
| 文件名改错一次，已经完成的目录任务也可能被重复执行 | [按步骤保存结果](scripts/recovery_probe.py)，修正失败项后重试。另测取消、连续修正和回滚 |
| 两个子进程输出都超过管道容量，先等待退出可能互相卡住 | [并发压力测试](scripts/parallel_probe.py)连续八轮核对输出次序和资源回收，另用[依赖探针](scripts/dependency_probe.py)检查循环等待及可继续写入的情形 |
| 生成了一张表盘，用户仍然不知道时间有没有在走 | [显示回执](docs/WINDOWS.md)按当前窗口的连续刷新记录回答。缺少实时数据源时保留原窗口 |
| 用户进程异常或机器断电，下一次启动还能读文件吗？ | [用户系统验收](scripts/kernel_accept.py)检查子进程故障隔离、资源回收和再次启动读回 |

[课程实验入口](docs/LABS.md) · [源码阅读顺序](docs/ENGINEERING.md) · [文件系统设计](docs/FILESYSTEM.md)

## 14　开源许可、参考与 AI 辅助开发

代码采用 [BSD-3-Clause](LICENSE)，原创文档采用 [CC BY-SA 4.0](LICENSE-DOCS)。MIT 操作系统课程前三周的工具、系统调用与页表内容用于学习参考。外部规范、工具链和推理服务见[引用与贡献说明](REFERENCES.md)。

开发过程中使用 OpenAI Codex 辅助编写与修改代码、排查故障、编写测试、整理实验数据和文档。演示素材的脚本与剪辑也使用了 Codex，发布短片配乐由 Sound 生成。运行时的 DeepSeek API 用于可选的在线意图解析与程序生成。文中的离线实验和在线实验分别列出执行环境和记录，便于按源码复查。
