# OriginOS · DeepSeek 联机实验

2026 年 12 月 22 日，QEMU virt / RV64，单 hart，128 MiB RAM。模型使用项目中配置的 `deepseek-flash`。本轮从 `rootfs-base.img` 复制一张临时盘，用默认的 `/bin/huginn` 提交请求。8 次真实请求均取得 API 用量记录，8 项功能检查通过。

## 1. 同一句话，两次读取

```text
$h find the latest release note and show its contents
```

第一次先取消发送。检查代理的用量日志，没有产生请求。再次输入并同意发送，读到 `OriginOS Huginn MVP release.`。实验中途进入 Shell，在测试盘中执行

```text
write /demo/release-note Probe updated
```

退出 Shell 后再向 Huginn 输入同一句话，得到 `Probe updated`。这两次输入中均未给出文件内容。DeepSeek 处理的是“哪份文件应该由哪个操作读取”，实际的 `open` 和 `read` 仍由客户机完成。

## 2. 联机结果

| 次序 | 提交的任务 | 客户机或窗口的检查结果 | 耗时 / ms | Token |
| ---: | --- | --- | ---: | ---: |
| 1 | 查看最新发布说明 | 读到原文 | 457 | 847 |
| 2 | `plese fnd the desgin note and display its contents` | 有三处拼写错误，仍读到设计说明 | 527 | 850 |
| 3 | 未指定哪份说明，要求先询问 | 返回 `DEYFTH`，未展示文件内容 | 466 | 857 |
| 4 | 播放音乐文件 | 返回 `ERGI`，未执行未登记操作 | 527 | 829 |
| 5 | 生成可以求导并计算指数的窗口 | `exp(2)` 得 7.38905609893，`x³` 在 2 处求导得 12.0000000004 | 793 | 1016 |
| 6 | 改名为 `Lab Calc` 后追问窗口位置 | 指向浏览器，窗口内容及改名保持不变 | 497 | 927 |
| 7 | 生成摄氏度转华氏度窗口 | 给输入框传入 100，计算结果为 212 | 626 | 1021 |
| 8 | 再次查看最新发布说明 | 读到改写后的内容 | 443 | 847 |

数值窗口使用实际返回的控件和公式，通过画面页使用的 `calculate` 接口计算。这里检验了公式执行，未对两张在线表单做鼠标点击测试。第 3 项明确要求模型先询问，仅验证模型遵循这一要求的情况。

本轮代理用时中位数 512 ms，平均 542 ms，最短 443 ms，最长 793 ms。计时从宿主开始请求至获得并处理回复为止，不含用户确认及页面绘制。输入 6885 Token，其中 4736 命中缓存，输出 309 Token，合计 **7194 Token**。未查询账户扣款金额。

## 3. 断开代理之后

先在上述真实会话中发出第 9 条需要模型处理的请求，Huginn 返回 `BLINDR Cloud quota exhausted.`。这里触发的是本项目每次启动 8 次的上限，DeepSeek 实际用量记录仍为 8 条。

此时询问温度换算窗口是否会实时更新，系统说明当前没有实时数据。要求生成实时 CPU 仪表，系统提示能力不足，原窗口描述保持不变。再要求生成一只动态时钟，浏览器本地时间源、表盘和 1000 ms 更新周期均已就绪。`$h show the release note` 仍能读到新内容。重启 Huginn 后状态查询正常，最后确认关机，QEMU 退出码为 0。

另起一组离线实验，在回环 HTTP 服务及私有套接字上注入故障，避免将模拟结果混入真实请求统计。

| 注入条件 | 实际结果 |
| --- | --- |
| 额度不足、服务不可达、请求超时 | 分别返回 `BLINDR` 及对应原因 |
| 服务拒绝、回包无效 | 分别返回 `DUMBR` 及对应原因 |
| 停止宿主代理进程 | 本次等待超时后提示 `BLINDR`。本地读文件、列目录、`gen` 与 `check` 的管道仍可执行 |
| 重启后返回错误协议版本 | 拒绝回包，未生成草稿。偏好和已写文件仍能读回 |
| 由 Shell 启动另一份 Huginn | 无法使用专用通道。由 `init` 重启的会话可以使用 |

在独立的离线 Edge 实验中，观察到时钟从 16:21:15 自动更新至 16:21:16，秒针从 90° 转至 96°。另将测试页时间从 11:59:59 推进到 12:00:00，三针均归零。此次时钟检查不产生 API 调用。

联机测试前后均为 3960 / 4096 空闲页、2 个进程，打开文件对象、文件引用和管道数均为 0。使用中的 `originfs.img` 测试前后 SHA256 一致。以上结果限于本次单会话、串行小样，不能据此估算长期可用率、并发吞吐或任意自然语言的正确率。

## 4. 复测

使用已构建的内核及当前模板，在 WSL 项目根目录运行。共享工作区按项目约定先领取 `V001`，结束后释放。前四条命令只使用本地资源。

```bash
source scripts/env.sh
python3 scripts/huginn_fault_probe.py
python3 scripts/resilience_probe.py
ORIGIN_CLOCK_NODE=node.exe python3 scripts/huginn_clock_probe.py
```

浏览器检查使用可加载 Playwright 的 Windows Node 和 Edge。去掉 `ORIGIN_CLOCK_NODE=node.exe` 可只检查客户机及窗口描述。

以下命令使用宿主已有的 DeepSeek 凭据，**会产生真实 API 用量**。本次通过 Windows 解析 `api.deepseek.com`，将当次得到的 IPv4 以 `--resolved-ipv4` 参数传给代理，TLS 仍校验原域名。WSL 能正常解析时可直接执行

```bash
python3 scripts/huginn_deepseek_probe.py --live
```

[联机探针](../scripts/huginn_deepseek_probe.py) · [故障注入](../scripts/huginn_fault_probe.py) · [权限与恢复](../scripts/resilience_probe.py) · [时钟实验](../scripts/huginn_clock_probe.py)

本次使用的内核 SHA256 前缀为 `b204b3172ea2`，模板为 `e9f114ef8c03`。本地 `build/` 下的 `huginn-deepseek-report.json`、`huginn-fault-report.json`、`resilience-report.json` 及 `huginn-clock.json` 与这两份产物的完整摘要一致。重新运行会更新对应报告。
