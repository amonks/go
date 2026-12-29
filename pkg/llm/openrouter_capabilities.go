package llm

import (
	"fmt"
	"slices"
)

// openRouterModel is one model as the package declares it on OpenRouter's
// Anthropic-compatible Messages API (openRouterModels).
type openRouterModel struct {
	// efforts are the reasoning levels it takes, low to high, by
	// OpenRouter's names, which the Messages API takes as
	// output_config.effort.
	efforts []string
	// off: its thinking can be disabled ({"type": "disabled"}).
	off    bool
	images bool
	// window and output are its context window and output ceiling, in
	// tokens.
	window int
	output int
	// precision is the one its maker releases it at, as OpenRouter labels
	// it, which a host has to serve it at.
	precision string
}

// openRouterModels are the models the package declares on OpenRouter's
// Anthropic-compatible Messages API, by OpenRouter's slug. OpenRouter lists
// hundreds; one is declared here because the owner asked for it, never
// because it is listed.
//
// Sources: https://openrouter.ai/api/v1/models (efforts, input, window) and
// https://openrouter.ai/api/v1/models/<slug>/endpoints (output ceilings);
// each model's precision is its maker's own release.
//
//   - DeepSeek V4.1 Flash 1214, the 2026-12-14 snapshot, thinks unless told
//     not to, at low, high (its default) or max, and reads images. DeepSeek
//     releases it at fp8 with the expert layers at 4 bits
//     (https://huggingface.co/deepseek-ai/DeepSeek-V4.1-Flash-1214). No
//     label OpenRouter has says that; fp8 is the one that promises no less.
var openRouterModels = map[string]openRouterModel{
	"deepseek/deepseek-v4.1-flash-1214": {
		efforts: []string{"low", "high", "max"},
		off:     true, images: true, window: 1_048_576, output: 943_718,
		precision: "fp8",
	},
}

// openRouter is the model's declaration on OpenRouter, false for a model of
// any other API and for one nobody declared.
func (m Model) openRouter() (openRouterModel, bool) {
	if m.API != APIOpenRouterMessages {
		return openRouterModel{}, false
	}
	c, ok := openRouterModels[m.ID]
	return c, ok
}

// takes reports whether the model takes level: off where its thinking can
// be disabled, an effort where it is listed. The zero model, an unknown
// one's, promises nothing.
func (c openRouterModel) takes(level ThinkingLevel) bool {
	if level == ThinkingOff {
		return c.off
	}
	return slices.Contains(c.efforts, string(level))
}

// openRouterThinkingRequest is how OpenRouter's Messages endpoint is asked
// for level: disabled, or adaptive at the effort, as Claude Code sends it.
// An empty level sends neither, leaving the model's default.
func openRouterThinkingRequest(model Model, level ThinkingLevel) (*anthropicThinking, *anthropicOutputConfig, error) {
	c, _ := model.openRouter()
	switch {
	case level == "":
		return nil, nil, nil
	case !c.takes(level):
		return nil, nil, fmt.Errorf("%s model %s does not support thinking level %q", messagesVendor(model.API), model.ID, level)
	case level == ThinkingOff:
		return &anthropicThinking{Type: "disabled"}, nil, nil
	}
	return &anthropicThinking{Type: "adaptive"}, &anthropicOutputConfig{Effort: string(level)}, nil
}

// A Route is what a call to OpenRouter says about who may serve it and what
// may run beside the model: the request's "provider", "service_tier" and
// "plugins" fields.
type Route struct {
	Provider    RouteProvider `json:"provider"`
	ServiceTier string        `json:"service_tier"`
	Plugins     []RoutePlugin `json:"plugins"`
}

// RouteProvider is OpenRouter's provider preferences, those the fleet sets.
type RouteProvider struct {
	Quantizations     []string `json:"quantizations"`
	ZDR               bool     `json:"zdr"`
	DataCollection    string   `json:"data_collection"`
	RequireParameters bool     `json:"require_parameters"`
}

// RoutePlugin is one of OpenRouter's plugins, as the fleet sets it.
type RoutePlugin struct {
	ID  string         `json:"id"`
	PDF RoutePDFParser `json:"pdf"`
}

// RoutePDFParser names what turns a PDF into text.
type RoutePDFParser struct {
	Engine string `json:"engine"`
}

// RouteFor is the route a declared model's calls to OpenRouter carry.
// OpenRouter serves nothing itself: it hands each call to one of a model's
// hosts, which differ in price, in precision, in how well they read the
// model's tool calls and in what they keep. Which of them is OpenRouter's to
// choose: it ranks them by how each is doing, and holds a conversation to
// one, where its prompt cache is, until that host fails or an hour passes
// without a call. A call that carries tools it may move sooner, off a host
// that has fallen behind (https://openrouter.ai/docs/guides/routing/auto-exacto).
//
// The route says which hosts it may choose from: ones that say they serve
// the model at the precision it is declared at, since the weights are open
// and a host may compress them and sell the result under the model's name;
// that take everything the call asks for, an effort above all; that don't
// train on it; and that are on the zero-retention list. That list has hosts
// that may keep a call to look for abuse, which only the account's own
// setting, "ZDR only", rules out
// (https://openrouter.ai/docs/guides/features/zdr).
//
// The route also names the free PDF parser, Cloudflare's. For a model that
// takes no files OpenRouter reads a PDF itself, and unless told otherwise
// has Mistral do it at $2 a thousand pages, on every request the PDF rides
// in. Zero retention covers the hosts, not the parser
// (https://openrouter.ai/docs/guides/overview/multimodal/pdfs).
func RouteFor(id string) (Route, bool) {
	m, ok := openRouterModels[id]
	if !ok {
		return Route{}, false
	}
	return Route{
		Provider: RouteProvider{
			Quantizations: []string{m.precision},
			ZDR:           true, DataCollection: "deny", RequireParameters: true,
		},
		ServiceTier: "default",
		Plugins:     []RoutePlugin{{ID: "file-parser", PDF: RoutePDFParser{Engine: "cloudflare-ai"}}},
	}, true
}
