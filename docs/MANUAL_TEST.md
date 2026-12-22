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

标有 `Built-in calculator` 的四则计算器使用客户机 RAMFB 和终端按键。新生成的数值窗口由在线代理交付给同一个画面页，在网页中用鼠标或键盘编辑输入并点击按钮。例如将 `x` 设为 `2`、将 `f(x)` 设为 `x^3`，求导按钮应返回约 `12`。浏览器可显示经验证的数值表单和纯数学表达式，其他交互需求需进一步澄清。明确索取源码时，代码在终端展示。

每次批准 `$o` 外发时，在线代理可随请求附带当前窗口和最近四次已批准的 `$o` 请求及结果摘要。窗口和摘要的有效期为本次在线启动，文件只存在于本次启动的临时目录。长期偏好仍通过 `$s memory` 管理。

有 VNC 客户端时，可用 `.\scripts\manual.ps1 -Vnc` 并连接 `127.0.0.1:5907`。终端输入 `$s display`，按 Tab、Enter 和 q 测试焦点及返回。键盘操作在原终端进行。QEMU VNC 仅绑定本地回环。

`.\scripts\manual.ps1 -Prepare` 只创建并打印体验盘路径。如果需另一张新盘，可指定尚未使用的 `-DiskPath`。日志和备份见 [运行与恢复](RESILIENCE.md)。
