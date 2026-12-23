package generated

import (
	"strings"
	"testing"
)

func TestVectorContract(t *testing.T) {
	const scene = `{"generated_window":{"title":"Bounce","vector":{"background":"#112233","shapes":[{"kind":"circle","p":[60,70,18],"color":"#abcdef","velocity":[-170,98]}]}}}`
	w, err := Decode([]byte(scene))
	if err != nil || w.Vector == nil || !w.Vector.Covers("弹跳小球") || w.Vector.Covers("拖拽") {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{
		{"circle", "script"}, {"60,70,18", "1,20,30"}, {"#abcdef", "url(test)"}, {"-170,98", "0,0"}, {"-170,98", "401,0"},
		{`"velocity"`, `"drag":true,"velocity"`}, {`"velocity"`, `"onclick":"alert","velocity"`},
		{`"vector"`, `"actions":[{"label":"a","formula":"1"}],"vector"`},
	} {
		if _, err := Decode([]byte(strings.Replace(scene, pair[0], pair[1], 1))); err == nil {
			t.Error(pair)
		}
	}
	static := strings.Replace(scene, `,"velocity":[-170,98]`, "", 1)
	w, err = Decode([]byte(static))
	if err != nil || w.Vector.Covers("画个弹跳小球") {
		t.Fatal("static scene claimed animation")
	}
}

func TestVectorRouting(t *testing.T) {
	for want, prompts := range map[Intent][]string{
		VectorScene:     {"画个svg小球在框里弹来弹去呗，点下停再点继续", "draw an SVG diagram", "做个能拖的方块"},
		UnsupportedLive: {"画个实时CPU使用率仪表", "draw an SVG clock with alarm", "draw a live chart"},
		Other:           {"draw a temperature converter", "给我弹跳小球的源码", "draw a calculator", "write SVG code for a bouncing ball"},
	} {
		for _, p := range prompts {
			if got := Classify(p); got != want {
				t.Errorf("%s: %v", p, got)
			}
		}
	}
}
