# OriginOS 手动体验

在 Windows PowerShell 5.1 或 PowerShell 7 中，进入包含 `origin.ps1` 的项目根目录后执行。

```powershell
.\scripts\manual.ps1
```

启动会优先读取 WSL 环境变量 `DEEPSEEK_API_KEY`，其次读取仅当前 WSL 用户可访问的 `~/.config/originos/deepseek-api-key`。两者都没有时才显示隐藏输入提示。本地凭据文件放在仓库外，在线代理在宿主使用密钥。每次启动最多发出 8 次模型请求，按屏幕提示确认后才发送。屏幕显示的用量日志路径可查看耗时、Token 用量和错误。

启动脚本使用当前模板创建独立体验盘，同一版本再次启动会复用该盘。页面未自动打开时，打开终端里 `OriginOS display:` 后的链接。看到 `huginn>` 后，在原终端输入命令和按键。

| 输入 | 应看到的结果 |
| --- | --- |
| `$h show the release note` | 发布说明内容 |
| `$h find the latest release note and show its contents`，然后输入 `yes` | 模型提出文件读取计划，Huginn 在本地读出发布说明 |
| `$h list demo files` | 目录列表及子进程退出状态 0 |
| `$s remember tools theme muted dark` | 确认已保存偏好 |
| `$o draft a calculator window`，随后输入 `yes` | 准备好结构化计算器草稿。主题在客户机根据本地偏好补全 |
| `$s open it`、`$s opn cal` 或 `$s open cal` | 打开本次会话里的计算器草稿，按 q 返回 Huginn |
| `$s rename the cal window "cal"` | 把当前草稿的窗口标题改为 `cal`。下次打开时使用该标题 |
| `$o write a science cal window, including exp and do f' for f(x)`，随后输入 `yes` | 画面页直接出现新的科学计算窗口，可点击指数和数值求导按钮 |
| 紧接着输入 `$o where is the window?`，随后输入 `yes` | 引用当前窗口并提示画面页的位置 |
| `$o write a Python function add(a, b) that returns their sum`，随后输入 `yes` | 模型生成可查看的 Python 代码草稿 |
| `$s open draft`，然后输入 `12+3=` | 浏览器中显示 OriginOS 计算器和结果 `15`。Tab 切换控件，Enter 选择，q 返回 Huginn |
| `$s debug shell`，输入 `gen \| check` 后输入 `exit` | 显示 `STREAM640 OK`，然后返回 Huginn |
| `$s restart session` | init 启动新 Huginn 会话并再次显示 `huginn>` |
| `exit`、`$s exit`、`$s shutdown` 或 `$s power off`，随后输入 `yes` | 显示关机预览，确认后退出 QEMU，输入 `no` 可取消 |

再次运行同一启动命令，输入 `$s memory` 可检查主题是否跨关机保留。需要显式指定样式或挑选外发的偏好字段时，可以用 `$o window theme=light -- draft a calculator window`。只需本机命令时，可用 `.\scripts\manual.ps1 -LocalOnly`。

终端接受有效 UTF-8，会将常见智能引号、全角引号和不换行空格归一为命令能理解的字符。生成用 `$o`，打开与改名用 `$s`。客户机预置的标题最长 18 个英文字母、数字、空格或连字符。浏览器窗口的标题可用 1 到 64 个可打印 ASCII 字符。

## 验证 Huginn 行内编辑

运行 `.\scripts\manual.ps1 -LocalOnly` 即可验证，不需要 API 密钥。在 `huginn>` 输入 `$h show the release noe`，先不要回车。按一次左方向键，输入 `t`，再回车。应看到发布说明，下一行仍可输入 `help`。

如果本次会话已有计算器草稿，可以输入 `$s rename it to ""`，按左键进入引号，输入 `cl`，再按左键、输入 `a`、按右键、输入 `c2`。回车后标题应为 `calc2`，可用 `$s open calc2` 重新打开。

Huginn 的命令行和确认行都支持左右移动、插入和退格。按 UTF-8 码点移动，行上限为 255 字节。括号粘贴中的换行折叠为空格。超长输入或不支持的转义序列会拒绝当前行，回车后可重新输入。回显面向单行 ANSI 终端，调试 Shell 使用独立的编辑器。

## 动态时钟与实时能力检查

执行 `.\scripts\manual.ps1 -OfflineProxy`，无需配置密钥。在线模式也使用同一套本地时钟逻辑。`-LocalOnly` 不启动宿主画面服务。每条 `$o` 按提示输入 `yes` 将请求交给宿主，以下三条 `$o` 都无需调用 DeepSeek。

```text
$o draw a dynamic clock window
$s rename it to "Desk"
$s open Desk
$o make a live CPU monitor window
$o is it updating in real time?
```

`published` 表示已发布窗口描述。打开终端给出的 `OriginOS display` 页面，观察数字和秒针是否随浏览器本地时间自行变化。改名应保留走时。CPU 实时采样尚未接入，终端应提示 `DEYFTH` 和 `no live data feed`，同时保留 Desk。用 `$o a clock with an alarm` 可检查闹钟功能缺失的提示。

重复输入 `$o is it updating in real time?`，每次按提示确认。此项追问只在宿主检查最近的浏览器回执。

1. 尚未打开画面页时，应收到 `Live updates not confirmed`。
2. 让画面页保持在前台两三秒，收到相邻两次走时反馈后，应看到 `reported consecutive ticks`。
3. 关闭所有显示这只钟的页面，等至少 5 秒再问，应恢复为未确认。切到后台或连接中断也可能产生同样结果。
4. 用 `$o draft a calculator window` 换成预置计算器再问，回答应明确没有自动刷新。

也可用 `$o 画一个动态时钟窗口` 和 `$o 它在实时更新吗？` 重做前两步。`$o draw a clock 带闹钟` 应提示缺少闹钟服务，不能把附加要求丢掉后直接交付一只普通钟。

另可在时钟走动时将浏览器开发者工具的网络切到离线，保留终端。页面应标出“已暂停”，并停在最后一次读数。恢复网络后无需刷新，时针、分针、秒针应回到当地时间。若单独阻断 `tick` 请求，本地时钟仍能走，表盘下方会提示无法回传记录。

此处的时钟仅供显示本地时间。闹钟、倒计时、任意时区及实时仪表未接入。详细的[窗口实验与后续方案](WINDOWS.md)包括浏览器跨分钟验证。

## 窗口操作

标有 `Built-in calculator` 的四则计算器使用客户机 RAMFB 和终端按键。新生成的数值窗口由在线代理交付给同一个画面页，在网页中用鼠标或键盘编辑输入并点击按钮。例如将 `x` 设为 `2`、将 `f(x)` 设为 `x^3`，求导按钮应返回约 `12`。浏览器可显示经验证的数值表单和纯数学表达式，其他交互需求需进一步澄清。明确索取源码时，代码在终端展示。

每次批准 `$o` 外发时，在线代理可随请求附带当前窗口和最近四次已批准的 `$o` 请求及结果摘要。窗口和摘要的有效期为本次在线启动，文件只存在于本次启动的临时目录。长期偏好仍通过 `$s memory` 管理。

有 VNC 客户端时，可用 `.\scripts\manual.ps1 -Vnc` 并连接 `127.0.0.1:5907`。终端输入 `$s display`，按 Tab、Enter 和 q 测试焦点及返回。键盘操作在原终端进行。QEMU VNC 仅绑定本地回环。

`.\scripts\manual.ps1 -Prepare` 只创建并打印体验盘路径。如果需另一张新盘，可指定尚未使用的 `-DiskPath`。日志和备份见 [运行与恢复](RESILIENCE.md)。
