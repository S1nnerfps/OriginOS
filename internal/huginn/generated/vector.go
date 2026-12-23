package generated

import (
	"regexp"
	"strings"
)

// Vector is a closed display list in 640 x 360 logical units.
// Never accept markup, element attributes, URLs or executable expressions.
type Vector struct {
	Background string  `json:"background"`
	Shapes     []Shape `json:"shapes"`
}

type Shape struct {
	Kind     string `json:"kind"`
	P        []int  `json:"p"`
	Color    string `json:"color"`
	Text     string `json:"text,omitempty"`
	Velocity []int  `json:"velocity,omitempty"`
	Drag     bool   `json:"drag,omitempty"`
}

var (
	formOrApp = regexp.MustCompile(`计算器|转换器|换算|表单|计算|扫雷|蜘蛛纸牌|浏览器|游戏|\b(calculator|converter|calculate|area|perimeter|form|minesweeper|solitaire|browser|game)\b`)
	hexColor  = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	drawing   = regexp.MustCompile(`\b(svg|vector|diagram|illustration|circle|rectangle|triangle|square|polygon|flowchart|draw|sketch|poster|bouncing ball)\b|svg|矢量|示意图|流程图|架构图|插画|海报|画个|画一|画幅|绘制|小球|图形窗口|圆形|三角形|方块|矩形`)
	motion    = regexp.MustCompile(`动画|动态|自动移动|运动|弹跳|弹来弹去|来回弹|蹦来蹦去|\b(bounc(e|ing|in)|moving|dynamic|animat(e|ed|ion))\b`)
	drag      = regexp.MustCompile(`拖动|拖拽|能拖|\bdrag(gable|ging)?\b`)
	external  = regexp.MustCompile(`实时|自动刷新|联网|数据源|时钟|钟表|当前时间|\b(live|real ?time|streaming|clock|feed|ticker|auto refresh)\b`)
)

func vectorRequest(text string) bool {
	return (drawing.MatchString(text) || ball.MatchString(text) && bouncing.MatchString(text)) &&
		!external.MatchString(text) && !timeDisplay.MatchString(text) && !staticMath.MatchString(text) && !formOrApp.MatchString(text)
}

func (v *Vector) valid() bool {
	if !hexColor.MatchString(v.Background) || len(v.Shapes) < 1 || len(v.Shapes) > 48 {
		return false
	}
	for _, s := range v.Shapes {
		p := s.P
		if !hexColor.MatchString(s.Color) || len(p) < 2 || len(p) > 32 || s.Kind != "text" && s.Text != "" || s.Kind != "circle" && len(s.Velocity) != 0 {
			return false
		}
		for i, n := range p {
			if n < 0 || n > 640 || i%2 == 1 && n > 360 {
				return false
			}
		}
		x, y := p[0], p[1]
		switch s.Kind {
		case "circle":
			if len(p) != 3 || p[2] < 1 || x < p[2] || y < p[2] || x+p[2] > 640 || y+p[2] > 360 {
				return false
			}
			if a := s.Velocity; len(a) > 0 {
				if len(a) != 2 || p[2] >= 180 || a[0] == 0 && a[1] == 0 || a[0] < -400 || a[0] > 400 || a[1] < -400 || a[1] > 400 || s.Drag {
					return false
				}
			}
		case "rect":
			if len(p) != 4 || p[2] < 1 || p[3] < 1 || x+p[2] > 640 || y+p[3] > 360 {
				return false
			}
		case "line":
			if len(p) != 4 || x == p[2] && y == p[3] {
				return false
			}
		case "polygon":
			if len(p) < 6 || len(p)%2 != 0 {
				return false
			}
		case "text":
			if len(p) != 3 || p[2] < 10 || p[2] > 48 || !validLabel(s.Text) || external.MatchString(strings.ToLower(s.Text)) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (v *Vector) Animated() bool {
	for _, s := range v.Shapes {
		if len(s.Velocity) > 0 {
			return true
		}
	}
	return false
}

// The renderer can pause motion, but cannot substitute a static image for it.
func (v *Vector) Covers(prompt string) bool {
	t := normalize(prompt)
	if motion.MatchString(t) && !v.Animated() {
		return false
	}
	if !drag.MatchString(t) {
		return true
	}
	for _, s := range v.Shapes {
		if s.Drag {
			return true
		}
	}
	return false
}
