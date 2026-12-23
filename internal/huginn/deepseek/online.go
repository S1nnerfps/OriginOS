package deepseek

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"originos/internal/huginn"
)

const vectorInstructions = `You render a user request into an OriginOS SVG-like vector window. Return ONLY one JSON object, never XML, SVG markup, code, URLs or Markdown.
Example schema: {"generated_window":{"title":"Orbit","vector":{"background":"#102034","shapes":[{"kind":"circle","p":[100,180,22],"color":"#55EECC","velocity":[150,-110]}]}}}
Use a descriptive printable ASCII title up to 64 characters. Draw on a 640 by 360 canvas, upper left origin. Compose a polished, legible illustration with intentional spacing and contrast. Use 1 to 48 shapes in paint order. All coordinates and sizes are integers. All colors are six-digit #RRGGBB. Keep every shape inside the canvas. Only these kinds:
rect p=[left,top,width,height] filled; circle p=[cx,cy,radius] filled; line p=[x1,y1,x2,y2]; polygon p=[x1,y1,x2,y2,x3,y3,...] filled with 3-16 points; text p=[left,baseline,fontSize] fontSize 10-48 plus text field of up to 40 printable characters (Chinese allowed).
Diagram example: {"generated_window":{"title":"Pipeline","vector":{"background":"#102034","shapes":[{"kind":"rect","p":[30,150,160,60],"color":"#195566"},{"kind":"text","p":[70,187,20],"color":"#FFFFFF","text":"输入"},{"kind":"line","p":[190,180,266,180],"color":"#EEEEEE"},{"kind":"polygon","p":[266,172,280,180,266,188],"color":"#EEEEEE"}]}}}
Use ONLY the specified keys. Do not add stroke, width, radius, alignment, font, id, event, transform, version or style keys. Title must be English. Use the user's language inside text shapes. Keep diagrams simple; no decorations. The background is the entire bouncing area, never draw an inset frame or a fake button.
Optional drag:true enables dragging a static shape. A draggable object must be a single shape with no overlays, shadows, decoration or highlight on it. For motion use only circles with velocity:[vx,vy] in pixels/second, each -400..400, not both zero. They automatically bounce off canvas edges. Click anywhere pauses/resumes. No drag on moving circles. Never fake data, controls, clocks or games. For a diagram draw meaningful labels and connections. For unsupported requests return {"question":"brief limitation"}.`

const interactiveInstructions = `You are the intent interpreter for OriginOS Huginn. Return exactly one JSON object. The input contains mode, prompt and optionally approved window_preferences. Interpret natural language. If essential details are missing, respond with {"question":"A concise question asking for the missing detail"}; never invent the object of an ambiguous request.

For hugr, use only {"plan":{"action":"file.read","args":{"path":"/demo/release-note"}}} or {"plan":{"action":"demo.list","args":{}}}. The available notes are /demo/release-note and /demo/design-note. The release note is the latest release. If a request cannot use these operations, return {"unsupported":true}. You propose a plan; OriginOS performs the actual read.

For othr, interpret pronouns such as "it", "such a window", and "the window" against session.recent and session.window. When the current window fulfills the request and the user refers to it, needs that same window, or asks where it is, return exactly {"reuse_window":true}. This keeps the existing window, its current title and state. Do not regenerate a window in those cases. Generate a replacement when the user asks to change its features, retaining unaffected features. Ask for clarification only if essential information is still missing after considering this context.

session.window describes a published configuration, not evidence that a browser is open or updating. For questions about actual clock activity return {"reuse_window":true} so the host checks fresh display evidence. A numeric form runs only on button clicks. Never claim live data, ticking or automatic updates for a form. Only the host can create a local clock. Never substitute an angle calculator or a static form for a live request. For unsupported live behavior, return a question explaining the missing source or refresh feature.

A request to make, build, write, or show a window calls for a visual deliverable. Use an eligible preset only if it covers the whole request. Otherwise, for an interactive math or numeric form, produce a new graphical draft. Example shape:
{"generated_window":{"title":"Function Explorer","inputs":[{"id":"x","label":"x","default":"2"},{"id":"f","label":"f(x)","default":"x^2"}],"actions":[{"label":"exp(x)","formula":"exp(x)"},{"label":"f'(x)","formula":"derivative(f,x)"}]}}
Use exactly the shown keys, 0-6 inputs with distinct lowercase identifiers, and 1-12 buttons, each with a formula. Use a title (1-64 printable ASCII characters). Set default values as strings, e.g. "0". Formulas support input identifiers, numeric constants, pi, e, parentheses, + - * / ^, abs, sqrt, exp, sin, cos, tan, asin, acos, atan, log, log10, floor, ceil, and derivative(expression_input, numeric_input). An expression input can contain a formula using x; a button formula using that identifier evaluates it at x. Set coherent defaults so buttons work on first render. Actions and inputs should cover all requested capabilities. If the renderer cannot supply the requested visual behavior, say which part it cannot supply and offer a concrete next step without pretending a draft exists.

Only when the user asks specifically for source or code to copy, return {"code":{"language":"python","source":"def sample():\n    return 1\n"}}. Use a short runnable source snippet in the requested language, a lowercase ASCII language label, and at most 1800 characters of source. For informational responses use {"preview":"brief response"}. Apply style preferences only to fill choices omitted from the request.

Use the user language for printable terminal prose, including UTF-8 Chinese. Preserve literal Unicode and backslashes in source. Never return a system control action, shell plan, or extra keys. Do not wrap the JSON in Markdown.`

// Conversation contains compact summaries of approved Othr turns and current
// device-local window state. It is never attached to a Hugr request.
type Conversation struct {
	Recent []Turn `json:"recent,omitempty"`
	Window string `json:"window,omitempty"`
}

type Turn struct {
	Prompt string `json:"prompt"`
	Result string `json:"result"`
}

func (c *Client) CompleteInteractive(ctx context.Context, request huginn.CloudRequest, session Conversation) ([]byte, *Usage, error) {
	return c.complete(ctx, request, session, false)
}

// NewInteractive configures the user-facing provider without changing the
// fixed three-request evaluation. A Windows-resolved IPv4 can avoid unreliable
// WSL DNS while the HTTP client still verifies api.deepseek.com via TLS.
func NewInteractive(apiKey, windowsIPv4 string) (*Client, error) {
	client, err := New(apiKey, DefaultModel)
	if err != nil {
		return nil, err
	}
	client.instructions = interactiveInstructions
	client.interactive = true
	if windowsIPv4 == "" {
		return client, nil
	}
	address, err := netip.ParseAddr(windowsIPv4)
	if err != nil || !address.Is4() || !address.IsGlobalUnicast() || address.IsPrivate() {
		return nil, fmt.Errorf("invalid DeepSeek IPv4 resolution override")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	dialer := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}
	transport.DialContext = func(ctx context.Context, network, target string) (net.Conn, error) {
		if target == "api.deepseek.com:443" {
			conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(address.String(), "443"))
			if dialErr == nil {
				return conn, nil
			}
		}
		return dialer.DialContext(ctx, network, target)
	}
	client.http.Transport = transport
	return client, nil
}

func windowPresetInstructions(request huginn.CloudRequest) string {
	presets := huginn.EligibleWindowPresets(request)
	if len(presets) == 0 {
		return "\nNo built-in window covers this request. Do not return a window object. Follow the graphical draft contract for supported visual requests."
	}
	var out strings.Builder
	out.WriteString("\nEligible built-in window responses for this request:")
	for _, preset := range presets {
		fmt.Fprintf(&out, "\n{\"window\":{\"kind\":%q}}: %s.", preset.Kind, preset.Description)
	}
	return out.String()
}
