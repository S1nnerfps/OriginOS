# 无堆 DTB 内存发现接口

`internal/dtb` 是独立的宿主可测试解析器。N002 交付解析模块，N005 已保存启动参数中的 DTB 物理地址、验证可访问范围并接入真实 QEMU 启动；内存扣除、映射和验收见 [MEMORY.md](MEMORY.md)。

```go
tree, status := dtb.Parse(blob)
if status != dtb.OK { /* 停止初始化 */ }
ramCount, reservedCount := tree.Counts()
// 使用启动阶段固定数组；数组长度上限由接入方决定。
var ram [16]dtb.Range
var reserved [64]dtb.Range
nr, ns, status := tree.Discover(ram[:], reserved[:])
// status == Capacity 时返回所需数量，不写输出。
// 成功后仅使用 ram[:nr] 和 reserved[:ns]。
_, _ = ramCount, reservedCount
```

所有长度均指 slice 的 len。Parse 完整校验后返回持有原始字节切片的 Tree；原 blob 必须始终有效且不可变，不能在 Parse 后修改或释放。解析和输出不做堆分配、不使用 unsafe、不读取 blob 中的物理地址。固定解析栈最多 32 层（包括根），超限报错；内部使用两个 16 层局部片段，适配 TinyGo 单个栈对象大小上限。Tree 零值无效，错误用枚举返回。

支持 v17 及声明兼容 v17 的新版 FDT，校验总长度、块边界/重叠/对齐、保留表终止、节点嵌套、属性顺序、字符串偏移和 NUL、token、reg 元组及 64 位范围溢出。每个节点子项的地址/长度 cell 数默认 2/1，不把祖先属性错误地逐级继承。用于内存范围时支持 1 或 2 个 32 位 cell；其他宽度显式返回 Unsupported。

输出包含根下按 memory 名称或 device_type 识别的启用 RAM 节点，以及 FDT reservation map 和启用的 `/reserved-memory` 直接子节点 reg。父节点禁用会禁用其子树。ranges 必须存在且为空，动态 size 保留区不能静态解析，返回 Unsupported；reusable 保留区仍保守保留。仅支持根下物理 RAM，不进行总线地址翻译。零长度范围不输出；重复/重叠范围保留原样，不合并、不排序、不做页对齐。输出顺序为 reservation map 在前，随后结构块中的静态保留区。

接入方必须先合并 RAM 并扣除**全部**保留区，再扣除内核 ELF 各段、启动/运行栈、页表、DTB 自身 `[dtbPA, dtbPA+tree.TotalSize())`、工具链运行时和设备窗口。DTB 未必把自身或内核记入 reservation map。可分配范围向内按页对齐、保留范围向外按页对齐，均需防止加法溢出。不要因输出 RAM 超过 16 MiB 就取消现有 allocator 的容量限制。

验证：`go test -count=1 -cover ./internal/dtb`；`go test ./internal/dtb -run '^$' -fuzz FuzzParse -fuzztime=10s -parallel=2`。测试含 1/2-cell 组合、多 RAM 范围、高于 4 GiB 地址、静态保留、禁用节点、逐字节截断、异常 token、边界变异、输出容量和零分配断言。这些是宿主算法测试；实际 QEMU DTB 和物理页分配安全性由 N005 验收。
