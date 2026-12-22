# 内存核心 API

该包只维护物理页的所有权和 Sv39 编码，不访问物理内存，不分配 Go 堆对象。
调用方须串行访问分配器，分配后自行清零物理页。页大小为 4096 字节，最多
管理 4096 页（16 MiB）；这是当前元数据容量，不代表机器的总内存上限。

```go
var pages mm.Allocator
status := pages.Init(start, end) // 严格页对齐，半开区间，不覆盖内核/栈/页表
pa, status := pages.Alloc()     // 用 status == mm.OK 判断成功，物理地址 0 合法
status = pages.IncRef(pa)       // 为共享/COW保留一个引用
status = pages.Free(pa)         // 释放一个引用，最后一个引用才回收
refs, status := pages.RefCount(pa)
stats := pages.Stats()         // Start/End/Total/Used/Free
```

`Init` 参数校验失败时不改变已有状态；成功调用会清空全部所有权，因此只应在
启动初始化时调用。错误状态是 `mm.Error` 数字枚举，`mm.OK == 0`。支持未初始化、
范围外、未对齐、重复释放、容量超限、耗尽及引用溢出检查。

`MakePTE(pa, flags)` 构造 Sv39 基础格式 PTE，检查物理地址对齐/56位范围、
有效位和非法权限组合。`PTEAddress`、`PTEFlags`、`PTELeaf` 为编码读取助手。
`Canonical(va)` 检查 bit 38 符号扩展；`VPN(va, level)` 提取三级索引。
`SATP(root)` 编码 ASID 为零的 Sv39 satp；写入 CSR 和 `sfence.vma` 由架构层负责。
`PTECOW` 使用第一个软件保留位，仅提供标记，不表示已经实现 COW fault 处理。

验证：`go test ./internal/mm`。测试覆盖整池耗尽与回收、引用计数溢出、无效输入
不破坏分配器、Sv39 地址边界、PTE 权限校验和 satp 编码。
