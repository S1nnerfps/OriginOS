# P024　看一次内核拒绝派发的过程

用 `.\scripts\manual.ps1 -OfflineProxy` 启动新模板，打开终端打印的 OriginOS display 地址。页面平时保留原有的显示内容。第一次提交多步计划后，顶部出现“预测态 · 任务执行”。在线模式也使用同一页面。

在 Huginn 中输入以下三行，先别回答最后的确认提示。

```text
$s model on
$s budget 1
$h 帮我看看演示目录，然后把里面的设计说明读出来
```

页面列出两个步骤。第一步需要启动 /bin/ls，第二步由 Huginn 自己打开文件。连线表示第二步要等第一步完整成功。此时可以输入 no 取消，页预算会留到下次使用。

如果回答 yes，内核会拒绝这次只有一页预算的派发。第一步停止，第二步跳过。此时再发一次同样的中文请求，回答 yes。一次性页预算已经用掉，新的计划按自动预算启动。可以用 `$s plan` 和 `$s tasks` 对照页面。查看记录不会触发第二次执行。

本次独立盘实测自动预算上限 64 页，估算 64 页，列表任务同类历史峰值 37 页，设计说明读取了 49 字节。历史峰值按这一轮开机以来同类任务统计，不能用它推断当前进程独占内存。被拒时显示的是内核当时记录的预算、估算和已有历史，不能据此断言程序真的运行过。

## 数据从哪里来

[Huginn](../programs/huginn_plan.h) 在计划开始、运行和结束时打印状态，目录派发返回后用已有的 `os_info(3)` 读取内核统计。[串口转发器](../scripts/run_logged.py) 把完整行交给[状态解析器](../scripts/plan_view.py)。它只取固定类型、序号、依赖、结果和数字字段，在本次体验的临时目录原子替换一份快照。文件路径、正文和命令原文不写入这份快照。浏览器没有执行或确认接口。

[显示页](../scripts/plan_view.js) 在前台约每 350 毫秒读取一次同一会话的 plan.json，后台间隔为 1.5 秒。短任务可能直接从等待切到完成。断开显示服务时保留上一份画面并提示暂停，恢复后重新读取。Huginn 重启后清空。视图只反映最新的本地多步计划。串口文本可能受其他程序输出干扰，页面只作观察，不参与内核授权或调度。直接启动纯终端模式时仍可用 `$s plan`。

## 验证

在 WSL 项目根目录加载 `source scripts/env.sh`。使用已有模板运行 `python3 scripts/plan_view_probe.py`，脚本会复制独立盘，并启动离线代理。设置 `ORIGIN_PLAN_NODE=node.exe` 且 Node 能加载 Playwright 时，额外使用 Edge 验证页面、窄屏和断联恢复。

结果见 `build/plan-view.json`、`build/plan-view.serial.log`。浏览器检查还会生成 `build/plan-pending.png`、`build/plan-denied.png` 和 `build/plan-success.png`。
