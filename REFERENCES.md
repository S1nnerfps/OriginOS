# OriginOS 引用与贡献说明

## 授权范围

| 内容 | 适用许可 |
| --- | --- |
| OriginOS 贡献者提供的内核、运行时适配层、用户程序、宿主工具、脚本、测试及构建配置 | [BSD-3-Clause 全文](LICENSE) |
| 本仓库的原创说明文档，包括 README、本文和各目录中的 Markdown 文档 | [CC BY-SA 4.0 全文](LICENSE-DOCS) |

文档建议署名为「OriginOS contributors，《OriginOS》项目文档」，附上[仓库地址](https://github.com/S1nnerfps/OriginOS)、所用版本和[许可链接](https://creativecommons.org/licenses/by-sa/4.0/)。改编时注明变更。文档中直接摘录的项目源代码沿用代码许可。外部规范、第三方软件、服务和许可证文本保留各自的权利与条款。

## 教学参照与实现范围

项目参考 [MIT 操作系统课程](https://pdos.csail.mit.edu/6.S081/2026/schedule.html) 中的 Unix 工具、系统调用和页表主题。参照内容及范围见[课程映射](docs/COURSE_MAPPING.md)。课程实验提供问题背景，本文列出的验证结果以 OriginOS 自有测试为准。

| 工程内容 | 项目实现与可核查入口 |
| --- | --- |
| RV64 内核 | [陷入汇编](arch/riscv64/platform.S)、[内存发现](kernel/memory.go)、[用户调度](kernel/runprocess.go) 与 [fork 只读页共享](kernel/family.go) |
| 文件与通信 | [OriginFS](internal/fs)、[重做日志](internal/journal)、[阻塞管道](kernel/pipes.go) 与 [Shell](programs/sh.c) |
| 预测态原型 | [Huginn](programs/huginn.c) 选择能力并核验计划，[内核](kernel/relay.go) 限制专用通道访问，[宿主程序](cmd/huginn-online) 转发推理请求并交付数值窗口 |

[工具链记录](docs/TOOLCHAIN.md) 说明了前期对 [CaveOS](https://github.com/S1nnerfps/CaveOS) 的工具链调查。当前构建使用 TinyGo 的汇编和链接工具。项目以人工智能工具辅助编程、测试与文档整理。运行时可选的 DeepSeek 在线服务与开发阶段的辅助工具分别使用。

## 协议和技术资料

| 来源 | 在项目中的用途 |
| --- | --- |
| [RISC-V 特权架构](https://docs.riscv.org/reference/isa/priv/machine.html) 和 [PLIC 规范](https://github.com/riscv/riscv-plic-spec) | 特权切换、中断委派及外部中断控制，见 [时钟](docs/TIMER.md) 和 [UART](docs/UART.md) |
| [QEMU virt 平台](https://www.qemu.org/docs/master/system/riscv/virt.html) 和 [Devicetree 规范](https://www.devicetree.org/specifications/) | 模拟机配置、物理内存及保留区解析，见 [DTB](docs/DTB.md) |
| [ELF gABI](https://gabi.xinuos.com/elf/08-pheader.html) 和 [RISC-V psABI](https://riscv-non-isa.github.io/riscv-elf-psabi-doc/) | 程序头、段装载与调用约定，见 [ELF](docs/ELF.md) |
| [OASIS VirtIO 1.2](https://docs.oasis-open.org/virtio/virtio/v1.2/virtio-v1.2.html) | VirtIO MMIO 设备发现、队列和块设备请求，见 [驱动设计](docs/VIRTIO.md) |
| [DeepSeek JSON 输出](https://api-docs.deepseek.com/guides/json_mode/) | [宿主客户端](internal/huginn/deepseek) 请求结构化响应。密钥由运行者在宿主配置，仓库不分发模型权重或凭据。 |

## 外部构建与运行依赖

[Go](https://go.dev/LICENSE)、[TinyGo](https://github.com/tinygo-org/tinygo/blob/v0.40.1/LICENSE) 和 [QEMU](https://www.qemu.org/docs/master/about/license.html) 由使用者另行安装。版本和下载校验见 [setup.ps1](scripts/setup.ps1)。本次发布只提供源码和文档。分发编译产物前应核对实际链接的运行时及其许可要求。

这些条目区分设计参考、外部依赖与项目实现，无法替代逐段来源核查。后续引入第三方代码或文档时，请在对应文件保留原署名和许可，记录上游版本、使用目的、修改范围及相应授权。若以已有参赛作品为基础，还需列明基线及增量贡献。
