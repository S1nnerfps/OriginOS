# OriginOS 宿主窗口预览

`huginn-window` 把带稳定 ID、按钮可访问名称和操作类型的计算器控件渲染为单个本地 HTML 文件。该文件包含样式和四则运算交互。

```sh
source scripts/env.sh
go run ./cmd/huginn-window -density compact > calculator.html
go run ./cmd/huginn-window -prefs /path/to/preferences.json -theme light > calculator-light.html
```

在本地浏览器打开输出文件。支持点击按键、输入数字和运算符，以及用 Escape 清空。窗口默认使用 `tools` 类别偏好，可用 `-project` 选择项目作用范围，用 `-pause-memory` 暂停读取。

支持的渲染值见 `go run ./cmd/huginn-window -help`。显式参数优先，未指定字段沿用已保存的主题、配色、字体、密度和边框。同级冲突或渲染器无法识别的样式会返回错误。`RenderCalculator` 也返回已解析的偏好来源，供宿主调用方展示。

控件验证覆盖样式切换前后的稳定 ID，浏览器验证覆盖渲染、点击、键盘、除零和窄屏布局。客户机显示、窗口焦点和图形随心框联动由后续阶段接入。
