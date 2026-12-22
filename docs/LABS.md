# 从一条命令看到内核

在同一个 QEMU 客户机里做四个实验。前三个共用一张新盘，第四个使用离线代理。预计 30 至 45 分钟，不需要模型密钥。

## 准备

在仓库根目录打开 PowerShell，确认 WSL Ubuntu 和项目工具链可用。首次安装见 [README](../README.md#构建运行和验收)。为了能在重启之后读到刚才写入的内容，请在同一个 PowerShell 窗口完成前三项。

```powershell
.\origin.ps1 build
$lab = Join-Path $PWD ("build\lab-" + [guid]::NewGuid() + ".img")
.\scripts\manual.ps1 -LocalOnly -DiskPath $lab
```

最后一条命令会从模板复制一张独立盘。请保留变量 `$lab`，记录其值。后面代码块中的 `huginn>` 和 `origin$` 是用来辨认当前位置的提示符，输入时略去。

## 一　Shell 在哪里运行

```text
huginn> $h show the release note
huginn> $s status
huginn> $s debug shell
origin$ mem
origin$ ps
```

记下两次的空闲物理页和进程数，暂时留在 Shell。进程数应从 2 变成 3。查阅 [init.c](../programs/init.c) 和 [huginn.c](../programs/huginn.c)，找出谁在等待谁退出。若 Shell 替换了 Huginn 的进程映像，进程数还会增加吗？

用两次空闲页数之差乘以 4 KiB，得到多开一个 Shell 后页池多占用的空间。页池只有 4096 页，不能用虚拟机的 128 MiB 直接减去剩余页数。

## 二　管道装不下全部数据怎么办

```text
origin$ gen | check
origin$ ps
origin$ fault
origin$ echo survived
```

1. 找到 `STREAM640 OK`。管道一次最多容纳 256 字节。如果先等待写者全部写完再启动读者，连续写入 64 字节的第几次会被阻塞？
2. 核对 `pipes=0`。在 [sh.c](../programs/sh.c) 中找到第二次 `fork` 后关闭两个描述符的位置。假如父进程只关闭读端，在下图中沿箭头找出不能退出的两个进程。无需实际把实验系统挂起。
3. `fault` 故意让子进程触发异常，应看到 `exited with status -15`。确认随后仍能输出 `survived`。这次故障结束了哪个进程？参见 [进程管理](PROCESS.md)。

![调度、管道和循环等待](figures/scheduling.svg)

## 三　关机以后能找回什么

```text
origin$ write /lab alpha
origin$ append /lab beta
origin$ cat /lab
origin$ exit
huginn> $s status
huginn> exit
confirm> yes
```

两行内容依次是 `alpha` 和 `beta`。回到 Huginn 后进程数应恢复为 2，空闲页和文件、管道计数应与实验一开始时一致。回到 PowerShell 后，只重复下面这一条启动命令。

```powershell
.\scripts\manual.ps1 -LocalOnly -DiskPath $lab
```

```text
huginn> $s debug shell
origin$ cat /lab
origin$ rm /lab
origin$ cat /lab
origin$ exit
huginn> exit
confirm> yes
```

首次读取应与关机前相同，删除后应看到 `cannot open file`。若第一次就找不到文件，先核对盘路径。正常关机后的读回只验证持久性。断电恢复由 [内核验收程序](../scripts/kernel_accept.py) 在另外的测试盘上验证。

## 四　发布时钟以后，谁知道它在走

```powershell
.\scripts\manual.ps1 -OfflineProxy
```

按终端给出的地址打开画面页。以下每条 `$o` 请求都在 `relay consent>` 后输入 `yes`。将页面放在前台两三秒，再发出第二条请求。

```text
$o draw a dynamic clock window
$o is it updating in real time?
$o plot CPU usage
```

观察秒针是否转动，核对终端是否收到 `reported consecutive ticks`。第三条请求应说明缺少实时数据源，原先的钟仍在走。关闭所有画面页，等五秒再问第二句，应得到 `Live updates not confirmed`。若始终未确认，检查是否打开本次启动的地址。最后在 Huginn 中输入 `exit` 并确认。

[预测态执行流程](figures/prediction.svg) 中的哪几条路径在本实验中用到了？为什么没有 API 密钥也能完成？

## 实验记录

| 观察点 | 应记录的内容 |
| --- | --- |
| 进入 Shell 前、进入后、退出后 | 三组页数、进程数及页数差换算结果 |
| 管道与异常 | 传输结果、管道计数、退出状态及下一条命令的输出 |
| 持久化 | 同一盘重启前后及删除后的三次读取结果 |
| 预测态 | 时钟走动时、请求未支持能力时、关闭画面后的三条反馈 |

附上实际串口片段，选一处与预想不同的结果，沿源码找到原因。继续做计时实验可参阅 [Huginn 与 Shell 对照](COMPARISON.md)。
