# P023　让 Huginn 顺序执行一组任务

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

## 谁决定下一步

[计划执行器](../programs/huginn_plan.h)在 Huginn 用户进程中运行。输入最多拆成四步，至少两步。支持 `then`、`and then`、`->`、“然后”“接着”“，再”等连接词。显式步骤支持 `list demo files` 和 `read /demo/PATH`，开启模型后还可使用 P022 的目录与笔记表达。所有步骤先完成路径和能力检查，再统一确认。无法解释的步骤会导致整份计划被拒，避免只执行前半句。多步计划不会发送给代理，单步请求继续使用原有分流。

[内核派发](../kernel/task.go)按实际启动逐次检查进程槽、可用页和同类任务历史。预览里的 pages 表示用户预算或自动模式，实际 estimate 和 peak_pages 见 `$s tasks`。读文件直接用 Huginn 的文件描述符，无需创建进程。列表任务沿用 fork、exec 和 wait，阻塞时仍受已有内核依赖检查约束。

步骤间传递的是成功、失败或部分完成状态。文件路径在确认前确定，程序不会解析 ls 的文本来猜文件名。读取超过 512 字节被截断也会停止后续操作。已经打印的内容保留。当前只支持串行只读操作，尚未实现通用管道数据传递、并行任务图、云端多步规划或失败回滚。

## 复查

在 WSL 项目根目录加载 `source scripts/env.sh`，使用当前构建的模板运行 `python3 scripts/plan_probe.py`。探针在独立盘上检查非法路径、取消、预算拒绝、中文顺序执行、查看记录、中途失败和资源恢复。结果见 `build/plan-probe.json` 和 `build/plan-probe.serial.log`。另用 `bash programs/test.sh` 检查截断、步数上限和歧义拒识。
