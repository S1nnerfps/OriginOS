# 同一个 ls，换一个入口要多花多久

在 Huginn 中输入 `$h list demo files`，再进入调试 Shell 输入 `ls /demo`。两次都调用磁盘上的 `/bin/ls`，按顺序列出 `.`、`..`、`design-note` 和 `release-note`。本次只改变调用入口，目录内容保持一致。

## 实测

2026 年 12 月 23 日在 WSL2 的 x86-64 宿主上运行 QEMU 10.2.1，客户机为 virt / RV64、单 hart、128 MiB。关闭代理和图形设备。五次启动各用一张从同一模板复制的新盘，保留宿主缓存。

| 入口 | 有效样本 | 中位数 | P95 |
| --- | ---: | ---: | ---: |
| Huginn | 40 | 6.20 ms | 7.37 ms |
| 调试 Shell | 40 | 4.15 ms | 5.51 ms |

| 启动轮次 | 先测 | Huginn 中位数 / ms | Shell 中位数 / ms |
| ---: | --- | ---: | ---: |
| 1 | Huginn | 6.09 | 4.33 |
| 2 | Shell | 6.68 | 4.19 |
| 3 | Huginn | 6.26 | 4.07 |
| 4 | Shell | 6.13 | 4.16 |
| 5 | Huginn | 5.98 | 3.96 |

换过先后顺序，五轮中仍是 Shell 更快。两组总体中位数相差 **2.05 ms**。Huginn 需要识别请求，还多打印一行 `/bin/ls exited with status 0`。串口收发也在计时范围内，不能把这 2.05 ms 都算到意图识别上。

两边都创建了一个子进程，因而在这项任务中，预测态并没有省去 `ls`。若希望考察少启动一个用户程序能省下什么，可以把下一组任务换成读文件。Huginn 在自身进程中打开文件，Shell 则要启动 `cat`。比较前还要统一输出格式，Huginn 默认会把换行转义为 `\x0A`。

## 复查

在已配置工具链的 WSL 仓库根目录执行。基线会更新本机 `build/kernel-baseline.json` 和五份串口日志。

```bash
set -e
source scripts/env.sh
ORIGIN_PRESERVE_DISK=1 python3 scripts/build.py
python3 scripts/kernel_accept.py --baseline
```

[实验程序](../scripts/kernel_accept.py)在每轮中对每种命令先预热一次，再测八次。从发送命令前开始计时，直到下一个提示符返回。进入及离开 Shell 的时间另计。只有目录内容正确、各自的空闲页数、进程数、文件及管道计数恢复时，该轮才通过。

[原始数据](figures/dispatch.csv)中 `boot` 为轮次，`order` 为该轮执行顺序，`sample` 为本组序号。按 `operation` 分组，把 40 个耗时从小到大排列，中间两项的平均值为中位数，第 38 项为最近秩 P95。

| 产物 | SHA256 |
| --- | --- |
| kernel.elf | `f36c03885cdf602efee38092d3ca2a0a9a9d877e8d18cb25dc6b97445dffcab5` |
| rootfs-base.img | `1815162ba95eff077ca9d7080696f6f8ea3a03a58493577bcfb8ed06156df3ab` |

[回到教学实验](LABS.md) · [较早的只读页共享对照](PERFORMANCE.md)
