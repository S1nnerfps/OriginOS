# OriginFS 用户程序镜像

`cmd/mkfs` 通过实际 `fs.Volume`、块缓存和日志写入文件，默认生成 32 MiB OriginFS v1 镜像。`-add /磁盘路径=宿主文件` 可重复使用；自动创建父目录。输出路径已存在时拒绝覆盖。

在项目根目录的 WSL 环境中执行（共享构建产物须先领取 V001）：

```sh
set -e
source scripts/env.sh
go run ./cmd/mkfs -image build/originfs-boot.img \
  -add /bin/first=build/user-first.elf \
  -add /bin/second=build/user-second.elf \
  -add /bin/fork=build/user-fork.elf \
  -add /bin/pipe=build/user-pipe.elf \
  -add /bin/reader=build/user-reader.elf
go run ./cmd/mkfs -image build/originfs-boot.img -check \
  -add /bin/first=build/user-first.elf \
  -add /bin/second=build/user-second.elf \
  -add /bin/fork=build/user-fork.elf \
  -add /bin/pipe=build/user-pipe.elf \
  -add /bin/reader=build/user-reader.elf
```

导入完成后，重新以只读 Volume 挂载，逐字节读回全部指定文件，输出按目标路径排序的大小和 SHA256。源文件内容与几何参数相同时，参数顺序、源文件名和修改时间不影响镜像字节；导入源首先读入宿主内存快照。

`-check -add ...` 验证指定文件的类型、大小与内容，允许镜像另有其他文件；它不是全面 fsck。没有 `-add` 时仍为原来的空文件系统创建/检查模式，因此不能用不带 `-add` 的 `-check` 验证已填充镜像。

路径必须为规范绝对路径，名称每段最多 27 字节，路径长度上限以 `fs.MaxPath` 为准；拒绝重复目标和文件充当父目录。每次最多导入 64 个文件；实际容量还受每目录条目、inode 数、直接/单间接块和镜像空间限制。可写日志至少 9 块。失败时删除本次创建的不完整输出，原有文件不会被覆盖或删除。

主内核接入方式：将镜像挂为现代 VirtIO MMIO 块设备，使用同一 Volume 挂载接口读取 `/bin/*`。本工具只交付磁盘内容，不代表主内核已经实现磁盘 exec 或 init/sh。

验证：`go test ./internal/fsimage ./cmd/mkfs`，覆盖跨直接/单间接数据导入、空文件、嵌套目录、确定性、拒绝覆盖、坏路径/父文件冲突、源文件限制、耗尽清理和数据损坏检测。
