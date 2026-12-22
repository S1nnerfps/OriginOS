# 无堆进程表与协作调度状态

N006A 提供 `internal/proc` 独立模块，作为 N006 的进程管理基础。模块本身不执行用户指令、不分配页、不安装 SATP、不切换 CPU 栈。宿主测试只验证状态机；内核接入及 N006/N007B/N007C 的真实 QEMU 证据见本文后半部分。

## 容量和句柄

`Table` 零值可用，固定 16 个槽位，适合在内核中静态声明全局变量。不要把整个表放入较小的陷入栈，也不要复制或重新清零一个已被外部引用的表。它不使用 map、切片扩容、goroutine、接口回调或物理指针。

`Handle{Slot, PID}` 标识一个表内的进程实例。PID 从 1 单调递增，达到 uint64 上限后拒绝创建，绝不回绕。释放后复用同一槽位会得到不同 PID；旧句柄在所有操作中返回 StaleHandle。句柄属于其原始 Table，不能跨表使用，也不是防恶意伪造的安全令牌。对外系统调用可使用 PID，句柄只在内核内部使用。

## 状态和调度

```text
Free --Alloc--> Embryo --Publish--> Runnable --Pick--> Running
                  |                    ^                |
                Abort                  +-----Yield------+
                  |                                     |
                  v                                    Exit
                 Free                                   |
                                                        v
Free <-----------------------Reap--------------------- Zombie

Running --Sleep(channel)--> Sleeping --Wake(channel)--> Runnable
```

Alloc 只占槽位，Embryo 不会被调度。内核应在此阶段分配并清零用户页、根页表、内核栈、保护页，构造用户映射及初始寄存器，再 Publish。失败可 Abort，先前自行分配的物理页仍须自行回滚；表不会自动释放它们。

Publish 接收 `Resources{RootPA, KernelStackBase, KernelStackSize}`。根地址为 4 KiB 对齐的基础 Sv39 物理地址；栈是按页对齐、大小至少一页的内核**虚拟**映射区间，不含保护页。栈顶也必须规范且不能溢出。已发布的进程（包括 Zombie）不得共享根页表地址或重叠内核栈虚拟区间。相邻区间可用。表不会验证这些地址真的已分配/映射、物理页彼此是否别名、用户 PC/SP 是否正确，接入方必须补齐这些检查。本阶段要求独立地址空间；共享地址空间可在将来明确扩展。

Pick 从上次选取之后的槽位开始轮转，跳过 Embryo/Zombie。全表最多一个 Running；已有 Running 时返回 Busy，无 Runnable 返回 NoRunnable。Yield 使当前进程重新 Runnable；Exit 使其成为携带 int64 状态的 Zombie。错误操作不改变状态；Get 返回快照，Current 返回当前句柄，Stats 返回各状态数量。

Frame/Context 仅允许借用 Embryo 或 Running 条目的内部存储。TrapFrame 为 36 个 uint64：X[32]、EPC、Status、Cause、TVal，与现有陷入布局一致。Context 为 RA、SP、S[12]，仅描述 RV64 被调用者保存寄存器，具体汇编是否适用于 TinyGo ABI 仍需 N006 实测。借用不跨越状态变化，尤其不能在 Abort/Reap 后继续使用；帧不是用户可访问的系统调用 ABI。

## 真实内核接入顺序

1. 使用单 hart 调度器栈和静态 Table。对所有状态操作及 Frame/Context 借用持有同一串行化保证；定时中断不直接修改 Table，U-mode 抢占由返回调度器后的路径完成。
2. Alloc 后准备物理资源和用户映射，利用 Frame/Context 写初始现场。Publish 成功前，资源全部由构建路径负责；成功后，由调度器按进程记录维护生命周期。
3. Pick 成功后获取 Frame/Context，由架构层安装目标 SATP、执行所需 sfence.vma、设置可信陷入栈并恢复用户现场。不能仅因 Pick 成功就声称已运行用户进程。
4. 用户 yield/exit 陷入后先保存全部用户现场/所需内核 continuation，再返回独立调度器栈，由调度器调用 Yield/Exit。表的状态变化必须与真实 CPU 当前执行者保持一致。重新进入调度器后再 Pick，不能在旧进程栈上回收它自身。
5. 进程确已停止使用、CPU/TLB 引用已解除时才 Reap。它一次性返回 Resources 和退出状态并清空槽位，调用方根据自己的页所有权清单释放用户页、页表、内核栈。Resources 不是完整物理页清单，不能只释放根页就宣称无泄漏。应立即完成清理再允许这些资源被新的 Publish 复用。

表模块提供 Sleeping/channel Wake、稳定父子关系及 WaitChild/ReapChild 元数据操作；时间、CPU 切换、状态 copyout 和实际资源回收由调用方管理。Reap 仍是内核内部清理接口，用户 wait 必须经过父子授权与状态复制。FD 表由内核 N007F 单独维护；SMP、锁、COW 和异步终止仍需后续扩展，不能无锁跨 hart 复用此表。

## 已执行验证

`go test -count=1 -cover ./internal/proc` 通过，语句覆盖率 100%。包括两个进程反复轮转且现场互不覆盖、16 槽位耗尽、Embryo 撤销、槽位复用清零、所有旧句柄访问拒绝、非法状态操作无副作用、栈/root 冲突和 Zombie 保留、PID 上限、零堆分配、5000 次确定性混合操作后的状态数量/单 Running 不变量，以及 TrapFrame/Context 的尺寸和字段偏移。

测试未运行 CPU 上下文切换，未证明 TinyGo 的实际调用约定、进程级内存隔离或物理资源回收。N006 应结合 `docs/USER_MEMORY.md` 接入通用用户复制，再通过真实 QEMU 行为与页分配计数守恒验收。

## N006 硬件接入（已通过 QEMU）

`kernel/process.go` 使用上述 Table，当前每个进程追踪最多 64 个自有物理页（N007D 扩容），分配失败时释放已准备的页并 Abort。N006 验证程序直接复制到每进程 RX 页，ELF 装载是后续 N007D 的独立路径。两个数据页在虚拟地址上连续，物理页独立；各任务使用相同的用户代码/数据/栈 VA。用户栈下方留一页保护区。

根页表的设备与内核 RAM 两个子树与内核共享（均无 U），用户子树和高半区内核栈子树独立。每个内核栈以非连续物理页映射为 64 KiB 连续高虚拟区间，前面一页不映射作为保护页。启动及调度器使用原内核栈；本阶段没有把启动栈改为保护栈。

`origin_process_enter(frame, stackTop, satp)` 在调度器栈保存 RA、s0–s11、gp/tp、sstatus 和 SATP，屏蔽 S 中断后安装目标页表，刷新 TLB/指令缓存，把完整用户帧复制到私有内核栈顶部，使用通用陷入恢复路径 sret。U-mode 陷入通过 sscratch 回到该私有栈；进入 Go 前重建可信 gp/tp。普通系统调用和中断在原进程帧恢复。yield/exit/用户异常保存用户帧后，由汇编恢复调度器页表和栈，再由 Go 更新进程状态及回收。没有挂起任意 Go 调用链，也没有使用 goroutine；Context 类型保留供后续内核 continuation 切换扩展。

真实进程使用最小测试 ABI：a7=1 write、2 getpid、3 exit、4 yield，a0/a1 为参数，a0 为返回值，错误为 -1。write 使用 `vm.CopyIn` 且限制每次 64 字节，完整校验后才输出，接受跨页缓冲区；getpid 返回当前稳定 PID。创建阶段使用 `CopyOut/CopyInstr` 准备并回读跨页消息，验证只读代码和保护页拒绝复制。旧的单任务微测试路径仍保留原 ABI/固定页校验，二者不应混为统一的正式系统调用层。

回收只在原内核根已恢复后执行；私有页表、用户页和内核栈页全部在自有清单中释放。代码页的共享内核物理别名先改回 RW/NX 并刷新 TLB，再交回 allocator，以便后续分配清零。共享内核页表不属于进程，绝不随进程释放。用户异常只终止故障进程；S-mode 非探针异常仍是内核致命错误。

已验收：两个任务各执行三轮 getpid、坏指针 write、跨页 write 和 yield；恢复后验证 caller/callee 保存寄存器及同 VA 的私有数据不被另一任务覆盖。跨页数据 VA 显式映射到不相邻的物理页。两轮测试分别验证双方正常退出，以及 A 访问 B 的物理内核别名时页故障、B 仍继续退出。每轮要求 8 次真实派发并检查空闲物理页数与进程槽位恢复。

验证命令（WSL）：`python3 scripts/build.py && bash scripts/test.sh && source scripts/env.sh && python3 scripts/smoke.py`。完整构建、全部五个宿主包及 QEMU smoke 均通过，退出码 0。`build/test-report.json` 的 cooperative_processes 检查启动自测，并在 kernel_selftests 内连续重跑三轮；每次包含两个阶段，每阶段核对真实 syscall 输出的 6 条 pA/pB 交替消息。轮转游标跨阶段保留，因此允许 A 或 B 首发。产物：`build/kernel.elf`、`build/smoke.log`、`build/test-report.json`。

N006 建立显式 yield 的单 hart 协作调度；定时抢占由 N007B 扩展，定时睡眠由 N007C 扩展。N006 自身的验证程序直接嵌入汇编；独立 ELF/exec 由 N007D 接入，fork/wait 由 N007E 接入，管道和正式用户态运行库留给后续阶段。

N007D 现已增加真实 ELF/exec 路径，沿用上述调度和回收机制，详细边界与硬件证据见 [ELF.md](ELF.md)。`Table.ReplaceResources` 只在当前 Running 进程上提交候选资源，不改变 PID、状态或帧；调用方随后安装新帧并释放旧资源。失败不改表，既有进程的内核栈 VA 可保持相同，但物理页和根页表均替换。宿主测试覆盖非法状态、冲突、帧/PID 保留和零分配。

## N007B：U-mode 时钟抢占（已通过 QEMU）

开启 `processPreemptEnabled` 的派发阶段，SSIP 若打断 U-mode，先清时钟通知并计数，再把完整用户帧保存至当前进程，使用与 yield 相同的汇编返回机制回到调度器栈。调度器把任务重新标为 Runnable，轮转至下一任务。sepc 保留被中断位置，不按 ecall 的规则加 4。S-mode 时钟仅计数，不在 Go handler 或任意内核调用中抢占；当前没有可挂起的内核调用链，也不允许中断 handler 内嵌套派发。

这是单 hart U-mode 抢占机制，开关当前由测试调度阶段管理，尚无常驻 init、可配置调度策略或内核抢占。时钟来源仍为 CLINT MTI 转 SSIP，计数不代表精确墙钟 tick。

硬件测试同时创建两个不调用 yield 的 CPU-bound 程序，各自用 rdtime 运行约 90 ms，保存 caller/callee 寄存器哨兵及同 VA 私有 PID。要求每个任务至少被时钟抢占 3 次、双方存活时真实交替派发，最终 exit(0)，物理页和槽位全部回收。纯计算期间没有模拟 yield 或 Go goroutine。新增 `preemptive_processes` smoke 检查，启动及连续三轮 test 均通过；全部旧隔离、串口、定时器、协作进程回归通过，QEMU exit 0。命令及产物同上。

## N007C：睡眠、channel 唤醒与空闲等待（已通过 QEMU）

`Table.Sleep(h, channel)` 只能把当前 Running 进程置为 Sleeping，清空 Current；`Wake(channel)` 把该 channel 上所有睡眠者置为 Runnable 并清空 channel，不影响其他 channel 或当前 Running 任务。channel 必须非零，是内核管理的身份值，不直接接受用户指针。Snapshot/Stats 可检查睡眠状态。Frame/Context 不允许在 Sleeping 状态借用。

Wake 不记录未来事件：先 Wake 再 Sleep 不会留下可消费的通知。调用方必须在同一串行化范围内检查等待条件并入队，唤醒后也应重查条件。单 hart 内核的定时睡眠在调度器栈屏蔽 SIE 后重查硬件截止时间，再 Sleep；期限已经满足就立即恢复 Runnable。时钟 IRQ 只清通知和计数，不修改进程表。调度器每次 Pick 前、在同一临界区检查全部期限，按各睡眠者的 PID 私有 channel 调用 Wake。因为硬件时间是持久条件，IRQ 在入睡前到达也不会丢失该期限。

新增测试 ABI a7=5：a0 为毫秒数，范围 0..1000，返回 0；0 不阻塞，超范围（含负值的无符号编码）返回 -1。正数请求保存用户帧和硬件截止时间，经汇编返回调度器后才转换状态。期限比较用有界时间差，支持硬件计数器回绕；最长请求 1 秒，依赖固定平台 10 MHz mtime。用户任务唤醒后在原 syscall 后继续，不保留阻塞中的 Go 调用链。

无 Runnable 且存在 Sleeping 时，调度器在屏蔽 SIE 下完成条件检查并执行 WFI，之后恢复中断使待处理通知得到服务，再重查期限。该顺序避免在“最后检查”和 WFI 之间消费掉唯一唤醒通知。局部 SSIE 和 M-mode 定时器保持启用；这仍是单 hart 合同，不能直接移植为 SMP 等待协议。没有给 UART 输入或块设备接入阻塞等待队列，也没有任意 channel 的用户态 wake 系统调用。

新增 `sleep_wakeup` 硬件验收：两个 U-mode 任务分别请求 20/35 ms，各三轮；用户指令用 rdtime 确认每次返回不早于要求时间，验证 caller/callee 保存寄存器和私有数据，并检查零/无效时长。每任务至少经历一次实际 Sleeping→Wake，全部请求完成；实际阻塞次数与唤醒次数相等，全部睡眠时确实执行 WFI，退出后页与槽位守恒。若请求在返回调度器前已到期，允许不入队。测试有 3 秒硬件进度期限和外部 QEMU 超时。

完整构建、全部 6 个宿主包、16 项 QEMU smoke 检查和连续三轮 selftests 通过，QEMU exit 0。`internal/proc` 新增多等待者/分 channel、重复和无效唤醒、睡眠状态非法操作、无分配及 5000 次混合操作不变量测试，语句覆盖率仍为 100%。命令和产物同上。

## N007E：eager-copy fork、阻塞 wait 与孤儿回收（已通过 QEMU）

`AllocChild(parent)` 只能由当前 Running 父进程预留 Embryo，父关系保存完整稳定 Handle，避免槽位复用后认错父进程。`WaitChild(parent)` 只检查，不清除 Zombie；有子但未退出返回 WouldBlock，没有子返回 NoChildren。`ReapChild` 检查当前父身份和子关系后才回收。父进程 Exit 时把所有未回收子进程的 Parent 清为零，由内核 reaper 暂代未来 init；子进程的资源不会在父退出时被直接释放。

测试 syscall a7=7 为 fork，无参数，父返回新 PID，子返回 0，失败返回 -1。内核在调度器栈新建根页表、私有带 guard 的内核栈，遍历当前支持的用户 root slot 1 中所有 4 KiB 叶，逐页复制完整内容并保持 R/W/X/U 权限，同时复制用户栈和完整陷入帧。父子从已越过 fork ecall 的同一用户 PC 继续，只有 a0 返回值不同。新子构造成功才 Publish、更新父返回值；失败恢复候选只读别名、释放所有新页并 Abort，不更改父映像或留下子进程。失败可能消耗 PID 序号，但不会复用它。

这是立即复制所有用户页的 fork，没有 COW，也不复制 Go runtime、活动内核栈或 continuation。只支持当前装载器构建的 root slot 1、4 KiB 用户映射，仍受每进程 64 页自有资源上限约束。N007F 已增加独立 FD 表，fork 按槽位继承管道的独立引用，exec 保留，exit 在 Zombie 前关闭；详见 [PIPE.md](PIPE.md)。

测试 syscall a7=8 为 wait-any，a0 为 4 字节状态缓冲区 VA（0 表示忽略），返回被回收子 PID，失败/无子返回 -1。状态为原始有符号 32 位退出码，不是 POSIX 编码的 wait status，也未实现 waitpid/WNOHANG。父亲没有 Zombie 子进程时，调度器在屏蔽 SIE 下完成子状态检查和 Sleep，保留待完成 wait；子退出在同一串行化合同下唤醒正在 wait 的父进程。唤醒后、重新进入用户态前重查条件。wait 与定时 sleep 均使用进程 PID 的私有 channel，但只按明确的 waiting/sleepArmed 原因唤醒，子退出不会提前唤醒定时睡眠的父亲。

状态通过 CopyOut 成功写入后才 ReapChild 并释放子页表、用户页和内核栈。copyout 失败返回 -1，Zombie 及其所有资源保留，父亲可再次 wait；跨页复制失败可能已写入部分状态缓冲区，遵循通用 CopyOut 的非事务语义。当前保留完整 Zombie 资源至 wait，因此不等待的父亲会占用容量；父退出后内核 reaper 会清理无父 Zombie，仍活跃的孤儿继续运行并在自身退出后回收。

独立 `user/exec_fork.S` ELF 验收三次 fork：第一个子改变私有 data、定时睡眠并 exit(42)，父等待后验证自身 data 不变，并从坏状态指针失败中重试成功；第二个子 exec(second)，父 wait 得到相同子 PID 和状态 0；第三个子在父 exit(0) 后继续睡眠并 exit(7)，由内核 reaper 清理。父还验证重复 wait 返回无子错误。内核先用 24 页配额强制 fork 中途失败，核对父帧、空闲页数及子关系不变。

N007E 验收时上述完整命令通过：9 个宿主包、18 项 QEMU 检查，fork_wait 启动及连续三轮重跑均通过，QEMU exit 0。内部断言全部 4 个进程退出、2 次授权 wait、1 次子 exec、真实父阻塞与孤儿回收，最后页数/槽位全部归还；外部 smoke 校验子 exec 输出后父进程才能输出。产物额外包含 `build/user-fork.elf`，其余内核/构建信息/日志和报告同上。

N007F 已通过真实 640 字节 fork/exec/pipe/wait 流水线，把完整 smoke 扩展为 19 项；能力、测试 ABI 和引用生命周期见 PIPE.md。最小用户调用库 `user/syscall.S`/`abi.h` 已由流水线实际使用。常驻 init、磁盘文件接口和 UART 阻塞读仍待 B4 集成。
