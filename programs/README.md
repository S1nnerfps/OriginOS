# 磁盘用户程序

这些程序使用无 libc 的 RV64 LP64 入口 `start.S`、静态 ET_EXEC 布局 `program.ld` 和 `../user/abi.h`。

- `init.c` 从 PID 1 fork/exec `/bin/huginn`，收养孤儿并等待子进程，Huginn 退出后延迟重启。
- `huginn.c` 提供 `huginn>`、固定英语指令、`/demo` 笔记预览、状态查询与同步 fork/exec/wait 分派。
- `sh.c` 是经 `$s debug shell` 启动的调试 shell。它支持输入编辑、四参数命令与一条双进程管道。退出后返回 Huginn。

在 Huginn 输入 `exit` 或 `$s exit` 会进入关机确认。输入 `$s restart session` 会结束当前 Huginn 进程并由 init 重启。
- `tools.c` 按 argv[0] 分派 ls、cat、echo、write、append、mkdir、rm、args、gen、check、fault 和 orphan。
- `common.h` 提供文本处理和按 64 字节调用上限分批写入的包装。

在 WSL 从项目根目录运行独立宿主测试、RV64 构建和 ELF 校验：

```sh
set -e
source scripts/env.sh
bash programs/test.sh
output="$(mktemp -d)"
python3 programs/build.py --output "$output"
go run ./programs/checkelf "$output"/{init,huginn,sh,tools}.elf
```

ASan/UBSan 测试覆盖固定路由、路径约束、控制字节转义、预览边界、长行恢复、调试 shell 语法和管道失败清理。真实磁盘导入和 TTY 分派经 `scripts/kernel_accept.py` 验收，完整入口为 `.\origin.ps1 verify`。启动、调试和磁盘保留方式见 [项目 README](../README.md)。

## QEMU 客户机显示

`ORIGIN_DISPLAY=1` 为客户机挂载可选的 480×320 RAMFB。宿主装有 QEMU GTK 显示后端时，可在 WSL 用 `ORIGIN_DISPLAY=1 ORIGIN_DISPLAY_BACKEND=gtk bash scripts/run.sh` 启动。显示程序需要当前镜像模板中的 `/bin/display`。

在 `huginn>` 输入 `$s display`，然后在原串口终端按 Tab 切换焦点、按 Enter 确定、按 q 退出。程序占用显示和当前串口输入，返回后 Huginn 继续接收指令。客户机的用户态绘制经内核校验所有权和矩形边界。默认启动仍使用文本终端。[QEMU fw_cfg 规范](https://www.qemu.org/docs/master/specs/fw_cfg.html)

连接支持结构化草稿的离线代理后，输入 `$o draft a calculator window`，按提示输入 `yes`。收到计算器草稿后，输入 `$s open draft` 启动本地预设。可用 Tab 和 Enter 操作控件，也可直接输入数字和 `+-*/=`，按 c 清零，按 q 返回 Huginn。结果为整数，除零或超出 ±999999 时显示 ERROR。

草稿读取本地主题。显式 `$o window theme=dark -- draft a calculator window` 优先，其次使用启用的工具或全局偏好；`light` 选择浅色，其余取深色。同意请求时可只输入 `yes`，主题仍在客户机应用。草稿随 Huginn 会话结束而清除。

`scripts/huginn_display_probe.py` 在独立测试盘上使用离线代理回包，校验草稿同意和显式打开，通过 QMP 核验计算器像素、焦点和计算结果，并检查退出后的资源基线。结果保存在 `build/huginn-display.json`，画面为同目录下的 `huginn-display-*.ppm`。DeepSeek 在线会话还可生成在宿主画面页运行的数值窗口。[手动体验](../docs/MANUAL_TEST.md)
