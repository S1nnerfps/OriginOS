# Huginn 如何把一个任务交给内核

输入 `$h list demo files`，Huginn 会启动 `/bin/ls`，然后等它退出。输入 `$s debug shell` 也要启动子进程，但这个子进程接下来直接接收键盘输入。这两次启动都需要页和进程槽，是否需要先拿到一次运行机会却可以分别处理。

## 在新模板上试一次

```text
$s tasks
$s budget 1
$h list demo files
$s tasks
$h list demo files
$h list demo files
$s tasks
$s budget 48
$s debug shell
gen | check
exit
$s tasks
$s status
```

第一次故意只给一页，预期看到 `task resource budget denied`。打开的文件、已分配的页和进程槽都应回到原来的数量。第二次不需要手动恢复预算。最后的 `exit` 在调试 shell 中执行，返回 Huginn。

`$s budget N` 只对下一次由 Huginn 发起的客户机程序启动有效，允许 1 到 64 页，包括共享只读页引用、内核栈和页表。失败也消耗这次设置。`$s budget auto` 可以提前取消。询问状态、直接读取文件、请求模型和浏览器页面操作都不消耗它。

## 启动过程

1. Huginn 对目录列表、调试 shell、客户机显示程序分别提交类别 1、2、3。远端模型没有设置预算或调度优先级的接口。
2. [系统调用 25](../user/abi.h) 使用 a0 传类别，a1 传页上限，0 表示默认上限 64。内核检查参数及从 PID 1 到 Huginn 的镜像授权。即便没接在线代理，内核也核对镜像。调试 shell 里再次运行的 Huginn 拿不到任务派发权限。原有 fork 仍可用。
3. [准入估算](../internal/proc/task.go)在首次派发时使用本次上限。以后根据同类任务成功 fork 或 exec 后观察到的最大映像页数加 4 页余量，最多取本次上限。exec 提交前新旧映像可能同时存在，因此启动时检查空闲页数是否至少为两倍估算再加 8，同时要求至少有两个空闲进程槽。这是启动前的估算，没有预占这些页。
4. [任务派发](../kernel/task.go)复用 fork 的分配和回滚流程。成功时父进程拿到 PID，子进程返回 0。无授权或参数无效返回 -1，准入或 fork 失败返回 -2。单个映像的硬上限在 fork 和随后的 exec 分别执行。exec 失败仍可回到原映像处理错误。
5. [调度循环](../kernel/runprocess.go)给交互任务一次优先运行机会。它只影响新子进程第一次进入用户态，不保证 exec 后的响应时间。优先选择不会推进普通轮转游标，两次优先选择之间至少完成一次普通选择。过期 PID 或非就绪状态会回退到普通轮转。之后仍使用原来的定时抢占、阻塞和唤醒机制。

## 读懂统计

`$s tasks` 显示本次启动累计的成功派发数 started、退出数 finished、资源拒绝数 denied、使用优先机会次数 boosts、任务 exec 失败数 exec_failed。finished 包含异常退出。最后一行给出最近一次派发请求的类别、上限、估算和同类历史峰值。峰值按映像持有的页数统计，共享页可能被不同映像重复计入，不代表实际独占物理内存。关机后统计清零。

在本次 QEMU 模板上，列表任务首次估算为 64 页，观察到 34 页，第二次估算为 38 页。两次上限都是 64 页。这里只说明准入条件根据记录作了调整，没有测出实际内存节省或加速比例。

预算针对直接启动的进程。调试 shell 后续 fork 出来的命令仍按普通进程管理。宿主生成、SQLite 程序库和浏览器隔离窗口都在客户机调度范围以外。当前也没有实现进程树总配额、CPU 时间配额或死锁预测。

## 复测

在 WSL 中加载 `source scripts/env.sh`。运行 `go test ./internal/proc` 检查持续优先请求下的轮转顺序、无效句柄和资源边界。持有 V001 时用 `ORIGIN_PRESERVE_DISK=1 python3 scripts/build.py` 重建模板，然后运行 `python3 scripts/task_probe.py`。探针复制独立盘，输出 `build/task-probe.json` 和 `build/task-probe.serial.log`。
