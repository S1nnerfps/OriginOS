# P022 / P026　Huginn 在断网时能听懂多少话？

假设我要看设计说明，忘了文件名，还把 design 敲成了 desgin。此前，Huginn 只能把这句话交给宿主代理规划。现在可以在客户机里先试着认一次。

在新模板的 `huginn>` 下逐行输入，看到 `confirm>` 再回答 yes 或 no。

```text
$s model on
$h FIND the desgin note
yes
$h 帮我看看发布说明
yes
$h list the demo files
yes
$s 看看系统状态吧
yes
$s 任务统计呢
yes
$s model
```

第一条查询会先给出 `Preview: read /demo/design-note`。选择 no 就到此为止。选择 yes 后 Huginn 用原来的文件读取接口取出内容。目录查询仍要启动 /bin/ls，下一次启动的页预算照常生效。模型只提议做什么，操作能否成功还要看文件、进程和资源限制。

## 可以交给模型的七类只读操作

系统状态、任务统计、演示目录、发布说明、设计说明、上次操作结果和可用能力都有固定入口，可以把候选操作逐个列出来。没有单独教过这个说法时，用户说“看看笔记”，两份笔记都说得通，所以即使相似度够高，也要找到对应的主题词才会建议读取。

精确命令优先。未匹配的 `$s` 留在本机，进入规划分支的 `$h` 在模型未命中时保留原有代理流程，看到 `relay consent>` 才是询问是否发送给宿主。`$o` 继续走生成流程。模型无法构造任意路径、启动 shell 或修改系统配置。

`$s model` 显示本次会话确认提议、跳过预测和取消提议的次数。确认数只计用户答应的次数。`$s model off` 关闭预测，重启 Huginn 后默认关闭且计数清零。旧持久盘里的 Huginn 不会随构建自动更新。

## P026　教错了怎么改

我把“my little handbook”教成了发布说明，实际要看的是设计说明。下面前一个 no 取消读取，再用同一句话改教。第二次查询故意把 handbook 少打一个 o。

```text
$s model on
$s model teach release my little handbook
$h my little handbook
no
$s model lessons
$s model teach design my little handbook
$h my little handbok
yes
$s model lessons
```

第一次查记录会看到 `threshold=1000`，第二次显示 `threshold=650`。学习只调整这条说法的匹配门槛，仍要确认才会读文件。你也可以教中文。

```text
$s model teach list 看看我的样例集
$h 看看我的样例集，然后my little handbook
yes
```

| 查询入口 | teach 标签 | 用途 |
| --- | --- | --- |
| `$h` | `release`、`design`、`list` | 发布说明、设计说明、演示目录 |
| `$s` | `status`、`tasks`、`result`、`caps` | 系统状态、任务统计、上次结果、能力清单 |

只记录用 `$s model teach 标签 说法` 明确教过的内容。最多八条，每条不超过 96 个 UTF-8 字节。相同说法忽略英文大小写，改教时替换原目标。容量满后拒绝新增，不自动淘汰。`$s model lessons` 列出原句、目标和门槛，`$s model off` 暂停预测，`$s model clear` 清除全部自定义样例。重启 Huginn 后全部复位。没有写盘训练，也没有把教学命令发给代理。

系统仍先解析精确命令和计划连接词，所以别把已有命令或包含“然后”的整句当作别名。进入预测后先过否定词等过滤，再看自定义样例。原句优先。近似匹配起始门槛为 700，每次单步确认下调 50，最低 600。取消后只接受原句，原句再次获准后恢复到 700。改教也会重置门槛。两条近似样例分差小于 90 时放弃猜测。多步计划可以引用学过的说法，但对整个计划的确认不会改变单条样例的门槛。

教学命令只在本地执行。日后用 `$h` 查询时，若预测没有命中，可能看到 `relay consent>`。此时回答 no 可以阻止该次查询发给宿主。

## 实现和限制

[预测器](../programs/huginn_semantic.h)借用了 HDC 的随机索引和向量叠加思路。按 Unicode 码点取单字和相邻字对，每个特征投到 1024 维向量中的 8 个带符号坐标。查询向量和样例向量共占 4 KiB 静态工作区。内置分类器使用 42 条手写样例，无需训练和浮点运算。

每类取最高的正余弦相似度平方，按千分制取整。第一名至少 300，且领先第二名至少 90 才能提议。这个分数不能当作正确率。输入去掉空格和部分标点后只支持 3 到 96 个码点。否定和多意图过滤只覆盖部分表达，陌生同义词容易漏判，字面相近也可能误判，因此保留操作预览。

## 复查

运行 `python3 scripts/learning_probe.py` 可复查纠错、手误、清除、跨模式拒识和重启，记录在 `build/learning-probe.json` 及 `build/learning-probe.serial.log`。

在 WSL 项目根目录执行 `source scripts/env.sh`，使用新构建的模板运行 `python3 scripts/semantic_probe.py`。脚本复制临时盘，第一次启动不接代理，第二次接本地测试套接字核查授权前后的请求帧。结果在 `build/semantic-probe.json` 和两份串口日志中。样例回归只能验证这些输入，真实使用中能省多少 API 调用还要另行统计。
