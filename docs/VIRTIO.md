# N008A：VirtIO 块设备驱动与独立裸机验收

`internal/virtio/block.go` 实现现代 VirtIO MMIO v2 块设备同步轮询驱动，仅在 `originos` 构建标签下启用。使用 RV64 volatile 与 I/O fence、split virtqueue 和一个固定 bounce buffer，不依赖 goroutine、GC、Go 堆分配或现有内核进程接口。

本任务可以和 N006 进程集成并行，因此通过 `probes/virtio` 独立 M-mode ELF 验证，不修改主内核 `kernel/arch`。这证明了真实硬件协议路径；主内核尚未挂载磁盘或文件系统，B4/N008 仍未完成。

## 驱动接口

```go
var device virtio.Block
// workspace: 至少4096字节，起始物理地址按4096对齐。
status := device.Init(mmioBase, workspace, monotonicClock)
status = device.ReadSector(sector, buffer512, timeoutTicks)
status = device.WriteSector(sector, buffer512, timeoutTicks)
status = device.Flush(timeoutTicks)
status = device.Reset(timeoutTicks)
```

- 协议扇区固定 512 字节，容量以扇区计；读写缓冲区长度必须恰为 512。提交前检查容量边界，拒绝只读设备上的写入。
- 只支持 MMIO v2 和 `VIRTIO_F_VERSION_1`，可选协商 RO 与 FLUSH，不支持 legacy v1、PCI、packed ring、间接描述符、多队列、IOMMU 或非一致性 DMA。
- 队列大小固定 8，只有一个同步请求在途：请求头→数据→状态。FLUSH 没有数据描述符，sector 为 0；不支持 FLUSH 的设备返回 Unsupported。
- `monotonicClock` 不能分配或阻塞，返回单调递增 uint64 tick。请求/Reset 的超时由调用者传入，使用无符号差值应对计数回绕。Init 的重置观察上限固定为 10000000 ticks，当前 QEMU 10 MHz 时钟下为一秒。
- `Init` 不能覆盖正在使用或失败后尚未 Reset 的实例；Reset 必须观察设备状态清零，才会释放驱动对工作区的引用。`Capacity/ReadOnly/HasFlush` 应在 Init 成功后使用。

## DMA 与并发契约

调用者必须提供连续、固定驻留、可写且 **虚拟地址等于设备可见物理地址** 的工作区。驱动把其地址直接发布给设备。当前探针 M-mode 无分页，满足该条件；未来 S-mode 集成应从物理页分配器提供恒等映射页，并保证其生命周期。用户传入的数据地址不直接作为 DMA 地址，数据经固定 bounce buffer 复制。

工作区前 4 KiB 布局为 descriptor@0、avail@0x100、used@0x200、header@0x300、status@0x320、512 字节 bounce@0x400，其余保留。必须由调用者串行化设备操作；驱动不提供锁、等待队列、异步取消或中断回调。

可用环发布与 notify 前有 fence；完成时检查 used idx、描述符 ID、写入长度和状态字节，再复制读结果。轮询模式请求抑制队列通知，并确认残留中断状态。Timeout/设备失败会禁止后续提交，但 **FAILED 不代表 DMA 已停止**：工作区必须保留，直到 Reset 成功。不得在超时后直接释放工作区或把它分配给其他用途。

## 可复现验证

先按协作规则领取 V001，再执行：

```bash
source scripts/env.sh
python3 scripts/virtio_probe.py
```

脚本构建独立 `build/virtio-probe.elf`；标签仍启用 gc=none，隐式堆分配会导致链接失败。它只创建/重建自己的 `build/virtio-probe.img`（1 MiB），不访问用户已有磁盘，也不覆盖 `build/kernel.elf`。

测试运行九次真实 QEMU：

1. 现代可写设备：读取已知初始扇区，40 个扇区依次写入再读回，跨过多轮队列环绕，执行 FLUSH；检查越界、错误缓冲区长度和非法超时拒绝，验证 Reset/reinit 后仍能读。
2. 同一磁盘重新以现代只读设备启动：拒绝写入，并逐字节核验上次启动写入的 40 个扇区。宿主还确认磁盘没有变化。
3. legacy v1 设备：明确返回 Unsupported，未建立 DMA 队列；宿主确认磁盘没有变化。
4. N008B 扩展：生成独立 OriginFS 空镜像，裸机通过 DMA 读取并校验超级块、根 inode 与根目录，宿主确认文件未变。此场景是元数据读取验证，尚非主内核挂载；格式和工具见 [DISK_FORMAT.md](DISK_FORMAT.md)。
5. N008C 扩展：日志 payload 与提交记录已 Flush 后停止 guest，宿主确认提交记录已持久化而 home 块仍未改变。
6. 重新启动 guest，由日志模块读取、校验并重放，宿主逐字节核对整个镜像；假设与边界见 [JOURNAL.md](JOURNAL.md)。
7. N008E扩展：使用独立填充的镜像运行只读Mount、嵌套路径查找、跨直接/间接块读取与EOF检查，宿主确认镜像哈希不变；见 [FILESYSTEM.md](FILESYSTEM.md)。
8. N008F扩展：真实创建目录/文件、写入直接及单间接块、跨块覆盖；宿主独立解析inode并逐字节核验数据。
9. 重启后完整读回，删除文件/空目录，验证inode与位图回收、重新分配清零；记录`virtio-fs-write-{4,5}.log`。

宿主把可写启动后的 **完整镜像** 与预期字节比较，包括不应改变的其他扇区。因此验收包含设备 DMA 和落盘内容，不依赖单独的串口成功标识。结果记录在 `build/virtio-probe.json`、`build/virtio-writable.log`、`build/virtio-readonly.log`、`build/virtio-legacy.log`、`build/virtio-originfs.log`。

尚未注入设备永不完成、损坏 used ring 或实际后端 I/O 错误，这些处理分支当前没有故障注入验收。多请求并行、IRQ 完成、缓存、文件系统和崩溃恢复仍是后续工作。

协议参考 [OASIS VirtIO 1.2](https://docs.oasis-open.org/virtio/virtio/v1.2/virtio-v1.2.html)：设备初始化、MMIO、split virtqueue 和块设备章节。主内核接入时，应显式开启现代 MMIO（探针使用 `virtio-mmio.force-legacy=false`）并加入相应设备页映射。
