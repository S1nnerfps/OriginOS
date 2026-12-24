# P023 / P027 / P028　让 Huginn 安排一组任务

在新模板的 `huginn>` 下输入以下两行。用 `.\scripts\manual.ps1 -OfflineProxy` 即可体验，不消耗 API 额度。

```text
$s model on
$h 帮我看看演示目录，然后把里面的设计说明读出来
```

Huginn 会先列出两步。`after=0` 表示可以直接开始，`after=1` 表示需要第一步完整成功。

```text
step=1 after=0 demo.list pages=auto pending
step=2 after=1 file.read /demo/design-note pending
```

回答 `yes` 后，Huginn 等 /bin/ls 正常退出，再打开设计说明。回答 `no` 会取消整份计划。用 `$s plan` 查看最近一次计划的每步结果，查看时不会重新执行，也不会再次输出文件内容。`$s result` 仍显示最后实际执行的操作。下一次提交计划会替换旧记录，解析失败会清空记录。

## 让内核拒绝一次任务

关掉本地模型也可以用显式语法。逐行输入以下命令。

```text
$s budget 1
$h plan list demo files then read /demo/design-note
yes
$s plan
$s tasks
```

一页装不下目录任务。内核在派发阶段拒绝启动，第一步显示 `stopped` 和 `stage=fork`，第二步显示 `skipped`。在 `$s tasks` 中可以看到 denied 增加。重复执行同一份计划时，一次性预算已经用掉，内核会重新估算用量。取消确认、计划被拒或在首次派发前读文件失败，都不会用掉预算。

## P027　哪些步骤可以一起做

我已经知道设计说明的文件名，所以列目录和读设计说明可以同时开始。等这两步都成功了，再读发布说明。新模板下可以这样试。

```text
$s model on
$h 帮我看看演示目录，同时看看设计说明，然后看看发布说明
yes
$s plan
$s tasks
```

关闭语义模型也能直接指定依赖关系。

```text
$h plan list demo files & read /demo/design-note then read /demo/release-note
```

这次 QEMU 的输出中，`Plan workers admitted: 3 4` 表示内核已经为两个工作进程分配了 PID。前两步都是 `after=0`，第三步是 `after=2`。这里的 2 表示前两步都必须完整成功。`同时` 和两侧有空格的 `&` 明确声明同组，`然后` 和 `then` 分组。一次计划最多四步，一组最多两步。输入三个连续并发步骤会被拒绝。没有声明可以同时进行的步骤仍按原顺序运行。

同组的一步失败，另一项仍会执行，整组结束后跳过后面的组。试一下 `$h plan read /demo/missing & read /demo/design-note then list demo files`。能看到设计说明，最后不会启动 ls。`$s result` 保留失败记录，`$s plan` 可以逐项查看。

### 任务何时退回串行

`$s workers 1` 强制逐项执行，`$s workers auto` 恢复会话默认策略。也可以先设 `$s budget 1` 再运行上面的目录与文件组合。为了避免临时读进程用掉下一次启动的预算，只要存在一次性页限制，整个组就按原有的串行路径执行。此时列表任务会被内核拒绝，独立的读操作仍可成功。

[内核容量判断](../internal/proc/task.go)通过 `os_info(INFO_PLAN_WIDTH)` 返回建议宽度。并发需要至少 264 个空闲页、3 个空进程槽、3 条空管道和 8 个空文件对象。页数按两个工作进程各自可能同时持有新旧两份 64 页映像，外加 8 页余量估算。这只是派发前的保守检查，不预留资源。每次 fork 仍会通过内核原有的类别估算与硬上限检查。新增的类别 4 表示独立文件读取进程。显示页按 PID 区分工作进程，内核的最近一次派发统计只对应组内最后派发的任务。

[工作进程](../programs/huginn_workers.h)各自持有输出管道，还共用一条启动管道。父进程收到两个 PID 后才发出启动许可。若中途无法建管道或创建第二个进程，父进程关闭启动管道，先回收已创建的进程，再按串行方式执行。已经发出许可的组不会自动重放。父进程先按指定顺序排空输出，再按 wait 返回的 PID 归属结果，避免子进程等管道空间而父进程只等退出。

目前平台只有一个 hart，两个进程可以交替运行、阻塞和唤醒。输出按原顺序展示，不能据此推断哪项先完成。额外创建进程和管道也有成本，本实验没有测出多核加速比。

## 谁决定下一步

[计划执行器](../programs/huginn_plan.h)在 Huginn 用户进程中运行。输入最多拆成四步，至少两步。支持 `then`、`and then`、`->`、“然后”“接着”“，再”等连接词。显式步骤支持 `list demo files` 和 `read /demo/PATH`，开启模型后还可使用 P022 的目录与笔记表达。所有步骤先完成路径和能力检查，再统一确认。无法解释的步骤会导致整份计划被拒，避免只执行前半句。多步计划不会发送给代理，单步请求继续使用原有分流。

[内核派发](../kernel/task.go)按实际启动逐次检查进程槽、可用页和同类任务历史。预览里的 pages 表示用户预算或自动模式，实际 estimate 和 peak_pages 见 `$s tasks`。串行读文件直接用 Huginn 的文件描述符，无需创建进程。列表任务沿用 fork、exec 和 wait，阻塞时仍受已有内核依赖检查约束。

步骤间传递的是成功、失败或部分完成状态。文件路径在确认前确定，程序不会解析 ls 的文本来猜文件名。读取超过 512 字节被截断也会阻止后续组执行。已经打印的内容保留。当前只支持分组只读操作，尚未实现通用管道数据传递、任意依赖图、云端多步规划或文件系统回滚。

## P028　改错一条路径，前面的任务要再做一次吗？

先让第二步读一个不存在的文件。第一步列目录仍会成功，第三步要等前两步都完成，所以暂时跳过。

```text
$h plan list demo files & read /demo/missing then read /demo/release-note
yes
$s tasks
$s plan fix 2 /demo/design-note
yes
$s tasks
```

新的预览里第一步已经是 complete。确认后，Huginn 只读设计说明和发布说明，不再启动 ls。独立盘实测中，修正前后 started 和 finished 均保持在 2，显示页把第一步标为“已保留”。沿用的是上次成功的记录，期间目录若有变化也不会刷新。想重新读取全部内容，可以重新提交整份计划。

| 命令 | 作用 |
| --- | --- |
| `$s plan retry` | 保留成功项，重新安排失败项和之前跳过的步骤。按当前页预算、并发设置和资源情况派发 |
| `$s plan fix 2 /demo/design-note` | 替换第 2 步的读取路径后预览恢复计划。只能修改失败的读文件步骤，沿用 /demo 路径校验 |
| `$s plan rollback` | 确认后恢复上一次批准恢复前的计划记录和当时的 `$s result`，不运行任务 |

如果只是页预算不足，先看 `$s tasks`。一次性预算通常已在派发时用完，可直接用 `$s plan retry`，也可以先设新的预算。一个组只剩一项需要重试时，它走原来的单步执行路径。如果两项都要重试，仍按当前条件判断能否并发。后续组继续受原来的依赖约束。

三条命令都需要确认。取消恢复会保留原来的失败记录、回滚点和未使用预算。每次批准恢复只保留一个回滚点，连着改两次只能退回一次。另起一份计划（包括解析失败）、重启 Huginn 或使用回滚后，旧回滚点即失效。普通单步命令不会刷新回滚点，因此回滚也会覆盖这期间的最近操作记录。

回滚只改本次会话内的记录，不撤回已经打印的内容、不退还已消耗的页预算、不重置内核统计，也不修改磁盘或已保存的结果。部分输出的步骤仍算失败，重试会从文件开头再读。恢复命令留在本机，不会请求 DeepSeek。

## 复查

运行 `python3 scripts/recovery_probe.py` 验证成功项保留、并发双失败、连续修正、取消、非法路径拒绝、单级回滚、预算更新和资源回收。输出见 `build/recovery-probe.json` 和 `build/recovery-probe.serial.log`。

并发部分在 WSL 加载 `source scripts/env.sh` 后运行 `python3 scripts/parallel_probe.py`。探针复制独立磁盘，核对两组 PID、资源回收、取消、页预算拒绝、缺失文件、显示快照和输出顺序。压力测试连续执行八轮，每轮两组、四个工作进程。单项输出超过 256 字节的管道容量，32 次派发全数回收。报告见 `build/parallel-probe.json` 和 `build/parallel-probe.serial.log`。空闲资源临界条件另由 `go test ./internal/proc` 验证。

在 WSL 项目根目录加载 `source scripts/env.sh`，使用当前构建的模板运行 `python3 scripts/plan_probe.py`。探针在独立盘上检查非法路径、取消、预算拒绝、中文顺序执行、查看记录、中途失败和资源恢复。结果见 `build/plan-probe.json` 和 `build/plan-probe.serial.log`。另用 `bash programs/test.sh` 检查截断、步数上限和歧义拒识。
