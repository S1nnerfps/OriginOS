# RV64 静态 ELF 校验与页面准备

N007A 的 `internal/elf` 是无堆静态映像解析器，本身不执行程序、不分配物理页、不处理重定位。N007D 已通过 `kernel/exec.go` 接入真实进程页表和 exec，使用内置静态 ELF 文件；文件系统路径读取仍待 N008。解析器契约如下，硬件接入见本文末尾。

## 接口

```go
image, status := elf.Parse(blob, elf.Policy{
    MinVA: 0x1000,
    MaxVA: userImageLimit, // 按页对齐，预先排除用户栈/保护页
})
// status 必须为 elf.OK；先检查 image.PageCount() 是否符合资源预算。
for index := 0; index < image.SegmentCount(); index++ {
    segment, _ := image.Segment(index)
    for va := segment.PageStart(); va < segment.PageEnd(); va += elf.PageSize {
        // 接入方分配 privatePage 并获得其可信内核映射，长度正好 4096。
        flags, status := image.Page(index, va, privatePage)
        // 成功后转换 ELF flags 为 PTE 权限并安装映射。
        _, _ = flags, status
    }
}
// 完整装载、建栈、同步指令缓存后，才可使用 image.Entry() 进入用户态。
```

`blob` 必须完整、持续有效且不可变，Image 持有它的切片。Page 的输出不得与 blob 或其他正在使用的内存别名。Policy 是按页对齐的低半区 Sv39 半开范围，最大上界可为 `1<<38`，零值无效。null 页、用户栈、保护页、内核保留区域等限制由调用方选择的 Policy 和装载器共同保证。

Segment 索引按 PT_LOAD 的序号计算，不是原始 program header 索引；其他元数据不会占序号。PageStart/PageEnd 返回覆盖该段的整页区间，只应用于成功解析得到且未被调用方改写的 Segment。Page 要求长度恰好 4096 的缓冲区、按页对齐且属于指定段的 VA。失败不写输出；成功先把整页清零，再仅复制段对应的文件字节，BSS、段前缀和末页填充均保留零，避免把同一文件中其他字节暴露给用户。

返回 flags 是 **ELF PF_X=1、PF_W=2、PF_R=4**，与 Sv39 PTE 编码不同。映射时显式转换 R/W/X，添加 V/U/A，若采用预设 A/D 策略则可写页设置 D。不要直接把 ELF flags 写入 PTE。映像代码页只读可执行，数据页可写不可执行；装载期间通过可信内核物理映射填充新页，不应为了复制而临时暴露用户 W+X 映射。

## 支持范围和拒绝策略

支持 ELF64、小端、当前版本、System V OSABI 0/ABI version 0、EM_RISCV、ET_EXEC、LP64 soft-float，可带 EF_RISCV_RVC。符合当前目标的 `lp64` 和 `rv64imac_zicsr_zifencei` 配置；不支持 ELF32、浮点调用 ABI、RVE/TSO 等额外 e_flags、ET_DYN/PIE、解释器、动态段、TLS、重定位执行或扩展 program-header 编号。最多 64 个 program header，固定 64 字节 ELF header、56 字节 program header。section header 不参与装载，不解析或验证它们的内容。

PT_LOAD 必须非空、文件长度不超过内存长度、地址落在 Policy 内、文件范围有效、对齐值为 0/1 或二的幂，且满足段对齐及 4 KiB 页偏移一致。拒绝所有溢出、未知权限位、无读权限段和 W+X 段。装载段必须按虚拟地址升序排列，**整页范围**不能重叠；即使段字节互不覆盖，但共用一页，也会拒绝。这是本内核的保守装载策略，需要用户链接脚本按页分隔不同权限的段。

至少一个 PT_LOAD，入口必须落在文件字节支持的可执行段内，不能位于 BSS、页填充或可写数据段。RVC 映像入口按 2 字节对齐，其他按 4 字节对齐。这不等于验证指令合法性；RISC-V attributes 等元数据不用于逐条确认程序指令扩展，实际非法指令需由进程异常路径处理。

PT_NULL 被跳过；PT_NOTE、PT_PHDR、PT_GNU_EH_FRAME、PT_RISCV_ATTRIBUTES 只检查文件范围，不解释其内容。PT_GNU_STACK 不得请求可执行栈，栈大小仍由内核固定策略决定。其他类型（包括当前不处理的 GNU_RELRO）返回 Unsupported。此实现有意支持受控的裸机用户链接输出，不能保证接受任意 Linux 可执行文件。

## 接入和失败回滚

先完整 Parse，再依据 PageCount 和空闲页预算决定是否分配。除用户数据页外还要预算页表、内核栈、用户栈和参数页。逐页分配、Page 填充、安装新地址空间映射；任一步失败都释放已分配页面并销毁新页表，保持旧进程映像不变。最终成功才提交新映像、替换入口和用户栈，执行架构要求的 TLB/指令缓存同步，再释放旧映像。不能在验证中途改写当前正在运行的地址空间。

本模块只规划 ELF 段；argv/envp、初始用户栈 ABI、ELF 文件读取、exec 的提交点、页所有权追踪、fork/wait 和退出清理都属于 N007。建议把页所有权清单独立于 ELF 段保存，供失败回滚与进程销毁使用。

## 规范与验证

格式依据：[gABI Program Loading](https://gabi.xinuos.com/elf/08-pheader.html)、[RISC-V ELF psABI](https://riscv-non-isa.github.io/riscv-elf-psabi-doc/)。当前内核额外施加上述 W^X、低半区、入口和整页不重叠限制。

宿主验证：`go test -count=1 -cover ./internal/elf`，以及 `go test ./internal/elf -run '^$' -fuzz FuzzParse -fuzztime=10s -parallel=2`。测试覆盖逐页内容（含 BSS/前后填充）、纯 BSS、非整页起始、多段元数据、逐字节截断、格式/ABI/对齐/溢出/权限/入口错误、用户上界和共享页拒绝、失败输出不变、零堆分配，以及 fuzz。这些宿主测试不覆盖硬件执行；真实 exec 证据见下节。

## N007D：真实 ELF 装载和 exec（已通过 QEMU）

`user/exec_first.S`、`user/exec_second.S` 经固定 TinyGo 0.40.1 自带的 clang/ld.lld 分别编译链接成独立 ET_EXEC。`user/user.ld` 显式划分按页分隔的 RX text、R rodata 和 RW data/BSS，入口为 `0x40000000`。不依赖额外宿主交叉 binutils。产物 `build/user-first.elf`、`build/user-second.elf` 经完整 ELF 字节内置到内核 rodata；构建记录在 `build/build-info.json` 的 user_images 字段中。

TinyGo 的汇编缓存不跟踪 `.incbin` 文件的传递依赖。因此 `scripts/build.py` 把每个 ELF 的 SHA256 写入生成汇编的输入内容，使 payload 变化必然令该汇编失效；链接完成还检查 `kernel.elf` 是否包含本次两个 ELF 的完整字节，防止旧用户程序被当作新程序验收。

装载器允许映像 VA `[0x40000000,0x41000000)`、最多 32 个用户段页，每进程所有自有资源上限 64 页（含页表、内核栈、用户栈）。逐页用 Page 清零并复制，显式转换 ELF 权限，所有无 W 段的内核物理别名也改为只读。用户栈位于 `[0x41001000,0x41002000)`，前一页不映射作为 guard；每次进入映像重置用户寄存器和 sstatus，SP 按 16 字节对齐。

启动 ABI 使用 a0=argc、a1=argv，argv 为用户栈内 64 位指针数组并以空指针结束；最多 4 个参数，每个至多 63 字节内容加 NUL。没有 envp、auxv、动态链接器或完整 Unix C 运行库。参数字符串和指针均复制到新地址空间；内核不会把 Go 指针或旧地址空间指针传给新程序。

测试 syscall a7=6 的 a0 为 NUL 结尾路径指针，a1 为 argv 指针数组。路径最多 31 字节内容，当前仅 `/elf/first`、`/elf/second` 两个真实内置源，以及用于失败测试的截断 `/elf/bad`。未知路径、坏指针、无终止字符串和超限参数返回 -1。路径来源是内核内置表，没有磁盘 open/read，也不具备文件系统命名空间语义。

N007E 另增 `user/exec_fork.S` → `build/user-fork.elf`，内置路径 `/elf/fork`。它实际验证 fork 后父子独立执行、wait 与子 exec 的组合；语义及硬件证据见 [PROCESS.md](PROCESS.md)。三个用户 ELF 均参与构建哈希及完整 payload 核验。

N007F 继续增加 `/elf/pipe` 和 `/elf/reader`，来自 `user/exec_pipe.S`、`user/exec_reader.S`。子进程 exec(reader) 后保留继承的管道和控制台 FD，再读取、输出、退出并由父 wait。当前五个用户 ELF 全部经独立链接和 payload 哈希/完整字节核验；最终 smoke 共 19 项，详见 [PIPE.md](PIPE.md)。

syscall 在原进程地址空间用 CopyIn/CopyInstr 完整捕获参数，再通过事件回到调度器栈。装载期间只改静态候选记录和新页表；旧映像继续保留。构造成功后，`Table.ReplaceResources` 检查当前 Running 身份与资源冲突，保留 PID/状态并提交新资源，安装全新用户帧，然后释放已不活跃的旧页面。成功不返回旧用户程序；失败保持旧 root/帧/PID，并回收候选页面。下一次进入用户态刷新 TLB 和指令缓存。当前单 hart 仅允许一个待处理 exec，静态构造区不能重入。

回收通过 64 位位图追踪所有只读别名，失败候选或旧映像释放前逐页恢复 RW/NX 并刷新 TLB，再交回分配器。测试将构造配额限制为 24 页，强制在 text/rodata 已建立保护后、data/BSS 尚未完成时分配失败，核对旧帧/root/PID 和空闲页数不变；这验证中途分配失败分支，不代表穷尽全机所有物理内存。

真实 first 程序逐字节验证初始 argv、读取初始化 data、遍历 8 KiB BSS 全零，再验证坏 path/argv/string 指针、未知路径、过多参数、未终止字符串及畸形 ELF 等 7 类失败，确认旧数据和 PID 保留。随后 exec(second)，旧程序若返回会失败退出；second 重新检查 argv/data/BSS、getpid、yield、write 和 exit(0)。内核核对同 PID、根页表替换、旧代码页释放及退出后所有页/槽回收，smoke 核对两个程序的真实输出顺序。

N007D 验证时上述命令全通过：7 个宿主包、17 项 QEMU 检查及启动/连续三轮 elf_exec，QEMU exit 0。N007E 增加 fork/wait 后为 18 项，N007F 管道与最小 syscall 库接入后为 19 项。当前产物为五个用户 ELF、`build/user-syscall.o`、`build/kernel.elf`、`build/build-info.json`、`build/smoke.log`、`build/test-report.json`。磁盘 ELF 读取和常驻 init/sh 仍属于 B4 后续阶段。
