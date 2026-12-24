# OriginOS 离线复现

这次实验故意把一个文件名写错。列目录和读文件同时发出，读文件失败，后面还有一步在等。改正文件名之后，已经列过的目录要不要再列一次？原来在等的那一步什么时候可以继续？

## 启动

在仓库根目录打开 PowerShell，使用已装好工具链的 WSL Ubuntu。首次安装见 [README](../README.md#构建运行和验收)，安装需要联网。下面两条命令分开运行，演示关机后再做验收。

| 用途 | PowerShell | WSL / Linux |
| --- | --- | --- |
| 交互演示 | `.\origin.ps1 demo` | `bash scripts/contest.sh demo` |
| 自动验收 | `.\origin.ps1 contest` | `bash scripts/contest.sh verify` |

演示每次重新构建，复制系统模板到临时盘，退出时清理。请勿用它保存作业。两条命令均跳过 `build/originfs.img` 的初始化和刷新，无需 DeepSeek 密钥。演示启动了本机离线代理，只提供预设样例和本地时钟。下面的计划和桌面都能在客户机内执行。

等待终端出现 `huginn>`。浏览器未自动打开时，复制本次打印的 `OriginOS display:` 地址。把浏览器和终端并排放，按键发给终端。

## 三分钟复现

**第一步，故意读一个不存在的文件。** 逐行输入，在 `confirm>` 输入 `yes`。

```text
$h plan list demo files & read /demo/missing then read /demo/release-note
yes
$s plan
$s tasks
$s desktop
```

`&` 将前两项放在一组，`then` 要等前一组全部成功。检查终端中的 `stage=open`。第三步还没运行，不能把它也算成读文件失败。桌面显示打开时的计划快照。按 `q` 回到 Huginn。

![第一步成功，第二步失败，第三步跳过](contest/desktop-failure.png)

**第二步，只改第二项的路径。**

```text
$s plan fix 2 /demo/design-note
yes
$s plan
$s tasks
$s desktop
```

确认后应读出设计说明和发布说明。对照两次终端输出，第二次没有重新列目录。按 Tab 切到计算器，输入 `6*7=`，应显示 42。方向键移动窗口，`m` 隐藏，Tab 恢复，`q` 退出桌面。桌面本身也会启动用户进程，统计时要算进去。

![修正后的三项结果和计算器](contest/desktop-result.png)

**第三步，检查管道阻塞并关机。**

```text
$s pipe test
exit
yes
```

确认看到 `PASS pipe dependencies`。这个测试单独构造空管道、满管道、其他可写端和循环等待。前面的文件打开失败不涉及死锁。

## 从终端追到内核

| 问题 | 可以检查的实现 |
| --- | --- |
| 谁把一句话拆成几步？ | [Huginn](../programs/huginn_plan.h) 在 U 态解析并列出计划，等用户确认。最多四项，同组最多两项并发。单 hart 上靠抢占交替运行。 |
| 谁决定能否派发？ | [任务系统调用](../kernel/task.go) 和 [进程记录](../internal/proc/task.go) 核算页预算，记录任务启动、拒绝和资源使用。可先输入 `$s budget 1`，再输入 `$h list demo files` 并确认，用 `$s tasks` 查看拒绝记录。 |
| 两个子进程都在输出怎么办？ | [工作进程](../programs/huginn_workers.h) 先读取管道再等待退出，避免写端塞满后父子互等。[内核依赖检查](../kernel/dependencies.go) 处理已知管道和等待关系，覆盖范围见[计划说明](TASK_PLAN.md)。 |
| 图是谁画的？ | [桌面程序](../programs/desktop.h) 在同一个用户进程内维护两个固定窗口，经[内核显示接口](../kernel/display.go) 写入 RAMFB。浏览器用于查看画面。自动验收直接从 QEMU 取帧。 |

这里说的“预测态”是系统安排任务的一层机制，CPU 仍然使用 RISC-V 原有特权级。所谓“压缩用户态”，在这个例子里能观察到的是用户少写了进程启动、同步和失败重试的控制逻辑。当前没有测出用户地址空间缩小的比例。`$s plan rollback` 只恢复最近一次修复或重试前的计划及结果记录，磁盘和已经发生的输出保持原样。

[本地语义](LOCAL_SEMANTICS.md) 只识别有限意图。开放式生成由宿主代理调用 DeepSeek，单独测试，费用和网络延迟不计入这次离线验收。[历史对照实验](PLAN_BENCHMARK.md) 记录了哪些请求可以在本机完成。

## 提交后如何核对归档

推送比赛仓库后，在希冀的 GitLab 项目题页面等项目加载完成，手动点击归档。下载本次生成的 `.tgz`，在仓库根目录运行下面的命令，文件名换成实际下载的包名。

```powershell
python -X utf8 scripts/check_archive.py "$HOME\Downloads\project3331746-429884.tgz"
```

脚本只读压缩包，核对其中的 main 分支提交号、文件清单及逐文件内容。默认目标为本地 HEAD，不含未提交的修改。要核对已推送的特定版本，追加 `--ref 提交号`。退出码 0 表示匹配，1 表示版本或内容不同，2 表示无法读包或确认版本。它不检查 Git 对象库完整性和文件权限。若页面一直停在加载中，请保留报错截图、推送记录和原归档，联系平台支持。

## 复查结果

`contest` 先运行原有 `scripts/verify.sh`，再测程序检查与保存、本地语义和学习、任务预算、依赖、计划、并发、恢复、计划投影、桌面和离线基准。某组失败就停止，先看终端错误和 `build/contest-report.json` 中最后一组的名称。整轮通过需同时满足顶层 `passed` 和 `persistent_disk_unchanged` 为真，12 组全部通过。

[归档报告](contest/verification.json) 中的秒数是各组测试耗时，包含构建或启动开销。报告附内核、模板和两张截图的 SHA-256。重新运行只更新 `build/` 下的结果。可在 WSL 中运行 `sha256sum docs/contest/*.png` 对照归档截图。桌面检查覆盖按键、像素和退出后的资源回收，浏览器布局与手感仍需人工查看。
