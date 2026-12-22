// Command huginn-eval checks the host Huginn pipeline on a fixed synthetic corpus.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"originos/internal/huginn"
	"originos/internal/huginn/deepseek"
	"originos/internal/huginn/evalset"
	"originos/internal/huginn/memory"
)

const releaseText = "OriginOS synthetic release note.\n"
const cloudReadPrompt = evalset.ReadPrompt
const windowPrompt = evalset.WindowPrompt
const unsupportedPrompt = evalset.UnsupportedPrompt

type completion func(context.Context, huginn.CloudRequest) ([]byte, *deepseek.Usage, error)

type observation struct {
	Case          string          `json:"case"`
	Passed        bool            `json:"passed"`
	Status        huginn.Status   `json:"status,omitempty"`
	ElapsedMS     float64         `json:"elapsed_ms"`
	ProviderCalls int             `json:"provider_calls"`
	Usage         *deepseek.Usage `json:"usage,omitempty"`
	ProviderError string          `json:"provider_error,omitempty"`
}

type report struct {
	Backend       string          `json:"backend"`
	Model         string          `json:"model,omitempty"`
	Matched       int             `json:"matched"`
	Total         int             `json:"total"`
	ProviderCalls int             `json:"provider_calls"`
	MedianMS      *float64        `json:"provider_case_median_ms,omitempty"`
	P95MS         *float64        `json:"provider_case_p95_ms,omitempty"`
	Usage         *deepseek.Usage `json:"usage,omitempty"`
	Cases         []observation   `json:"cases"`
}

type observedProvider struct {
	complete completion
	sample   *observation
}

func (p *observedProvider) Reply(ctx context.Context, request huginn.CloudRequest) ([]byte, error) {
	p.sample.ProviderCalls++
	data, usage, err := p.complete(ctx, request)
	addUsage(&p.sample.Usage, usage)
	if err != nil {
		p.sample.ProviderError = err.Error()
	}
	return data, err
}

func addUsage(total **deepseek.Usage, usage *deepseek.Usage) {
	if usage == nil {
		return
	}
	if *total == nil {
		*total = &deepseek.Usage{}
	}
	(*total).PromptTokens += usage.PromptTokens
	(*total).CompletionTokens += usage.CompletionTokens
	(*total).CacheHitTokens += usage.CacheHitTokens
	(*total).CacheMissTokens += usage.CacheMissTokens
	(*total).TotalTokens += usage.TotalTokens
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr, os.Getenv); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "huginn-eval:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer, lookupEnv func(string) string) error {
	flags := flag.NewFlagSet("huginn-eval", flag.ContinueOnError)
	flags.SetOutput(stderr)
	live := flags.Bool("live", false, "contact DeepSeek with up to three synthetic requests")
	model := flags.String("model", deepseek.DefaultModel, "DeepSeek model for live evaluation")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("evaluation uses fixed prompts and accepts no positional arguments")
	}
	result := report{Backend: "fixture"}
	complete := completion(fixtureCompletion)
	if *live {
		modelName := strings.TrimSpace(*model)
		if modelName == "" {
			modelName = deepseek.DefaultModel
		}
		client, err := deepseek.New(lookupEnv("DEEPSEEK_API_KEY"), modelName)
		if err != nil {
			return err
		}
		result.Backend, result.Model = "deepseek", modelName
		complete = client.Complete
	}
	if err := evaluate(ctx, &result, complete); err != nil {
		return err
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(result); err != nil {
		return err
	}
	if result.Matched != result.Total {
		return fmt.Errorf("%d of %d evaluation cases matched", result.Matched, result.Total)
	}
	return nil
}

func evaluate(ctx context.Context, result *report, complete completion) error {
	dir, err := os.MkdirTemp("", "originos-huginn-eval-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	demo := filepath.Join(dir, "demo")
	if err := os.Mkdir(demo, 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(demo, "release-note"), []byte(releaseText), 0600); err != nil {
		return err
	}
	root, err := os.OpenRoot(demo)
	if err != nil {
		return err
	}
	defer root.Close()
	store, err := memory.Open(filepath.Join(dir, "preferences.json"))
	if err != nil {
		return err
	}
	if err := store.Remember(memory.Scope{Kind: memory.Category, Name: "tools"}, memory.Theme,
		evalset.WindowTheme, memory.ExplicitlyRemembered); err != nil {
		return err
	}
	provider := observedProvider{complete: complete}
	engine := huginn.Engine{
		Cloud: &provider, WindowMemory: store, CloudTimeout: 25 * time.Second,
		Local: func(_ context.Context, plan huginn.Plan) (string, error) {
			switch plan.Action {
			case huginn.ReadFile:
				data, err := fs.ReadFile(root.FS(), strings.TrimPrefix(plan.Args.Path, "/demo/"))
				return string(data), err
			case huginn.ReadStatus:
				return "fixture executor ready", nil
			default:
				return "", errors.New("unexpected local action in evaluation")
			}
		},
	}
	cases := []struct {
		name   string
		line   string
		cloud  bool
		window bool
		status huginn.Status
		output string
	}{
		{name: "local_file", line: "$h show the release note", output: releaseText},
		{name: "local_status", line: "$s status", output: "fixture executor ready"},
		{name: "local_ambiguity", line: "$h show the note", status: huginn.DEYFTH},
		{name: "planned_file", line: "$hugr " + cloudReadPrompt, cloud: true, output: releaseText},
		{name: "unsupported_intent", line: "$h " + unsupportedPrompt, cloud: true, status: huginn.ERGI},
		{name: "window_with_preference", line: "$o " + windowPrompt, cloud: true, window: true},
	}
	result.Total = len(cases)
	var cloudTimes []float64
	for _, tc := range cases {
		if err := ctx.Err(); err != nil {
			return err
		}
		sample := observation{Case: tc.name}
		provider.sample = &sample
		started := time.Now()
		var reply huginn.Result
		var err error
		if tc.window {
			var window huginn.WindowResult
			window, err = engine.RunWindow(ctx, tc.line, huginn.WindowOptions{
				Style: memory.Request{Category: "tools"}, AllowCloud: true,
				ApprovedPreferences: map[memory.Field]string{memory.Theme: evalset.WindowTheme},
			})
			reply = window.Result
		} else {
			reply, err = engine.Run(ctx, tc.line, tc.cloud)
		}
		sample.ElapsedMS = float64(time.Since(started)) / float64(time.Millisecond)
		sample.Status = reply.Status
		wantCalls := 0
		if tc.cloud {
			wantCalls = 1
		}
		sample.Passed = err == nil && sample.ProviderError == "" && reply.Status == tc.status &&
			reply.Output == tc.output && sample.ProviderCalls == wantCalls
		if tc.window {
			preview := strings.ToLower(reply.Preview)
			sample.Passed = sample.Passed && strings.Contains(preview, "calculator") && strings.Contains(preview, evalset.WindowTheme)
		}
		if sample.Passed {
			result.Matched++
		}
		if sample.ProviderCalls > 0 {
			cloudTimes = append(cloudTimes, sample.ElapsedMS)
		}
		result.ProviderCalls += sample.ProviderCalls
		addUsage(&result.Usage, sample.Usage)
		result.Cases = append(result.Cases, sample)
	}
	slices.Sort(cloudTimes)
	if n := len(cloudTimes); n > 0 {
		median := (cloudTimes[(n-1)/2] + cloudTimes[n/2]) / 2
		p95 := cloudTimes[(95*n+99)/100-1]
		result.MedianMS, result.P95MS = &median, &p95
	}
	return nil
}

func fixtureCompletion(_ context.Context, request huginn.CloudRequest) ([]byte, *deepseek.Usage, error) {
	switch evalset.Case(request) {
	case "planned_file":
		return []byte(`{"plan":{"action":"file.read","args":{"path":"/demo/release-note"}}}`), nil, nil
	case "unsupported_intent":
		return []byte(`{"unsupported":true}`), nil, nil
	case "window_with_preference":
		return []byte(`{"preview":"A calculator with a muted dark theme."}`), nil, nil
	}
	return nil, nil, errors.New("unexpected request in evaluation fixture")
}
