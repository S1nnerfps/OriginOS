# Sv39 用户内存访问契约

[`processSpace`](../kernel/process.go) 将当前进程的页表根及内核物理内存适配器交给 [`vm.Space`](../internal/vm/vm.go)。例如 [`exec`](../kernel/exec.go) 通过 `CopyInstr` 读入程序路径和参数，[普通文件读取](../kernel/files.go)通过 `CopyOut` 将数据送回用户缓冲区。

```go
space := vm.Space{Root: rootPhysicalAddress, Memory: physicalAdapter}
n, status := space.CopyIn(kernelBuffer, userVA)
n, status = space.CopyOut(userVA, kernelBuffer)
n, status = space.CopyInstr(pathBuffer, userPathVA)
mapping, status := space.Walk(userVA, vm.Read)
```

Root 是物理页表地址，不是 SATP 或内核虚拟指针。`Memory` 是调用方实现的可信适配器，提供 ReadPTE、Read、Write；包本身不使用 unsafe 或直接解引用物理地址。适配器必须验证整个物理请求位于允许的 RAM/已分配页内，拒绝 MMIO、溢出、失效页和不可访问页，再以恒等映射或受控直接映射访问。ReadPTE 读取 8 字节自然对齐小端 PTE。成功返回必须完成整个请求；失败可能有部分副作用，不能重试有设备副作用的操作。适配器自身也必须不分配；用真实内核适配器时应重新检查编译器逃逸和栈需求。

Walk 校验 Sv39 符号扩展、根对齐和 56 位物理地址、V、保留高位、W 必须伴随 R、非叶 U/A/D 为零、超页对齐，以及叶 U/R/W 和 A/D。只支持基础 Sv39，不支持 Svnapot/Svpbmt。读复制不接受 execute-only 页面，不依赖 MXR/SUM。写复制要求 D，读写均要求 A；本模块不自动设置 A/D、不处理 COW、不分配页。映射缺失、权限错误和物理适配器失败有不同返回码。

Walk 接受上下两个规范虚拟地址区间，前提是页表明确设置 U。进程若采用仅低半区的用户地址策略，应在系统调用层施加该限制。CopyIn/Out 在访问前检查完整范围的溢出和规范性，不允许跨越规范地址空洞。长度零且地址规范时成功，不需要页表映射。

CopyIn/Out 每次最多复制到下一个 4 KiB 边界，逐页重新检查权限，即使 leaf 是超页也如此。返回值 n 是错误前**完整完成**的字节数；不是事务操作，第二页出错不会回滚第一页。物理适配器在失败块内可能已改变数据，n 不包括该块；调用方不得把失败操作的数据当作有效系统调用输入，也不要重用未验证的输出。内核缓冲区应是可信且不与正在访问的用户区域别名的存储。

CopyInstr 返回包括终止 NUL 的长度。仅 `dst[:n]` 属于返回字符串，NUL 后的同页缓冲区也可能被写入；到达 NUL 后不检查下一页。满缓冲区且无 NUL 返回 Unterminated；空缓冲区也返回该错误。跨越规范地址边界/整数回绕仅在确实还需下一个字节时报告，因此边界最后一个字节为 NUL 时可成功。

调用方必须在**整个** Walk/复制期间禁止地址空间映射变化和页面释放/复用，而非仅保护单个 PTE 读取。单 hart 可由调度/中断策略保证，后续 SMP 需页表锁和页面生命周期保护。页表更新、sfence.vma、SATP 安装、进程调度、COW 异常处理属于接入层责任。不要通过设置 SUM 后直接读取未经验证的用户指针来代替适配器。

验证命令：`go test -count=1 -cover ./internal/vm`。测试包含非连续物理页跨页读写、只读和未映射第二页的部分失败、字符串跨页/NUL/长度限制、空洞和整数溢出、超页、异常 PTE、A/D、物理访问失败，以及 Walk/三种复制 API 的零分配断言。用户进程中的地址错误重试、页故障隔离及重启读回由 [文件与 TTY 探针](../scripts/file_probe.py)和[用户系统验收](../scripts/kernel_accept.py)在 QEMU 中检查。
