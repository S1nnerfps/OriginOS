# Huginn 共享代理的宿主接口

`Engine.Run` 接受带前缀的命令和该次请求的云端授权。已知的 `$h` 规则及 `$s` 固定操作调度到本地 `Executor`。需要推理的 `$h` 和 `$o` 共用 `Provider`，请求保留原类型和指令正文。宿主框架独立于当前的 TTY 客户机。

DeepSeek 适配器接入时，将模型返回值整理为以下任意一种 JSON 对象：

```json
{"plan":{"action":"file.read","args":{"path":"/demo/release-note"}}}
{"plan":{"action":"demo.list","args":{}}}
{"preview":"A draft calculator window"}
{"question":"Which note should I read?"}
{"unsupported":true}
```

`$h` 可以返回只读文件或目录计划，由本地执行器提供真实结果。文件路径在执行前校验到 `/demo/`，执行器负责自身的文件隔离和展示转义。`$o` 的生成结果进入 `Result.Preview`。澄清和能力缺口分别对应 `DEYFTH`、`ERGI`。适配器用 `ErrUnavailable`、`ErrQuota`、`ErrRejected` 报告服务状态，框架映射为 `BLINDR` 或 `DUMBR`。调用方取消和本地执行错误走 Go 的 `error` 返回值。

适配器接入用例可复用 `engine_test.go` 中的固定请求和期望结果。运行 `go test ./internal/huginn`，或用仓库入口 `bash scripts/test.sh` 执行宿主包测试。

## 能力目录

宿主和客户机都可用 `$s capabilities` 查询各自已注册的操作。每行显示操作名、命令类型、执行来源、效果和参数约束。`via=command,plan` 允许用户命令或受检的代理计划触发，`via=command` 只允许本地命令触发。`effect` 标明只读、交互、持久写入或会话状态变化。客户机目录另外列出本地偏好管理。

代理计划通过目录中的命令类型、来源和参数规则校验后再分派。当前可由计划触发的操作是读取 `/demo/` 内文件和列出固定样例目录。调试 shell 和记忆修改由显式本地命令进入。

## 本地操作确认

客户机中的 `$s shutdown` 先预览关闭当前 OriginOS 实例，再等待用户在 `confirm>` 输入 `yes`。其他答复取消操作并回到 Huginn。`$s capabilities` 将其显示为 `effect=power-off` 和 `confirm=required`。

宿主 `Engine.Run` 为需要确认的本地操作返回 `Preview` 和 `Confirmation`。调用方通过 `Confirmation.Decide` 传入当次选择。句柄绑定原操作、执行器和请求上下文，同一确认只能使用一次。运行环境通过 `Executor` 提供其本地执行行为。

## 执行结果

在客户机用 `$s result` 查看最近一次文件预览、目录列表或调试 shell 的本地执行结果。文件摘要给出失败或截断阶段和完整输出的原始字节数。子进程摘要保留已取得的退出码。`$s result save` 把这一条摘要写入 OriginFS 的 `/.huginn-result`，重启后用 `$s result saved` 查看。持久摘要只记录操作、结果、阶段、字节数和退出码，普通命令执行只更新会话中的最近结果。

宿主执行器返回部分内容和错误时，`Engine` 继续返回该内容。`errors.As` 可以取得 `ExecutionError` 中的操作名和已返回字节数，`errors.Is` 仍可检查原始错误。

## 窗口偏好与生成

宿主把偏好存储注入 `Engine.WindowMemory` 后，可以用 `Engine.RunWindow` 处理显式的 `$o` 窗口请求。调用方可先关闭 `AllowCloud`，用 `WindowResult.Style` 展示补全后的参数及来源。同级冲突返回 `DEYFTH`，用户可在本次请求的 `Style.Explicit` 中选择所需值。用户在原指令中明确写出的样式随指令正文提交。

调用方在用户允许联网后设置 `AllowCloud`，并将用户确认允许发送的记忆字段及值放入 `ApprovedPreferences`。发出请求前重新解析偏好。审批值与当前解析结果不符、已被删除或被显式参数覆盖时，返回 `DEYFTH` 并保留当前本地解析结果供重新确认。只有匹配的记忆字段和值进入代理请求的 `window_preferences`，未选字段及记录来源留在本地。普通 `Engine.Run` 只提交类型与正文。

`window_test.go` 用代理替身检查经偏好补全的窗口请求、确切的外发 JSON、重开存储后的复用和授权失效。接入真实适配器时，窗口偏好作为用于补全缺省值的数据，用户在正文明确指定的样式优先。

`$o` 接受结构化离线草稿回包 `{"window":{"kind":"calculator"}}`，正文可以直接用自然语言。宿主 `Run` 或 `RunWindow` 将它作为草稿返回，客户机等用户输入 `$s open draft` 后打开本地计算器。预设类型由本地校验，主题取自本地请求和记忆。普通 `$o` 的主题只参与本地渲染。显式窗口选项提供偏好外发确认。其他窗口类型、额外字段和与其他回包类型混合的结构会被拒绝。当前 DeepSeek 测评仍使用文本预览。

在线入口从 `EligibleWindowPresets` 获取本次可提供的窗口，`CheckWindowPresetReply` 在 Go 引擎和宿主 relay 校验同一规则。接入客户机处理器后才能登记新预置的对象别名、已支持操作和样式。当前词级覆盖无法确认的请求仍会发给模型，输出保留为代码或文本草稿，或者澄清问题。在线生成达到输出上限时显示明确的澄清，未完成的 JSON 和代码不会进入执行路径。

## DeepSeek 适配器与测评入口

在 WSL 的仓库根目录运行以下命令。默认用固定替身执行全部六项检查，无需联网。`-live` 通过宿主环境中的 `DEEPSEEK_API_KEY` 调用 DeepSeek，默认模型为 `deepseek-flash`，可通过 `-model` 修改。

```sh
source scripts/env.sh
go run ./cmd/huginn-eval
go run ./cmd/huginn-eval -live
```

联网模式最多提交三条固定的合成指令，包含样例窗口风格，使用模型 API 额度。文件读取、状态查询和歧义用例仍在本地检查。测评使用临时样例盘目录和临时偏好文件。报告记录匹配数、逐项耗时、参与代理的样本中位数和 P95，以及服务返回的 Token 用量。生成的文本和 API 凭据都留在进程内。这个小样本用于检查流程，延迟数据只代表本次执行条件。[DeepSeek Chat Completions](https://api-docs.deepseek.com/api/create-chat-completion/) · [DeepSeek 模型和计费](https://api-docs.deepseek.com/quick_start/pricing/)
