package intent

import (
	"originos/internal/huginn"
	"testing"
)

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		prompt string
		want   Intent
	}{
		{"咦刚那个去哪了，再给我看看，别新建啊", Intent{Reuse, Window, true, true}},
		{"Explicit window style: theme=light; show it again", Intent{Reuse, Window, true, true}},
		{"顺手把反过来换的也加上，原来那个留着哈", Intent{Modify, Window, true, false}},
		{"draw a dynmaic clok windwo pls", Intent{Create, Clock, false, false}},
		{"draw a clock 带闹钟", Intent{RejectLive, Window, false, true}},
		{"它在实时更新吗？", Intent{Inspect, Window, true, true}},
		{"画个小球弹来弹去", Intent{Create, Vector, false, false}},
		{"给个动态时钟的html源码", Intent{Create, Source, false, true}},
		{"make a new window", Intent{Create, Window, false, false}},
		{"别新建，先问我", Intent{Clarify, Window, false, true}},
		{"what does it do?", Intent{Interpret, Window, true, true}},
		{"explain dynamic programming", Intent{}},
		{"给个完整的扫雷html源码", Intent{Create, Program, false, true}},
		{"single file html game", Intent{Create, Program, false, true}},
		{"给个代码片段，不要完整程序", Intent{}},
		{"explain the full game", Intent{}},
	} {
		if got := Parse(huginn.CloudRequest{Mode: huginn.Othr, Prompt: tc.prompt}); got != tc.want {
			t.Errorf("%s: %+v", tc.prompt, got)
		}
		if got := Parse(huginn.CloudRequest{Mode: huginn.Hugr, Prompt: tc.prompt}); got != (Intent{}) {
			t.Errorf("mode leak: %+v", got)
		}
	}
}
