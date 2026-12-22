# 磁盘用户态与交付验收

更新于 2026-12-10。当前模板从磁盘装载 U-mode init 和 Huginn。完整验收记录为 `build/kernel-accept.json`，两次启动串口日志为 `build/kernel-accept-{0,1}.log`。

## 正常执行路径

启动完成隔离、时钟、进程及文件自测后，确认任务表和 FD 表全空，再创建新的生产进程表。`kernel/userboot.go` 装载磁盘 `/sbin/init`，以 PID 1 进入 U-mode 并注册为孤儿收养者。init fork/exec `/bin/huginn`，等待并回收子进程，Huginn 退出后延迟重启。运行时 PID 递增，失效句柄不能复用。

`kernel/runprocess.go`是正常常驻调度器，处理抢占、睡眠、TTY/管道阻塞、exec、fork、wait、退出及故障，没有自测的派发次数/时限上限。文件事务和页回收在单hart串行执行；IRQ只搬运输入。没有init的测试盘或无磁盘启动保留诊断监视器，可用`test`重跑基础自测；用户shell不调用假定任务表全空的旧selftest。

## ELF与用户调用

仅支持静态RV64 LP64 ET_EXEC，映像文件最多128KiB、用户映像最多32页、单进程物理页预算64页，装载区间`[0x40000000,0x41000000)`。禁止W+X与越界/重叠段。用户栈4KiB并有未映射保护页；最多4个参数，每个含NUL最多64字节。内核路径最多256字节，shell程序路径最多31字节。

exec完整捕获路径/argv，返回调度器读取磁盘并准备候选映像；失败保留原PID/映像/FD，成功切换后回收旧映像。生产程序在磁盘；`/elf/*`只为兼容旧回归保留内置来源。FD在fork/dup时共享打开对象与offset，exec保留，exit关闭；坏copyout不消费TTY、管道数据或推进文件/目录offset。具体接口见SYSCALLS.md。

## Huginn 与调试工具

源码为`programs/`，构建复用`user/abi.h`、syscall.S与最小编译器运行库。工具共用同一ELF并按argv[0]分派；独立磁盘名字不是硬链接。

默认提示符是 `huginn>`。Huginn 按英语词表解析整行输入，最多 255 字节。超限后丢弃至行末。读取操作限于 `/demo/` 中的绝对路径，各路径成分最多 27 字节，允许 ASCII 字母、数字、点、连字符和下划线，并拒绝空成分、`.`、`..`。每次最多预览 512 个原始字节，非可打印字节显示为十六进制转义。

`$h list demo files` 直接 fork/exec `/bin/ls` 并传入 `/demo`。`$s status` 经 `info(2)` 系统调用读取稳态页数及进程、FD 和管道计数。`$s debug shell` 启动 `/bin/sh`，Huginn 等待子进程退出再读取 TTY。`exit` 在调试 shell 中返回 Huginn，在 Huginn 中由 init 重启会话。

## 可选的宿主代理通道

`ORIGIN_RELAY_SOCKET` 指定宿主 Unix socket 后，`scripts/run.sh` 为 QEMU 挂载独立的单端口 VirtIO console。Huginn 的命令输入和提示符仍走原 UART。客户机通过 `SYS_RELAY` 分批收发二进制帧，每次最多 64 字节，空读返回 0。发送和等待回包有时间上限。丢失帧边界时，该通道停用至重启。

固定的本地命令继续直接执行。需要规划的 `$h` 指令经宿主返回受支持的操作，再由客户机核对路径并在本地执行。`$o` 返回转义后的文本草稿。每次代理请求先展示将发送的正文，在 `relay consent>` 接受当次授权。当前接线使用 `cmd/huginn-relay` 的离线替身，`scripts/huginn_relay_probe.py` 使用临时 socket 和测试盘。[VirtIO console 设备规范](https://docs.oasis-open.org/virtio/virtio/v1.2/virtio-v1.2.html)

## 客户机窗口偏好

在 `huginn>` 记录全局或工具窗口偏好。字段为 `theme`、`palette`、`font`、`density` 和 `border`。

```text
$s remember global theme muted dark
$s remember tools border thin
$s memory
$o window draft a calculator window
yes theme border
$o window theme=light -- draft a calculator window
yes border
$s forget tools border
$s memory pause
$s memory resume
```

`$o window` 按本次显式样式、工具窗口偏好、全局偏好的顺序补全字段，预览注明记忆的来源。在同意提示符输入 `yes` 只发送请求正文，输入 `yes FIELD ...` 才包含列明并选中的偏好。输入 `no` 或无法匹配的字段会取消请求。`memory pause` 用于暂停当前 Huginn 会话中的自动补全，查看和管理仍在本地可用。

样式数据保存在 OriginFS 根目录的 `/.huginn-prefs0` 和 `/.huginn-prefs1`。写入新一代时保留上一份完整快照。读取校验版本、长度和校验和，从可用快照中选择最新一代。

- 内建：help、exit、shutdown、mem、irq、ps。
- 工具：ls、cat、echo、write、append、mkdir、rm、args、gen、check、fault、orphan。
- shell处理原始TTY回显、退格、CR/LF、空行和超长行恢复。最多256字节输入缓冲，四参数、每项63字节，一条双进程管道；各端关闭多余FD再exec，父进程先关闭管道再wait。
- 文件路径只接受绝对路径；裸程序名映射到`/bin/`。无引号、重定向、变量、后台作业、cwd或完整POSIX。append以fstat+seek+write实现，不保证并发原子追加。
- IO每调用64字节，用户库循环处理短读/短写/EOF。`gen | check`逐字节验证640字节及EOF。`fault`写受保护UART，只有子进程终止；`orphan`父先退、子睡眠后退出，由init回收。

## 构建与持久盘

`scripts/build.py` 编译 init、Huginn、调试 shell 与工具，通过真实 fs.Volume 写入 OriginFS 及两个样例笔记，逐字节读回并保存 `build/rootfs-manifest.txt`。验收使用专用盘并跳过默认盘的初始化和刷新。已有磁盘使用当前模板的方式见 README。

## 验收证据

`origin.ps1 verify`（WSL 为 `bash scripts/verify.sh`）顺序执行构建、12 个宿主 Go 包、`programs/test.sh` 的 ASan/UBSan 测试、任务协调器测试、基础 smoke 和三轮自测、DTB 保留探针、文件/TTY 两次启动及完整用户系统两次启动。

完整用户系统检查冷启动直达 Huginn、真实文件及内容变化、歧义、越界、超长恢复、固定程序分派及退出状态。经调试入口保留 shell、管道、故障隔离、孤儿收养和断电恢复检查。报告绑定内核和模板 SHA256，同时记录 Huginn 和调试 shell 各自的稳态资源，以及状态指令到提示符、文件指令到首个预览结果的串口时延。

独立的 QEMU 代理用例经正式 `verify` 路径运行。它验证专用端口、客户机计划回读和本地分派、生成结果、错误后的会话恢复，以及同一会话资源基线。第一轮校验逐请求确认和精确的外发字段，模拟未完成的非活动槽写入后强制断电。第二轮使用同一测试盘，检查偏好恢复、作用范围和删除后的回退。报告和串口证据见 `build/huginn-relay.json`、`build/huginn-relay-guest.log` 和 `build/huginn-relay-host.log`。

## 真实模型小样验收

在持有 `V001` 的 WSL 窗口中加载 `scripts/env.sh`，然后可用 `python3 scripts/huginn_relay_probe.py --rehearse-live` 离线演练实测用例。正式小样用 `python3 scripts/huginn_relay_probe.py --live`，需要宿主环境的 `DEEPSEEK_API_KEY` 和可用额度。

真实小样使用临时 OriginFS 盘。每次只允许三条固定合成请求，各一次，覆盖计划读取、能力拒绝和使用一条样例风格的窗口草稿。代理记录每条调用的耗时、模型和服务返回的 Token 用量。密钥只交给负责 DeepSeek 请求的宿主代理进程。正式报告写入 `build/huginn-live.json`，离线演练报告写入 `build/huginn-rehearsal.json`。
