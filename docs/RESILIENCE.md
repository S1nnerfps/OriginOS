# Relay 权限、运行日志和 OriginFS 恢复

## Relay 权限

带 relay 的客户机只向当前构建对应的 Huginn 会话开放 relay 系统调用。内核核对 PID 1 启动的 `/sbin/init` 字节，并在该 init 的直接子进程首次成功执行 `/bin/huginn` 时核对 Huginn ELF 字节。子进程不会继承 Huginn 的 relay 访问，成功更换映像会重新计算权限。由调试 shell 退出后再启动的正常会话继续通过 init 获得访问。

若正在使用保留了用户文件的旧镜像，Huginn 仍可走本地命令。需要测试 relay 时，应使用当前构建模板的独立副本。宿主实测入口继续限定三个固定合成请求，每个最多一次。关机、诊断与账户权限仍按单用户开发环境管理。

## 正常运行日志

`.\origin.ps1 run` 或默认磁盘的 `bash scripts/run.sh` 会在 WSL 的 `$XDG_STATE_HOME/originos/runs` 保存 JSON Lines。未设置 `XDG_STATE_HOME` 时使用 `~/.local/state/originos/runs`。自定义磁盘可显式设置 `ORIGIN_RUN_LOG_DIR`，目录须由当前用户持有且权限为 `0700`。设为空值可关闭留存。

每次启动记录内核 SHA-256、用户进程故障、内核陷阱、已识别的存储故障、Huginn 重启、关机和退出状态。普通终端输出继续直接显示。日志只保留预定的诊断行，每次约 64 KiB 上限，保留最近 10 份并保护仍在写入的文件。宿主突然中止时，可使用此前已写入的事件；退出记录需要监督进程正常收尾。

## 备份与恢复

先正常关闭使用目标盘的 QEMU。在 WSL 仓库目录执行以下命令，按需替换路径。

```bash
source scripts/env.sh
python3 scripts/disk_backup.py backup build/originfs.img ~/originos-backup.originbackup
python3 scripts/disk_backup.py check ~/originos-backup.originbackup
python3 scripts/disk_backup.py restore ~/originos-backup.originbackup build/originfs-restored.img
python3 scripts/disk_backup.py inspect build/originfs-restored.img
python3 scripts/disk_backup.py extract build/originfs-restored.img /demo/release-note ~/restored-release-note.txt
ORIGIN_DISK=build/originfs-restored.img bash scripts/run.sh
```

备份保存完整镜像和 SHA-256 清单。还原校验通过后才发布新的镜像文件，现有目标路径会被拒绝。正式启动入口和备份工具使用 WSL 状态目录下的同一个协作锁；通过其他程序直接打开镜像时，操作者应先确保这些程序完全退出。磁盘仍由 QEMU 按原方式加锁。

`inspect` 验证可挂载性；`extract` 核查路径与文件元数据并导出仍可读取的普通文件。需要重放的已提交事务应用到内存覆盖层，源镜像始终以只读模式打开。完整目录树一致性修复和已删除文件找回超出当前工具范围。

## 验收

`.\origin.ps1 verify` 在独立临时盘运行 `scripts/resilience_probe.py`。结果位于 `build/resilience-report.json`，记录 relay 权限、实际启动故障日志、截断与轮转、新盘恢复启动的证据。探针使用离线代理。

`scripts/huginn_fault_probe.py` 使用 Go DeepSeek 适配器、宿主 relay 和 QEMU 客户机。环回 HTTP 替身提供额度限制、拒绝、服务不可用、超时和无效响应；每种错误后核对同一会话的页、进程、文件引用和管道，以及后续真实文件分派。

探针还关闭代理进程以制造实际断开，并在重启后的独立链路送入不受支持的协议版本。帧边界丢失或版本不兼容后，本次开机的云端分支停止使用该链路，本地文件、程序、调试 shell 和管道继续可用。重启客户机并建立正常链路后，验证已写文件和偏好仍在，且可执行新的代理计划。结果见 `build/huginn-fault-report.json` 及同名日志。
