package llm

import (
	"fmt"
	"slices"
)

// compatibleModel is one model declared on another provider's
// Anthropic-compatible Messages API (compatibleModels): the reasoning
// efforts its provider documents and the ones it says are served as
// another, whether its thinking can be turned off, whether it reads
// images, and its context window and output ceiling in tokens.
type compatibleModel struct {
	// efforts are the reasoning levels the provider documents, low to
	// high, as it names them, which the Messages API takes as
	// output_config.effort; nil for a model that takes none and thinks or
	// not as it decides.
	efforts []string
	// servedAs maps each documented level the provider says the model
	// serves as another to that level: the API takes it, and answers as
	// asked for the other.
	servedAs map[ThinkingLevel]ThinkingLevel
	// off: thinking can be disabled ({"type": "disabled"}).
	off    bool
	images bool
	window int
	output int
	// precision is the one the model's maker releases it at, as OpenRouter
	// labels it, which a host there has to serve it at; "" elsewhere, where
	// the provider serves its own model.
	precision string
}

// compatibleModels are the Anthropic-compatible Messages APIs the package
// calls, each with the models it declares there. The wire is Anthropic's
// and the models are not, so what one takes is read from its declaration
// rather than from Claude's families.
var compatibleModels = map[API]map[string]compatibleModel{
	APIZaiMessages:        zaiModels,
	APIOpenRouterMessages: openRouterModels,
}

// compatibleAPI reports whether api is another provider's copy of the
// Messages API.
func compatibleAPI(api API) bool {
	_, ok := compatibleModels[api]
	return ok
}

// compatible is the model's declaration on an Anthropic-compatible API,
// false for a model of any other API and for one nobody declared.
func (m Model) compatible() (compatibleModel, bool) {
	c, ok := compatibleModels[m.API][m.ID]
	return c, ok
}

// takes reports whether the model documents level: off where its thinking
// can be disabled, an effort where its provider lists it. The zero model,
// an unknown one's, promises nothing.
func (c compatibleModel) takes(level ThinkingLevel) bool {
	if level == ThinkingOff {
		return c.off
	}
	return slices.Contains(c.efforts, string(level))
}

// compatibleThinkingRequest is how a compatible Messages endpoint is asked
// for level: disabled, or adaptive at the provider's own name for the
// effort, as Claude Code sends it. An empty level sends neither, leaving
// the model's default.
func compatibleThinkingRequest(model Model, level ThinkingLevel) (*anthropicThinking, *anthropicOutputConfig, error) {
	c, _ := model.compatible()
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

// ContextWindow is the context window, in tokens, of a model the package
// declares on api with its window — Bedrock's, Z.ai's and OpenRouter's —
// and false for any other. llmproxy's pass-throughs bound a request's size
// by it, and a harness that doesn't know the model is told it.
func ContextWindow(api API, id string) (int, bool) {
	if api == APIBedrockResponses {
		m, ok := bedrockModels[id]
		return m.window, ok
	}
	c, ok := Model{API: api, ID: id}.compatible()
	return c.window, ok
}
