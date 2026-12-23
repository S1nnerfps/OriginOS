package generated

import (
	"regexp"
	"strings"
)

// Clock specifies a renderer-owned time source, never a provider URL or script.
type Clock struct {
	Source string `json:"source"`
	Face   string `json:"face"`
	TickMS int    `json:"tick_ms"`
}

type Intent int

const (
	Other Intent = iota
	LocalClock
	UnsupportedLive
	InspectLive
	VectorScene
)

var (
	explicitCode = regexp.MustCompile(`源码|源程序|html代码|写.{0,6}代码|\b(html|js|javascript|svg) code\b|\bcode (for|to|of)\b`)
	// Correct display vocabulary only. Never rewrite the original prompt,
	// user filenames or the contents of generated code.
	clockSpelling = regexp.MustCompile(`\b(dynmaic|dnyamic|clok|clcok|clockk|windwo|winodw|pls|plz)\b`)
	spellings     = map[string]string{"dynmaic": "dynamic", "dnyamic": "dynamic", "clok": "clock", "clcok": "clock", "clockk": "clock", "windwo": "window", "winodw": "window", "pls": "please", "plz": "please"}
	bouncing      = regexp.MustCompile(`弹来弹去|弹跳|来回弹|蹦来蹦去|\bbounc(e|ing|in)\b`)
	ball          = regexp.MustCompile(`小球|圆球|\b(ball|svg)\b`)
	words         = regexp.MustCompile(`[a-z0-9]+|[\p{Han}]+|[\pL\pN]+`)
	sourceRequest = regexp.MustCompile(`\b(source code|source for|code for|write code|generate code|snippet|program in|write (a |an )?(python|javascript))\b|源代码|代码示例`)
	explanation   = regexp.MustCompile(`^(explain|define|describe the meaning of|what is a |what is an )`)
	live          = regexp.MustCompile(`\b(real ?time|live|dynamic|animat(e|ed|ion)|ticking|ticks|stopwatch|countdown|timer|alarm|streaming|` +
		`(auto(matic(ally)?)?|continuously) ?(updat|refresh|tick|sync)\w*|(updat|refresh)\w* (automatically|on its own|continuously|by itself|itself)|` +
		`(every|per) (one |[0-9]+ ?)?(ms|milliseconds?|seconds?|minutes?|hours?)|make it move|moving hands|hands are moving)\b`)
	timeDisplay = regexp.MustCompile(`\b(clock|(current|local|actual|system|wall) time|time in [a-z]+|time of day|time right now)\b`)
	telemetry   = regexp.MustCompile(`\b((cpu|gpu|ram|memory|network|disk) (load|monitor|usage|graph|meter|utilization|temperature|activity|dashboard)|stock (ticker|price|prices)|weather (widget|dashboard|monitor))\b`)
	timer       = regexp.MustCompile(`\b(alarm|timer|countdown|stopwatch)\b|闹钟|倒计时|计时器|秒表`)
	period      = regexp.MustCompile(`(?i)\b(every|per) (1 )?(hour|minute)s?\b|[0-9][.,][0-9]`)
	zone        = regexp.MustCompile(`\b(utc|gmt|time ?zones?|time in [a-z]{2,})\b`)
	zhClock     = regexp.MustCompile(`^(请)?(帮我|给我)?(画|画出|生成|创建|显示|打开|绘制)?(一个|个)?(动态|实时|本地|当前|圆形|数字|指针式)*(时钟|时间|钟表)(窗口|表盘)?[。！! ]*$`)
	zhInspect   = regexp.MustCompile(`^(它|这个窗口|这个时钟|时钟)?(现在|还|真的|是否|是不是|正在|在|有|实时|自动)*(更新|刷新|走时|走动|走|运行|动|实时的)(吗|么)?[？?。 ]*$`)
	zhLive      = regexp.MustCompile(`实时|动态|动画|时钟|钟表|自动(刷新|更新)|当前时间|本地时间|每秒|正在运行`)
	zhFeed      = regexp.MustCompile(`(cpu|gpu|内存|磁盘|网络) ?(使用率|占用率|监控|负载|温度|流量)`)
	running     = regexp.MustCompile(`\b(it|window|clock|display) (is |s )?(now |already |currently )?(running|ticking|updating|refreshing|working)\b`)
	status      = regexp.MustCompile(`\b(updating|refreshing|working|moving|running|tick|update|refresh|showing|frozen|stuck|stopped|changing|visible)\b`)
	inspect     = regexp.MustCompile(`^(is|does|did|why|where|what|how|will|has|are|can it|can this|can the|do you see)\b`)
	reference   = regexp.MustCompile(`\b(it|this|that|window|clock|time|widget|display|dashboard|form|hands)\b`)
	staticMath  = regexp.MustCompile(`\b(angle|angles|formula|calculate|convert|conversion|manual input)\b`)
	clockWords  = regexp.MustCompile(`^(please|can|could|would|you|i|want|need|me|make|build|create|give|show|display|open|draw|render|generate|draft|write|a|an|the|my|simple|basic|dynamic|live|real|time|realtime|ticking|wall|clock|window|widget|with|and|analog|analogue|digital|round|circular|dial|face|hands|hour|minute|second|seconds|local|current|system|that|shows|updates|refreshes|every|automatically|auto|updating|refreshing|now|in|ticks|once|per|actual|right|1)$`)
)

func normalize(s string) string {
	return strings.Join(words.FindAllString(strings.ToLower(s), -1), " ")
}

// RequestsCode shares the same vocabulary with the intent parser.
func RequestsCode(prompt string) bool {
	text := normalize(prompt)
	return sourceRequest.MatchString(text) || explicitCode.MatchString(text)
}

// Classify recognizes a small set of English and Chinese requests. Only
// deliver a local clock if it covers the entire request.
func Classify(prompt string) Intent {
	if strings.HasPrefix(prompt, "Explicit window style: ") {
		if i := strings.Index(prompt, "; "); i >= 0 {
			prompt = prompt[i+2:]
		}
	}
	text := normalize(prompt)
	if RequestsCode(prompt) || explanation.MatchString(text) || strings.Contains(text, "动态规划") || strings.Contains(text, "dynamic programming") {
		return Other
	}
	text = clockSpelling.ReplaceAllStringFunc(text, func(s string) string { return spellings[s] })
	// An explicit external source must never be answered using the previous
	// window's clock, even when phrased as a follow-up question.
	if (telemetry.MatchString(text) && (!staticMath.MatchString(text) || live.MatchString(text))) ||
		timer.MatchString(text) || zhFeed.MatchString(text) {
		return UnsupportedLive
	}
	if zhClock.MatchString(prompt) {
		return LocalClock
	}
	if zhInspect.MatchString(prompt) {
		return InspectLive
	}
	if vectorRequest(text) && !period.MatchString(prompt) {
		return VectorScene
	}
	if zhLive.MatchString(strings.ReplaceAll(text, "时钟夹角", "")) {
		return UnsupportedLive
	}
	clock := timeDisplay.MatchString(text) && !staticMath.MatchString(text)
	needsLive := live.MatchString(text) || clock
	if clock && (period.MatchString(prompt) || zone.MatchString(strings.ReplaceAll(text, "time in the window", "time"))) {
		return UnsupportedLive
	}
	if inspect.MatchString(text) && reference.MatchString(text) &&
		(needsLive || status.MatchString(text)) {
		return InspectLive
	}
	if !needsLive {
		return Other
	}
	if clock {
		for _, word := range strings.Fields(text) {
			if !clockWords.MatchString(word) {
				return UnsupportedLive
			}
		}
		return LocalClock
	}
	return UnsupportedLive
}

// MissingLive describes the missing capability without echoing prompt text
// or assuming that the currently open window was the requested replacement.
func MissingLive(prompt string) string {
	text := normalize(prompt)
	switch {
	case telemetry.MatchString(text) || zhFeed.MatchString(text):
		return "This display has no live data feed for the requested measurement."
	case timer.MatchString(text):
		return "There is no live timer or alarm service. The local clock only shows the time."
	case timeDisplay.MatchString(text) || strings.Contains(text, "时钟"):
		return "There is no live clock matching all requested features. Only browser local time at 1-second intervals is available."
	default:
		return "There is no live source or automatic animation for this request. Formula buttons run only when clicked."
	}
}

func NewClock() Window {
	return Window{Title: "Local Clock", Clock: &Clock{Source: "browser-local", Face: "analog-digital", TickMS: 1000},
		Inputs: []Input{}, Actions: []Action{}}
}

// A numeric form never gains live behavior just because its label says so.
func ClaimsLive(text string) bool {
	normalized := normalize(text)
	return live.MatchString(normalized) || running.MatchString(normalized) ||
		zhLive.MatchString(strings.ReplaceAll(normalized, "时钟夹角", "")) ||
		(timeDisplay.MatchString(normalized) && !staticMath.MatchString(normalized))
}

// Check user-visible promises independently of the prompt. A model can add
// unsupported behavior to an otherwise ordinary numerical request.
func (w Window) PromisesLive() bool {
	if kind := Classify(w.Title); ClaimsLive(w.Title) || (kind != Other && kind != VectorScene) {
		return true
	}
	for _, action := range w.Actions {
		if ClaimsLive(action.Label) {
			return true
		}
	}
	for _, input := range w.Inputs {
		if ClaimsLive(input.Label) {
			return true
		}
	}
	return false
}
