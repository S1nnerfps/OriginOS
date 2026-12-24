# OriginOS

OriginOS 是以 Go/TinyGo 编写的 RV64 单核内核，运行于 QEMU virt。使用当前系统模板时，内核从 OriginFS 装载 U-mode init，由 PID 1 启动 Huginn。内核支持进程隔离、抢占、fork/exec/wait、管道、文件与目录操作、持久保存及事务恢复。启动和特权切换使用汇编，最小用户程序使用无 libc 的 C/汇编。

[52 秒无口播演示](https://github.com/S1nnerfps/OriginOS/releases/download/v0.1.0/OriginOS-demo.mp4) · [教学实验](docs/LABS.md) · [实验文档](OriginOS实验文档.md) · [功能验收与 385 条计时记录](docs/experiments/README.md) · [源码导读](docs/ENGINEERING.md)

已归档的数据可以直接复算。在仓库根目录执行 `python docs/experiments/check.py`，仅需 Python 标准库。复算使用随仓库保存的样本，重新启动 QEMU 采样的步骤见[实验记录](docs/experiments/README.md)。

## 离线复现一次任务失败和恢复

配置好[工具链](#构建运行和验收)后，在 PowerShell 运行 `.\origin.ps1 demo`。按[三分钟复现步骤](docs/CONTEST.md#三分钟复现)故意读错一个文件，再改正路径。在原生桌面上可以看到三项任务从只完成一项到全部完成。演示使用一次性磁盘，无需 API 密钥。

关机后运行 `.\origin.ps1 contest` 可重新执行 12 组检查。[归档报告](docs/contest/verification.json)附内核、系统模板和桌面截图的校验值。上面的 52 秒视频和计时记录保留的是早期版本。

## 从一只时钟开始

![Huginn 发布时钟和浏览器中的实时表盘](docs/figures/clock.png)

配置好[工具链](#构建运行和验收)后，在仓库根目录运行 `.\origin.ps1 build` 和 `.\scripts\manual.ps1 -OfflineProxy`。打开终端给出的 `OriginOS display` 地址，在 `huginn>` 依次输入以下命令，每次请求按提示输入 `yes`。

```text
$o draw a dynamic clock window
$o is it updating in real time?
$o plot CPU usage
```

第二条命令前先让画面页保持可见两三秒。时钟使用浏览器本地时间，终端通过连续走时回执判断是否在刷新。第三条命令请求目前尚未接入的 CPU 数据，原来的时钟会保留下来。以上操作均不需要 API 密钥。

## 回到内核

![QEMU 中通过管道传送 640 字节，退出 Shell 后回到两个进程](docs/figures/pipe.png)

在 `huginn>` 输入 `$s debug shell`，再输入 `gen | check`。为什么 256 字节的管道可以传完 640 字节？[调度与管道图解](docs/figures/scheduling.svg) 展示了两个进程如何交替读写，以及忘记关闭一个写端会发生什么。

## 系统总体架构

[![OriginOS 系统总体架构](docs/architecture.svg)](docs/architecture.svg)

[内核架构说明](docs/ARCHITECTURE.md) · [预测态执行流程](docs/figures/prediction.svg) · [当前实现与验收记录](docs/STATUS.md)

## 许可与引用

本项目代码采用 [BSD-3-Clause](LICENSE)，原创文档采用 [CC BY-SA 4.0](LICENSE-DOCS)。[引用与贡献说明](REFERENCES.md) 列出了教学参考、协议规范、构建工具、推理服务及其与实现的关系。

## 构建、运行和验收

Windows + WSL Ubuntu，在本目录的 PowerShell 中运行：

```powershell
.\origin.ps1 build
.\origin.ps1 run
```

首次安装工具链可运行 `.\origin.ps1 setup`。已有工具链无需重复安装。一键构建、宿主测试及真实 QEMU 全套验收：

```powershell
.\origin.ps1 verify
```

WSL/Linux 等效入口：

```sh
python3 scripts/build.py
bash scripts/run.sh
# 或一次完成构建和所有交付检查
bash scripts/verify.sh
```

运行日志、relay 权限和 OriginFS 的离线备份、还原与文件导出用法见 [运行与恢复](docs/RESILIENCE.md)。

要在独立测试盘中体验 Huginn 的在线预测态和图形计算器，运行 `.\scripts\manual.ps1`。脚本读取宿主已配置的 DeepSeek 密钥，并提供显示 QEMU 画面的本地网页。操作见 [手动体验](docs/MANUAL_TEST.md)。

工具链为 Go 1.25.4、TinyGo 0.40.1、QEMU 10.2.1；脚本查找 `$HOME/originos-tools`。内核关闭 GC 和 TinyGo 自带调度器。

## 使用 Huginn

等待 `huginn> ` 后输入以下指令。短前缀和长前缀等价。生成窗口需启动代理，普通启动可直接试用本机命令。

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

Huginn 同步执行固定操作。`show the note` 返回 `DEYFTH` 和两个候选。文件读取限于 `/demo/` 内的绝对路径，预览最多 512 个原始字节，控制字符和非 ASCII 字节显示为 `\xNN`，反斜杠会加倍。普通启动使用本地命令。在线生成和浏览器窗口通过 `.\scripts\manual.ps1` 启动。[手动体验](docs/MANUAL_TEST.md)

Huginn 中的 `exit`、`$s exit` 和 `$s shutdown` 都要求确认关机。`$s restart session` 由 init 重启 Huginn。调试 shell 的 `exit` 返回 Huginn。

## 使用调试 shell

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

## 磁盘与产物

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

## 范围与协作

当前交付 QEMU virt、128MiB、单 hart 的基础内核和 Huginn MVP。页池最多16MiB，进程16槽、每进程64物理页预算和8个FD。MIT 课程仅参考前三周。

实现边界见 [STATUS](docs/STATUS.md)，文件系统见 [FILESYSTEM](docs/FILESYSTEM.md)。维护者共享工作区另有本地任务看板与协作规则。独立克隆不依赖这些记录即可构建、运行和验收。
