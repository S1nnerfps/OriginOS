# N008B：OriginFS v1 磁盘格式与 mkfs

`internal/diskfs/format.go` 提供无堆、显式 little-endian 编解码；`image.go` 仅在宿主构建中提供格式化和空镜像校验，避免把 os/io 引入裸机。`cmd/mkfs` 是宿主工具。该格式由 OriginOS 独立定义，借鉴 inode/目录/位图/日志分层，不与 MIT xv6 磁盘镜像兼容。

本任务定义格式与**空镜像**生成/验证。后续已交付独立redo日志、缓存和可写Volume，支持路径/创建/写入/删除，见[JOURNAL.md](JOURNAL.md)、[FILESYSTEM.md](FILESYSTEM.md)。主内核挂载、FD/syscall和通用fsck仍待实现；`mkfs -check`仍只用于初始空镜像。

## 布局

块大小固定 4096 字节，即 VirtIO 协议的 8 个 512 字节扇区。块号和 inode 号采用 uint32。布局由 `Layout(blocks,inodes,journalBlocks)` 计算，所有尺寸运算先提升到 uint64，验证后才转换为磁盘字段。

| 区域 | 起点与长度 |
| --- | --- |
| 保留启动块 | block 0，全零 |
| 超级块 | block 1，版本、几何及 IEEE CRC32 |
| 预留日志区 | block 2 开始，2..257 块；初始全零 |
| 块位图 | 日志后，ceil(totalBlocks / 32768) 块 |
| inode 区 | 位图后，ceil(inodes / 32) 块 |
| 数据区 | inode 区后，第一块用于根目录 |

默认 `8192 blocks / 128 inodes / 33 journal blocks` 生成 32 MiB 镜像，数据起点为 block 40。必须至少容纳根目录数据块。最多约 16 TiB 的字段容量是格式算术边界，不表示内核或工具已在该规模运行过。

## 超级块

固定占一个块。下表除 magic 外字段都是 uint32 little-endian；未使用区必须为零。解码除校验 CRC 外，还重算布局，拒绝重叠、越界和不一致字段。

| 字节偏移 | 内容 |
| --- | --- |
| 0..7 | ASCII `ORIGINFS` |
| 8 | version = 1 |
| 12 | block size = 4096 |
| 16 / 20 | total blocks / inode count |
| 24 / 28 | journal start = 2 / journal blocks |
| 32 / 36 | bitmap start / bitmap blocks |
| 40 / 44 | inode start / inode blocks |
| 48 | data start |
| 52..4091 | 保留，全零 |
| 4092 | 前 4092 字节的 IEEE CRC32 |

位图低位对应低块号，1 表示不可分配：全部元数据、根目录数据块以及超过磁盘容量的尾部填充位均设为 1。其余初始为 0。inode 分配计划通过 inode TypeFree 判断，当前没有单独 inode 位图；inode 0 始终保留。

## inode 与目录项

inode 固定 128 字节。偏移 0/2/4/6 是 uint16 的 type/links/major/minor；偏移 8 是 uint64 size；偏移 16 是 13 个 uint32 块地址（12 个直接块和一个单重间接块）；偏移 68 为 uint32 generation；72..123 为零；124 为前 124 字节的 CRC32。

类型 0/1/2/3 分别为空闲、普通文件、目录和设备。空闲 inode 的全部 128 字节为零，是唯一不附 CRC 的规范表示。已分配 inode links 必须非零；设备 inode 没有数据块；普通文件/目录块地址必须覆盖 size 所需的连续逻辑块，不支持稀疏洞。单重间接块最多容纳 1024 个 uint32 地址，因此 size 上限为 4243456 字节。

`ValidateInode` 检查已记录地址不指向元数据、不越界且无重复；本阶段不遍历间接块，也不证明整盘不存在跨 inode 共享块。generation 只是格式字段，尚未实现磁盘 inode 复用协议。

目录项固定 32 字节：uint32 inode 号和 28 字节 NUL 结尾名字，名字最多 27 字节，其余填零。名字按字节处理，允许非 ASCII，拒绝 `/` 与内嵌 NUL；inode 0 的整个目录项必须为零。初始 inode 1 为根目录，links=2，size=64，包含指向自身的 `.` 和 `..`。

## 工具与验证

在 WSL/Linux 中运行，若输出到共享 `build/`，按协作规则先领取 V001：

```bash
source scripts/env.sh
go run ./cmd/mkfs -image build/originfs.img
go run ./cmd/mkfs -check -image build/originfs.img
go test -count=1 -cover ./internal/diskfs
```

生成器用 O_EXCL 拒绝已有文件，不提供默认覆盖。它创建精确尺寸的零填充文件，写入超级块/位图/根 inode/根目录并 Sync，然后工具重新读回验证。`-check` 是空镜像验证器，会拒绝日志非空、非根 inode 已分配或根目录不同的镜像，不能用于校验未来已有文件的文件系统。

宿主测试覆盖布局溢出、跨位图块边界、尾部位、已知 CRC 测试向量、元数据损坏、文件长度、直接/间接边界、非法块地址、文件名、拒绝覆盖和编解码零分配。额外 fuzz 入口为 `FuzzSuper`。

`scripts/virtio_probe.py` 包含 OriginFS 元数据读取，以及 N008C 的持久提交后停止/重启重放场景，均通过真实 VirtIO DMA 运行，编译仍为 gc=none。元数据读取阶段确认镜像未变；日志阶段按预期逐字节核验修改。产物是 `build/virtio-originfs.log`、`build/virtio-journal-{1,2}.log` 和 `build/virtio-probe.json`；临时文件系统镜像在探针结束后删除，普通 VirtIO 测试镜像仍保留。

后续 N008 应先完成块缓存、事务/恢复协议及挂载验证，再实现路径、文件描述符和用户工具；L8 才增加双重间接块与符号链接。
