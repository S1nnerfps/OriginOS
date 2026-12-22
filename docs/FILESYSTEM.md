# OriginFS：读取与事务写入

`internal/fs.Volume` 将磁盘格式、事务日志恢复和块缓存接为可用文件系统。主内核已通过S-mode VirtIO挂载，并接入用户文件FD、目录和TTY系统调用。磁盘ELF与init/sh仍待下一阶段；尚无权限账户。

## 接口和挂载

```go
var volume fs.Volume // 静态实例，约201 KiB，不能放在小陷入栈
status := volume.Mount(device, sectorCount)
inode, status := volume.Lookup("/sub/file")
metadata, status := volume.Stat(inode)
n, status := volume.ReadAt(inode, offset, destination)
entry, status := volume.Entry(directoryInode, entryIndex)
```

device 是 `journal.Device` 同步扇区接口。Mount 先验证超级块 CRC、几何和实际扇区容量，再通过 Cache.Open 恢复已提交日志，随后检查元数据保留位、根 inode 及 `.`/`..`。因此“只读”指对外 API 不提供修改操作；如果磁盘存在待重放日志，挂载可能写回已提交事务。物理只读设备只在无需恢复时挂载成功。

当前最大 1048576 个 4 KiB 块（4 GiB）、65536 个 inode、每目录4096个条目、路径256字节。超出能力范围返回 Unsupported/InvalidArgument，不扩大内核静态工作区。挂载失败的实例不重试，调用方先处理底层设备，再使用新实例；不能复制或清零仍被使用的 Volume。

全部操作必须串行化，挂载后不能绕过Volume修改设备。读写共享同一缓存和事务边界；inode号不是持久打开文件句柄。

## 事务写入（N008F）

`Mount`保留只读API策略，修改方法返回ReadOnly；`MountReadWrite`显式开启写入，要求日志至少9块（至少8个payload槽）。调用方须保证底层设备可写并支持可靠Flush。已有日志仍在开放访问前恢复。

- `Create(path)`创建空普通文件，`Mkdir(path)`同时建立`.`/`..`并调整父目录链接数。要求绝对路径，叶子名不能为`.`/`..`，不接受末尾`/`；已有名字返回Exists。
- `WriteAt(inode,offset,src)`单次最多4096字节，可以跨两个数据块；支持覆盖和连续追加，不支持稀疏洞。每次调用用一个事务提交数据、位图、间接块和inode，成功返回完整长度；大写入由上层分块，不保证多次调用合为一个事务。
- 分配器从位图选择空闲块并完整清零，再建立直接或单重间接映射。inode从空闲槽选择，目录中的空槽优先复用，必要时扩展目录数据块。
- `Unlink(path)`删除普通文件或空目录，回收数据块、间接块与inode，调整父目录链接数；非空目录返回NotEmpty。普通inode有多硬链接时只减links（尚无创建硬链接API）。父目录数据区保留空槽，不收缩目录大小。
- 各操作中的普通错误通过Abort使脏缓存失效，不留下部分命名空间或分配位修改。日志I/O失败会Poison缓存，结果可能已提交；先停止使用旧实例/设备，确认DMA安全后重新挂载恢复，不能把错误直接当成未发生。

缓存16块和日志槽数限制单事务的不同脏块数量。极端碎片化大盘上，删除涉及过多位图页时可能因事务预算不足返回NoSpace并完整回滚；默认32MiB单页位图覆盖整个盘，直接/单间接文件删除已验证。`Truncate(inode)`可原子清空普通文件，保留inode身份及打开引用；尚无任意长度截断、rename、用户权限和磁盘inode代际持久身份协议。

`Unlink`适用于无打开引用的inode；主内核先查`internal/file.Table.HasInode`，有引用时调用`UnlinkOpen`，事务移除名字并保留links=0的inode。文件仍可由旧FD读写，同名新文件分配另一inode。最后一个引用关闭后调用`Reclaim`释放旧inode与数据。可写挂载在日志恢复后扫描并回收links=0的崩溃遗留inode；只读挂载不做孤儿清理。目录仅允许空目录删除。

文件对象表具有32个打开对象/128个唯一引用，FD每进程8个。独立open各自持有offset；dup/fork创建不同引用但共享同一offset，exec保留，exit关闭。目录FD以槽号记录游标，坏copyout不推进；常规read将Volume的EOF转换为短读/0，只有成功copyout才推进offset。TTY原始输入按需睡眠，用户态负责行编辑和回显。ABI见[SYSCALLS.md](SYSCALLS.md)。

## 元数据和块校验

Stat 校验 inode 编码/CRC、类型/大小/地址，以及地址在数据区内且位图标为已分配。未分配 inode 返回 NotFound，目录项指向未分配 inode 则视为 Corrupt。所有操作用后立即释放 cache lease。

读取支持12个直接块和一个单重间接块。间接区域首次被该次读取访问时，验证所有已使用间接地址的边界、分配位和重复/别名，拒绝指向自身或直接块的地址，未使用的间接表项要求为零。文件不支持稀疏洞。

这不是全盘 fsck：不扫描所有 inode 之间的块重复分配或整个目录树，也不在只读取直接区域时强制读取其尚未访问的间接表。数据块没有内容 CRC；元数据一致与普通文件内容完整性是不同层面的检查。

## 路径和读取语义

- Lookup 从根开始，只接受绝对路径；允许重复 `/` 和实际目录中的 `.`、`..`。名字按字节匹配，最多27字节，拒绝 NUL。尾随 `/` 要求结果是目录。
- Entry 可返回空目录槽（inode=0）；越过目录长度返回 EOF。`.` 必须指向本目录，`..` 必须指向目录，根的两者必须指向根。
- ReadAt 只读取普通文件，不把目录/设备当字节文件。跨块、直接→间接、非连续物理块都通过映射读取；不改变共享读偏移。
- 请求越过文件末尾返回已复制长度和 EOF；偏移已在末尾或更大返回0/EOF。零长度读取返回0/OK。存储或格式错误可能在已复制有效前缀后返回，调用者必须同时检查 n 和 status。
- 所有返回为固定枚举，不使用 fmt、动态字符串、map或堆分配。底层 cache/journal 错误可通过 LastCacheError/LastJournalError 辅助诊断。

## 验证

宿主测试使用含大文件、多级目录、非连续直接块和单间接块的镜像，覆盖全文件超过缓存容量的读取、跨块与EOF、路径、目录关系、损坏/未分配/别名块、错误容量及零分配。

`scripts/virtio_probe.py` 额外用 Python 按公开格式独立填充镜像（包含CRC），以只读VirtIO设备启动独立裸机探针。真实 Volume.Mount/Lookup/ReadAt 读取 `/sub/../large`、跨直接/间接边界的数据和 `/sub/tiny`，检查数据模式和EOF；宿主核验整个镜像哈希不变。它是文件系统API的实际磁盘验证，仍不是主内核用户态 syscall 验收。

只读证据为 `build/virtio-filesystem.log`、`build/virtio-probe.json` 的 `originfs_read_path_guest`/`originfs_read_path_image_unchanged`。

N008F宿主测试补充14块文件、跨块覆盖、目录跨块扩展、空间不足回滚、四个Flush边界中断后的命名空间恢复，以及分配回收/清零/零分配。真实探针合为九次QEMU：新增一次创建目录并写入13块文件，宿主独立解析inode/间接块并逐字节核验；再启动完整读回、删除、清零复用。记录为`virtio-fs-write-4.log`、`virtio-fs-write-5.log`；宿主确认位图恢复初始值、子inode归零、根links正确和提交扇区清空。

`scripts/file_probe.py`使用真正主内核和U-mode文件测试ELF，重启同一VirtIO磁盘两次，验证持久标记、用户FD/fork/dup共享offset、独立open、短读与EOF、坏指针不消费、打开删除/同名重建、目录游标、截断和资源回收。每次启动还执行TTY阻塞/坏copyout重试及完整自测。证据为`build/kernel-files-report.json`与`kernel-files-{0,1}.log`。宿主测试覆盖最后关闭、13块间接文件的崩溃孤儿回收和四个提交边界断电恢复。

下一步为磁盘ELF及init/sh，执行计划见[EXECUTION_PLAN.md](EXECUTION_PLAN.md)。
