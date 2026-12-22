package generated

import "testing"

func TestLiveIntent(t *testing.T) {
	for want, prompts := range map[Intent][]string{
		LocalClock: {"draw a dynamic clock window", "Explicit window style: theme=light; show a real-time analog clock",
			"a digital clock", "show the current time in a window", "draw a clock that ticks once per second",
			"画一个动态时钟窗口", "显示本地时间", "draw a clock that updates every second"},
		UnsupportedLive: {"a clock with alarm", "a live CPU window", "make it update every second", "a clock in Tokyo",
			"an auto-refreshing plot", "show a countdown timer", "plot CPU usage", "a memory monitor window",
			"make it move", "refresh it once per second", "make a CPU graph that updates every 500ms",
			"show live data in an HTML window", "a clock with a calculator", "show the time in London",
			"animate the chart", "make it refresh on its own", "show the latest stock price in a window",
			"draw a clock that updates every minute", "does this clock have an alarm?",
			"draw a clock 带闹钟", "实时CPU使用率", "生成一个动态曲线窗口", "make it update by itself",
			"make a continuously updating graph", "write an HTML window displaying CPU usage",
			"draw a clock that updates every 1.1 seconds", "is it showing the time in Tokyo?",
			"Explicit window style: theme=light; make a live CPU monitor; add a clock"},
		InspectLive: {"is it updating in real time?", "why isn't it moving?", "does the clock work?",
			"is it actually ticking?", "is the window frozen?", "why has it stopped?", "is the time changing?",
			"它在实时更新吗？", "is it updating by itself?"},
		Other: {"write Python code for an animated clock", "clock angle calculator", "create a temperature converter",
			"a calculator for lifetime costs", "explain dynamic programming", "write a Python countdown timer",
			"make an input form to calculate CPU usage from two numbers", "explain the meaning of real-time systems",
			"解释一下动态规划", "写一段动态时钟的源代码", "计算时钟夹角", "write HTML code for a clock"},
	} {
		for _, prompt := range prompts {
			if got := Classify(prompt); got != want {
				t.Errorf("%q: got %d, want %d", prompt, got, want)
			}
		}
	}
}

func TestProviderCannotSupplyTimeSource(t *testing.T) {
	for _, data := range []string{
		`{"generated_window":{"title":"Clock","clock":{"source":"browser-local"},"actions":[{"label":"Go","formula":"1"}]}}`,
		`{"generated_window":{"title":"Clock","tick_ms":1,"actions":[{"label":"Go","formula":"1"}]}}`,
	} {
		if _, err := Decode([]byte(data)); err == nil {
			t.Fatalf("accepted provider time source: %s", data)
		}
	}
}
