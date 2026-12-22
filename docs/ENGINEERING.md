# OriginOS 工程规范与源码导读

从项目根目录开始阅读。先在用户态找到触发操作的命令，再跟踪系统调用、内核中改变的状态以及失败时的清理路径。下文的函数名称可以直接在源码中搜索。

## 从实验现象定位实现

| 要解释的现象 | 源码入口 | 检验方法 |
| --- | --- | --- |
| 为什么第一个正式用户进程是 PID 1 | [main](../kernel/main.go) 在设备初始化后执行自测。[bootUserspace](../kernel/userboot.go) 检查进程槽与描述符均已清空，再重建进程表并登记回收者。 | 启动出现 `Starting disk /sbin/init as PID 1` 后，应进入 `huginn>`。缺少 init 时进入内核监视器。 |
| 为什么时钟中断不能跳过一条指令 | [陷入汇编](../arch/riscv64/platform.S) 保存寄存器和四个控制状态寄存器。[handleProcessTrap](../kernel/process.go) 只对用户 ecall 前移 EPC，定时抢占保留原 EPC。 | 对照 [testPreemption](../kernel/process.go) 与 [runUserProcesses](../kernel/runprocess.go)，分别跟踪抢占和主动让出。 |
| 为什么 fork 后可共享代码、不能共享可写栈 | [copyForkImage](../kernel/family.go) 验证只读页的归属，保留引用，可写页单独复制。[release](../kernel/process.go) 到最后一个引用才恢复内核别名的写权限。 | 查看 [共享前后的页数对照](PERFORMANCE.md)，再检查 fork 中途失败时父进程的页和寄存器。 |
| 为什么 exec 失败后旧程序还能继续 | [captureExec、prepareELF 和 replaceELF](../kernel/exec.go) 分别复制参数、构造候选映像和替换进程资源。提交前失败只释放候选映像。 | [内核验收](../scripts/kernel_accept.py) 包含无效 ELF、缺失程序及其后的正常命令。 |
| 为什么读者可能等不到 EOF | [Shell](../programs/sh.c) 在等待前关闭父进程两端。[管道表](../internal/pipe/pipe.go) 在缓冲区为空且没有写者时返回 EOF。 | 在调试 Shell 执行 `gen | check`，检查 `STREAM640 OK` 与运行前后的 `ps`。 |
| 删除文件后旧描述符为什么仍有效 | [closeRegular](../kernel/files.go) 在最后一个打开引用释放后检查孤立 inode。删除路径和释放打开对象发生在不同时间。 | [文件探针](../scripts/file_probe.py) 覆盖删除、同名重建、关闭和重启。 |
| 在提交记录落盘后中断怎么办 | [Commit 和 install](../internal/journal/journal.go) 先持久化重做记录，再安装目标块。恢复期间重复安装相同内容是安全的。 | [日志说明](JOURNAL.md) 区分宿主故障模拟、VirtIO 中断探针和设备原子写假设。 |

## 追踪一条 Huginn 请求

客户机入口是 [programs/huginn.c](../programs/huginn.c)。宿主 Go 包与客户机共享部分协议和概念，调试时要区分两个执行环境。

1. `$h show the release note` 由 `read_note` 限定路径并直接打开文件。`$h list demo files` 经 `list_demo` 启动磁盘上的 `/bin/ls`。统计进程开销时应分开测量。
2. 复杂的 `$h` 请求和 `$o` 生成请求可以共用在线通道，但解码时要保留原始模式。允许外发、允许调用某项本地工具、允许执行有副作用的操作是三个不同的判断。
3. [relayCall](../kernel/relay.go) 根据加载时取得的角色控制设备访问。普通子进程不继承 Huginn 的通道权限。先验证同次启动下的正常请求，再用 `relay-check` 验证拒绝路径，避免将设备离线误判为权限有效。
4. [客户机协议](../programs/huginn_relay.h) 使用有界缓冲区。超长但边界可信的响应需要排空。读取中断导致帧边界丢失时，应停用流，避免把上一条响应交给下一条请求。
5. [数值窗口](../internal/huginn/generated/window.go) 校验字段、标识符和公式字符范围。验收时还应校验行为，例如给定输入后求导结果是否正确。能打开窗口无法证明具备实时刷新能力。

当前调度器负责选择可运行进程。`gen | check` 的进程组合由 Shell 写明。预测态自动规划流水线和一般性的死锁检测仍是研究目标。

## 修改代码时要保留的约束

- **接口与内存**　用户指针通过 [vm.Space](../internal/vm/vm.go) 访问。跨页复制可能只完成前缀。检查失败后不要提前推进管道读指针、文件偏移或代理消费位置。避免让借用静态缓冲区的字符串越过下一次写入。
- **调用约定**　修改系统调用时同时检查 [ABI 编号](../user/abi.h)、[汇编封装](../user/syscall.S) 和内核分派。调度事件值与系统调用号各自独立。修改陷入帧时同步核对寄存器偏移和 Go 布局。
- **并发与回滚**　注明谁持有资源、何时转移所有权、哪一步之后不能再回退。唤醒后重查条件。当前临界区依赖单 hart 和 S 模式串行执行，屏蔽本核中断不能提供多核互斥。
- **注释与来源**　新增接口注明输入界限、返回值、所有权和失败语义。内联注释解释关键顺序及其原因。保留 Go 构建标签、编译器指令和上游版权声明。引入外部实现时在对应位置注明项目、版本、来源与授权，并在设计文档说明增量工作。

## 格式与检查

编辑器默认值见 [.editorconfig](../.editorconfig)，Git 检出规则见 [.gitattributes](../.gitattributes)。Go 代码采用 gofmt。C 和 Python 使用四空格缩进。保留 Makefile 的制表符和 Markdown 行尾硬换行。

在 WSL 的项目根目录执行以下只读检查。脚本扫描指定源码目录中的 Go、C、头文件、汇编、链接脚本、Shell、Python 和 JavaScript，包含新增文件，跳过符号链接。它检查 UTF-8、LF、末尾换行、行尾空白以及 Go 格式。不会自动重写文件。

```bash
source scripts/env.sh
python3 scripts/check_source.py
git diff --check -- .
git diff --cached --check -- .
```

按改动选择回归。格式检查不能替代行为测试。

| 改动范围 | 验证入口 | 能覆盖的边界 |
| --- | --- | --- |
| Go 独立包 | `bash scripts/test.sh` | 宿主模块测试，包括进程表、页表、文件和代理逻辑 |
| 用户程序 | `bash programs/test.sh` | C 宿主测试及 ASan、UBSan，无法证明 RV64 陷入正确 |
| 内核、汇编、ABI 或跨模块集成 | `bash scripts/verify.sh` | 重新构建、宿主测试和 QEMU 验收，在线部分使用离线替身 |
| 真实推理或浏览器交互 | [手动体验](MANUAL_TEST.md) | 需要独立体验盘，外发前确认范围与费用，记录输入和实际交付结果 |

维护者在带有本地 AGENTS.md 和任务看板的共享目录构建或完整验收前，按协作规则领取 V001。独立克隆可直接按上表验证。交接记录要区分宿主测试、QEMU、模拟服务与真实请求。保留构建摘要和复现命令，公开前排除本地凭据、个人磁盘与敏感日志。
