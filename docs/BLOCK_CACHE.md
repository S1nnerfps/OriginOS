# N008D：事务块缓存

`internal/blockcache` 把固定容量的块缓存与 `internal/journal` 衔接。它已通过独立裸机 VirtIO 验证；主内核挂载与文件系统系统调用尚未接入。

## 容量与使用

```go
var cache blockcache.Cache // 裸机应静态声明，约193 KiB，不能放在陷入栈
status := cache.Open(device, superblock)
lease, status := cache.Acquire(block)
status = cache.Read(lease, offset, destination)
status = cache.Release(lease)

status = cache.Begin()
lease, status = cache.Acquire(block)
status = cache.Write(lease, offset, source)
status = cache.Release(lease)
status = cache.Commit() // 或 Abort
```

缓存固定 16 个 4 KiB 块、32 个同时有效的 lease，内置独立日志工作区。设备接口与 journal 相同，均为同步扇区读写和 Flush；沿用日志对原子512字节扇区和可靠 Flush 的要求。Open 先恢复已提交日志，再允许 Acquire，避免从尚未恢复的 home 读入旧数据。

调用方必须串行化所有缓存操作，并在整个 Begin→Commit/Abort 期间持有文件系统事务锁。当前没有内部自旋锁、阻塞等待队列或 SMP；容量不足返回状态，不会睡眠等待。不能绕过缓存同时修改它管理的块。

可缓存范围为 BitmapStart 到磁盘末尾。boot、superblock 和日志内部块不开放给缓存，避免其直接写入形成陈旧别名；超级块由挂载阶段单独读取。

## Lease 与替换

Acquire 对同一块复用数据，但每次返回独立、单调编号的 lease。Release 只释放这一次借用，重复释放或旧编号返回 StaleLease，不会偷走另一次借用。编号耗尽时停止发放，不回绕。lease 只属于生成它的 Cache，不可跨缓存使用；缓存也不能复制或重新清零后继续使用旧 lease。

Read/Write 复制字节，不公开可变内部切片，避免在 Release 后继续修改旧缓存页。offset 与长度须在一个块内；零长度操作可位于块末尾。Acquire/Read/Write 更新有界 LRU 排名，驱逐时跳过仍被借用或未提交的 dirty 块；无可用块返回 NoBuffers。排名在失效/替换后压紧，避免长期固定旧页造成年龄溢出。

## 事务行为

- Write 只在事务中有效，立即更新缓存供事务持有者读己写，不写磁盘。
- 不同脏块最多为 `min(16, JournalBlocks-1)`；超过限制返回 Full，失败写不改变内容。dirty 块即使没有 lease 也不可驱逐。
- Commit/Abort 要求全部 lease 已 Release，否则返回 Busy。
- Commit 把 dirty 内容交给日志，按已验证的持久化协议提交，成功后保留干净缓存以复用。
- Abort 不写磁盘，使全部 dirty 缓存行失效，再读取必须重新从磁盘获取原内容；保留其他干净行。
- 磁盘读取失败或日志失败会 poison 缓存，禁止继续发放或访问 lease。日志错误原因可由 LastJournalError 获取。调用者先确认底层 DMA 已停止，再建立新缓存恢复；错误返回不意味着提交必然未发生。

## 验证

`go test -count=1 -cover ./internal/blockcache` 覆盖缓存命中、独立 lease/旧编号/重复释放、引用与容量、1000 次固定旧页下的 LRU 替换、dirty 固定、读己写、Commit/Abort、I/O 失败和零分配。

按协作规则领取 V001 后运行 `scripts/virtio_probe.py`：第二次日志 guest 启动由 Cache.Open 完成重放，之后验证缓存命中不会重复 DMA 读取、重复 Release 不影响另一 lease、未释放 lease 时 Commit 被拒绝、Abort 重新读到原内容、Commit 在真实磁盘上形成预期字节，并在超过缓存容量的替换后重新读回提交结果。

宿主最终逐字节核对完整磁盘镜像，包括缓存提交的新 home/log 字节、Abort 不应遗留的字节和其他未修改区域。记录见 `build/virtio-journal-2.log`、`build/virtio-probe.json` 中的 `block_cache_transaction_guest` 和完整镜像检查。此验证不代表 inode/目录操作或主内核挂载已经完成。
