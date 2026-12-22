# 工具链

Windows 通过已有 WSL Ubuntu 构建和运行，所有新增工具放在 WSL `$HOME/originos-tools`，下载缓存在项目 `.tools`，不改系统 PATH。运行 `./origin.ps1 setup` 自动下载、检查 SHA256 并解压。

| 工具 | 固定版本 | 用途 |
| --- | --- | --- |
| Go | 1.25.4 linux/amd64 | Go 包分析、宿主测试 |
| TinyGo | 0.40.1 / LLVM 20.1.1 | RV64 裸机编译和链接 |
| QEMU | 10.2.1，Ubuntu `10.2.1+ds-1ubuntu3` amd64 便携包 | `virt` 硬件模拟 |

下载地址和 SHA256 固定在 `scripts/setup.ps1`。Go 使用 Google 官方分发；TinyGo 使用项目官方 GitHub release，并与 release API 中的 digest 对照；QEMU 使用 Ubuntu 官方包。QEMU SHA256 是本次下载内容的固定指纹。此 QEMU 动态链接宿主 Ubuntu 库，本次已在 Ubuntu 26.04 验证；其他 Linux 发行版应安装其原生 `qemu-system-riscv64` 并通过 `QEMU` 指定，不保证此便携包通用。

`scripts/build.py` 把仓库内的 `runtime/runtime_originos.go` 复制到本地 TinyGo 的 `src/runtime`。文件只在 `originos` tag 下启用，提供启动、UART、时钟读取、退出等最小平台接口。上游 qemu target 的运行时针对 RV32，直接用于 RV64 会遇到异常位宽及不支持的 defer，因此没有使用它。RV64 target 使用 medium code model，使内核可以链接到 `0x80000000`。

内核开启 `gc=none` 和 `scheduler=none`。动态分配会因缺少 `runtime.alloc` 在链接阶段失败；不能使用需要分配的标准库和 goroutine。普通 Go 的 `GOOS=linux GOARCH=riscv64 go build` 产物需要 Linux，不能替代此构建流程。

初始检查访问了 [CaveOS](https://github.com/S1nnerfps/CaveOS)，该仓库提供 `riscv-gnu-toolchain` 源码子模块；本机也存在相应源码和 RISC-V GCC。当前交付使用 TinyGo 附带的汇编器和链接器，无需重新编译 GNU 工具链，也未复制 CaveOS 的内核代码。

运行参数使用 `-display none -audiodev none,id=noaudio -serial stdio`。这是为了避免便携 QEMU 加载本机其他版本的图形/音频模块。单 hart、128 MiB、无 BIOS 是当前固定硬件合同。使用 `shutdown` 关闭 QEMU。
