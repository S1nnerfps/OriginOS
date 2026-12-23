// Package intent extracts local delivery constraints from approved prompts.
// Unrecognized text stays with the existing interpreter, never a guessed action.
package intent

import (
	"originos/internal/huginn"
	"originos/internal/huginn/generated"
	"regexp"
	"strings"
)

type Action uint8

const (
	Interpret Action = iota
	Clarify
	Create
	Modify
	Reuse
	Inspect
	RejectLive
)

type Object uint8

const (
	Unknown Object = iota
	Note
	Window
	Clock
	Source
	Program
	Vector
)

type Intent struct {
	Action   Action
	Object   Object
	Current  bool // refers to the session display
	ReadOnly bool // cannot publish a replacement
}

// Only bare references are ambiguous. A filename, qualifier or exclusion
// carries information that the normal interpreter must still see.
var ambiguousNote = regexp.MustCompile(`^((请|麻烦|帮我|给我|把|打开|看看|看下|翻下|读一下|找下)*(那|这|刚才那|刚刚那)(个|份|篇)?(说明|笔记|文档)(给我|瞅一眼|看一眼|打开|看看|看下|读一下|一下|吧|呗)*|(please )?(show|open|read)( me)? (that|this|the) (note|document)( please)?)[。！？!?. ]*$`)
var refersToDisplay = regexp.MustCompile(`^(what|how|why|is|does|can|did)\b.*\b(it|this|that|current window)\b|^(它|这个窗口|刚才那个|刚刚那个)`)

var (
	full    = regexp.MustCompile(`单文件|一个文件|完整|可运行的|直接.{0,5}能.{0,6}(玩|运行)|\b(full|whole|complete|standalone|single[ -]file|(one|1) file)\b`)
	program = regexp.MustCompile(`程序|网页|游戏|代码|\b(html|program|app|game|code)\b`)
	snippet = regexp.MustCompile(`片段|解释|分析|不要源码|不要代码|不要完整|不用完整|\b(snippet|explain|review|no code|not (a )?(full|complete))\b`)
	reuse   = regexp.MustCompile(`^(where (is|s) (it|the window)|((please )?(show|open|bring back|reopen)( me)? (it|that|the current window|the last window)( again)?( please)?)|(咦|请|帮我|把|再|打开|看看)*(刚才|刚刚|刚|之前)?(那个|上一个|它|这个窗口)(窗口)?(去哪了|呢|再|给我|看看|打开|一下|看下|找回来|别新建|不要新建|啊|吧|呗|[,， ]+)*)[!?？。！. ]*$`)
	modify  = regexp.MustCompile(`(原来那个|原来的|原先的|之前的).{0,6}(留着|保留|别删)|给(它|这个窗口|刚才那个)(加|改)|\b(add .+ to (it|this window)|modify (it|this window)|keep the original)\b`)
	create  = regexp.MustCompile(`^(请|帮我|给我|再)*(画|做|创建|生成|搞|整|新建)(个|一个|一份)?|^(please )?(draw|make|create|generate|build|draft)\b`)
	noNew   = regexp.MustCompile(`别新建|不要新建|别创建|不要创建|\b(do not|don't|never) (make|create|open) (a |another )?new\b`)
)

func Parse(r huginn.CloudRequest) Intent {
	text := strings.ToLower(strings.TrimSpace(r.Prompt))
	if r.Mode == huginn.Hugr && ambiguousNote.MatchString(text) {
		return Intent{Action: Clarify, Object: Note, ReadOnly: true}
	}
	if r.Mode != huginn.Othr {
		return Intent{}
	}
	if strings.HasPrefix(text, "explicit window style: ") {
		if _, body, ok := strings.Cut(text, "; "); ok {
			text = body
		}
	}
	switch {
	case full.MatchString(text) && !snippet.MatchString(text) && (generated.RequestsCode(text) || program.MatchString(text)):
		return Intent{Action: Create, Object: Program, ReadOnly: true}
	case generated.RequestsCode(text):
		return Intent{Action: Create, Object: Source, ReadOnly: true}
	case reuse.MatchString(text) && text != "它" && text != "那个":
		return Intent{Action: Reuse, Object: Window, Current: true, ReadOnly: true}
	case noNew.MatchString(text):
		return Intent{Action: Clarify, Object: Window, ReadOnly: true}
	}
	switch generated.Classify(r.Prompt) {
	case generated.VectorScene:
		return Intent{Action: Create, Object: Vector}
	case generated.LocalClock:
		return Intent{Action: Create, Object: Clock}
	case generated.UnsupportedLive:
		return Intent{Action: RejectLive, Object: Window, ReadOnly: true}
	case generated.InspectLive:
		return Intent{Action: Inspect, Object: Window, Current: true, ReadOnly: true}
	}
	switch {
	case modify.MatchString(text):
		return Intent{Action: Modify, Object: Window, Current: true}
	case create.MatchString(text):
		return Intent{Action: Create, Object: Window}
	case refersToDisplay.MatchString(text):
		return Intent{Object: Window, Current: true, ReadOnly: true}
	}
	return Intent{}
}
