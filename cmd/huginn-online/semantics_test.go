package main

import (
	"path/filepath"
	"strings"
	"testing"

	"originos/internal/huginn"
)

func TestIntentBoundaries(t *testing.T) {
	p := sessionProvider{offline: true, draftPath: filepath.Join(t.TempDir(), "draft.json")}
	ask := func(mode huginn.Mode, prompt, want string) {
		t.Helper()
		b, err := p.Reply(t.Context(), huginn.CloudRequest{Mode: mode, Prompt: prompt})
		if err != nil || !strings.Contains(string(b), want) {
			t.Errorf("%s => %s, %v", prompt, b, err)
		}
	}
	for _, s := range []string{"把那个说明给我瞅一眼", "打开那份笔记", "show me that note"} {
		ask(huginn.Hugr, s, "Which note")
	}
	for _, s := range []string{"不是说发布的那份，另一份写了啥来着", "打开那个说明里的附件", "show the design note"} {
		ask(huginn.Hugr, s, "unsupported")
	}
	if _, err := p.recordReply(huginn.CloudRequest{Mode: huginn.Othr, Prompt: "make a clock angle calculator"}, []byte(strings.Replace(angleForm, "Clock", "Angle calculator", 1))); err != nil || p.window == nil {
		t.Fatal("missing initial window", err)
	}
	before := p.revision
	ask(huginn.Othr, "画个svg小球在框里弹来弹去呗，点下停再点继续", "unsupported")
	ask(huginn.Othr, "draw a clok with alarm", "alarm")
	ask(huginn.Othr, "don't draw a clok", "no live")
	for _, s := range []string{"给我弹跳小球的源码", "html code for a bouncin ball in svg", "source code for a dynamic clock"} {
		ask(huginn.Othr, s, "unsupported")
	}
	b, err := p.recordReply(huginn.CloudRequest{Mode: huginn.Othr, Prompt: "make a new window"}, []byte(`{"preview":"It is refreshing automatically"}`))
	if err != nil || !strings.Contains(string(b), "previous window is unchanged") || p.revision != before {
		t.Fatalf("unexpected replacement: %s %v", b, err)
	}
	ask(huginn.Othr, "draw a dynmaic clok windwo pls", "Local Clock")
	if p.revision != before+1 || p.count != 0 {
		t.Fatal("unexpected revision or API call")
	}
}

func TestDeliveryFollowsRequestedObject(t *testing.T) {
	p := sessionProvider{offline: true, draftPath: filepath.Join(t.TempDir(), "window.json")}
	request := func(prompt string) huginn.CloudRequest { return huginn.CloudRequest{Mode: huginn.Othr, Prompt: prompt} }
	for _, q := range []string{"show it again", "给它加个按钮"} {
		b, err := p.Reply(t.Context(), request(q))
		if err != nil || !strings.Contains(string(b), "question") {
			t.Fatalf("missing reference: %s %v", b, err)
		}
	}
	if _, err := p.Reply(t.Context(), request("draw a clock")); err != nil || p.window == nil {
		t.Fatal(err)
	}
	draft := strings.Replace(angleForm, "Clock", "Other", 1)
	for _, tc := range []struct{ q, model, want string }{
		{"show it again", draft, "Local Clock"},
		{"别新建，先问我", draft, "question"},
		{"give me html code for a clock", draft, "question"},
		{"给个时钟源码", `{"window":{"kind":"calculator"}}`, "question"},
		{"what does it do?", draft, "question"},
		{"make a new window", `{"reuse_window":true}`, "question"},
		{"给它加个按钮", `{"reuse_window":true}`, "question"},
		{"给个时钟源码", `{"code":{"language":"html","source":"<p>hi</p>"}}`, "<p>hi</p>"},
	} {
		b, err := p.recordReply(request(tc.q), []byte(tc.model))
		if err != nil || !strings.Contains(string(b), tc.want) || p.window == nil || p.window.Revision != 1 || p.window.Clock == nil {
			t.Errorf("%s: %s %v", tc.q, b, err)
		}
	}
}
