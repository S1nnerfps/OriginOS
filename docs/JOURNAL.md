# N008C：OriginFS 有界 redo 事务日志

`internal/journal` 提供可在裸机使用的无堆日志模块，依赖 `internal/diskfs` 的布局及调用方提供的同步扇区设备。当前已完成独立协议与恢复验收，尚未接入主内核挂载、文件系统锁或文件系统系统调用。

## 接口与生命周期

```go
var log journal.Log
var workspace [journal.MaxEntries * diskfs.BlockSize]byte
status := log.Open(device, superblock, workspace[:]) // 先恢复，再允许新事务
status = log.Begin()
status = log.WriteBlock(homeBlock, newBlock4096)
status = log.Commit()
// 尚未 Commit 的事务可 Abort；所有调用由单一调用方串行化。
```

设备实现 `ReadSector(uint64, []byte) bool`、`WriteSector(uint64, []byte) bool` 和 `Flush() bool`，扇区固定 512 字节。返回成功必须表示同步读写完成，不能把尚在使用调用者缓冲区的异步操作报告为完成。真实 VirtIO 适配示例在 `probes/virtio/main.go`。

一个事务最多覆盖 `min(JournalBlocks-1,32)` 个不同的 4 KiB 块，相同块重复写会替换已有暂存内容，不消耗新槽位。WriteBlock 复制内容到调用者提供的固定工作区，Begin/WriteBlock/Abort 不写磁盘。日志不支持并发、嵌套事务或事务期间读取覆盖视图；文件系统缓存须负责向读者提供尚未提交的新内容，其他读者的可见性由文件系统锁控制。

目标块必须位于 BitmapStart 到磁盘末尾，拒绝 boot/superblock/日志区域；允许事务更新位图、inode 和数据块。工作区最多 128 KiB，裸机应静态分配或明确分配固定页，不能将大数组放在 TinyGo 自动堆迁移的局部栈对象中。

## 磁盘协议

- block 2 的第一个扇区是提交记录，其余 3584 字节不使用。
- block 3 起依次存放完整的新块内容，最多 32 个。
- 提交扇区全零表示无已提交事务，旧 payload 内容可忽略。
- 非空头：0..7 为 `ORIGLOG1`，偏移 8 为 uint32 version=1，12 为 uint32 count，16..31 为零；偏移 32 起每项为 uint32 home block + uint32 payload CRC32。所有字段 little-endian；未使用区为零，偏移 508 为前 508 字节的 IEEE CRC32。

Commit 严格按以下顺序执行：

1. 写全部 log payload，然后 Flush。
2. 写一个提交扇区，然后 Flush。此后即使尚未安装 home，恢复也必须重放整个事务。
3. 写全部 home 块，然后 Flush。
4. 清零提交扇区，然后 Flush，才能开始下一事务。

**正确性依赖设备对单个 512 字节扇区写入的原子性，以及 Flush 的排序和持久性承诺。** 4 KiB payload/home 不要求原子写：未提交的 payload 可忽略，已提交的 home 由完整日志重放。该协议不承诺修复撕裂提交扇区、静默损坏或不遵守 Flush 的存储设备；CRC 异常时失败停止，不猜测“尚未提交”而清除日志。

Open 对头、count、目标范围、重复目标、保留字段和每块 payload CRC 全部验证后，才安装任何 home。重放后同样先 Flush home 再清除提交扇区，因此在恢复过程中再次中断也能从同一日志重试。

任一设备错误会 poison 当前实例，后续 Begin/WriteBlock/Commit/Abort 拒绝继续。特别是超时不意味着 DMA 已停止：调用方先停止并确认底层设备安全，再重新建立 Log/工作区并恢复。提交返回错误可能意味着事务已经持久提交，调用方不能直接当作“什么也没发生”重做外部操作。

## 验收与边界

宿主测试：

```bash
source scripts/env.sh
go test -count=1 -cover ./internal/journal
```

两个块的提交包含 38 个写扇区/Flush 操作。测试对每一步的执行前、执行后分别中断，在“仅 Flush 持久化”和“扇区可提前持久化”两种模型下恢复，共 152 种提交中断场景；结果必须是两个旧块或两个新块，不允许混合。另有 36 个恢复过程再中断场景、重复恢复、重复块合并、容量/状态边界、校验正确但语义非法的头，以及第二块 payload 损坏时不允许先覆盖第一块 home 的检查。正常事务另有零分配断言。

真实设备验证：按协作规则领取 V001 后运行 `python3 scripts/virtio_probe.py`。新增两次 QEMU 启动：第一次在日志数据和提交记录 Flush 完成后停止 guest，宿主确认提交记录存在且 home 仍未改变；第二次重新启动，让 Open 经真实 VirtIO DMA 重放并清除日志。宿主对完整磁盘逐字节核对，仅允许两个 log payload、两个目标块和探针控制扇区的预期变化。

停止点由测试设备结束 guest 执行，是“操作系统在持久提交之后停止”的受控验证，不声称做了物理断电或真实硬盘撕裂扇区实验。探针控制字节放在私有测试镜像的最后一个空闲扇区，不是公共磁盘格式字段。记录为 `build/virtio-journal-1.log`、`build/virtio-journal-2.log` 和 `build/virtio-probe.json`。

下一步需将日志接入块缓存与挂载代码，规定 inode/位图/目录操作的事务边界，再验证真实文件创建、删除和重启恢复。`mkfs -check` 只校验初始空镜像，不能用于检查已经产生日志 payload 或用户文件的文件系统。
